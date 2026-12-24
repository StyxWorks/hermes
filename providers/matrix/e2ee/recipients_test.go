package e2ee

import (
	"context"
	"errors"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"
)

func TestUnverifiedDeviceGetsNoKey(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	unsigned := e.hs.addDevice(t, alice, "UNSIGNED")
	ownUnsigned := e.hs.addDevice(t, bot, "OLDSESSION")
	noIdentity := e.hs.addDevice(t, bob, "BOB")
	e.hs.members[bob] = "join"

	m := e.send(t)

	e.reads(t, alicePhone, m)
	for _, p := range []*peer{unsigned, ownUnsigned, noIdentity} {
		if e.received(p) != 0 {
			t.Errorf("%s %s was sent the key", p.client.UserID, p.client.DeviceID)
		}
		e.cannotRead(t, p, m)
	}
	e.wantSkipped(t,
		Skipped{UserID: string(alice), DeviceID: "UNSIGNED", Reason: SkipUnverified},
		Skipped{UserID: string(bob), DeviceID: "BOB", Reason: SkipUnverified},
		Skipped{UserID: string(bot), DeviceID: "OLDSESSION", Reason: SkipUnverified},
	)
}

func TestIdentityChangedAndResetUser(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	bobPhone := e.member(t, bob, "BOB")
	first := e.send(t)
	e.reads(t, alicePhone, first)

	alicePhone.newIdentity(t)
	skipped := Skipped{UserID: string(alice), DeviceID: "ALICE", Reason: SkipIdentityChanged}
	for _, restart := range []bool{false, true} {
		if restart {
			e.restart(t)
		}
		m := e.send(t)
		e.wantSkipped(t, skipped)
		if e.received(alicePhone) != 0 {
			t.Fatal("a changed identity was sent the key")
		}
		e.cannotRead(t, alicePhone, m)
		e.reads(t, bobPhone, m)
	}

	if err := e.enc.ResetUser(t.Context(), string(alice)); err != nil {
		t.Fatal(err)
	}
	m := e.send(t)

	e.wantSkipped(t)
	e.reads(t, alicePhone, m)
	e.reads(t, bobPhone, m)
}

// resign replaces what the server holds for the device of p by keys with the
// given identity and signing accounts, signed by the device and by the owner's
// self-signing key.
func resign(t *testing.T, p *peer, identity, signing *crypto.OlmAccount) {
	t.Helper()
	userID, device := p.client.UserID, p.client.DeviceID
	keys := &mautrix.DeviceKeys{
		UserID:     userID,
		DeviceID:   device,
		Algorithms: []id.Algorithm{id.AlgorithmMegolmV1, id.AlgorithmOlmV1},
		Keys: mautrix.KeyMap{
			id.NewDeviceKeyID(id.KeyAlgorithmCurve25519, device): string(identity.IdentityKey()),
			id.NewDeviceKeyID(id.KeyAlgorithmEd25519, device):    string(signing.SigningKey()),
		},
	}
	own, err := signing.SignJSON(keys)
	if err != nil {
		t.Fatal(err)
	}
	cross, err := p.keys.SelfSigningKey.SignJSON(keys)
	if err != nil {
		t.Fatal(err)
	}
	p.hs.mu.Lock()
	defer p.hs.mu.Unlock()
	stored := p.hs.devices[userID][device]
	stored["keys"] = keys.Keys
	stored["signatures"] = object{string(userID): object{
		"ed25519:" + string(device):                             own,
		"ed25519:" + p.keys.SelfSigningKey.PublicKey().String(): cross,
	}}
}

func TestChangedDeviceKeyGetsNoKey(t *testing.T) {
	// A changed identity key with the same signing key is the case where
	// mautrix alone would still trust the device.
	for name, newSigningKey := range map[string]bool{"identity key": false, "identity and signing key": true} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.member(t, alice, "ALICE")
			bobPhone := e.member(t, bob, "BOB")
			e.send(t)
			e.hs.take(alice, "ALICE")

			signing := alicePhone.mach.GetAccount()
			if newSigningKey {
				signing = crypto.NewOlmAccount()
			}
			resign(t, alicePhone, crypto.NewOlmAccount(), signing)

			for _, restart := range []bool{false, true} {
				if restart {
					e.restart(t)
				}
				m := e.send(t)
				e.wantSkipped(t, Skipped{UserID: string(alice), DeviceID: "ALICE", Reason: SkipDeviceKeyChanged})
				if got := e.hs.take(alice, "ALICE"); len(got) != 0 {
					t.Errorf("the changed device was sent %d events", len(got))
				}
				e.reads(t, bobPhone, m)
			}
		})
	}
}

