package e2ee

import (
	"time"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"
)

// retryAfter is how long a room's session is kept when an eligible device could
// not be given it.
const retryAfter = time.Hour

// account identifies the account that sessions belong to.
type account struct {
	userID   id.UserID
	deviceID id.DeviceID
	identity id.Curve25519
}

// devices holds the identity key of each of a set of devices.
type devices map[crypto.UserDevice]id.Curve25519

// sessionCache holds the Olm and outbound Megolm sessions. They are never
// persisted, so that no stored state can make one be used again.
type sessionCache struct {
	owner account
	olm   map[id.SenderKey]crypto.OlmSessionList
	// peers is the device that the Olm sessions of an identity key are for.
	peers map[id.SenderKey]crypto.UserDevice
	rooms map[id.RoomID]*roomSession
}

// assign gives the Olm sessions of each identity key to the eligible device that
// publishes it, ending those made for another device: nothing proves that a
// device holds the identity key it publishes, and mautrix finds sessions by that
// key alone. It must be called before sessions are made or used.
func (c *sessionCache) assign(eligible devices) {
	for device, identity := range eligible {
		if peer, ok := c.peers[identity]; ok && peer != device {
			delete(c.olm, identity)
		}
		c.peers[identity] = device
	}
}

// bind drops everything unless it belongs to owner. It must be called before
// the sessions are used with a loaded state.
func (c *sessionCache) bind(owner account) {
	if c.rooms != nil && c.owner == owner {
		return
	}
	*c = sessionCache{
		owner: owner,
		olm:   map[id.SenderKey]crypto.OlmSessionList{},
		peers: map[id.SenderKey]crypto.UserDevice{},
		rooms: map[id.RoomID]*roomSession{},
	}
}

// roomSession is the outbound Megolm session of a room.
type roomSession struct {
	session       *crypto.OutboundGroupSession
	sharedHistory bool
	delivered     devices // were given the session
	unreachable   devices // may read, but could not be given it
	retryAt       time.Time
}

// usable reports whether the session may encrypt a message for exactly the
// eligible devices. limits is a session as the room's settings would make it
// now: they may have been lowered since this one was made.
func (r *roomSession) usable(limits *crypto.OutboundGroupSession, sharedHistory bool, eligible devices, now time.Time) bool {
	if r.session.Expired() || r.session.MaxAge > limits.MaxAge || r.session.MaxMessages > limits.MaxMessages ||
		r.sharedHistory != sharedHistory ||
		len(eligible) != len(r.delivered)+len(r.unreachable) ||
		(len(r.unreachable) > 0 && !now.Before(r.retryAt)) {
		return false
	}
	for device, identity := range eligible {
		if r.delivered[device] != identity && r.unreachable[device] != identity {
			return false
		}
	}
	return true
}

// reaches reports whether a device of another user than own holds the session.
func (r *roomSession) reaches(own id.UserID) bool {
	for device := range r.delivered {
		if device.UserID != own {
			return true
		}
	}
	return false
}
