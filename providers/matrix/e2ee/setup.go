package e2ee

import (
	"context"
	"errors"
	"slices"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/ssss"
	"maunium.net/go/mautrix/id"
)

// identityKeysOnly is the number of one-time keys that mautrix aims to keep on
// the server. Telling it that they are there uploads the identity keys alone:
// this device receives nothing.
const identityKeysOnly = 50

// SetupRequest is what Setup needs to set up one device.
type SetupRequest struct {
	// HomeserverURL is the base URL of the homeserver's Client-Server API.
	HomeserverURL string
	// AccessToken is the access token of the device to set up. Secret.
	AccessToken string
	// RecoveryKey is the recovery key of the account's secret storage. Secret.
	// Required on the first Setup, and after the account's cross-signing was
	// reset. It is not stored.
	RecoveryKey string
}

// Setup uploads the device's keys and cross-signs the device with the
// account's existing self-signing key. Call it before the first Encrypt.
// Calling it again is safe, and writes nothing if nothing is missing.
//
// To change to a new device, empty the Store first, or Setup returns
// ErrDeviceMismatch. That drops every pin: the identity each user shows next is
// trusted.
//
// Use a device of its own, from a new login, that has no keys yet. The account
// must already have cross-signing and secret storage: Setup creates neither,
// and writes only the device's keys and one signature.
func (e *Encryptor) Setup(ctx context.Context, req SetupRequest) error {
	req.HomeserverURL = strings.TrimRight(strings.TrimSpace(req.HomeserverURL), "/")
	req.RecoveryKey = strings.TrimSpace(req.RecoveryKey)
	if req.HomeserverURL == "" || req.AccessToken == "" {
		return errors.New("e2ee: a setup request needs a homeserver URL and an access token")
	}
	return e.locked(ctx, func() error { return e.setup(ctx, req) })
}

// setupCall is one attempt at setting up a device.
type setupCall struct {
	ctx    context.Context // of the caller
	quiet  context.Context // carries the discarding logger
	client *mautrix.Client
	filter *keyFilter
}

// published is what a keys/query says about the bot's own user.
type published struct {
	memory *crypto.MemoryStore // holds the keys and verified signatures
	answer keyAnswer
	device *id.Device // nil if not listed, or not signed by itself
	listed bool
}

// setup is one run of Setup, from loading the state.
func (e *Encryptor) setup(ctx context.Context, req SetupRequest) error {
	doc, err := e.codec.load(ctx, e.store)
	if err != nil {
		return err
	}
	s := &doc.state
	client, filter, err := e.homeserver(req.HomeserverURL, req.AccessToken)
	if err != nil {
		return err
	}
	c := &setupCall{ctx: ctx, quiet: quiet.WithContext(ctx), client: client, filter: filter}

	who, err := client.Whoami(c.quiet)
	switch {
	case err != nil:
		return requestError(ctx, "whoami", err)
	case who == nil || who.UserID == "" || who.DeviceID == "":
		return errors.New("e2ee: whoami returned no user or device ID")
	case (s.UserID != "" || len(s.Account) > 0) && (s.UserID != who.UserID || s.DeviceID != who.DeviceID):
		return ErrDeviceMismatch
	}
	client.UserID, client.DeviceID = who.UserID, who.DeviceID

	before, err := c.query()
	if err != nil {
		return err
	}
	master := before.answer.master[who.UserID]
	if master == "" {
		return ErrCrossSigningMissing
	}
	memory, err := e.codec.memoryStore(s)
	if err != nil {
		return err
	}

	if req.RecoveryKey == "" {
		// Only a check that an earlier Setup still holds.
		if s.OwnMasterKey != master || !s.Uploaded || memory.Account == nil || !c.chain(before, master, memory.Account) {
			return ErrRecoveryKeyRequired
		}
		return nil
	}

	signer := newMachine(client, memory, &roomState{})
	defer signer.Destroy()
	if err := c.readSecretStorage(signer, req.RecoveryKey); err != nil {
		return err
	}
	// Before anything is written, the private keys must be those of the
	// identity that the homeserver publishes.
	private := signer.CrossSigningKeys.PublicKeys()
	selfSigning := before.answer.selfSigning[who.UserID]
	switch {
	case selfSigning == "":
		return ErrCrossSigningMissing
	case private.MasterKey != master || private.SelfSigningKey != selfSigning:
		return ErrRecoveryKeyMismatch
	}
	if signed, err := before.memory.IsKeySignedBy(c.quiet, who.UserID, selfSigning, who.UserID, master); err != nil || !signed {
		return errors.New("e2ee: the published self-signing key is not signed by the master key")
	}

	if err := e.uploadDeviceKeys(c, doc, signer, memory, before); err != nil {
		return err
	}

	if !c.chain(before, master, memory.Account) {
		// The keys/query that SignOwnDevice makes is not filtered: all it
		// reads is this device's keys, which must be signed by the account.
		if err := signer.SignOwnDevice(c.quiet, signer.OwnIdentity()); err != nil {
			return requestError(ctx, "sign the device", err)
		}
	}

	after, err := c.query()
	if err != nil {
		return err
	}
	if !c.chain(after, master, memory.Account) {
		return ErrNotSetUp
	}
	s.OwnMasterKey = master
	return e.codec.save(ctx, e.store, doc)
}