func TestKeysUnavailable(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	bobPhone := e.member(t, bob, "BOB")
	const carol = id.UserID("@carol:example.org")
	e.hs.members[carol] = "join" // has no device
	first := e.send(t)
	e.reads(t, alicePhone, first)
	e.wantSkipped(t, Skipped{UserID: string(carol), Reason: SkipKeysUnavailable})

	// The server now leaves alice out. Her stored devices must not be used.
	e.hs.editQuery = func(answer map[string]object) {
		for _, users := range answer {
			delete(users, string(alice))
		}
	}
	for _, restart := range []bool{false, true} {
		if restart {
			e.restart(t)
		}
		m := e.send(t)
		e.wantSkipped(t,
			Skipped{UserID: string(alice), Reason: SkipKeysUnavailable},
			Skipped{UserID: string(carol), Reason: SkipKeysUnavailable},
		)
		if e.received(alicePhone) != 0 {
			t.Fatal("an omitted user was sent the key")
		}
		e.reads(t, bobPhone, m)
	}
}

func TestInvalidDeviceSignatureIsReported(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	bobPhone := e.member(t, bob, "BOB")
	e.hs.devices[alice]["ALICE"]["algorithms"] = []string{"changed after signing"}

	m := e.send(t)

	e.wantSkipped(t, Skipped{UserID: string(alice), DeviceID: "ALICE", Reason: SkipUnverified})
	e.reads(t, bobPhone, m)
}

// secondKey returns a copy of a cross-signing key entry with one key more.
func secondKey(entry any) object {
	changed := object{}
	for field, value := range entry.(map[string]any) {
		changed[field] = value
	}
	keys := object{"ed25519:second": "second"}
	for id, key := range changed["keys"].(map[string]any) {
		keys[id] = key
	}
	changed["keys"] = keys
	return changed
}

func TestDroppedKeyEntries(t *testing.T) {
	for name, tt := range map[string]struct {
		field  string
		pinned bool
		want   SkipReason // empty: alice still gets the key
	}{
		"master keys, no pin":       {"master_keys", false, SkipUnverified},
		"master keys, pinned":       {"master_keys", true, ""},
		"self-signing keys, no pin": {"self_signing_keys", false, SkipUnverified},
		"self-signing keys, pinned": {"self_signing_keys", true, SkipUnverified},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.member(t, alice, "ALICE")
			bobPhone := e.member(t, bob, "BOB")
			if tt.pinned {
				e.reads(t, alicePhone, e.send(t))
				e.restart(t)
			}
			e.hs.editQuery = func(answer map[string]object) {
				if answer[tt.field][string(alice)] == nil {
					return // a recipient asking about the bot
				}
				answer[tt.field][string(alice)] = secondKey(roundTrip(t, answer[tt.field][string(alice)]))
			}

			m := e.send(t)

			e.reads(t, bobPhone, m)
			if tt.want == "" {
				e.wantSkipped(t)
				e.reads(t, alicePhone, m)
				return
			}
			e.wantSkipped(t, Skipped{UserID: string(alice), DeviceID: "ALICE", Reason: tt.want})
			e.cannotRead(t, alicePhone, m)
		})
	}
}

