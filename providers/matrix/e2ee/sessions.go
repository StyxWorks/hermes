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
	rooms map[id.RoomID]*roomSession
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
// eligible devices.
func (r *roomSession) usable(sharedHistory bool, eligible devices, now time.Time) bool {
	if r.session.Expired() || r.sharedHistory != sharedHistory ||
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
