package e2ee

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/id"
)

const (
	mallory = id.UserID("@mallory:example.org")
	carol   = id.UserID("@carol:example.org")
)

// copier adds a cross-signed member whose device claims the identity key of
// victim. Nothing proves that a device holds the identity key it publishes.
func (e *env) copier(t *testing.T, victim *peer) *peer {
	t.Helper()
	p := e.member(t, mallory, "MALLORY")
	resign(t, p, victim.mach.GetAccount(), p.mach.GetAccount())
	return p
}

func (e *env) remove(userID id.UserID, device id.DeviceID) {
	e.hs.mu.Lock()
	defer e.hs.mu.Unlock()
	delete(e.hs.devices[userID], device)
}

func duplicates() []Skipped {
	return []Skipped{
		{UserID: string(alice), DeviceID: "ALICE", Reason: SkipDuplicateKey},
		{UserID: string(mallory), DeviceID: "MALLORY", Reason: SkipDuplicateKey},
	}
}

func TestCopiedIdentityKey(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	bobPhone := e.member(t, bob, "BOB")
	attacker := e.copier(t, alicePhone)

	m := e.send(t)

	e.wantSkipped(t, duplicates()...)
	e.reads(t, bobPhone, m)
	if e.received(alicePhone) != 0 || e.received(attacker) != 0 {
		t.Error("a claimant of a copied identity key was sent something")
	}
	e.cannotRead(t, alicePhone, m)
	e.cannotRead(t, attacker, m)
}

// An Olm session made for the copy must never carry the victim's room key.
func TestCopiedIdentityKeyBeforeTheVictimJoins(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.hs.addDevice(t, alice, "ALICE").newIdentity(t)
	e.member(t, bob, "BOB")
	e.copier(t, alicePhone)
	e.send(t)

	e.hs.members[alice] = "join"
	second := e.send(t)
	e.wantSkipped(t, duplicates()...)
	e.cannotRead(t, alicePhone, second)

	e.remove(mallory, "MALLORY")
	third := e.send(t)
	e.wantSkipped(t, Skipped{UserID: string(mallory), Reason: SkipKeysUnavailable})
	e.reads(t, alicePhone, third)
}

func TestCopiedIdentityKeyRemovedBeforeTheVictimsSend(t *testing.T) {
	for name, sameRoom := range map[string]bool{"the victim joins": true, "the copy leaves": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.hs.addDevice(t, alice, "ALICE").newIdentity(t)
			e.member(t, bob, "BOB")
			e.copier(t, alicePhone)
			e.send(t)

			if sameRoom {
				e.remove(mallory, "MALLORY")
			} else {
				e.hs.members[mallory] = "leave"
			}
			e.hs.members[alice] = "join"
			m := e.send(t)

			e.reads(t, alicePhone, m)
		})
	}
}

// A device cannot claim another's signing key: it must sign itself with it.
// mautrix checks that, so this passes without any code of this package.
func TestCopiedSigningKeyIsRefused(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	attacker := e.member(t, mallory, "MALLORY")
	keys := roundTrip(t, e.hs.devices[mallory]["MALLORY"]["keys"]).(map[string]any)
	keys["ed25519:MALLORY"] = alicePhone.mach.GetAccount().SigningKey()
	e.hs.devices[mallory]["MALLORY"]["keys"] = keys

	m := e.send(t)

	e.wantSkipped(t, Skipped{UserID: string(mallory), DeviceID: "MALLORY", Reason: SkipUnverified})
	e.reads(t, alicePhone, m)
	e.cannotRead(t, attacker, m)
}

