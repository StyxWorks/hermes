package e2ee

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"

	"github.com/styxworks/hermes/transport"
)

const serverText = "text supplied by the server"

var serverError = object{"errcode": "M_FORBIDDEN", "error": serverText}

// clean fails the test if err holds a secret, plain text or server text.
func (e *env) clean(t *testing.T, err error) {
	t.Helper()
	// A mautrix error holds the request, with the token: none may be wrapped.
	if httpErr := (mautrix.HTTPError{}); errors.As(err, &httpErr) {
		t.Errorf("the error wraps a mautrix error: %v", err)
	}
	secrets := []string{e.bot.token, serverText, "secret plain text", string(testPickleKey), "syt_secret"}
	if e.recoveryKey != "" {
		secrets = append(secrets, e.recoveryKey, strings.ReplaceAll(e.recoveryKey, " ", ""))
	}
	for _, secret := range secrets {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error holds %q: %v", secret, err)
		}
	}
}

func TestNotSetUpMakesNoRequest(t *testing.T) {
	for name, change := range map[string]func(*state){
		"empty":             func(s *state) { *s = state{Version: stateVersion} },
		"no account":        func(s *state) { s.Account = nil },
		"keys not uploaded": func(s *state) { s.Uploaded = false },
		"no own pin":        func(s *state) { s.OwnMasterKey = "" },
		"no user":           func(s *state) { s.UserID = "" },
		"no device":         func(s *state) { s.DeviceID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			c := testCodec(t)
			doc, err := c.load(t.Context(), e.store)
			if err != nil {
				t.Fatal(err)
			}
			change(&doc.state)
			if err := c.save(t.Context(), e.store, doc); err != nil {
				t.Fatal(err)
			}
			before := e.hs.count("")

			if err := e.trySend(t); !errors.Is(err, ErrNotSetUp) {
				t.Errorf("error = %v, want ErrNotSetUp", err)
			}
			if after := e.hs.count(""); after != before {
				t.Errorf("%d requests were made", after-before)
			}
		})
	}
}

func TestServerThatDoesNotMatch(t *testing.T) {
	const roomKeys = "/sendToDevice/"
	for name, tt := range map[string]struct {
		change func(t *testing.T, e *env)
		want   error
	}{
		"another device": {func(t *testing.T, e *env) {
			e.hs.tokens[e.bot.token] = deviceID{bot, "OTHER"}
		}, ErrDeviceMismatch},
		"another user": {func(t *testing.T, e *env) {
			e.hs.tokens[e.bot.token] = deviceID{alice, botDevice}
		}, ErrDeviceMismatch},
		"no device in whoami": {func(t *testing.T, e *env) {
			e.hs.tokens[e.bot.token] = deviceID{bot, ""}
		}, nil},
		"null whoami":        {func(_ *testing.T, e *env) { e.fail("/whoami", 200, nil) }, nil},
		"room not encrypted": {func(_ *testing.T, e *env) { e.hs.encryption = nil }, ErrRoomNotEncrypted},
		"unknown algorithm":  {func(_ *testing.T, e *env) { e.hs.encryption["algorithm"] = serverText }, nil},
		"null members":       {func(_ *testing.T, e *env) { e.fail("/members", 200, nil) }, nil},
		"new master key for the bot": {func(t *testing.T, e *env) {
			e.hs.addDevice(t, bot, "ATTACKER").newIdentity(t)
			e.hs.devices[bot][botDevice] = e.bot.hs.devices[bot][botDevice]
		}, ErrNotSetUp},
		"own master key left out": {func(_ *testing.T, e *env) {
			e.hs.editQuery = func(answer map[string]object) { delete(answer["master_keys"], string(bot)) }
		}, ErrNotSetUp},
		"own self-signing key left out": {func(_ *testing.T, e *env) {
			e.hs.editQuery = func(answer map[string]object) { delete(answer["self_signing_keys"], string(bot)) }
		}, ErrNotSetUp},
		"own device left out": {func(_ *testing.T, e *env) { delete(e.hs.devices[bot], botDevice) }, ErrNotSetUp},
		"own user left out": {func(_ *testing.T, e *env) {
			e.hs.editQuery = func(answer map[string]object) {
				for _, users := range answer {
					delete(users, string(bot))
				}
			}
		}, ErrNotSetUp},
		"own device not cross-signed": {func(t *testing.T, e *env) {
			signatures := e.hs.devices[bot][botDevice]["signatures"].(map[string]any)[string(bot)].(map[string]any)
			delete(signatures, "ed25519:"+e.bot.keys.SelfSigningKey.PublicKey().String())
		}, ErrNotSetUp},
		"other keys for the own device": {func(t *testing.T, e *env) {
			resign(t, e.bot, crypto.NewOlmAccount(), crypto.NewOlmAccount())
		}, ErrNotSetUp},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.member(t, alice, "ALICE")
			tt.change(t, e)

			err := e.trySend(t)

			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			e.clean(t, err)
			if e.hs.count(roomKeys) != 0 || e.hs.count("/keys/claim") != 0 {
				t.Error("keys were claimed or shared")
			}
		})
	}
}

