package e2ee

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/crypto/ssss"
	"maunium.net/go/mautrix/id"
)

// newSetupEnv is a bot account as its owner leaves it in Element, with
// cross-signing and secret storage, and a new device for the bot that has no
// keys yet. The Store is empty.
func newSetupEnv(t *testing.T, configure ...func(*Config)) *env {
	t.Helper()
	e := &env{hs: newFakeHomeserver(t), store: &fakeStore{}}
	e.hs.members[bot] = "join"
	e.element = e.hs.addDevice(t, bot, "ELEMENT")
	e.createCrossSigning(t)

	const token = "fake-token-of-the-new-device"
	e.hs.tokens[token] = deviceID{bot, botDevice}
	e.bot = &peer{hs: e.hs, token: token, client: deviceClient(e.element, botDevice)}
	e.start(t, configure...)
	return e
}

// createCrossSigning does what "Create recovery key" does in Element, also when
// it is used again to reset the identity.
func (e *env) createCrossSigning(t *testing.T) {
	t.Helper()
	recoveryKey, keys, err := e.element.mach.GenerateAndUploadCrossSigningKeys(t.Context(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	e.recoveryKey = recoveryKey
	e.element.signedBy(t, keys)
}

func (e *env) setupRequest(recoveryKey string) SetupRequest {
	return SetupRequest{HomeserverURL: e.hs.server.URL, AccessToken: e.bot.token, RecoveryKey: recoveryKey}
}

func (e *env) setup(t *testing.T, recoveryKey string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	return e.enc.Setup(ctx, e.setupRequest(recoveryKey))
}

// writes returns how many requests may have changed something on the server,
// other than sending.
func (e *env) writes() int {
	return e.hs.count("/keys/upload") + e.hs.count("/keys/signatures/upload") +
		e.hs.count("/keys/device_signing/") + e.hs.count("PUT /_matrix/client/v3/user/")
}

func (e *env) loadState(t *testing.T) state {
	t.Helper()
	doc, err := testCodec(t).load(t.Context(), e.store)
	if err != nil {
		t.Fatal(err)
	}
	return doc.state
}

// serverKeys returns the identity and signing key that the homeserver holds for
// the bot's device.
func (e *env) serverKeys(t *testing.T) (id.Curve25519, id.Ed25519) {
	t.Helper()
	e.hs.mu.Lock()
	defer e.hs.mu.Unlock()
	keys, _ := roundTrip(t, e.hs.devices[bot][botDevice]["keys"]).(map[string]any)
	identity, _ := keys["curve25519:"+string(botDevice)].(string)
	signing, _ := keys["ed25519:"+string(botDevice)].(string)
	return id.Curve25519(identity), id.Ed25519(signing)
}

// worksNow fails the test unless the device is set up: its pin is the account's
// master key, the server has the account of the state, and another user can
// read what is sent.
func (e *env) worksNow(t *testing.T) {
	t.Helper()
	s := e.loadState(t)
	if want := e.element.keys.MasterKey.PublicKey(); s.OwnMasterKey != want || !s.Uploaded || s.DeviceID != botDevice || s.UserID != bot {
		t.Fatalf("state: pin %q, uploaded %v, %s %s, want pin %q", s.OwnMasterKey, s.Uploaded, s.UserID, s.DeviceID, want)
	}
	memory, err := testCodec(t).memoryStore(&s)
	if err != nil {
		t.Fatal(err)
	}
	identity, signing := e.serverKeys(t)
	if identity != memory.Account.IdentityKey() || signing != memory.Account.SigningKey() {
		t.Fatal("the server does not have the keys of the state's account")
	}
	// A new user each time: a second identity for one user would be refused.
	reader := e.member(t, id.UserID(fmt.Sprintf("@reader%d:example.org", e.hs.count(""))), "READER")
	e.reads(t, reader, e.send(t))
}

func TestSetupThenEncrypt(t *testing.T) {
	e := newSetupEnv(t)
	if err := e.trySend(t); !errors.Is(err, ErrNotSetUp) {
		t.Fatalf("error = %v, want ErrNotSetUp", err)
	}
	signing, data := e.hs.count("/keys/device_signing/"), e.hs.count("PUT /_matrix/client/v3/user/")

	// A key read from a file ends with a line break.
	if err := e.setup(t, "  "+e.recoveryKey+"\n"); err != nil {
		t.Fatal(err)
	}

	if e.hs.count("/keys/device_signing/") != signing || e.hs.count("PUT /_matrix/client/v3/user/") != data {
		t.Error("Setup wrote cross-signing keys or account data")
	}
	if n := len(e.hs.oneTimeKeys[deviceID{bot, botDevice}]); n != 0 {
		t.Errorf("%d one-time keys were uploaded", n)
	}
	e.worksNow(t)
	e.reads(t, e.element, e.send(t))

	writes, revision, secrets := e.writes(), e.store.revision, e.hs.count("/account_data/")
	for _, recoveryKey := range []string{"", e.recoveryKey} {
		e.restart(t)
		if err := e.setup(t, recoveryKey); err != nil {
			t.Fatalf("Setup again: %v", err)
		}
		if e.writes() != writes || e.store.revision != revision {
			t.Error("Setup again wrote something")
		}
		if recoveryKey == "" && e.hs.count("/account_data/") != secrets {
			t.Error("secret storage was read without a recovery key")
		}
	}
	e.worksNow(t)
}

// Nothing may be written, neither to the server nor to the Store.
func TestSetupRefuses(t *testing.T) {
	const defaultKey = "m.secret_storage.default_key"
	data := func(e *env) map[string]json.RawMessage { return e.hs.accountData[bot] }
	keyData := func(t *testing.T, e *env) string {
		var content struct{ Key string }
		if err := json.Unmarshal(data(e)[defaultKey], &content); err != nil {
			t.Fatal(err)
		}
		return "m.secret_storage.key." + content.Key
	}
	// change rewrites one piece of account data.
	change := func(t *testing.T, e *env, name string, edit func(object)) {
		var content object
		if err := json.Unmarshal(data(e)[name], &content); err != nil {
			t.Fatal(err)
		}
		edit(content)
		raw, err := json.Marshal(content)
		if err != nil {
			t.Fatal(err)
		}
		data(e)[name] = raw
	}
	encrypted := func(content object) object { return content["encrypted"].(map[string]any) }

	for name, tt := range map[string]struct {
		change func(t *testing.T, e *env)
		key    func(e *env) string // nil: the right one
		want   error               // nil: any
	}{
		"no recovery key":    {key: func(*env) string { return "" }, want: ErrRecoveryKeyRequired},
		"blank recovery key": {key: func(*env) string { return " \n" }, want: ErrRecoveryKeyRequired},
		"not a recovery key": {key: func(*env) string { return "syt_secret" }, want: ErrRecoveryKeyMismatch},
		"another recovery key": {key: func(*env) string {
			key, err := ssss.NewKey("")
			if err != nil {
				panic(err)
			}
			return key.RecoveryKey()
		}, want: ErrRecoveryKeyMismatch},
		"no published master key": {
			change: func(_ *testing.T, e *env) { delete(e.hs.master, bot) },
			want:   ErrCrossSigningMissing,
		},
		"no published self-signing key": {
			change: func(_ *testing.T, e *env) { delete(e.hs.selfSigning, bot) },
			want:   ErrCrossSigningMissing,
		},
		"published identity is not the one in secret storage": {
			change: func(t *testing.T, e *env) { e.hs.addDevice(t, bot, "ATTACKER").newIdentity(t) },
			want:   ErrRecoveryKeyMismatch,
		},
		// Only the comparison with secret storage stops the server from
		// having its own master key pinned.
		"server's own master key signs the real self-signing key": {
			change: func(t *testing.T, e *env) {
				forged, err := olm.NewPKSigning()
				if err != nil {
					t.Fatal(err)
				}
				keyID := "ed25519:" + forged.PublicKey().String()
				selfSigning := roundTrip(t, e.hs.selfSigning[bot]).(map[string]any)
				delete(selfSigning, "signatures")
				signature, err := forged.SignJSON(selfSigning)
				if err != nil {
					t.Fatal(err)
				}
				selfSigning["signatures"] = object{string(bot): object{keyID: signature}}
				e.hs.selfSigning[bot] = selfSigning
				e.hs.master[bot] = object{"user_id": bot, "usage": []string{"master"}, "keys": object{keyID: forged.PublicKey()}}
			},
			want: ErrRecoveryKeyMismatch,
		},
		"published self-signing key is not the one in secret storage": {
			change: func(t *testing.T, e *env) {
				master := e.hs.master[bot]
				e.hs.addDevice(t, bot, "ATTACKER").newIdentity(t)
				e.hs.master[bot] = master
			},
			want: ErrRecoveryKeyMismatch,
		},
		"self-signing key without the master key's signature": {
			change: func(_ *testing.T, e *env) { delete(e.hs.selfSigning[bot], "signatures") },
		},
		"no default secret storage key": {
			change: func(_ *testing.T, e *env) { delete(data(e), defaultKey) },
			want:   ErrCrossSigningMissing,
		},
		"default key disabled": {
			change: func(_ *testing.T, e *env) { data(e)[defaultKey] = json.RawMessage(`{}`) },
			want:   ErrCrossSigningMissing,
		},
		"default key not described": {
			change: func(t *testing.T, e *env) { delete(data(e), keyData(t, e)) },
			want:   ErrCrossSigningMissing,
		},
		"default key described by nothing": {
			change: func(t *testing.T, e *env) { data(e)[keyData(t, e)] = json.RawMessage(`{}`) },
			want:   ErrCrossSigningMissing,
		},
		"unsupported secret storage algorithm": {
			change: func(t *testing.T, e *env) {
				change(t, e, keyData(t, e), func(o object) { o["algorithm"] = serverText })
			},
		},
		"no master key in secret storage": {
			change: func(_ *testing.T, e *env) { delete(data(e), "m.cross_signing.master") },
			want:   ErrCrossSigningMissing,
		},
		"no self-signing key in secret storage": {
			change: func(_ *testing.T, e *env) { delete(data(e), "m.cross_signing.self_signing") },
			want:   ErrCrossSigningMissing,
		},
		"no user-signing key in secret storage": {
			change: func(_ *testing.T, e *env) { delete(data(e), "m.cross_signing.user_signing") },
			want:   ErrCrossSigningMissing,
		},
		"secret stored under another key": {
			change: func(t *testing.T, e *env) {
				change(t, e, "m.cross_signing.master", func(o object) { o["encrypted"] = object{"other": object{}} })
			},
			want: ErrCrossSigningMissing,
		},
		"damaged secret": {
			change: func(t *testing.T, e *env) {
				change(t, e, "m.cross_signing.master", func(o object) {
					for _, entry := range encrypted(o) {
						entry.(map[string]any)["mac"] = "AAAA"
					}
				})
			},
			want: ErrRecoveryKeyMismatch,
		},
		"server holds other keys for the device": {
			change: func(t *testing.T, e *env) { e.hs.addDevice(t, bot, botDevice) },
			want:   ErrDeviceMismatch,
		},
		"state of another device": {
			change: func(t *testing.T, e *env) { writeState(t, e.element, e.store) },
			want:   ErrDeviceMismatch,
		},
		"token of another user": {
			change: func(t *testing.T, e *env) {
				writeState(t, e.element, e.store)
				e.hs.tokens[e.bot.token] = deviceID{alice, "ELEMENT"}
			},
			want: ErrDeviceMismatch,
		},
		"no device in whoami": {
			change: func(_ *testing.T, e *env) { e.hs.tokens[e.bot.token] = deviceID{bot, ""} },
		},
		"null whoami": {change: func(_ *testing.T, e *env) { e.fail("/whoami", 200, nil) }},
		"damaged account in the state": {
			change: func(t *testing.T, e *env) {
				c := testCodec(t)
				doc, err := c.load(t.Context(), e.store)
				if err != nil {
					t.Fatal(err)
				}
				doc.state.UserID, doc.state.DeviceID, doc.state.Account = bot, botDevice, []byte("junk")
				if err := c.save(t.Context(), e.store, doc); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			if tt.change != nil {
				tt.change(t, e)
			}
			recoveryKey := e.recoveryKey
			if tt.key != nil {
				recoveryKey = tt.key(e)
			}
			writes, saves := e.writes(), e.store.saves

			err := e.setup(t, recoveryKey)

			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) || !strings.HasPrefix(err.Error(), "e2ee: ") {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			e.clean(t, err)
			if e.writes() != writes {
				t.Error("something was written to the server")
			}
			if e.store.saves != saves {
				t.Error("something was saved")
			}
		})
	}
}

// Secret storage may describe its key without a way to check it.
func TestSetupWithAnUncheckableRecoveryKey(t *testing.T) {
	e := newSetupEnv(t)
	for name, content := range e.hs.accountData[bot] {
		if strings.HasPrefix(name, "m.secret_storage.key.") {
			var described object
			if err := json.Unmarshal(content, &described); err != nil {
				t.Fatal(err)
			}
			delete(described, "iv")
			delete(described, "mac")
			e.hs.accountData[bot][name], _ = json.Marshal(described)
		}
	}
	other, err := ssss.NewKey("")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.setup(t, other.RecoveryKey()); !errors.Is(err, ErrRecoveryKeyMismatch) {
		t.Fatalf("error = %v, want ErrRecoveryKeyMismatch", err)
	}

	if err := e.setup(t, e.recoveryKey); err != nil {
		t.Fatal(err)
	}
	e.worksNow(t)
}

// After each of these, Setup without the recovery key is refused and writes
// nothing.
func TestSetupNeedsTheRecoveryKeyAgain(t *testing.T) {
	for name, tt := range map[string]struct {
		change  func(t *testing.T, e *env)
		withKey error // of Setup with the current recovery key
	}{
		"cross-signing was reset": {change: func(t *testing.T, e *env) {
			old := e.recoveryKey
			e.createCrossSigning(t)
			if err := e.trySend(t); !errors.Is(err, ErrNotSetUp) {
				t.Errorf("Encrypt error = %v, want ErrNotSetUp", err)
			}
			if err := e.setup(t, old); !errors.Is(err, ErrRecoveryKeyMismatch) {
				t.Errorf("old recovery key: %v, want ErrRecoveryKeyMismatch", err)
			}
		}},
		"the device's cross-signature is gone": {change: func(t *testing.T, e *env) {
			signatures := e.hs.devices[bot][botDevice]["signatures"].(map[string]any)[string(bot)].(map[string]any)
			delete(signatures, "ed25519:"+e.element.keys.SelfSigningKey.PublicKey().String())
		}},
		"the server lost the device keys": {change: func(_ *testing.T, e *env) { delete(e.hs.devices[bot], botDevice) }},
		"the bot's own user was reset": {change: func(t *testing.T, e *env) {
			if err := e.enc.ResetUser(t.Context(), string(bot)); err != nil {
				t.Fatal(err)
			}
		}},
		"the server holds other keys": {
			change: func(t *testing.T, e *env) {
				resign(t, &peer{hs: e.hs, keys: e.element.keys, client: e.bot.client}, crypto.NewOlmAccount(), crypto.NewOlmAccount())
			},
			withKey: ErrDeviceMismatch,
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			if err := e.setup(t, e.recoveryKey); err != nil {
				t.Fatal(err)
			}
			tt.change(t, e)
			writes := e.writes()

			if err := e.setup(t, ""); !errors.Is(err, ErrRecoveryKeyRequired) {
				t.Fatalf("without the key: %v, want ErrRecoveryKeyRequired", err)
			}
			if e.writes() != writes {
				t.Error("something was written")
			}

			err := e.setup(t, e.recoveryKey)
			if !errors.Is(err, tt.withKey) {
				t.Fatalf("with the key: %v, want %v", err, tt.withKey)
			}
			if tt.withKey == nil {
				e.worksNow(t)
			}
		})
	}
}

// requestsOfSetup returns how many requests a successful first Setup makes, and
// how often it saves.
func requestsOfSetup(t *testing.T) (requests, saves int) {
	e := newSetupEnv(t)
	before := e.hs.count("")
	if err := e.setup(t, e.recoveryKey); err != nil {
		t.Fatal(err)
	}
	return e.hs.count("") - before, e.store.saves
}

// Every request of Setup fails once, both before the server acts on it and
// after, as when a response is lost. A second Setup then succeeds.
func TestSetupRetryAfterAFailedRequest(t *testing.T) {
	requests, _ := requestsOfSetup(t)
	if requests < 10 {
		t.Fatalf("Setup made only %d requests", requests)
	}
	for n := range requests {
		for _, applied := range []bool{false, true} {
			t.Run(fmt.Sprintf("request %d applied=%v", n+1, applied), func(t *testing.T) {
				e := newSetupEnv(t)
				failing := e.hs.count("") + n + 1
				var failed string
				e.hs.override = func(w http.ResponseWriter, r *http.Request) bool {
					if e.hs.count("") != failing {
						return false
					}
					failed = r.Method + " " + r.URL.Path
					if applied {
						e.hs.mux.ServeHTTP(httptest.NewRecorder(), r)
					}
					reply(w, http.StatusForbidden, serverError)
					return true
				}

				err := e.setup(t, e.recoveryKey)
				if err == nil {
					t.Fatalf("no error although %s failed", failed)
				}
				if !strings.Contains(err.Error(), "M_FORBIDDEN") {
					t.Errorf("%s: error = %v", failed, err)
				}
				e.clean(t, err)

				if err := e.setup(t, e.recoveryKey); err != nil {
					t.Fatalf("Setup after %s failed: %v", failed, err)
				}
				e.worksNow(t)
			})
		}
	}
}

func TestSetupRetryAfterAFailedSave(t *testing.T) {
	_, saves := requestsOfSetup(t)
	if saves != 3 {
		t.Fatalf("Setup saved %d times, want the account, the upload and the pin", saves)
	}
	boom := errors.New("disk full")
	for n := range saves {
		for _, applied := range []bool{false, true} {
			t.Run(fmt.Sprintf("save %d applied=%v", n+1, applied), func(t *testing.T) {
				e := newSetupEnv(t)
				e.store.fail = func(attempt int) (bool, error) {
					if attempt == n+1 {
						return applied, boom
					}
					return false, nil
				}

				err := e.setup(t, e.recoveryKey)
				if !errors.Is(err, boom) {
					t.Fatalf("error = %v, want it to wrap %v", err, boom)
				}
				e.clean(t, err)
				// Keys are never uploaded before their account is saved.
				if n == 0 && e.hs.devices[bot][botDevice] != nil {
					t.Error("keys were uploaded although the account was not saved")
				}

				if err := e.setup(t, e.recoveryKey); err != nil {
					t.Fatal(err)
				}
				e.worksNow(t)
			})
		}
	}
}

func TestSetupAfterAFailedLoad(t *testing.T) {
	e := newSetupEnv(t)
	boom := errors.New("disk gone")
	e.store.loadErr = boom
	if err := e.setup(t, e.recoveryKey); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want it to wrap %v", err, boom)
	}
	e.store.loadErr = nil
	if err := e.setup(t, e.recoveryKey); err != nil {
		t.Fatal(err)
	}
	e.worksNow(t)
}

