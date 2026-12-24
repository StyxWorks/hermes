package e2ee

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"github.com/styxworks/hermes/providers/matrix"
)

var _ matrix.Encryptor = (*Encryptor)(nil)

func TestNewChecksTheConfig(t *testing.T) {
	good := newEnv(t).cfg
	for name, change := range map[string]func(*Config){
		"no Wrapper":                  func(c *Config) { c.Wrapper = nil },
		"no Store":                    func(c *Config) { c.Store = nil },
		"no OnSkipped":                func(c *Config) { c.OnSkipped = nil },
		"no PickleKey":                func(c *Config) { c.PickleKey = nil },
		"short PickleKey":             func(c *Config) { c.PickleKey = testPickleKey[:31] },
		"empty user in the allowlist": func(c *Config) { c.AllowedUsers = []string{""} },
	} {
		cfg := good
		change(&cfg)
		if enc, err := New(cfg); err == nil || enc != nil {
			t.Errorf("%s: New = %v, %v, want an error", name, enc, err)
		}
	}
}

func TestRecipientsDecryptAndTheSessionIsReused(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	bobPhone := e.member(t, bob, "BOB")

	queries := e.hs.count("/keys/query") // by the peers while they set up
	first := e.send(t)
	var event map[string]string
	if err := json.Unmarshal(first.content, &event); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(event))
	for key := range event {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if want := []string{"algorithm", "ciphertext", "device_id", "sender_key", "session_id"}; !slices.Equal(keys, want) {
		t.Errorf("fields = %v, want %v", keys, want)
	}
	second := e.send(t)
	if got := e.hs.count("/keys/query") - queries; got != 2 {
		t.Errorf("keys/query was requested %d times for 2 messages", got)
	}

	for _, p := range []*peer{alicePhone, bobPhone} {
		e.reads(t, p, first)
		e.reads(t, p, second)
	}
	if first.session(t) != second.session(t) {
		t.Error("the session was not reused")
	}
	if got := e.hs.count("/sendToDevice/m.room.encrypted/"); got != 1 {
		t.Errorf("room keys were shared %d times, want once", got)
	}
	if got := e.hs.count("/keys/claim"); got != 1 {
		t.Errorf("one-time keys were claimed %d times, want once", got)
	}
	e.wantSkipped(t)
	for _, unused := range []string{"/sync", "/filter", "/keys/changes", "/keys/upload/"} {
		if e.hs.count(unused) != 0 {
			t.Errorf("%s was requested", unused)
		}
	}
}

func TestOwnOtherDeviceReads(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	element := e.hs.addDevice(t, bot, "ELEMENT").signedBy(t, e.bot.keys)

	m := e.send(t)

	e.reads(t, element, m)
	e.wantSkipped(t)
}

func TestNewEncryptorMakesANewSession(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")

	first := e.send(t)
	e.restart(t)
	second := e.send(t)

	if first.session(t) == second.session(t) {
		t.Error("a new Encryptor resumed the session")
	}
	e.reads(t, alicePhone, first)
	e.reads(t, alicePhone, second)
}

func TestRestoredStateBlob(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	old, revision := e.store.blob, e.store.revision

	first := e.send(t)
	second := e.send(t)
	e.reads(t, alicePhone, first)
	e.reads(t, alicePhone, second)

	e.store.blob, e.store.revision = old, revision
	for _, restart := range []bool{false, true} {
		if restart {
			e.restart(t)
		}
		m := e.send(t)
		e.reads(t, alicePhone, m)
	}
}

// Another account under one Encryptor must not use the sessions of the first.
func TestReplacedStoreContents(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	first := e.send(t)
	e.reads(t, alicePhone, first)

	const carol = id.UserID("@carol:example.org")
	other := e.hs.addDevice(t, carol, "OTHERBOT").newIdentity(t)
	e.hs.members[carol] = "join"
	writeState(t, other, e.store)
	e.bot = other

	m := e.send(t)

	if m.session(t) == first.session(t) {
		t.Error("the session of the first account was used by the second")
	}
	if body, err := alicePhone.decrypt(t, carol, m.content); err != nil || body != m.body {
		t.Fatalf("decrypted %q, %v, want %q", body, err, m.body)
	}
}

