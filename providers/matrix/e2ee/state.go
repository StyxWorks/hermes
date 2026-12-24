package e2ee

import (
	"errors"
	"maps"
	"slices"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/id"
)

// The most that is stored, so that the state cannot grow without bound. A device
// that cannot be stored cannot be checked for changed keys later, so it is given
// no room key.
const (
	maxUserDevices   = 500
	maxStoredDevices = 10000
	maxStoredUsers   = 5000
	maxIDBytes       = 255 // of a user or device ID
	maxKeyBytes      = 64  // of a public key, 43 characters in Matrix
)

// state is what is persisted about one device. It holds no Olm or Megolm
// session, so a restored or rolled back state cannot make one be used again, and
// no signature or cross-signing private key.
type state struct {
	Version int `json:"version"`

	// UserID and DeviceID are the device the state belongs to.
	UserID   id.UserID   `json:"user_id,omitempty"`
	DeviceID id.DeviceID `json:"device_id,omitempty"`

	// Account is the pickled Olm account, the identity of the device. Uploaded
	// says whether the homeserver has its keys.
	Account  []byte `json:"account,omitempty"`
	Uploaded bool   `json:"uploaded,omitempty"`

	// OwnMasterKey is the bot's own cross-signing master key. It comes from
	// secret storage, never from the homeserver's word.
	OwnMasterKey id.Ed25519 `json:"own_master_key,omitempty"`

	Users map[id.UserID]*userState `json:"users,omitempty"`
}

// userState is what is stored about one user, the bot's own user included.
type userState struct {
	// MasterKey is the first master key seen for another user. It is empty for
	// the bot's own user, whose pin is state.OwnMasterKey.
	MasterKey id.Ed25519                  `json:"master_key,omitempty"`
	Devices   map[id.DeviceID]deviceState `json:"devices,omitempty"`
}

// deviceState holds the keys first seen for a device ID.
type deviceState struct {
	IdentityKey id.Curve25519 `json:"identity_key"`
	SigningKey  id.Ed25519    `json:"signing_key"`
}

// setAccount puts account into s.
func (c *codec) setAccount(s *state, account *crypto.OlmAccount) error {
	pickled, err := account.Internal.Pickle(c.accountKey)
	if err != nil {
		return errors.New("e2ee: the Olm account could not be pickled")
	}
	s.Account, s.Uploaded = pickled, account.Shared
	return nil
}

// memoryStore returns a new mautrix store holding what s knows: the account, the
// device keys and the pinned master keys. A pin is put in as both the current
// and the first seen key, so it stays in force until a keys/query says
// otherwise.
func (c *codec) memoryStore(s *state) (*crypto.MemoryStore, error) {
	memory := crypto.NewMemoryStore(nil)
	if len(s.Account) > 0 {
		// A copy, because an olm driver may overwrite its input.
		account, err := olm.AccountFromPickled(slices.Clone(s.Account), c.accountKey)
		if err != nil {
			return nil, errors.New("e2ee: the Olm account in the state does not open")
		}
		memory.Account = &crypto.OlmAccount{Internal: account, Shared: s.Uploaded}
	}
	pin := func(userID id.UserID, key id.Ed25519) {
		if key != "" {
			memory.CrossSigningKeys[userID] = map[id.CrossSigningUsage]id.CrossSigningKey{
				id.XSUsageMaster: {Key: key, First: key},
			}
		}
	}
	for userID, user := range s.Users {
		pin(userID, user.MasterKey)
		if len(user.Devices) == 0 {
			continue
		}
		devices := make(map[id.DeviceID]*id.Device, len(user.Devices))
		for deviceID, keys := range user.Devices {
			devices[deviceID] = &id.Device{
				UserID:      userID,
				DeviceID:    deviceID,
				IdentityKey: keys.IdentityKey,
				SigningKey:  keys.SigningKey,
			}
		}
		memory.Devices[userID] = devices
	}
	pin(s.UserID, s.OwnMasterKey)
	return memory, nil
}

// capture records what memory holds about users after a keys/query: the keys of
// their devices and, for other users, the first seen master key. It only adds. A
// stored key or pin is never changed or removed, not even when the device is
// gone from the answer, so that a later answer cannot replace it. The bot's own
// pin is not written here. It returns the devices that the limits leave no room
// for.
func (s *state) capture(memory *crypto.MemoryStore, users []id.UserID) (excess []crypto.UserDevice) {
	total := 0
	for _, user := range s.Users {
		total += len(user.Devices)
	}
	for _, userID := range users {
		var pin id.Ed25519
		if userID != s.UserID {
			pin = memory.CrossSigningKeys[userID][id.XSUsageMaster].First
		}
		devices := memory.Devices[userID]
		if pin == "" && len(devices) == 0 {
			continue
		}

		if s.Users == nil {
			s.Users = map[id.UserID]*userState{}
		}
		user := s.Users[userID]
		if user == nil {
			if len(s.Users) >= maxStoredUsers || len(userID) > maxIDBytes {
				for _, deviceID := range slices.Sorted(maps.Keys(devices)) {
					excess = append(excess, crypto.UserDevice{UserID: userID, DeviceID: deviceID})
				}
				continue
			}
			user = &userState{}
			s.Users[userID] = user
		}
		if user.MasterKey == "" {
			user.MasterKey = pin
		}
		// Sorted, so that the same devices are left out each time.
		for _, deviceID := range slices.Sorted(maps.Keys(devices)) {
			if _, known := user.Devices[deviceID]; known {
				continue
			}
			if len(user.Devices) >= maxUserDevices || total >= maxStoredDevices {
				excess = append(excess, crypto.UserDevice{UserID: userID, DeviceID: deviceID})
				continue
			}
			if user.Devices == nil {
				user.Devices = map[id.DeviceID]deviceState{}
			}
			user.Devices[deviceID] = deviceState{IdentityKey: devices[deviceID].IdentityKey, SigningKey: devices[deviceID].SigningKey}
			total++
		}
	}
	return excess
}
