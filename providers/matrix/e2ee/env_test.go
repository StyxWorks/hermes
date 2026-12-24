package e2ee

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"github.com/styxworks/hermes/providers/matrix"
	"github.com/styxworks/hermes/transport"
)

const (
	testRoom  = id.RoomID("!room:example.org")
	botDevice = id.DeviceID("HERMES")
)

func testWrapper() *transport.Wrapper {
	return transport.NewWrapper(
		transport.WithAllowHTTP(true),
		// The fake homeserver is on the loopback address.
		transport.WithURLValidator(func(raw string, _ bool) (string, error) { return raw, nil }),
	)
}

// env is a bot that is set up, in a room of a fake homeserver.
type env struct {
	hs    *fakeHomeserver
	store *fakeStore
	bot   *peer // the bot's device, as mautrix set it up
	cfg   Config
	enc   *Encryptor

	// Set by newSetupEnv: the bot account's Element session and the recovery
	// key that it showed.
	element     *peer
	recoveryKey string

	mu      sync.Mutex
	skipped []Skipped
	sent    int
}

func newEnv(t *testing.T, configure ...func(*Config)) *env {
	t.Helper()
	e := &env{hs: newFakeHomeserver(t), store: &fakeStore{}}
	e.bot = e.hs.addDevice(t, bot, botDevice).newIdentity(t)
	e.hs.members[bot] = "join"
	writeState(t, e.bot, e.store)
	e.start(t, configure...)
	return e
}

// start configures the Encryptor and makes it.
func (e *env) start(t *testing.T, configure ...func(*Config)) {
	t.Helper()
	e.cfg = Config{
		Wrapper:   testWrapper(),
		Store:     e.store,
		PickleKey: testPickleKey,
		OnSkipped: func(_ context.Context, s Skipped) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.skipped = append(e.skipped, s)
		},
	}
	for _, c := range configure {
		c(&e.cfg)
	}
	e.restart(t)
}

// writeState stores what Setup will store for the device of p.
func writeState(t *testing.T, p *peer, store *fakeStore) {
	t.Helper()
	c := testCodec(t)
	doc, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	doc.state = state{
		Version:      stateVersion,
		UserID:       p.client.UserID,
		DeviceID:     p.client.DeviceID,
		OwnMasterKey: p.keys.MasterKey.PublicKey(),
	}
	if err := c.setAccount(&doc.state, p.mach.GetAccount()); err != nil {
		t.Fatal(err)
	}
	if err := c.save(t.Context(), store, doc); err != nil {
		t.Fatal(err)
	}
}

// restart replaces the Encryptor, as a new process would.
func (e *env) restart(t *testing.T) {
	t.Helper()
	enc, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.enc = enc
}

// member adds a cross-signed user with one device to the room.
func (e *env) member(t *testing.T, userID id.UserID, device id.DeviceID) *peer {
	t.Helper()
	p := e.hs.addDevice(t, userID, device).newIdentity(t)
	e.hs.members[userID] = "join"
	return p
}

func (e *env) request(body string) matrix.EncryptRequest {
	content, _ := json.Marshal(object{"msgtype": "m.text", "body": body, "m.mentions": object{}})
	return matrix.EncryptRequest{
		HomeserverURL: e.hs.server.URL,
		AccessToken:   e.bot.token,
		RoomID:        string(testRoom),
		Content:       content,
	}
}

type message struct {
	body    string
	content json.RawMessage
}

func (m message) session(t *testing.T) string {
	t.Helper()
	var event struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(m.content, &event); err != nil {
		t.Fatal(err)
	}
	return event.SessionID
}

// send encrypts a new message, which must succeed.
func (e *env) send(t *testing.T) message {
	t.Helper()
	e.sent++
	body := fmt.Sprintf("alert number %d", e.sent)
	content, err := e.enc.Encrypt(t.Context(), e.request(body))
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	return message{body, content}
}

// trySend encrypts a message and returns the error.
func (e *env) trySend(t *testing.T) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	content, err := e.enc.Encrypt(ctx, e.request("secret plain text"))
	if err != nil && content != nil {
		t.Errorf("content returned with an error: %s", content)
	}
	return err
}

// reads fails the test unless p can decrypt m.
func (e *env) reads(t *testing.T, p *peer, m message) {
	t.Helper()
	body, err := p.decrypt(t, bot, m.content)
	if err != nil || body != m.body {
		t.Fatalf("%s %s decrypted %q, %v, want %q", p.client.UserID, p.client.DeviceID, body, err, m.body)
	}
}

// cannotRead fails the test if p can decrypt m.
func (e *env) cannotRead(t *testing.T, p *peer, m message) {
	t.Helper()
	if body, err := p.decrypt(t, bot, m.content); err == nil {
		t.Fatalf("%s %s decrypted %q, but should have no key", p.client.UserID, p.client.DeviceID, body)
	}
}

// takeSkipped returns what OnSkipped was told since the last call.
func (e *env) takeSkipped() []Skipped {
	e.mu.Lock()
	defer e.mu.Unlock()
	skipped := e.skipped
	e.skipped = nil
	return skipped
}

func (e *env) wantSkipped(t *testing.T, want ...Skipped) {
	t.Helper()
	if got := e.takeSkipped(); !slices.Equal(got, want) {
		t.Errorf("skipped = %+v, want %+v", got, want)
	}
}

// received returns how many encrypted to-device events wait for p.
func (e *env) received(p *peer) int {
	e.hs.mu.Lock()
	defer e.hs.mu.Unlock()
	n := 0
	for _, sent := range e.hs.inbox[deviceID{p.client.UserID, p.client.DeviceID}] {
		if sent.Type == "m.room.encrypted" {
			n++
		}
	}
	return n
}

// fail makes the fake homeserver answer status and body to requests with a path
// containing part.
func (e *env) fail(part string, status int, body object) {
	e.hs.mu.Lock()
	defer e.hs.mu.Unlock()
	e.hs.override = func(w http.ResponseWriter, r *http.Request) bool {
		if part == "" || !strings.Contains(r.URL.Path, part) {
			return false
		}
		reply(w, status, body)
		return true
	}
}

// roundTrip turns v into plain maps, so that a test can change a copy.
func roundTrip(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var plain any
	if err := json.Unmarshal(raw, &plain); err != nil {
		t.Fatal(err)
	}
	return plain
}

// deviceClient returns a client that only names another device of p's user.
func deviceClient(p *peer, device id.DeviceID) *mautrix.Client {
	return &mautrix.Client{UserID: p.client.UserID, DeviceID: device}
}