func TestSetupConflicts(t *testing.T) {
	e := newSetupEnv(t)
	e.store.saveErr = ErrConflict
	before := e.hs.count("/whoami")
	if err := e.setup(t, e.recoveryKey); !errors.Is(err, ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict", err)
	}
	if got := e.hs.count("/whoami") - before; got != 4 {
		t.Errorf("Setup ran %d times, want 1 and 3 restarts", got)
	}
	if e.hs.devices[bot][botDevice] != nil {
		t.Error("keys were uploaded although the account was not saved")
	}

	e.store.saveErr = nil
	conflicts := 1
	e.store.fail = func(int) (bool, error) {
		if conflicts == 0 {
			return false, nil
		}
		conflicts--
		return false, ErrConflict
	}
	if err := e.setup(t, e.recoveryKey); err != nil {
		t.Fatal(err)
	}
	e.worksNow(t)
}

// Another process sets the device up just before the first save. The loser
// continues with the winner's account.
func TestSetupLosesARace(t *testing.T) {
	e := newSetupEnv(t)
	other, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.store.fail = func(attempt int) (bool, error) {
		if attempt == 1 {
			if err := other.Setup(t.Context(), e.setupRequest(e.recoveryKey)); err != nil {
				t.Errorf("the other Setup: %v", err)
			}
		}
		return false, nil
	}
	uploads := e.hs.count("/keys/upload")

	if err := e.setup(t, e.recoveryKey); err != nil {
		t.Fatal(err)
	}

	if got := e.hs.count("/keys/upload") - uploads; got != 1 {
		t.Errorf("device keys were uploaded %d times", got)
	}
	e.worksNow(t)
}

