package e2ee

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

// uncrossSign removes every signature on a device but its own.
func (e *env) uncrossSign(userID id.UserID, device id.DeviceID) {
	e.hs.mu.Lock()
	defer e.hs.mu.Unlock()
	signatures := e.hs.devices[userID][device]["signatures"].(map[string]any)[string(userID)].(map[string]any)
	for keyID := range signatures {
		if keyID != "ed25519:"+string(device) {
			delete(signatures, keyID)
		}
	}
}

// A copy from a device that would get no key anyway must not cost the victim
// its own.
func TestIneligibleCopyDoesNotExcludeTheVictim(t *testing.T) {
	for name, test := range map[string]struct {
		spoil  func(t *testing.T, e *env, attacker, victim *peer)
		reason SkipReason
	}{
		"not cross-signed": {
			spoil:  func(_ *testing.T, e *env, _, _ *peer) { e.uncrossSign(mallory, "MALLORY") },
			reason: SkipUnverified,
		},
		"identity changed": {
			// New device IDs, so that no stored key changes.
			spoil: func(t *testing.T, e *env, _, victim *peer) {
				e.remove(mallory, "MALLORY")
				e.hs.addDevice(t, mallory, "FIRST").newIdentity(t)
				e.send(t)
				e.remove(mallory, "FIRST")
				again := e.hs.addDevice(t, mallory, "MALLORY").newIdentity(t)
				resign(t, again, victim.mach.GetAccount(), again.mach.GetAccount())
			},
			reason: SkipIdentityChanged,
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.member(t, alice, "ALICE")
			attacker := e.copier(t, alicePhone)
			test.spoil(t, e, attacker, alicePhone)

			m := e.send(t)

			e.wantSkipped(t, Skipped{UserID: string(mallory), DeviceID: "MALLORY", Reason: test.reason})
			e.reads(t, alicePhone, m)
		})
	}
}

// laterCopier sets up a victim that has been sent a key, so that there is an
// Olm session for its identity key, and a copier that is not yet cross-signed.
func laterCopier(t *testing.T) (e *env, alicePhone, bobPhone *peer, crossSign func()) {
	t.Helper()
	e = newEnv(t)
	alicePhone = e.member(t, alice, "ALICE")
	bobPhone = e.member(t, bob, "BOB")
	attacker := e.copier(t, alicePhone)
	e.uncrossSign(mallory, "MALLORY")
	e.reads(t, alicePhone, e.send(t))
	e.takeSkipped()
	return e, alicePhone, bobPhone, func() {
		resign(t, attacker, alicePhone.mach.GetAccount(), attacker.mach.GetAccount())
	}
}

func TestCopierCrossSignedLater(t *testing.T) {
	t.Run("with the victim there", func(t *testing.T) {
		e, alicePhone, bobPhone, crossSign := laterCopier(t)
		crossSign()

		m := e.send(t)
		e.wantSkipped(t, duplicates()...)
		e.cannotRead(t, alicePhone, m)
		e.reads(t, bobPhone, m)

		e.remove(mallory, "MALLORY")
		e.reads(t, alicePhone, e.send(t))
	})
	t.Run("with the victim away", func(t *testing.T) {
		e, alicePhone, _, crossSign := laterCopier(t)
		e.hs.members[alice] = "leave"
		crossSign()
		claims := e.hs.count("/keys/claim")

		e.send(t)
		// A session of its own, not the one that was made for the victim.
		if got := e.hs.count("/keys/claim"); got != claims+1 {
			t.Errorf("%d keys claims, want %d", got, claims+1)
		}

		e.hs.members[alice] = "join"
		e.remove(mallory, "MALLORY")
		e.reads(t, alicePhone, e.send(t))
	})
}

// deepen serves path with each "DEEP" string replaced by arrays nested 9996
// deep. The fake cannot encode that itself. It returns how often it did.
func (e *env) deepen(t *testing.T, path string, handler http.HandlerFunc) (replaced *int) {
	replaced = new(int)
	e.hs.override = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != path {
			return false
		}
		recorded := httptest.NewRecorder()
		handler(recorded, r)
		body := recorded.Body.String()
		e.hs.mu.Lock()
		*replaced += strings.Count(body, `"DEEP"`)
		e.hs.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, strings.ReplaceAll(body, `"DEEP"`, strings.Repeat("[", 9996)+strings.Repeat("]", 9996)))
		return true
	}
	return replaced
}