// Keys that the server makes up for the bot's own device must not be stored.
func TestFalseOwnDeviceIsNotStored(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	honest := e.hs.devices[bot][botDevice]
	e.hs.devices[bot][botDevice] = roundTrip(t, honest).(map[string]any)
	resign(t, e.bot, crypto.NewOlmAccount(), crypto.NewOlmAccount())
	if err := e.trySend(t); !errors.Is(err, ErrNotSetUp) {
		t.Fatalf("error = %v, want ErrNotSetUp", err)
	}

	e.hs.devices[bot][botDevice] = honest
	m := e.send(t)

	e.reads(t, alicePhone, m)
}

func TestRequestErrors(t *testing.T) {
	limited := object{"errcode": "M_LIMIT_EXCEEDED", "error": serverText}
	for name, tt := range map[string]struct {
		path   string
		status int
		body   object
		want   string
	}{
		"whoami":               {"/whoami", 403, serverError, "whoami failed: M_FORBIDDEN"},
		"encryption":           {"/state/m.room.encryption/", 403, serverError, "failed: M_FORBIDDEN"},
		"visibility":           {"/state/m.room.history_visibility/", 403, serverError, "failed: M_FORBIDDEN"},
		"members":              {"/members", 403, serverError, "failed: M_FORBIDDEN"},
		"query":                {"/keys/query", 403, serverError, "failed: M_FORBIDDEN"},
		"claim":                {"/keys/claim", 403, serverError, "failed: M_FORBIDDEN"},
		"share":                {"/sendToDevice/m.room.encrypted/", 403, serverError, "failed: M_FORBIDDEN"},
		"code that is no code": {"/whoami", 403, object{"errcode": "syt_secret", "error": serverText}, "failed: status 403"},
		"no code":              {"/whoami", 418, object{"error": serverText}, "failed: status 418"},
		"rate limited":         {"/whoami", 429, limited, "failed: M_LIMIT_EXCEEDED"},
		"not an answer":        {"/keys/query", 200, object{"device_keys": serverText}, "failed"},
		"wrong answer":         {"/whoami", 200, object{"user_id": 1, "error": serverText}, "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.member(t, alice, "ALICE")
			e.fail(tt.path, tt.status, tt.body)

			err := e.trySend(t)

			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.HasPrefix(err.Error(), "e2ee: ") {
				t.Fatalf("error = %v, want an e2ee error containing %q", err, tt.want)
			}
			e.clean(t, err)
			e.wantSkipped(t)
			if len(e.enc.cache.rooms) != 0 {
				t.Error("the room's session was kept after a failure")
			}

			e.fail("", 0, nil)
			if err := e.trySend(t); err != nil {
				t.Errorf("the next call: %v", err)
			}
		})
	}
}

// The error of a refused redirect quotes its target, which the server chose.
func TestRefusedRedirect(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	e.hs.override = func(w http.ResponseWriter, r *http.Request) bool {
		http.Redirect(w, r, "http://syt_secret.invalid/", http.StatusTemporaryRedirect)
		return true
	}

	err := e.trySend(t)

	if err == nil {
		t.Fatal("no error")
	}
	e.clean(t, err)
}

func TestFailureDropsTheRoomSession(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	first := e.send(t)
	e.fail("/whoami", 403, serverError)
	if err := e.trySend(t); err == nil {
		t.Fatal("no error")
	}
	e.fail("", 0, nil)

	second := e.send(t)

	if first.session(t) == second.session(t) {
		t.Error("the session was kept")
	}
	e.reads(t, alicePhone, second)
}