// mautrix stores a key under the usages its entry lists, not under the field it
// arrived in, so a master key can be offered among the user-signing keys.
func TestMislabelledMasterKeyIsNotPinned(t *testing.T) {
	for name, offered := range map[string]func(master any) any{
		"one key":  func(master any) any { return master },
		"two keys": func(master any) any { return secondKey(master) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.member(t, alice, "ALICE")
			bobPhone := e.member(t, bob, "BOB")
			e.hs.editQuery = func(answer map[string]object) {
				if answer["master_keys"][string(alice)] == nil {
					return
				}
				master := roundTrip(t, answer["master_keys"][string(alice)])
				answer["master_keys"][string(alice)] = secondKey(master) // dropped
				answer["user_signing_keys"][string(alice)] = offered(master)
			}

			m := e.send(t)

			e.reads(t, bobPhone, m)
			e.cannotRead(t, alicePhone, m)
			e.wantSkipped(t, Skipped{UserID: string(alice), DeviceID: "ALICE", Reason: SkipUnverified})
			doc, err := testCodec(t).load(t.Context(), e.store)
			if err != nil {
				t.Fatal(err)
			}
			if user := doc.state.Users[alice]; user != nil && user.MasterKey != "" {
				t.Errorf("pinned %q", user.MasterKey)
			}
		})
	}
}

func TestMislabelledKeysLeaveThePinInForce(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	e.reads(t, alicePhone, e.send(t))
	e.restart(t)
	e.hs.editQuery = func(answer map[string]object) {
		if answer["master_keys"][string(alice)] == nil {
			return
		}
		answer["user_signing_keys"][string(alice)] = object{
			"user_id": alice,
			"usage":   []string{"master"},
			"keys":    object{"ed25519:x": "x", "ed25519:y": "y"},
		}
	}

	m := e.send(t)

	e.wantSkipped(t)
	e.reads(t, alicePhone, m)
}

func TestOwnDevicesAloneAreNoRecipients(t *testing.T) {
	for name, members := range map[string]func(t *testing.T, e *env){
		"only the bot":          func(*testing.T, *env) {},
		"an unverified user":    func(t *testing.T, e *env) { e.hs.addDevice(t, alice, "ALICE"); e.hs.members[alice] = "join" },
		"a user with no device": func(_ *testing.T, e *env) { e.hs.members[alice] = "join" },
		"no one-time key": func(t *testing.T, e *env) {
			e.member(t, alice, "ALICE")
			clear(e.hs.oneTimeKeys[deviceID{alice, "ALICE"}])
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.hs.addDevice(t, bot, "ELEMENT").signedBy(t, e.bot.keys)
			members(t, e)

			for range 2 {
				if err := e.trySend(t); !errors.Is(err, ErrNoRecipients) {
					t.Fatalf("error = %v, want ErrNoRecipients", err)
				}
			}
			if len(e.enc.cache.rooms) != 0 {
				t.Error("the session was kept")
			}
			if name != "only the bot" && len(e.takeSkipped()) == 0 {
				t.Error("nothing was reported as skipped")
			}
		})
	}
}

func TestAllowedUsers(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.AllowedUsers = []string{string(alice)} })
	alicePhone := e.member(t, alice, "ALICE")
	injected := e.member(t, "@mallory:example.org", "MALLORY")
	element := e.hs.addDevice(t, bot, "ELEMENT").signedBy(t, e.bot.keys)

	m := e.send(t)

	e.reads(t, alicePhone, m)
	e.reads(t, element, m)
	if e.received(injected) != 0 {
		t.Error("a user outside AllowedUsers was sent the key")
	}
	e.cannotRead(t, injected, m)
	e.wantSkipped(t, Skipped{UserID: "@mallory:example.org", Reason: SkipNotAllowed})
}

func TestOnSkippedMayCallResetUser(t *testing.T) {
	var e *env
	calls := 0
	e = newEnv(t, func(c *Config) {
		c.OnSkipped = func(ctx context.Context, s Skipped) {
			calls++
			// A lock that is still held would block until the deadline of ctx.
			if err := e.enc.ResetUser(ctx, s.UserID); err != nil {
				t.Errorf("ResetUser: %v", err)
			}
		}
	})
	e.member(t, alice, "ALICE")
	e.hs.addDevice(t, alice, "UNSIGNED")

	if err := e.trySend(t); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("OnSkipped was called %d times, want once", calls)
	}
}

func TestResetOwnUser(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	e.send(t)

	if err := e.enc.ResetUser(t.Context(), string(bot)); err != nil {
		t.Fatal(err)
	}

	if err := e.trySend(t); !errors.Is(err, ErrNotSetUp) {
		t.Errorf("error = %v, want ErrNotSetUp", err)
	}
}
