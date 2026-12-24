package e2ee

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"maps"
	"slices"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/styxworks/hermes/providers/matrix"
)

// maxDevices is the most devices a room key is shared with.
const maxDevices = 1000

// call is one attempt at encrypting a message.
type call struct {
	ctx     context.Context // carries the discarding logger
	mach    *crypto.OlmMachine
	memory  *crypto.MemoryStore
	filter  *keyFilter // the one of the client that mach uses
	state   *state
	skipped []Skipped
}

func (c *call) skip(userID id.UserID, deviceID id.DeviceID, reason SkipReason) {
	c.skipped = append(c.skipped, Skipped{UserID: string(userID), DeviceID: string(deviceID), Reason: reason})
}

// attempt is one run of Encrypt, from loading the state. The recipients it
// returns are sorted.
func (e *Encryptor) attempt(ctx context.Context, req matrix.EncryptRequest) (json.RawMessage, []Skipped, error) {
	doc, err := e.codec.load(ctx, e.store)
	if err != nil {
		return nil, nil, err
	}
	s := &doc.state
	if len(s.Account) == 0 || !s.Uploaded || s.OwnMasterKey == "" || s.UserID == "" || s.DeviceID == "" {
		return nil, nil, ErrNotSetUp
	}
	memory, err := e.codec.memoryStore(s)
	if err != nil {
		return nil, nil, err
	}
	// Before anything else is done with the sessions: the Store may now hold
	// another account.
	e.cache.bind(account{s.UserID, s.DeviceID, memory.Account.IdentityKey()})
	memory.Sessions = e.cache.olm

	client, filter, err := e.homeserver(req.HomeserverURL, req.AccessToken)
	if err != nil {
		return nil, nil, err
	}
	ctxQuiet := quiet.WithContext(ctx)
	who, err := client.Whoami(ctxQuiet)
	switch {
	case err != nil:
		return nil, nil, requestError(ctx, "whoami", err)
	case who == nil || who.DeviceID == "":
		return nil, nil, errors.New("e2ee: whoami returned no device ID")
	case who.UserID != s.UserID || who.DeviceID != s.DeviceID:
		return nil, nil, ErrDeviceMismatch
	}
	client.UserID, client.DeviceID = s.UserID, s.DeviceID

	roomID := id.RoomID(req.RoomID)
	settings, err := room(ctxQuiet, client, roomID)
	if err != nil {
		return nil, nil, err
	}
	users, err := members(ctxQuiet, client, roomID, settings.history.HistoryVisibility)
	if err != nil {
		return nil, nil, err
	}

	c := &call{ctx: ctxQuiet, memory: memory, filter: filter, state: s}
	c.mach = newMachine(client, memory, settings)
	if err := c.mach.Load(ctxQuiet); err != nil {
		return nil, nil, errors.New("e2ee: the Olm account could not be loaded")
	}
	defer c.mach.Destroy()

	delete(users, s.UserID)
	for userID := range users {
		if len(e.allowed) > 0 && !e.allowed[userID] {
			c.skip(userID, "", SkipNotAllowed)
			delete(users, userID)
		}
	}
	users[s.UserID] = true
	queried := slices.Sorted(maps.Keys(users))

	filter.asked = users
	fetched, err := c.mach.FetchKeys(ctxQuiet, slices.Clone(queried), true)
	filter.asked = nil
	if err != nil {
		return nil, nil, requestError(ctx, "query keys", err)
	}

	// The keys of this device are known from the account, so what the server
	// says about it is checked, and not stored.
	own := fetched[s.UserID][s.DeviceID]
	delete(memory.Devices[s.UserID], s.DeviceID)
	excess := s.capture(memory, queried)
	if err := e.codec.save(ctx, e.store, doc); err != nil {
		return nil, nil, err
	}
	if err := c.checkOwnDevice(filter.answer, own); err != nil {
		return nil, nil, err
	}

	eligible, shareWith := c.recipients(queried, filter.answer, fetched, excess)
	if len(eligible) > maxDevices {
		return nil, nil, errors.New("e2ee: the room has more than 1000 devices")
	}
	content, err := e.encrypt(c, roomID, settings, eligible, shareWith, req.Content)
	slices.SortFunc(c.skipped, func(a, b Skipped) int {
		return cmp.Or(cmp.Compare(a.UserID, b.UserID), cmp.Compare(a.DeviceID, b.DeviceID))
	})
	return content, c.skipped, err
}