// unsignedSelfSigningKey publishes a self-signing key for the bot that the
// master key did not sign, and signs the bot's device with it.
func (e *env) unsignedSelfSigningKey(t *testing.T) {
	t.Helper()
	forged, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	keyID := "ed25519:" + forged.PublicKey().String()
	device := e.hs.devices[bot][botDevice]
	signed := roundTrip(t, device).(map[string]any)
	delete(signed, "signatures")
	delete(signed, "unsigned")
	signature, err := forged.SignJSON(signed)
	if err != nil {
		t.Fatal(err)
	}
	signatures := device["signatures"].(map[string]any)[string(bot)].(map[string]any)
	signatures[keyID] = signature
	e.hs.selfSigning[bot] = object{"user_id": bot, "usage": []string{"self_signing"}, "keys": object{keyID: forged.PublicKey()}}
}

func TestSelfSigningKeyThatTheMasterDidNotSign(t *testing.T) {
	e := newSetupEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	if err := e.setup(t, e.recoveryKey); err != nil {
		t.Fatal(err)
	}
	e.reads(t, alicePhone, e.send(t))
	e.unsignedSelfSigningKey(t)

	if err := e.trySend(t); !errors.Is(err, ErrNotSetUp) {
		t.Errorf("Encrypt error = %v, want ErrNotSetUp", err)
	}
	if err := e.setup(t, ""); !errors.Is(err, ErrRecoveryKeyRequired) {
		t.Errorf("Setup error = %v, want ErrRecoveryKeyRequired", err)
	}
	if err := e.setup(t, e.recoveryKey); !errors.Is(err, ErrRecoveryKeyMismatch) {
		t.Errorf("Setup with the key: %v, want ErrRecoveryKeyMismatch", err)
	}
}

// The same, in the answer to the query that Setup verifies its work with.
func TestSelfSigningSignatureGoneWhenSetupVerifies(t *testing.T) {
	e := newSetupEnv(t)
	e.hs.editQuery = func(answer map[string]object) {
		if _, signed := e.hs.devices[bot][botDevice]; !signed {
			return
		}
		signatures, _ := e.hs.devices[bot][botDevice]["signatures"].(map[string]any)[string(bot)].(map[string]any)
		if len(signatures) < 2 {
			return // not cross-signed yet
		}
		selfSigning := roundTrip(t, answer["self_signing_keys"][string(bot)]).(map[string]any)
		delete(selfSigning, "signatures")
		answer["self_signing_keys"][string(bot)] = selfSigning
	}

	if err := e.setup(t, e.recoveryKey); !errors.Is(err, ErrNotSetUp) {
		t.Fatalf("error = %v, want ErrNotSetUp", err)
	}
	if pin := e.loadState(t).OwnMasterKey; pin != "" {
		t.Errorf("pinned %q", pin)
	}
}

// mautrix decodes a keys/query answer as a whole, so a member could block every
// send with one mistyped field.
func TestMistypedEntries(t *testing.T) {
	for name, spoil := range map[string]func(e *env, device, master object){
		"algorithms": func(_ *env, device, _ object) { device["algorithms"] = 5 },
		"keys":       func(_ *env, device, _ object) { device["keys"] = "none" },
		"unsigned":   func(_ *env, device, _ object) { device["unsigned"] = []int{1} },
		"dehydrated": func(_ *env, device, _ object) { device["dehydrated"] = "no" },
		"master key": func(_ *env, _, master object) { master["signatures"] = 5 },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.member(t, alice, "ALICE")
			attacker := e.member(t, mallory, "MALLORY")
			spoil(e, e.hs.devices[mallory]["MALLORY"], e.hs.master[mallory])

			m := e.send(t)

			e.reads(t, alicePhone, m)
			e.cannotRead(t, attacker, m)
			e.wantSkipped(t, Skipped{UserID: string(mallory), DeviceID: "MALLORY", Reason: SkipUnverified})
		})
	}
}

// storeDevices adds n devices of userID to the stored state.
func (e *env) storeDevices(t *testing.T, userID id.UserID, n int) {
	t.Helper()
	c := testCodec(t)
	doc, err := c.load(t.Context(), e.store)
	if err != nil {
		t.Fatal(err)
	}
	user := &userState{Devices: map[id.DeviceID]deviceState{}}
	for i := range n {
		user.Devices[id.DeviceID(fmt.Sprintf("OLD%d", i))] = deviceState{IdentityKey: "i", SigningKey: "s"}
	}
	if doc.state.Users == nil {
		doc.state.Users = map[id.UserID]*userState{}
	}
	doc.state.Users[userID] = user
	if err := c.save(t.Context(), e.store, doc); err != nil {
		t.Fatal(err)
	}
}