// Success is reported, and the pin set, only when a new query shows the chain.
func TestSetupVerifiesWhatWasWritten(t *testing.T) {
	const signatures = "/keys/signatures/upload"
	answerUpload := func(body object) func(t *testing.T, e *env) {
		return func(_ *testing.T, e *env) { e.fail(signatures, 200, body) }
	}
	afterSigning := func(edit func(t *testing.T, e *env, answer map[string]object)) func(t *testing.T, e *env) {
		return func(t *testing.T, e *env) {
			before := e.hs.count(signatures)
			e.hs.editQuery = func(answer map[string]object) {
				n := 0
				for _, request := range e.hs.requests { // the lock is held
					if strings.Contains(request, signatures) {
						n++
					}
				}
				if n > before {
					edit(t, e, answer)
				}
			}
		}
	}
	for name, change := range map[string]func(t *testing.T, e *env){
		"the signature is dropped": answerUpload(object{}),
		"the signature is refused": answerUpload(object{"failures": object{string(bot): object{"x": object{"error": serverText}}}}),
		"the master key changes": afterSigning(func(t *testing.T, _ *env, answer map[string]object) {
			entry := roundTrip(t, answer["master_keys"][string(bot)]).(map[string]any)
			entry["keys"] = object{"ed25519:other": "other"}
			answer["master_keys"][string(bot)] = entry
		}),
		"the device disappears": afterSigning(func(_ *testing.T, _ *env, answer map[string]object) {
			delete(answer["device_keys"], string(bot))
		}),
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			change(t, e)

			err := e.setup(t, e.recoveryKey)

			if err == nil {
				t.Fatal("no error")
			}
			e.clean(t, err)
			if pin := e.loadState(t).OwnMasterKey; pin != "" {
				t.Errorf("pinned %q", pin)
			}
			e.hs.override, e.hs.editQuery = nil, nil
			if err := e.setup(t, e.recoveryKey); err != nil {
				t.Fatal(err)
			}
			e.worksNow(t)
		})
	}
}