// checkOwnDevice fails unless the homeserver publishes the pinned master key for
// the bot, and this device is cross-signed under it. Without this check mautrix
// would trust a new master key on first use.
func (c *call) checkOwnDevice(answer keyAnswer, own *id.Device) error {
	if !crossSigned(c.ctx, c.memory, answer, c.state.UserID, c.state.OwnMasterKey, own, c.memory.Account) {
		return ErrNotSetUp
	}
	return nil
}

// crossSigned reports whether a keys/query answer publishes master for userID,
// and shows device, with the keys of account, signed by a self-signing key that
// master signed. memory holds the signatures that mautrix verified in the
// answer.
func crossSigned(ctx context.Context, memory *crypto.MemoryStore, answer keyAnswer, userID id.UserID, master id.Ed25519, device *id.Device, account *crypto.OlmAccount) bool {
	selfSigning := answer.selfSigning[userID]
	if master == "" || answer.master[userID] != master || selfSigning == "" || device == nil ||
		device.SigningKey != account.SigningKey() || device.IdentityKey != account.IdentityKey() {
		return false
	}
	keySigned, err := memory.IsKeySignedBy(ctx, userID, selfSigning, userID, master)
	if err != nil || !keySigned {
		return false
	}
	deviceSigned, err := memory.IsKeySignedBy(ctx, userID, device.SigningKey, userID, selfSigning)
	return err == nil && deviceSigned
}

// recipients sorts out which of the devices in the answer may be given the key,
// reporting the others. It returns the eligible devices and the users to share
// with. Only what the answer holds is used, never a stored device. excess are
// the devices that could not be stored.
func (c *call) recipients(queried []id.UserID, answer keyAnswer, fetched map[id.UserID]map[id.DeviceID]*id.Device, excess []crypto.UserDevice) (devices, []id.UserID) {
	unstored := map[crypto.UserDevice]bool{}
	for _, device := range excess {
		unstored[device] = true
		delete(c.memory.Devices[device.UserID], device.DeviceID)
	}
	// Who claims each identity key, this device included. Only devices that
	// could otherwise be given the room key count, so that nobody else can
	// cost another its key.
	claims := map[id.Curve25519]int{c.memory.Account.IdentityKey(): 1}
	eligible := devices{}
	for _, userID := range queried {
		own := userID == c.state.UserID
		if len(answer.devices[userID]) == 0 {
			if !own {
				c.skip(userID, "", SkipKeysUnavailable)
			}
			continue
		}
		for _, deviceID := range answer.devices[userID] {
			if own && deviceID == c.state.DeviceID {
				continue
			}
			if unstored[crypto.UserDevice{UserID: userID, DeviceID: deviceID}] {
				c.skip(userID, deviceID, SkipTooManyDevices)
				continue
			}
			device, valid := fetched[userID][deviceID]
			if !valid { // bad entry, or mautrix refused its self-signature
				c.skip(userID, deviceID, SkipUnverified)
				continue
			}
			trust, err := c.mach.ResolveTrustContext(c.ctx, device)
			master := c.memory.CrossSigningKeys[userID][id.XSUsageMaster]
			// Devices that mautrix does not trust either stay, so that it
			// tells them why they get no key. The others must go.
			remove := trust >= id.TrustStateCrossSignedTOFU
			switch {
			// mautrix keeps the old keys, but its trust ignores this mark.
			case device.Trust == id.TrustStateDeviceKeyMismatch:
				c.skip(userID, deviceID, SkipDeviceKeyChanged)
				remove = true
			case master.Key != master.First:
				c.skip(userID, deviceID, SkipIdentityChanged)
			case err != nil || trust < id.TrustStateCrossSignedTOFU:
				c.skip(userID, deviceID, SkipUnverified)
			default:
				eligible[crypto.UserDevice{UserID: userID, DeviceID: deviceID}] = device.IdentityKey
				claims[device.IdentityKey]++
				continue
			}
			if remove {
				delete(c.memory.Devices[userID], deviceID)
			}
		}
	}
	// One of the claims of a key is false, and it cannot be told which.
	for device, identity := range eligible {
		if claims[identity] > 1 {
			c.skip(device.UserID, device.DeviceID, SkipDuplicateKey)
			delete(eligible, device)
			delete(c.memory.Devices[device.UserID], device.DeviceID)
		}
	}
	var shareWith []id.UserID
	for _, userID := range queried {
		if len(fetched[userID]) > 0 {
			shareWith = append(shareWith, userID)
		}
	}
	return eligible, shareWith
}