// A 101 hands over the raw connection, which neither ctx nor a client timeout
// interrupts. It must not hold Encrypt, nor the lock that every call takes.
func TestSwitchingProtocolsDoesNotHoldTheLock(t *testing.T) {
	// The devices are set up over the loopback network, outside the bubble.
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")

	var next message
	// The bubble's clock moves only while every goroutine waits, so any wait
	// shows in the elapsed time. That needs a network in memory, in front of the
	// same homeserver.
	synctest.Test(t, func(t *testing.T) {
		srv := httptest.NewTestServer(t, e.hs.server.Config.Handler)
		client := srv.Client()
		e.start(t, func(c *Config) {
			c.Wrapper = transport.NewWrapper(
				transport.WithAllowHTTP(true),
				transport.WithURLValidator(func(raw string, _ bool) (string, error) { return raw, nil }),
				transport.WithClientFactory(func(bool, int) *http.Client { return client }),
			)
		})
		before := e.hs.count("")
		e.hs.override = func(w http.ResponseWriter, _ *http.Request) bool {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return true
			}
			defer conn.Close()
			// Hold the connection until the client closes it, but not longer
			// than this.
			timer := time.AfterFunc(5*time.Second, func() { _ = conn.Close() })
			defer timer.Stop()
			_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			_, _ = io.Copy(io.Discard, conn)
			return true
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()

		_, err := e.enc.Encrypt(ctx, e.request("x"))

		if elapsed := time.Since(start); elapsed != 0 {
			t.Errorf("Encrypt waited %v", elapsed)
		}
		if err == nil || err.Error() != "e2ee: whoami failed: status 101" {
			t.Errorf("error = %v, want status 101", err)
		}
		if n := e.hs.count("") - before; n != 1 {
			t.Errorf("requests = %d, want 1", n)
		}

		e.fail("", 0, nil)
		next = e.send(t)
	})
	e.reads(t, alicePhone, next)
}

func TestContext(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	ctx, cancel := context.WithCancel(t.Context())
	e.hs.override = func(http.ResponseWriter, *http.Request) bool {
		cancel()
		return false
	}

	if _, err := e.enc.Encrypt(ctx, e.request("secret plain text")); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}

	// Waiting for the lock ends with the context too.
	e.enc.lock <- struct{}{}
	defer func() { <-e.enc.lock }()
	if _, err := e.enc.Encrypt(ctx, e.request("x")); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if err := e.enc.ResetUser(ctx, string(alice)); !errors.Is(err, context.Canceled) {
		t.Errorf("ResetUser error = %v, want context.Canceled", err)
	}
}

func TestBadRequests(t *testing.T) {
	e := newEnv(t)
	before := e.hs.count("")
	for name, change := range map[string]func() error{
		"no token": func() error {
			req := e.request("x")
			req.AccessToken = ""
			_, err := e.enc.Encrypt(t.Context(), req)
			return err
		},
		"no room": func() error {
			req := e.request("x")
			req.RoomID = ""
			_, err := e.enc.Encrypt(t.Context(), req)
			return err
		},
		"content that is not JSON": func() error {
			req := e.request("x")
			req.Content = []byte("secret plain text")
			_, err := e.enc.Encrypt(t.Context(), req)
			return err
		},
		"content that is not an object": func() error {
			req := e.request("x")
			req.Content = []byte(`"secret plain text"`)
			_, err := e.enc.Encrypt(t.Context(), req)
			return err
		},
		"null content": func() error {
			req := e.request("x")
			req.Content = []byte(`null`)
			_, err := e.enc.Encrypt(t.Context(), req)
			return err
		},
	} {
		err := change()
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		e.clean(t, err)
	}
	if e.hs.count("") != before {
		t.Error("requests were made")
	}

	req := e.request("x")
	req.HomeserverURL = "ftp://syt_secret@example.org"
	_, err := e.enc.Encrypt(t.Context(), req)
	if err == nil {
		t.Fatal("no error for a bad homeserver URL")
	}
	e.clean(t, err)
}

// Content that canonical JSON refuses fails after the key is shared.
func TestContentThatCannotBeEncrypted(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	req := e.request("x")
	req.Content = []byte(`{"body":"secret plain text","body":"secret plain text"}`)

	content, err := e.enc.Encrypt(t.Context(), req)

	if err == nil || content != nil {
		t.Fatalf("Encrypt = %s, %v, want an error", content, err)
	}
	e.clean(t, err)
}

func TestConflictRestarts(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	e.hs.addDevice(t, alice, "UNSIGNED")

	e.store.saveErr = ErrConflict
	if err := e.trySend(t); !errors.Is(err, ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict", err)
	}
	if got := e.hs.count("/whoami"); got != 4 {
		t.Errorf("the call ran %d times, want 1 and 3 restarts", got)
	}
	e.wantSkipped(t)
	if e.hs.count("/sendToDevice/") != 0 {
		t.Error("the key was shared although the pins were not saved")
	}

	e.store.saveErr = nil
	e.store.conflicts = 1
	m := e.send(t)

	e.reads(t, alicePhone, m)
	e.wantSkipped(t, Skipped{UserID: string(alice), DeviceID: "UNSIGNED", Reason: SkipUnverified})
}

func TestFailedSaveSharesNothing(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	boom := errors.New("disk full")
	e.store.saveErr = boom

	if err := e.trySend(t); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want it to wrap %v", err, boom)
	}
	if e.hs.count("/sendToDevice/") != 0 || e.hs.count("/keys/claim") != 0 {
		t.Error("keys were claimed or shared")
	}
	e.store.saveErr = nil
	e.store.loadErr = boom
	if err := e.trySend(t); !errors.Is(err, boom) {
		t.Errorf("error = %v, want it to wrap %v", err, boom)
	}
	if err := e.enc.ResetUser(t.Context(), string(alice)); !errors.Is(err, boom) {
		t.Errorf("ResetUser error = %v, want it to wrap %v", err, boom)
	}
}