func TestRotation(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(t *testing.T, e *env, alicePhone *peer) (reader, excluded *peer)
	}{
		"join": {func(t *testing.T, e *env, _ *peer) (*peer, *peer) {
			return e.member(t, bob, "BOB"), nil
		}},
		"leave": {func(t *testing.T, e *env, p *peer) (*peer, *peer) {
			reader := e.member(t, bob, "BOB")
			e.send(t)
			e.hs.members[alice] = "leave"
			return reader, p
		}},
		"ban": {func(t *testing.T, e *env, p *peer) (*peer, *peer) {
			reader := e.member(t, bob, "BOB")
			e.send(t)
			e.hs.members[alice] = "ban"
			return reader, p
		}},
		"new device": {func(t *testing.T, e *env, p *peer) (*peer, *peer) {
			return e.hs.addDevice(t, alice, "LAPTOP").signedBy(t, p.keys), nil
		}},
		"removed device": {func(t *testing.T, e *env, p *peer) (*peer, *peer) {
			laptop := e.hs.addDevice(t, alice, "LAPTOP").signedBy(t, p.keys)
			e.send(t)
			e.hs.mu.Lock()
			defer e.hs.mu.Unlock()
			delete(e.hs.devices[alice], "ALICE")
			return laptop, p
		}},
		"visibility": {func(_ *testing.T, e *env, p *peer) (*peer, *peer) {
			e.hs.visibility = "joined"
			return p, nil
		}},
		"expiry by age": {func(_ *testing.T, e *env, p *peer) (*peer, *peer) {
			e.enc.cache.rooms[testRoom].session.CreationTime = time.Now().Add(-8 * 24 * time.Hour)
			return p, nil
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			alicePhone := e.member(t, alice, "ALICE")
			first := e.send(t)

			reader, excluded := tt.change(t, e, alicePhone)
			second := e.send(t)

			if first.session(t) == second.session(t) {
				t.Error("the session was not rotated")
			}
			e.reads(t, reader, second)
			if excluded != nil {
				e.cannotRead(t, excluded, second)
			}
			if third := e.send(t); third.session(t) != second.session(t) {
				t.Error("the new session was not reused")
			}
		})
	}
}

func TestExpiryByMessageCount(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	e.hs.encryption["rotation_period_msgs"] = 2

	messages := []message{e.send(t), e.send(t), e.send(t)}

	if messages[0].session(t) != messages[1].session(t) || messages[1].session(t) == messages[2].session(t) {
		t.Errorf("sessions = %q %q %q, want the third to be new", messages[0].session(t), messages[1].session(t), messages[2].session(t))
	}
	if got := e.hs.count("/keys/claim"); got != 1 {
		t.Errorf("one-time keys were claimed %d times: the Olm session was not reused", got)
	}
	for _, m := range messages {
		e.reads(t, alicePhone, m)
	}
}

func TestInvitedMembers(t *testing.T) {
	for visibility, gets := range map[string]bool{"": true, "shared": true, "invited": true, "joined": false} {
		t.Run(visibility, func(t *testing.T) {
			e := newEnv(t)
			e.member(t, alice, "ALICE")
			invited := e.member(t, bob, "BOB")
			e.hs.members[bob] = "invite"
			e.hs.visibility = visibility

			m := e.send(t)

			if gets {
				e.reads(t, invited, m)
			} else {
				e.cannotRead(t, invited, m)
			}
		})
	}
}

// A device without a one-time key is retried after an hour, not on every send,
// and reported on every send.
func TestNoRoomKeyAndRetry(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	bobPhone := e.member(t, bob, "BOB")
	bobKeys := deviceID{bob, "BOB"}
	saved := e.hs.oneTimeKeys[bobKeys]
	e.hs.oneTimeKeys[bobKeys] = map[string]any{}
	now := time.Now()
	e.enc.now = func() time.Time { return now }
	want := Skipped{UserID: string(bob), DeviceID: "BOB", Reason: SkipNoRoomKey}

	first := e.send(t)
	e.wantSkipped(t, want)
	e.hs.oneTimeKeys[bobKeys] = saved
	second := e.send(t)
	e.wantSkipped(t, want)
	if first.session(t) != second.session(t) {
		t.Error("the session was rotated before the retry time")
	}
	e.reads(t, alicePhone, second)
	e.cannotRead(t, bobPhone, second)

	now = now.Add(time.Hour)
	third := e.send(t)

	e.wantSkipped(t)
	e.reads(t, bobPhone, third)
	e.reads(t, alicePhone, third)
}

func TestForgedOneTimeKey(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	e.member(t, bob, "BOB")
	e.hs.editClaim = func(answer map[id.UserID]map[id.DeviceID]any) {
		for _, key := range answer[bob]["BOB"].(object) {
			key.(map[string]any)["key"] = e.bot.mach.GetAccount().IdentityKey()
		}
	}

	e.send(t)

	e.wantSkipped(t, Skipped{UserID: string(bob), DeviceID: "BOB", Reason: SkipNoRoomKey})
}
