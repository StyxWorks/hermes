package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

const (
	testCiphertext = "bm90LXJlYWwtY2lwaGVydGV4dA" // unpadded base64
	testEncrypted  = `{"algorithm":"m.megolm.v1.aes-sha2","ciphertext":"` + testCiphertext + `"}`
)

// fakeEncryptor returns out and err, and records the requests made to it.
type fakeEncryptor struct {
	out  string
	err  error
	reqs []EncryptRequest
}

func (f *fakeEncryptor) Encrypt(_ context.Context, req EncryptRequest) (json.RawMessage, error) {
	f.reqs = append(f.reqs, req)
	return json.RawMessage(f.out), f.err
}

func encryptedCfg(enc Encryptor) Config {
	cfg := validCfg()
	cfg.Encrypt = true
	cfg.Encryptor = enc
	return cfg
}

func TestSendEncrypted(t *testing.T) {
	const out = `{"algorithm":"m.megolm.v1.aes-sha2", "ciphertext":"` + testCiphertext + `",
		"sender_key":"sk", "session_id":"sid", "device_id":"DEV"}`
	enc := &fakeEncryptor{out: out}
	cfg := encryptedCfg(enc)
	cfg.HomeserverURL = " " + testHomeserver + "/hs/ "
	cfg.RoomID = " " + testRoomID + "\n"
	cfg.AccessToken = " " + testToken + " "
	rt := &capturingRoundTripper{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "v")

	if err := New(cfg, newTestWrapper(rt)).Send(ctx, notify.Message{Title: "zzsecret", Body: "zzsecret body"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(enc.reqs) != 1 || len(rt.sent) != 1 {
		t.Fatalf("encryptor calls %d, requests %d, want 1 and 1", len(enc.reqs), len(rt.sent))
	}
	req := enc.reqs[0]
	if req.HomeserverURL != testHomeserver+"/hs" || req.RoomID != testRoomID || req.AccessToken != testToken {
		t.Errorf("request = %q %q, or wrong token", req.HomeserverURL, req.RoomID)
	}
	var plain map[string]any
	if err := json.Unmarshal(req.Content, &plain); err != nil {
		t.Fatalf("decode content: %v", err)
	}
	if want := htmlEvent("zzsecret\nzzsecret body", "<strong>zzsecret</strong><br>zzsecret body"); !reflect.DeepEqual(plain, want) {
		t.Errorf("content = %#v, want %#v", plain, want)
	}

	got := rt.sent[0]
	wantPath := "/hs/_matrix/client/v3/rooms/%21not-a-real-room:example.org/send/m.room.encrypted/"
	if got.method != http.MethodPut || !strings.HasPrefix(got.path, wantPath) || len(got.path) <= len(wantPath) {
		t.Errorf("%s %q, want PUT %q plus a transaction ID", got.method, got.path, wantPath)
	}
	want := `{"algorithm":"m.megolm.v1.aes-sha2","ciphertext":"` + testCiphertext + `","device_id":"DEV","sender_key":"sk","session_id":"sid"}`
	if string(got.body) != want {
		t.Errorf("body = %s, want %s", got.body, want)
	}
}

type ctxKey struct{}

// ctxEncryptor records the context value it is called with.
type ctxEncryptor struct{ got any }

func (c *ctxEncryptor) Encrypt(ctx context.Context, _ EncryptRequest) (json.RawMessage, error) {
	c.got = ctx.Value(ctxKey{})
	return json.RawMessage(testEncrypted), nil
}

func TestSendPassesContextToEncryptor(t *testing.T) {
	enc := &ctxEncryptor{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "v")
	if err := New(encryptedCfg(enc), newTestWrapper(&capturingRoundTripper{})).Send(ctx, notify.Message{Body: "x"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if enc.got != "v" {
		t.Errorf("context value = %v", enc.got)
	}
}

func TestSendWithoutEncryptIgnoresEncryptor(t *testing.T) {
	enc := &fakeEncryptor{err: errors.New("must not be called")}
	cfg := validCfg()
	cfg.Encryptor = enc

	rt, err := send(t, cfg, notify.Message{Body: "x"})

	if err != nil || len(enc.reqs) != 0 {
		t.Fatalf("err = %v, encryptor calls = %d", err, len(enc.reqs))
	}
	if !strings.Contains(rt.sent[0].path, "/send/m.room.message/") {
		t.Errorf("path = %q", rt.sent[0].path)
	}
}

// funcEncryptor, mapEncryptor, sliceEncryptor and chanEncryptor are Encryptors
// of the other kinds that can be nil.
type funcEncryptor func() (json.RawMessage, error)

func (f funcEncryptor) Encrypt(context.Context, EncryptRequest) (json.RawMessage, error) { return f() }

type mapEncryptor map[string]string

func (m mapEncryptor) Encrypt(context.Context, EncryptRequest) (json.RawMessage, error) {
	m["called"] = "yes" // panics on a nil map
	return json.RawMessage(testEncrypted), nil
}

type sliceEncryptor []string

func (s sliceEncryptor) Encrypt(context.Context, EncryptRequest) (json.RawMessage, error) {
	return json.RawMessage(s[0]), nil
}

type chanEncryptor chan string

func (c chanEncryptor) Encrypt(context.Context, EncryptRequest) (json.RawMessage, error) {
	select {
	case out := <-c:
		return json.RawMessage(out), nil
	case <-time.After(time.Second): // a nil channel never delivers
		return nil, errors.New("no content")
	}
}

type structEncryptor struct{}

func (structEncryptor) Encrypt(context.Context, EncryptRequest) (json.RawMessage, error) {
	return json.RawMessage(testEncrypted), nil
}

func nilEncryptors() map[string]Encryptor {
	return map[string]Encryptor{
		"nil":       nil,
		"typed nil": (*fakeEncryptor)(nil),
		"nil func":  funcEncryptor(nil),
		"nil map":   mapEncryptor(nil),
		"nil slice": sliceEncryptor(nil),
		"nil chan":  chanEncryptor(nil),
	}
}

// Only a nil value of these kinds is refused.
func TestSendAcceptsNonNilEncryptorKinds(t *testing.T) {
	for name, enc := range map[string]Encryptor{
		"func":   funcEncryptor(func() (json.RawMessage, error) { return json.RawMessage(testEncrypted), nil }),
		"map":    mapEncryptor{},
		"slice":  sliceEncryptor{testEncrypted},
		"struct": structEncryptor{},
	} {
		if _, err := send(t, encryptedCfg(enc), notify.Message{Body: "x"}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSendRequiresEncryptor(t *testing.T) {
	const want = "matrix encryption is on but no encryptor is configured"
	for name, enc := range nilEncryptors() {
		cfg := encryptedCfg(enc)
		// Rendering this would fail, so the check comes first.
		cfg.Template, cfg.CustomTemplate = "custom", "{{"
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err == nil || err.Error() != want {
			t.Errorf("%s: want %q, got %v", name, want, err)
		}
		if len(rt.sent) != 0 {
			t.Errorf("%s: no request should be made", name)
		}
	}
}

func TestSendDoesNotEncryptInvalidMessage(t *testing.T) {
	for name, tmpl := range map[string]string{"unrendered": "{{", "empty": `{"message": ""}`} {
		enc := &fakeEncryptor{out: testEncrypted}
		cfg := encryptedCfg(enc)
		cfg.Template, cfg.CustomTemplate = "custom", tmpl
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err == nil || len(enc.reqs) != 0 || len(rt.sent) != 0 {
			t.Errorf("%s: err = %v, encryptor calls = %d, requests = %d", name, err, len(enc.reqs), len(rt.sent))
		}
	}
}

func TestSendEncryptorFailure(t *testing.T) {
	cause := errors.New("no recipients")
	enc := &fakeEncryptor{out: testEncrypted, err: cause}

	rt, err := send(t, encryptedCfg(enc), notify.Message{Body: "x"})

	if !errors.Is(err, cause) || err.Error() != "failed to encrypt matrix message: no recipients" {
		t.Errorf("err = %v", err)
	}
	if len(rt.sent) != 0 {
		t.Errorf("requests = %d, want 0", len(rt.sent))
	}
}

// A fake homeserver sees no PUT when encryption fails, in either way.
func TestSendEncryptionFailureSendsNothing(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		mu.Lock()
		defer mu.Unlock()
		methods = append(methods, r.Method)
	}))
	defer server.Close()

	for name, enc := range map[string]*fakeEncryptor{
		"error":      {err: errors.New("boom")},
		"plain text": {out: `{"msgtype":"m.text","body":"x"}`},
	} {
		cfg := encryptedCfg(enc)
		cfg.HomeserverURL = server.URL
		err := New(cfg, transport.NewWrapper(transport.WithAllowHTTP(true))).Send(context.Background(), notify.Message{Body: "x"})
		if err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if slices.Contains(methods, http.MethodPut) || len(methods) != 0 {
		t.Errorf("requests = %v, want none", methods)
	}
}

func TestSendRejectsInvalidEncryptedContent(t *testing.T) {
	const want = "matrix encryptor returned invalid encrypted content"
	const algorithm = `"algorithm":"m.megolm.v1.aes-sha2"`
	const ciphertext = `"ciphertext":"Yw"`
	object := func(fields ...string) string { return "{" + strings.Join(fields, ",") + "}" }
	for name, out := range map[string]string{
		"nothing":              "",
		"not JSON":             "zzsecret",
		"trailing data":        testEncrypted + `{"body":"zzsecret"}`,
		"null":                 "null",
		"string":               `"zzsecret"`,
		"array":                "[" + testEncrypted + "]",
		"empty object":         "{}",
		"plain event":          `{"msgtype":"m.text","body":"zzsecret"}`,
		"added body":           object(algorithm, ciphertext, `"body":"zzsecret"`),
		"added formatted_body": object(algorithm, ciphertext, `"formatted_body":"zzsecret"`),
		"added mentions":       object(algorithm, ciphertext, `"m.mentions":{}`),
		"added relation":       object(algorithm, ciphertext, `"m.relates_to":"zzsecret"`),
		"key in another case":  object(algorithm, ciphertext, `"Ciphertext":"zzsecret"`),
		"no algorithm":         object(ciphertext),
		"other algorithm":      object(`"algorithm":"m.olm.v1.curve25519-aes-sha2"`, ciphertext),
		"no ciphertext":        object(algorithm),
		"empty ciphertext":     object(algorithm, `"ciphertext":""`),
		"echoed content":       object(algorithm, `"ciphertext":"{\"body\":\"zzsecret\"}"`),
		"words":                object(algorithm, `"ciphertext":"disk is full"`),
		"padded base64":        object(algorithm, `"ciphertext":"Yw=="`),
		"URL base64":           object(algorithm, `"ciphertext":"-_-_"`),
		"broken base64":        object(algorithm, `"ciphertext":"c"`),
		"spare bits set":       object(algorithm, `"ciphertext":"Yx"`),
		"line feed":            object(algorithm, `"ciphertext":"Yw\n"`),
		"carriage return":      object(algorithm, `"ciphertext":"Y\rw"`),
		"object ciphertext":    object(algorithm, `"ciphertext":{"body":"zzsecret"}`),
		"numeric session_id":   object(algorithm, ciphertext, `"session_id":1`),
		"null device_id":       object(algorithm, ciphertext, `"device_id":null`),
		"object sender_key":    object(algorithm, ciphertext, `"sender_key":{}`),
		"numeric algorithm":    object(`"algorithm":1`, ciphertext),
	} {
		rt, err := send(t, encryptedCfg(&fakeEncryptor{out: out}), notify.Message{Body: "x"})
		if err == nil || err.Error() != want {
			t.Errorf("%s: want %q, got %v", name, want, err)
		}
		if len(rt.sent) != 0 {
			t.Errorf("%s: no request should be made", name)
		}
	}
}

// With a repeated key, the value that was checked is the one that is sent.
func TestSendSendsCheckedEncryptedContent(t *testing.T) {
	enc := &fakeEncryptor{out: `{"algorithm":"m.megolm.v1.aes-sha2","ciphertext":{"body":"zzsecret"},"ciphertext":"Yw"}`}

	rt, err := send(t, encryptedCfg(enc), notify.Message{Body: "x"})

	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if want := `{"algorithm":"m.megolm.v1.aes-sha2","ciphertext":"Yw"}`; string(rt.sent[0].body) != want {
		t.Errorf("body = %s, want %s", rt.sent[0].body, want)
	}
}

func TestSendEncryptedRetriesReuseCiphertextAndTransactionID(t *testing.T) {
	enc := &fakeEncryptor{out: testEncrypted}
	rt := &capturingRoundTripper{statuses: []int{503, 200}}

	if err := New(encryptedCfg(enc), newTestWrapper(rt)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(enc.reqs) != 1 || len(rt.sent) != 2 {
		t.Fatalf("encryptor calls %d, requests %d, want 1 and 2", len(enc.reqs), len(rt.sent))
	}
	if first, second := rt.sent[0], rt.sent[1]; first.url != second.url || string(first.body) != string(second.body) {
		t.Errorf("retry differs: %q %s, then %q %s", first.url, first.body, second.url, second.body)
	}
}