func TestSetupBadRequests(t *testing.T) {
	e := newSetupEnv(t)
	before := e.hs.count("")
	for name, change := range map[string]func(*SetupRequest){
		"no homeserver":       func(r *SetupRequest) { r.HomeserverURL = " " },
		"no token":            func(r *SetupRequest) { r.AccessToken = "" },
		"not a URL":           func(r *SetupRequest) { r.HomeserverURL = "ftp://syt_secret@example.org" },
		"a URL with userinfo": func(r *SetupRequest) { r.HomeserverURL = "https://user:syt_secret@example.org" },
	} {
		req := e.setupRequest(e.recoveryKey)
		change(&req)
		err := e.enc.Setup(t.Context(), req)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		e.clean(t, err)
	}
	if e.hs.count("") != before {
		t.Error("requests were made")
	}

	req := e.setupRequest(e.recoveryKey)
	req.HomeserverURL += "/"
	if err := e.enc.Setup(t.Context(), req); err != nil {
		t.Errorf("a URL with a trailing slash: %v", err)
	}
}

func TestSetupContextAndPanic(t *testing.T) {
	e := newSetupEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	e.hs.override = func(http.ResponseWriter, *http.Request) bool {
		cancel()
		return false
	}
	if err := e.enc.Setup(ctx, e.setupRequest(e.recoveryKey)); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	e.hs.override = nil

	e.enc.lock <- struct{}{}
	if err := e.enc.Setup(ctx, e.setupRequest(e.recoveryKey)); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	<-e.enc.lock

	store := e.enc.store
	e.enc.store = panickingStore{e.bot.token}
	err := e.setup(t, e.recoveryKey)
	if err == nil {
		t.Fatal("no error")
	}
	e.clean(t, err)

	e.enc.store = store
	if err := e.setup(t, e.recoveryKey); err != nil {
		t.Fatal(err)
	}
}

func TestSetupLogsNothing(t *testing.T) {
	e := newSetupEnv(t)
	captured := &strings.Builder{}
	logger := zerolog.New(captured)
	previous := zerolog.DefaultContextLogger
	zerolog.DefaultContextLogger = &logger
	defer func() { zerolog.DefaultContextLogger = previous }()
	own := logger.WithContext(context.Background())

	e.fail("/keys/signatures/upload", 502, serverError)
	if err := e.enc.Setup(own, e.setupRequest(e.recoveryKey)); err == nil {
		t.Fatal("no error")
	}
	e.hs.override = nil
	for _, recoveryKey := range []string{e.recoveryKey, ""} {
		if err := e.enc.Setup(own, e.setupRequest(recoveryKey)); err != nil {
			t.Fatal(err)
		}
	}
	if captured.Len() != 0 {
		t.Errorf("logged:\n%s", captured.String())
	}
}