// Pins are saved right after keys/query, so a later failure keeps them.
func TestPinsAreKeptWhenTheCallFails(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	e.member(t, bob, "BOB")
	e.fail("/keys/claim", 403, serverError)
	if err := e.trySend(t); err == nil {
		t.Fatal("no error")
	}
	e.fail("", 0, nil)
	alicePhone.newIdentity(t)

	e.send(t)

	e.wantSkipped(t, Skipped{UserID: string(alice), DeviceID: "ALICE", Reason: SkipIdentityChanged})
}

func TestResetUserRetriesAConflict(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	e.send(t)

	e.store.saveErr = ErrConflict
	if err := e.enc.ResetUser(t.Context(), string(alice)); !errors.Is(err, ErrConflict) {
		t.Errorf("error = %v, want ErrConflict", err)
	}
	e.store.saveErr = nil
	e.store.conflicts = 1
	if err := e.enc.ResetUser(t.Context(), string(alice)); err != nil {
		t.Fatal(err)
	}
	if err := e.enc.ResetUser(t.Context(), "@nobody:example.org"); err != nil {
		t.Errorf("an unknown user: %v", err)
	}
}

// New Olm sessions are made after ResetUser.
func TestResetUserDropsOlmSessions(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	e.member(t, bob, "BOB")
	e.send(t)

	if err := e.enc.ResetUser(t.Context(), string(alice)); err != nil {
		t.Fatal(err)
	}
	e.send(t)

	if len(e.enc.cache.olm) != 2 || e.hs.count("/keys/claim") != 2 {
		t.Errorf("olm sessions = %d, claims = %d, want 2 and 2", len(e.enc.cache.olm), e.hs.count("/keys/claim"))
	}
	claimed := 50 - len(e.hs.oneTimeKeys[deviceID{bob, "BOB"}])
	if claimed != 1 {
		t.Errorf("%d one-time keys of bob were claimed, want 1", claimed)
	}
}

func TestPanicsAreRecovered(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	e.send(t)
	store := e.enc.store
	e.enc.store = panickingStore{e.bot.token}

	err := e.trySend(t)
	if err == nil {
		t.Fatal("no error")
	}
	e.clean(t, err)
	if len(e.enc.cache.rooms) != 0 || len(e.enc.cache.olm) != 0 {
		t.Error("sessions were kept after a panic")
	}
	if err := e.enc.ResetUser(t.Context(), string(alice)); err == nil {
		t.Error("ResetUser: no error")
	} else {
		e.clean(t, err)
	}

	e.enc.store = store
	e.reads(t, alicePhone, e.send(t))

	e.enc.onSkipped = func(context.Context, Skipped) { panic(e.bot.token) }
	e.hs.addDevice(t, alice, "UNSIGNED")
	content, err := e.enc.Encrypt(t.Context(), e.request("x"))
	if err == nil || content != nil {
		t.Fatalf("Encrypt = %s, %v, want an error", content, err)
	}
	e.clean(t, err)
}

type panickingStore struct{ secret string }

func (s panickingStore) Load(context.Context) ([]byte, uint64, error) { panic(s.secret) }

func (s panickingStore) Save(context.Context, []byte, uint64) error { panic(s.secret) }

// mautrix logs through the context, where zerolog falls back to a logger of the
// host's.
func TestNothingIsLogged(t *testing.T) {
	e := newEnv(t)
	e.member(t, alice, "ALICE")
	e.hs.addDevice(t, alice, "UNSIGNED")
	e.hs.addDevice(t, id.UserID("@bob:example.org"), "BOB")
	e.hs.members[bob] = "join"
	captured := &strings.Builder{}
	logger := zerolog.New(captured)
	previous := zerolog.DefaultContextLogger
	zerolog.DefaultContextLogger = &logger
	defer func() { zerolog.DefaultContextLogger = previous }()

	e.send(t)
	e.fail("/keys/query", 502, serverError)
	if err := e.trySend(t); err == nil {
		t.Fatal("no error")
	}
	if err := e.enc.ResetUser(context.Background(), string(alice)); err != nil {
		t.Fatal(err)
	}

	// A logger that the host put on its context gets nothing either.
	own := logger.WithContext(context.Background())
	if _, err := e.enc.Encrypt(own, e.request("x")); err == nil {
		t.Fatal("no error")
	}
	if captured.Len() != 0 {
		t.Errorf("logged:\n%s", captured.String())
	}
}
