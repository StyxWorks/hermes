package e2ee

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"maunium.net/go/mautrix/id"

	"github.com/styxworks/hermes/providers/matrix"
	"github.com/styxworks/hermes/transport"
)

// Errors returned by an Encryptor, to be tested for with errors.Is.
var (
	// ErrNotSetUp means that the device is not set up, or that the bot's own
	// cross-signing identity or the signature of its device has changed.
	ErrNotSetUp = errors.New("e2ee: the device is not set up or its cross-signing has changed")
	// ErrCrossSigningMissing means that the account has no cross-signing keys
	// that are both published and held in secret storage.
	ErrCrossSigningMissing = errors.New("e2ee: no cross-signing keys are published and held in secret storage")
	// ErrRecoveryKeyRequired means that Setup cannot do its work, or confirm
	// that it was done, without the recovery key.
	ErrRecoveryKeyRequired = errors.New("e2ee: the recovery key is required to set up the device")
	// ErrRecoveryKeyMismatch means that the recovery key is wrong, or that
	// secret storage holds other cross-signing keys than those published.
	ErrRecoveryKeyMismatch = errors.New("e2ee: the recovery key does not match the account's cross-signing identity")
	// ErrRoomNotEncrypted means that encryption is not turned on in the room.
	ErrRoomNotEncrypted = errors.New("e2ee: the room is not encrypted")
	// ErrNoRecipients means that no other user would be able to read the
	// message.
	ErrNoRecipients = errors.New("e2ee: no other user would be able to read the message")
	// ErrDeviceMismatch means that the state and the access token belong to
	// different devices, or that the state was lost. After the device changes,
	// Setup returns it until the host empties the Store, which drops every pin.
	ErrDeviceMismatch = errors.New("e2ee: the state and the access token belong to different devices, or the state was lost")
)

// errPanic never holds the panic value, which may hold secrets.
var errPanic = errors.New("e2ee: internal error: a panic was recovered")

// maxRestarts is how often a call starts again after ErrConflict.
const maxRestarts = 3

// Skipped is a recipient that was not given the key of a message.
type Skipped struct {
	UserID   string
	DeviceID string // empty when the reason is about the user
	Reason   SkipReason
}

// SkipReason says why a recipient got no key.
type SkipReason string

// The reasons for which a recipient gets no key.
const (
	SkipUnverified       SkipReason = "unverified"         // device not cross-signed
	SkipIdentityChanged  SkipReason = "identity changed"   // user's master key differs from the first seen
	SkipDeviceKeyChanged SkipReason = "device key changed" // known device ID, new keys
	SkipNoRoomKey        SkipReason = "no room key"        // no one-time or fallback key
	SkipKeysUnavailable  SkipReason = "keys unavailable"   // user omitted by the server, or has no device
	SkipNotAllowed       SkipReason = "not allowed"        // member not in AllowedUsers
	SkipDuplicateKey     SkipReason = "duplicate key"      // another device claims the same identity key
	SkipTooManyDevices   SkipReason = "too many devices"   // new device beyond what is stored
)

// Config configures an Encryptor.
type Config struct {
	// Wrapper makes every request to the homeserver, with its URLValidator
	// and ClientFactory. Required.
	Wrapper *transport.Wrapper
	// Store persists the state of the device. Required.
	Store Store
	// PickleKey seals the state: at least 32 random bytes. Required. Secret.
	PickleKey []byte
	// OnSkipped is told about each recipient that was not given the key.
	// Required, so that partial delivery is never silent. It is called after
	// the Encryptor's lock is released and before Encrypt returns, so it may
	// call ResetUser. It must not block. Concurrent calls of Encrypt call it
	// concurrently, so it must be safe for concurrent use.
	OnSkipped func(context.Context, Skipped)
	// AllowedUsers, if not empty, limits the keys to these user IDs and the
	// bot's own devices. Without it, every room member the homeserver lists
	// can get the key.
	AllowedUsers []string
}

// Encryptor implements matrix.Encryptor for one Matrix device. Create one per
// process and share it between all Senders that use that device: each new one
// claims one-time keys from, and sends a room key to, every recipient device.
// It is safe for concurrent use; calls run one at a time.
type Encryptor struct {
	wrapper   *transport.Wrapper
	store     Store
	codec     *codec
	onSkipped func(context.Context, Skipped)
	allowed   map[id.UserID]bool
	now       func() time.Time

	lock  chan struct{} // holds one value while a call runs
	cache sessionCache  // guarded by lock
}

var _ matrix.Encryptor = (*Encryptor)(nil)