// A device that cannot be stored cannot be checked for changed keys later.
func TestStoredDevicesAreCapped(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	bobPhone := e.member(t, bob, "BOB")
	e.storeDevices(t, alice, maxUserDevices)

	for range 2 {
		m := e.send(t)
		e.wantSkipped(t, Skipped{UserID: string(alice), DeviceID: "ALICE", Reason: SkipTooManyDevices})
		e.reads(t, bobPhone, m)
		e.cannotRead(t, alicePhone, m)
	}
	if got := len(e.loadState(t).Users[alice].Devices); got != maxUserDevices {
		t.Errorf("%d devices of alice are stored, want %d", got, maxUserDevices)
	}

	if err := e.enc.ResetUser(t.Context(), string(alice)); err != nil {
		t.Fatal(err)
	}
	e.reads(t, alicePhone, e.send(t))
}

// captured returns a store as after a keys/query with n devices of each user.
func captured(n int, users ...id.UserID) *crypto.MemoryStore {
	memory := crypto.NewMemoryStore(nil)
	for _, userID := range users {
		memory.Devices[userID] = map[id.DeviceID]*id.Device{}
		for i := range n {
			memory.Devices[userID][id.DeviceID(fmt.Sprintf("D%05d", i))] = &id.Device{IdentityKey: "i", SigningKey: "s"}
		}
	}
	return memory
}

func TestCaptureLimits(t *testing.T) {
	count := func(s *state) (devices int) {
		for _, user := range s.Users {
			devices += len(user.Devices)
		}
		return devices
	}
	t.Run("per user", func(t *testing.T) {
		s := &state{}
		excess := s.capture(captured(maxUserDevices+2, alice), []id.UserID{alice})
		want := []crypto.UserDevice{{UserID: alice, DeviceID: "D00500"}, {UserID: alice, DeviceID: "D00501"}}
		if count(s) != maxUserDevices || fmt.Sprint(excess) != fmt.Sprint(want) {
			t.Errorf("stored %d, excess %v", count(s), excess)
		}
		// What is stored stays usable.
		if excess := s.capture(captured(maxUserDevices, alice), []id.UserID{alice}); len(excess) != 0 {
			t.Errorf("excess = %v", excess)
		}
	})
	t.Run("in total", func(t *testing.T) {
		s := &state{}
		var users []id.UserID
		for i := range maxStoredDevices/maxUserDevices + 1 {
			users = append(users, id.UserID(fmt.Sprintf("@u%03d:example.org", i)))
		}
		excess := s.capture(captured(maxUserDevices, users...), users)
		if count(s) != maxStoredDevices || len(excess) != maxUserDevices {
			t.Errorf("stored %d, excess %d", count(s), len(excess))
		}
	})
	t.Run("users", func(t *testing.T) {
		s := &state{}
		var users []id.UserID
		for i := range maxStoredUsers + 1 {
			users = append(users, id.UserID(fmt.Sprintf("@u%05d:example.org", i)))
		}
		excess := s.capture(captured(1, users...), users)
		if len(s.Users) != maxStoredUsers || len(excess) != 1 || excess[0].UserID != users[maxStoredUsers] {
			t.Errorf("stored %d users, excess %v", len(s.Users), excess)
		}
	})
	t.Run("an over-long user ID", func(t *testing.T) {
		s := &state{}
		long := id.UserID("@" + strings.Repeat("x", 300) + ":example.org")
		if excess := s.capture(captured(1, long), []id.UserID{long}); len(s.Users) != 0 || len(excess) != 1 {
			t.Errorf("stored %d users, excess %d", len(s.Users), len(excess))
		}
	})
}