// A member can publish an entry that decodes on its own but not inside the
// answer that holds it, or that is simply huge.
func TestOversizedEntryOfOneMember(t *testing.T) {
	for name, spoil := range map[string]func(e *env){
		"deep device": func(e *env) { e.hs.devices[mallory]["MALLORY"]["unsigned"] = object{"x": "DEEP"} },
		"huge device": func(e *env) {
			e.hs.devices[mallory]["MALLORY"]["unsigned"] = object{"x": strings.Repeat("a", 20000)}
		},
		"deep master key": func(e *env) { e.hs.master[mallory]["unsigned"] = object{"x": "DEEP"} },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.member(t, alice, "ALICE")
			e.member(t, mallory, "MALLORY")
			spoil(e)
			replaced := e.deepen(t, "/_matrix/client/v3/keys/query", e.hs.keysQuery)

			m := e.send(t)

			if strings.HasPrefix(name, "deep") && *replaced == 0 {
				t.Fatal("nothing deep was served")
			}

			e.wantSkipped(t, Skipped{UserID: string(mallory), DeviceID: "MALLORY", Reason: SkipUnverified})
			e.reads(t, alicePhone, m)
		})
	}
	t.Run("deep one-time key", func(t *testing.T) {
		e := newEnv(t)
		alicePhone := e.member(t, alice, "ALICE")
		e.member(t, mallory, "MALLORY")
		e.hs.editClaim = func(answer map[id.UserID]map[id.DeviceID]any) {
			if answer[mallory] != nil {
				answer[mallory]["MALLORY"] = object{"signed_curve25519:AAAA": object{"key": "k", "x": "DEEP"}}
			}
		}
		replaced := e.deepen(t, "/_matrix/client/v3/keys/claim", e.hs.keysClaim)

		m := e.send(t)

		if *replaced == 0 {
			t.Fatal("nothing deep was served")
		}

		e.wantSkipped(t, Skipped{UserID: string(mallory), DeviceID: "MALLORY", Reason: SkipNoRoomKey})
		e.reads(t, alicePhone, m)
	})
}

// splice serves the fake's answers to paths containing part with change applied
// to the body.
func (e *env) splice(part string, change func(body string) string) {
	e.hs.override = func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.Contains(r.URL.Path, part) {
			return false
		}
		recorded := httptest.NewRecorder()
		e.hs.mux.ServeHTTP(recorded, r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(recorded.Code)
		_, _ = io.WriteString(w, change(recorded.Body.String()))
		return true
	}
}

// tooDeep is deeper than the parser accepts.
var tooDeep = strings.Repeat("[", 12000) + strings.Repeat("]", 12000)

func TestDeeplyNestedMemberEvent(t *testing.T) {
	for name, field := range map[string][2]string{
		"in the content":          {`"membership":`, `"x":` + tooDeep + `,"membership":`},
		"in the previous content": {`"content":`, `"unsigned":{"prev_content":{"x":` + tooDeep + `}},"content":`},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.member(t, alice, "ALICE")
			bobPhone := e.member(t, bob, "BOB")
			e.hs.members[bob] = "invite"
			e.splice("/members", func(body string) string { return strings.ReplaceAll(body, field[0], field[1]) })

			m := e.send(t)

			e.wantSkipped(t)
			e.reads(t, alicePhone, m)
			e.reads(t, bobPhone, m)
		})
	}
}

// A member whose membership cannot be read may not be left out silently.
func TestUnreadableMembership(t *testing.T) {
	for name, field := range map[string]string{
		"too deep": `"membership":` + tooDeep,
		"an array": `"membership":["join"]`,
		"a number": `"membership":5`,
		"missing":  `"other":"join"`,
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.member(t, alice, "ALICE") // the first event of the answer
			e.member(t, bob, "BOB")
			e.splice("/members", func(body string) string { return strings.Replace(body, `"membership":"join"`, field, 1) })

			err := e.trySend(t)

			if err == nil || err.Error() != "e2ee: list the room's members failed: no usable answer" {
				t.Errorf("error = %v", err)
			}
		})
	}
}

func TestDeeplyNestedRoomState(t *testing.T) {
	deepField := func(body string) string { return strings.Replace(body, `{`, `{"x":`+tooDeep+`,`, 1) }
	t.Run("encryption", func(t *testing.T) {
		e := newEnv(t)
		alicePhone := e.member(t, alice, "ALICE")
		e.splice("m.room.encryption", deepField)

		e.reads(t, alicePhone, e.send(t))
	})
	t.Run("history visibility", func(t *testing.T) {
		e := newEnv(t)
		alicePhone := e.member(t, alice, "ALICE")
		bobPhone := e.member(t, bob, "BOB")
		e.hs.members[bob] = "invite"
		e.hs.visibility = "joined"
		e.splice("m.room.history_visibility", deepField)

		m := e.send(t)

		e.reads(t, alicePhone, m)
		e.cannotRead(t, bobPhone, m) // the setting is still read
	})
	t.Run("the setting itself", func(t *testing.T) {
		e := newEnv(t)
		e.member(t, alice, "ALICE")
		e.hs.visibility = "joined"
		e.splice("m.room.history_visibility", func(body string) string {
			return strings.Replace(body, `"joined"`, tooDeep, 1)
		})

		err := e.trySend(t)

		if err == nil || err.Error() != "e2ee: read the room's history visibility failed: no usable answer" {
			t.Errorf("error = %v", err)
		}
	})
}
