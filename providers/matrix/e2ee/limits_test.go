package e2ee

import (
	"context"
	"strings"
	"sync"
	"testing"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"

	"github.com/styxworks/hermes/transport"
)

// The answer is larger than transport.MaxResponseBodyBytes, which must not cap
// it, and holds more devices than a key is shared with.
func TestTooManyDevices(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	padding := strings.Repeat("x", 2048)
	// Spread over users, as only so many devices of one are stored.
	peers := []*peer{alicePhone, e.member(t, bob, "BOB"), e.member(t, carol, "CAROL")}
	for i := range maxDevices {
		alicePhone := peers[i%len(peers)]
		alice := alicePhone.client.UserID
		device := id.DeviceID("EXTRA" + string(rune('A'+i/26/26)) + string(rune('A'+i/26%26)) + string(rune('A'+i%26)))
		e.hs.devices[alice][device] = object{"unsigned": object{"device_display_name": padding}}
		extra := &peer{hs: e.hs, keys: alicePhone.keys, client: deviceClient(alicePhone, device)}
		account := crypto.NewOlmAccount()
		resign(t, extra, account, account)
		e.hs.devices[alice][device]["user_id"] = alice
		e.hs.devices[alice][device]["device_id"] = device
		e.hs.devices[alice][device]["algorithms"] = []id.Algorithm{id.AlgorithmMegolmV1, id.AlgorithmOlmV1}
	}

	err := e.trySend(t)

	if err == nil || !strings.Contains(err.Error(), "more than 1000 devices") {
		t.Fatalf("error = %v", err)
	}
	if e.hs.count("/keys/claim") != 0 || e.hs.count("/sendToDevice/") != 0 {
		t.Error("keys were claimed or shared")
	}
}

func TestRequestsGoThroughTheWrapper(t *testing.T) {
	for name, wrapper := range map[string]*transport.Wrapper{
		"plain HTTP is off": transport.NewWrapper(),
		"validator refuses": transport.NewWrapper(transport.WithURLValidator(func(string, bool) (string, error) {
			return "", context.DeadlineExceeded
		})),
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *Config) { c.Wrapper = wrapper })
			before := e.hs.count("")

			err := e.trySend(t)

			if err == nil {
				t.Fatal("no error")
			}
			e.clean(t, err)
			if e.hs.count("") != before {
				t.Error("a request reached the homeserver")
			}
		})
	}
}

// Run with -race too.
func TestConcurrentCalls(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	e.member(t, bob, "BOB")

	const calls = 8
	messages := make([]message, calls)
	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			req := e.request("alert")
			content, err := e.enc.Encrypt(t.Context(), req)
			if err != nil {
				t.Errorf("Encrypt: %v", err)
			}
			messages[i] = message{"alert", content}
			if i%3 == 0 {
				if err := e.enc.ResetUser(t.Context(), string(bob)); err != nil {
					t.Errorf("ResetUser: %v", err)
				}
			}
		})
	}
	wg.Wait()

	if t.Failed() {
		return
	}
	for _, m := range messages {
		e.reads(t, alicePhone, m)
	}
}

// A panic must not let the sessions be cleared outside the lock. Fails only
// with -race.
func TestConcurrentPanics(t *testing.T) {
	e := newEnv(t)
	e.enc.store = panickingStore{}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := e.enc.ResetUser(t.Context(), string(alice)); err == nil {
				t.Error("ResetUser: no error")
			}
			if _, err := e.enc.Encrypt(t.Context(), e.request("x")); err == nil {
				t.Error("Encrypt: no error")
			}
		})
	}
	wg.Wait()
}