// New returns an Encryptor. It makes no request.
func New(cfg Config) (*Encryptor, error) {
	switch {
	case cfg.Wrapper == nil:
		return nil, errors.New("e2ee: Wrapper is required")
	case cfg.Store == nil:
		return nil, errors.New("e2ee: Store is required")
	case cfg.OnSkipped == nil:
		return nil, errors.New("e2ee: OnSkipped is required")
	}
	codec, err := newCodec(cfg.PickleKey)
	if err != nil {
		return nil, err
	}
	allowed := make(map[id.UserID]bool, len(cfg.AllowedUsers))
	for _, userID := range cfg.AllowedUsers {
		if userID == "" {
			return nil, errors.New("e2ee: AllowedUsers holds an empty user ID")
		}
		allowed[id.UserID(userID)] = true
	}
	return &Encryptor{
		wrapper:   cfg.Wrapper,
		store:     cfg.Store,
		codec:     codec,
		onSkipped: cfg.OnSkipped,
		allowed:   allowed,
		now:       time.Now,
		lock:      make(chan struct{}, 1),
	}, nil
}

// Encrypt returns the m.room.encrypted content for req, after giving the room
// key to the devices that may read it: those that are cross-signed by the
// identity first seen for their user. Every other recipient is reported to
// Config.OnSkipped, also when the error is ErrNoRecipients.
//
// The room, its members and their keys are asked for on every call. No error
// holds the access token, the content or text supplied by the homeserver.
func (e *Encryptor) Encrypt(ctx context.Context, req matrix.EncryptRequest) (content json.RawMessage, err error) {
	defer func() {
		if recover() != nil {
			content, err = nil, errPanic
		}
	}()
	content, skipped, err := e.encryptLocked(ctx, req)
	if err == nil || errors.Is(err, ErrNoRecipients) {
		for _, s := range skipped {
			e.onSkipped(ctx, s)
		}
	}
	return content, err
}

// encryptLocked runs Encrypt under the lock, which is released before the
// skipped recipients are reported.
func (e *Encryptor) encryptLocked(ctx context.Context, req matrix.EncryptRequest) (content json.RawMessage, skipped []Skipped, err error) {
	var object map[string]json.RawMessage
	if req.AccessToken == "" || req.RoomID == "" || json.Unmarshal(req.Content, &object) != nil || object == nil {
		return nil, nil, errors.New("e2ee: a request needs an access token, a room ID and a JSON object as content")
	}
	err = e.locked(ctx, func() (err error) {
		content, skipped, err = e.attempt(ctx, req)
		if err != nil {
			delete(e.cache.rooms, id.RoomID(req.RoomID))
		}
		return err
	})
	return content, skipped, err
}

// ResetUser forgets what is stored about a user (pinned identity, device keys,
// Olm sessions), so that their current identity is trusted on next use. For the
// bot's own user ID the device must then be set up again with the recovery key.
func (e *Encryptor) ResetUser(ctx context.Context, userID string) error {
	return e.locked(ctx, func() error { return e.reset(ctx, id.UserID(userID)) })
}

func (e *Encryptor) reset(ctx context.Context, userID id.UserID) error {
	doc, err := e.codec.load(ctx, e.store)
	if err != nil {
		return err
	}
	if user := doc.state.Users[userID]; user != nil {
		for _, device := range user.Devices {
			delete(e.cache.olm, device.IdentityKey)
		}
	}
	// Share anew, whoever was given the current keys.
	clear(e.cache.rooms)
	delete(doc.state.Users, userID)
	if userID == doc.state.UserID {
		doc.state.OwnMasterKey = ""
	}
	return e.codec.save(ctx, e.store, doc)
}

// locked runs f under the lock, and again, at most maxRestarts times, while it
// returns ErrConflict. A panic ends every session and is returned as an error
// that does not hold the panic value.
func (e *Encryptor) locked(ctx context.Context, f func() error) (err error) {
	defer func() {
		if recover() != nil {
			err = errPanic
		}
	}()
	if err := e.acquire(ctx); err != nil {
		return err
	}
	defer e.release()

	returned := false
	defer func() {
		if !returned { // a panic: trust no session
			e.cache = sessionCache{}
		}
	}()
	for restarts := 0; ; restarts++ {
		if err = f(); !errors.Is(err, ErrConflict) || restarts == maxRestarts {
			break
		}
	}
	returned = true
	return err
}

// acquire takes the lock, unless ctx ends first.
func (e *Encryptor) acquire(ctx context.Context) error {
	select {
	case e.lock <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("e2ee: %w", ctx.Err())
	}
	// Both cases may have been ready.
	if err := ctx.Err(); err != nil {
		e.release()
		return fmt.Errorf("e2ee: %w", err)
	}
	return nil
}

func (e *Encryptor) release() { <-e.lock }