// Another process stores new keys for a device ID. The room session that was
// shared with the old keys must not be reused.
func TestSessionIsNotReusedForNewKeys(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	e.reads(t, alicePhone, e.send(t))

	clear(e.hs.oneTimeKeys[deviceID{alice, "ALICE"}])
	reinstalled := e.hs.addDevice(t, alice, "ALICE").signedBy(t, alicePhone.keys)
	other, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.ResetUser(t.Context(), string(alice)); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Encrypt(t.Context(), e.request("from the other process")); err != nil {
		t.Fatal(err)
	}
	e.hs.take(alice, "ALICE")

	e.reads(t, reinstalled, e.send(t))
}

func TestLoweredRotationPeriod(t *testing.T) {
	for _, setting := range []string{"rotation_period_msgs", "rotation_period_ms"} {
		t.Run(setting, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.member(t, alice, "ALICE")
			first := e.send(t)

			e.hs.encryption[setting] = json.Number("7200000")
			if setting == "rotation_period_msgs" {
				e.hs.encryption[setting] = json.Number("50")
			}
			second := e.send(t)

			if first.session(t) == second.session(t) {
				t.Error("the session was not rotated")
			}
			if third := e.send(t); third.session(t) != second.session(t) {
				t.Error("the new session was not reused")
			}
			e.reads(t, alicePhone, second)
		})
	}
}

func TestCopiedIdentityKeyOfTheBot(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	e.copier(t, e.bot)

	m := e.send(t)

	e.wantSkipped(t, Skipped{UserID: string(mallory), DeviceID: "MALLORY", Reason: SkipDuplicateKey})
	e.reads(t, alicePhone, m)
}

// Changing its keys instead of being removed must not keep the copy's claim.
func TestCopiedIdentityKeyWithdrawnByChangingKeys(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.hs.addDevice(t, alice, "ALICE").newIdentity(t)
	e.member(t, bob, "BOB")
	attacker := e.copier(t, alicePhone)
	e.send(t)

	resign(t, attacker, attacker.mach.GetAccount(), attacker.mach.GetAccount())
	e.hs.members[alice] = "join"
	m := e.send(t)

	e.wantSkipped(t, Skipped{UserID: string(mallory), DeviceID: "MALLORY", Reason: SkipDeviceKeyChanged})
	e.reads(t, alicePhone, m)
}

// mautrix decodes a keys/claim answer as a whole, so a member could block every
// send with one malformed one-time key.
func TestMalformedOneTimeKey(t *testing.T) {
	signed := func(key any) any { return object{"signed_curve25519:AAAA": key} }
	for name, entry := range map[string]any{
		"key of the wrong type":        signed(object{"key": 5}),
		"signatures of the wrong type": signed(object{"key": "k", "signatures": 5}),
		"a number as the key":          signed(5),
		"a number as the entry":        5,
	} {
		for route, redirected := range map[string]bool{"direct": false, "redirected": true} {
			t.Run(name+" "+route, func(t *testing.T) {
				e := newEnv(t)
				alicePhone := e.member(t, alice, "ALICE")
				attacker := e.member(t, mallory, "MALLORY")
				e.hs.editClaim = func(answer map[id.UserID]map[id.DeviceID]any) {
					if answer[mallory] != nil {
						answer[mallory]["MALLORY"] = entry
					}
				}
				if redirected {
					e.hs.override = func(w http.ResponseWriter, r *http.Request) bool {
						switch r.URL.Path {
						case "/_matrix/client/v3/keys/claim":
							http.Redirect(w, r, "/moved", http.StatusTemporaryRedirect)
						case "/moved":
							e.hs.keysClaim(w, r)
						default:
							return false
						}
						return true
					}
				}

				m := e.send(t)

				e.wantSkipped(t, Skipped{UserID: string(mallory), DeviceID: "MALLORY", Reason: SkipNoRoomKey})
				e.reads(t, alicePhone, m)
				e.cannotRead(t, attacker, m)
			})
		}
	}
}