// uploadDeviceKeys sees to it that the homeserver has the keys of the state's
// account, which it makes and saves first if there is none. On return signer
// has loaded that account.
func (e *Encryptor) uploadDeviceKeys(c *setupCall, doc *document, signer *crypto.OlmMachine, memory *crypto.MemoryStore, server published) error {
	s := &doc.state
	switch {
	case !server.listed:
		if memory.Account == nil {
			// Saved before the upload, so that the keys on the server are
			// never those of an account that was lost.
			account := crypto.NewOlmAccount()
			if err := e.codec.setAccount(s, account); err != nil {
				return err
			}
			s.UserID, s.DeviceID = c.client.UserID, c.client.DeviceID
			if err := e.codec.save(c.ctx, e.store, doc); err != nil {
				return err
			}
			memory.Account = account
		}
		memory.Account.Shared = false
	case memory.Account != nil && server.device != nil &&
		server.device.SigningKey == memory.Account.SigningKey() && server.device.IdentityKey == memory.Account.IdentityKey():
		// The answer to an earlier upload may have been lost.
		memory.Account.Shared = true
	default:
		return ErrDeviceMismatch
	}

	if err := signer.Load(c.quiet); err != nil {
		return errors.New("e2ee: the Olm account could not be loaded")
	}
	if !memory.Account.Shared {
		if err := signer.ShareKeys(c.quiet, identityKeysOnly); err != nil {
			return requestError(c.ctx, "upload the device keys", err)
		}
	}
	if err := e.codec.setAccount(s, memory.Account); err != nil {
		return err
	}
	return e.codec.save(c.ctx, e.store, doc)
}

// query asks for the bot's own keys, into a store that holds nothing else.
func (c *setupCall) query() (published, error) {
	userID := c.client.UserID
	memory := crypto.NewMemoryStore(nil)
	mach := newMachine(c.client, memory, &roomState{})
	defer mach.Destroy()

	c.filter.asked = map[id.UserID]bool{userID: true}
	fetched, err := mach.FetchKeys(c.quiet, []id.UserID{userID}, true)
	c.filter.asked = nil
	if err != nil {
		return published{}, requestError(c.ctx, "query keys", err)
	}
	return published{
		memory: memory,
		answer: c.filter.answer,
		device: fetched[userID][c.client.DeviceID],
		listed: slices.Contains(c.filter.answer.devices[userID], c.client.DeviceID),
	}, nil
}

// chain reports whether the answer shows this device, with the keys of account,
// cross-signed under master.
func (c *setupCall) chain(p published, master id.Ed25519, account *crypto.OlmAccount) bool {
	return crossSigned(c.quiet, p.memory, p.answer, c.client.UserID, master, p.device, account)
}

// readSecretStorage gives mach the account's private cross-signing keys. No
// mautrix error is wrapped: see requestError.
func (c *setupCall) readSecretStorage(mach *crypto.OlmMachine, recoveryKey string) error {
	const step = "read secret storage"
	keyID, metadata, err := ssss.NewSSSSMachine(c.client).GetDefaultKeyData(c.quiet)
	switch {
	case errors.Is(err, ssss.ErrNoDefaultKeyID) || errors.Is(err, mautrix.MNotFound):
		return ErrCrossSigningMissing
	case err != nil:
		return requestError(c.ctx, step, err)
	case metadata == nil || metadata.Algorithm == "":
		return ErrCrossSigningMissing
	case metadata.Algorithm != ssss.AlgorithmAESHMACSHA2:
		return errors.New("e2ee: secret storage uses an unsupported algorithm")
	}
	// A key that cannot be checked here is checked by decrypting with it.
	key, err := metadata.VerifyRecoveryKey(keyID, recoveryKey)
	if err != nil && !errors.Is(err, ssss.ErrUnverifiableKey) {
		return ErrRecoveryKeyMismatch
	}
	err = mach.FetchCrossSigningKeysFromSSSS(c.quiet, key)
	switch {
	case errors.Is(err, mautrix.MNotFound) || errors.Is(err, ssss.ErrNotEncryptedForKey):
		return ErrCrossSigningMissing
	case errors.Is(err, ssss.ErrKeyDataMACMismatch):
		return ErrRecoveryKeyMismatch
	case err != nil:
		return requestError(c.ctx, step, err)
	}
	return nil
}