// encrypt encrypts content with the room's session, sharing a new one first if
// the current one may not be used for the eligible devices.
func (e *Encryptor) encrypt(c *call, roomID id.RoomID, settings *roomState, eligible devices, shareWith []id.UserID, content json.RawMessage) (json.RawMessage, error) {
	current := e.cache.rooms[roomID]
	delete(e.cache.rooms, roomID) // put back only on success
	others := false
	for device := range eligible {
		others = others || device.UserID != c.state.UserID
	}
	if !others {
		return nil, ErrNoRecipients
	}

	sharedHistory := settings.history.SharedHistory()
	limits, err := crypto.NewOutboundGroupSession(roomID, &settings.encryption, nil)
	if err != nil {
		return nil, errors.New("e2ee: no room session could be made")
	}
	if current != nil && current.usable(limits, sharedHistory, eligible, e.now()) {
		if err := c.memory.AddOutboundGroupSession(c.ctx, current.session); err != nil {
			return nil, errors.New("e2ee: the room session could not be used")
		}
	} else {
		e.cache.assign(eligible)
		if current, err = c.share(roomID, eligible, shareWith); err != nil {
			return nil, err
		}
		current.sharedHistory = sharedHistory
		current.retryAt = e.now().Add(retryAfter)
	}
	for device := range current.unreachable {
		c.skip(device.UserID, device.DeviceID, SkipNoRoomKey)
	}
	if !current.reaches(c.state.UserID) {
		return nil, ErrNoRecipients
	}

	encrypted, err := c.mach.EncryptMegolmEvent(c.ctx, roomID, event.EventMessage, jsontext.Value(content))
	if err != nil {
		// Not wrapped: it can quote the plain text.
		return nil, errors.New("e2ee: the content could not be encrypted")
	}
	// Only these fields: mautrix may add more, taken from the plain content.
	out, err := json.Marshal(map[string]string{
		"algorithm":  string(encrypted.Algorithm),
		"ciphertext": string(encrypted.MegolmCiphertext),
		"sender_key": string(encrypted.SenderKey),
		"session_id": string(encrypted.SessionID),
		//lint:ignore SA1019 deprecated in Matrix 1.3, still sent for older clients
		"device_id": string(encrypted.DeviceID),
	})
	if err != nil {
		return nil, errors.New("e2ee: the content could not be encrypted")
	}
	e.cache.rooms[roomID] = current
	return out, nil
}

// share makes a new session for the room, gives it to the eligible devices and
// records which of them received it: mautrix reports success when some did not.
func (c *call) share(roomID id.RoomID, eligible devices, shareWith []id.UserID) (*roomSession, error) {
	c.filter.claiming = true
	err := c.mach.ShareGroupSession(c.ctx, roomID, shareWith)
	c.filter.claiming = false
	if err != nil {
		return nil, requestError(c.ctx, "share the room key", err)
	}
	session, err := c.memory.GetOutboundGroupSession(c.ctx, roomID)
	if err != nil || session == nil {
		return nil, errors.New("e2ee: no room session was made")
	}
	shared := &roomSession{session: session, delivered: devices{}, unreachable: maps.Clone(eligible)}
	for device, sharing := range session.Users {
		if sharing != crypto.OGSAlreadyShared {
			continue
		}
		identity, ok := eligible[device]
		if !ok {
			return nil, errors.New("e2ee: the room key was shared with a device that is not eligible")
		}
		shared.delivered[device] = identity
		delete(shared.unreachable, device)
	}
	return shared, nil
}
