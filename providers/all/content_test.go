package all

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webpush"
	"github.com/styxworks/hermes/transport"
)

const (
	titleMarker = "TITLE-marker-7f3"
	bodyMarker  = "BODY-marker-9d1"
)

// capture builds the provider with a transport that accepts every request,
// sends msg and returns the request body, or nil if nothing was sent. It never
// retries.
func capture(t *testing.T, provider string, config map[string]any, msg notify.Message) ([]byte, error) {
	t.Helper()
	var sent []byte
	server := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		sent = body
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("{}")),
			Header:     make(http.Header),
		}, nil
	})
	config["transport"] = transport.NewWrapper(
		transport.WithURLValidator(func(raw string, _ bool) (string, error) { return raw, nil }),
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: server} }),
		transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
	)
	sender, err := notify.New(provider, config)
	if err != nil {
		t.Fatalf("%s: %v", provider, err)
	}
	err = sender.Send(context.Background(), msg)
	return sent, err
}

// field returns the value at the path of object keys in the JSON body.
func field(t *testing.T, body []byte, path ...string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("not a JSON body: %v", err)
	}
	for _, key := range path {
		object, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("no object to read %q from", key)
		}
		value = object[key]
	}
	return value
}

type mail struct{ subject, html string }

type captureMailer struct{ sent mail }

func (m *captureMailer) Send(_ context.Context, _ []string, subject, html string) error {
	m.sent = mail{subject, html}
	return nil
}

// formToJSON decodes a form-urlencoded body into a JSON object of first values
// so JSON field assertions can inspect form providers.
func formToJSON(t *testing.T, body []byte) []byte {
	t.Helper()
	values, err := url.ParseQuery(string(body))
	if err != nil {
		t.Fatalf("not a form body: %v", err)
	}
	object := make(map[string]string, len(values))
	for key := range values {
		object[key] = values.Get(key)
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// decryptPush reverses the aes128gcm encryption of RFC 8291 with the
// subscriber's keys.
func decryptPush(t *testing.T, subscriber *ecdh.PrivateKey, auth, body []byte) []byte {
	t.Helper()
	// salt (16), record size (4), key length (1), sender key (65).
	const headerSize = 16 + 4 + 1 + 65
	if len(body) < headerSize {
		t.Fatalf("push body of %d bytes is too short", len(body))
	}
	check := func(b []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	salt, senderRaw := body[:16], body[21:headerSize]
	sender, err := ecdh.P256().NewPublicKey(senderRaw)
	if err != nil {
		t.Fatal(err)
	}
	shared := check(subscriber.ECDH(sender))
	info := "WebPush: info\x00" + string(subscriber.PublicKey().Bytes()) + string(senderRaw)
	ikm := check(hkdf.Key(sha256.New, shared, auth, info, 32))
	key := check(hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	nonce := check(hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12))
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	plain := check(gcm.Open(nil, nonce, body[headerSize:], nil))
	// The delimiter of the last record.
	return plain[:len(plain)-1]
}

// Every provider delivers a plain title and body, with no template, in the
// fields its service displays. The table is written by hand.
func TestEveryProviderDeliversTitleAndBody(t *testing.T) {
	vapidPublic, vapidPrivate, err := webpush.GenerateVAPIDKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	subscriber, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}

	type shown struct{ title, body []string }
	both := func(keys ...string) shown { return shown{keys, keys} }
	titleAndMessage := shown{[]string{"title"}, []string{"message"}}

	tests := map[string]struct {
		config map[string]any
		shown  shown
		decode func([]byte) []byte
	}{
		"apprise": {
			config: map[string]any{"base_url": "https://apprise.example.test", "config_key": "FAKE"},
			shown:  shown{[]string{"title"}, []string{"body"}},
		},
		"discord": {
			config: map[string]any{"webhook_url": "https://discord.com/api/webhooks/000000/FAKE"},
			shown:  both("content"),
		},
		"gotify": {config: map[string]any{"base_url": "https://gotify.example.test"}, shown: titleAndMessage},
		"matrix": {
			config: map[string]any{
				"base_url": "https://matrix.example.org", "room_id": "!not-a-real-room:example.org",
				"access_token": "not-a-real-token",
			},
			shown: both("body"),
		},
		"notifiarr": {
			config: map[string]any{"api_key": "FAKE-notifiarr-key-0000", "channel_id": "123"},
			shown:  shown{[]string{"discord", "text", "title"}, []string{"discord", "text", "description"}},
		},
		"ntfy":    {config: map[string]any{"url": "https://ntfy.example.test/FAKE"}, shown: titleAndMessage},
		"pinglet": {config: map[string]any{"namespace": "acme", "topic": "alerts", "api_key": "FAKE"}, shown: titleAndMessage},
		"pushover": {
			config: map[string]any{"user_key": "FAKE", "api_token": "FAKE"},
			shown:  titleAndMessage,
		},
		"slack": {
			config: map[string]any{"webhook_url": "https://hooks.slack.com/services/T00/B00/FAKE"},
			shown:  both("text"),
		},
		"telegram": {config: map[string]any{"bot_token": "0000:FAKE", "chat_id": "42"}, shown: both("text")},
		"trigv": {
			config: map[string]any{"channel": "general", "api_key": "FAKE"},
			shown:  shown{[]string{"title"}, []string{"description"}},
		},
		"twilio": {
			config: map[string]any{
				"account_sid": "AC00000000000000000000000000000001", "auth_token": "FAKE",
				"from": "+15550100100", "to": "+15550100199",
			},
			shown:  both("Body"),
			decode: func(body []byte) []byte { return formToJSON(t, body) },
		},
		"webhook": {config: map[string]any{"url": "https://hook.example.test/in"}, shown: titleAndMessage},
		"webpush": {
			config: map[string]any{
				"vapid_public_key": vapidPublic, "vapid_private_key": vapidPrivate,
				"vapid_subject": "mailto:ops@example.com",
				"endpoint":      "https://push.example.test/wpush/FAKE",
				"p256dh":        base64.RawURLEncoding.EncodeToString(subscriber.PublicKey().Bytes()),
				"auth":          base64.RawURLEncoding.EncodeToString(auth),
			},
			shown:  titleAndMessage,
			decode: func(body []byte) []byte { return decryptPush(t, subscriber, auth, body) },
		},
		"zulip": {
			config: map[string]any{
				"base_url": "https://zulip.example.test", "bot_email": "alerts-bot@zulip.example.test",
				"api_key": "FAKE", "channel": "alerts",
			},
			shown:  shown{[]string{"topic"}, []string{"content"}},
			decode: func(body []byte) []byte { return formToJSON(t, body) },
		},
	}

	msg := notify.Message{Title: titleMarker, Body: bodyMarker}

	// email shows the title in the subject and the body in the HTML.
	mailer := &captureMailer{}
	sender, err := notify.New("email", map[string]any{"mailer": mailer, "recipients": []string{"ops@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mailer.sent.subject, titleMarker) || !strings.Contains(mailer.sent.html, bodyMarker) {
		t.Errorf("email: got subject %q and HTML %q", mailer.sent.subject, mailer.sent.html)
	}

	covered := []string{"email"}
	for provider, tt := range tests {
		covered = append(covered, provider)
		body, err := capture(t, provider, tt.config, msg)
		if err != nil {
			t.Errorf("%s: %v", provider, err)
			continue
		}
		if tt.decode != nil {
			body = tt.decode(body)
		}
		for marker, path := range map[string][]string{titleMarker: tt.shown.title, bodyMarker: tt.shown.body} {
			if got, _ := field(t, body, path...).(string); !strings.Contains(got, marker) {
				t.Errorf("%s: %q does not show %q", provider, strings.Join(path, "."), marker)
			}
		}
	}
	slices.Sort(covered)
	registered := notify.RegisteredTypes()
	slices.Sort(registered)
	if !slices.Equal(covered, registered) {
		t.Errorf("covered %v, registered are %v", covered, registered)
	}
}

// titled is one of the services that shows no "title" of its own.
type titled struct {
	provider string
	config   map[string]any
	text     string // the payload key it displays
	blocks   string // the other key that means the template wrote the content
	limit    int    // UTF-16 code units; 0 for none
}

var titledServices = []titled{
	{"discord", map[string]any{"webhook_url": "https://discord.com/api/webhooks/000000/FAKE"}, "content", "embeds", 2000},
	{"slack", map[string]any{"webhook_url": "https://hooks.slack.com/services/T00/B00/FAKE"}, "text", "blocks", 0},
	{"telegram", map[string]any{"bot_token": "0000:FAKE", "chat_id": "42"}, "text", "", 4096},
}

// send sends msg through s, with custom_template set to tmpl if it is not
// empty.
func (s titled) send(t *testing.T, tmpl string, msg notify.Message) ([]byte, error) {
	t.Helper()
	config := map[string]any{}
	for k, v := range s.config {
		config[k] = v
	}
	if tmpl != "" {
		config["template"] = "custom"
		config["custom_template"] = tmpl
	}
	return capture(t, s.provider, config, msg)
}

func TestTitleRules(t *testing.T) {
	for _, s := range titledServices {
		for tmpl, want := range map[string]any{
			`{"message": "m", "title": "T"}`: "T\nm",
			`{"message": "", "title": "T"}`:  "T",
			`{"message": "m"}`:               "m",
			`{"message": "m", "title": ""}`:  "m",
			`{"message": "m", "title": 5}`:   "m",
			`{"message": 7, "title": "T"}`:   7.0,
			// The template wrote the content itself.
			`{"` + s.text + `": "own", "message": "m", "title": "T"}`: "own",
		} {
			body, err := s.send(t, tmpl, notify.Message{})
			if err != nil {
				t.Errorf("%s %s: %v", s.provider, tmpl, err)
				continue
			}
			if got := field(t, body, s.text); !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s: got %#v, want %#v", s.provider, tmpl, got, want)
			}
		}

		if s.blocks != "" {
			tmpl := `{"` + s.blocks + `": [], "message": "m", "title": "T"}`
			body, err := s.send(t, tmpl, notify.Message{})
			if err != nil {
				t.Errorf("%s %s: %v", s.provider, tmpl, err)
			} else if got := field(t, body, s.text); got != nil {
				t.Errorf("%s %s: got %#v, want no %q", s.provider, tmpl, got, s.text)
			}
		}

		body, err := s.send(t, `{"title": "T"}`, notify.Message{})
		if err == nil || !strings.Contains(err.Error(), "requires") || body != nil {
			t.Errorf("%s without a message: got %v", s.provider, err)
		}
	}
}

// Markup and entity offsets would be broken by a title, so Telegram payloads
// that use them are left alone.
func TestTelegramFormattedMessagesKeepTheirText(t *testing.T) {
	for _, s := range titledServices {
		for _, key := range []string{`"parse_mode": "HTML"`, `"entities": []`} {
			want := "T\nm"
			if s.provider == "telegram" {
				want = "m"
			}
			body, err := s.send(t, `{`+key+`, "message": "m", "title": "T"}`, notify.Message{})
			if err != nil {
				t.Errorf("%s %s: %v", s.provider, key, err)
				continue
			}
			if got := field(t, body, s.text); got != want {
				t.Errorf("%s %s: got %#v, want %q", s.provider, key, got, want)
			}
		}
	}
}

func TestTitleNeverReplacesTheBody(t *testing.T) {
	for _, s := range titledServices {
		if s.limit == 0 {
			continue
		}
		for _, n := range []int{s.limit - 1, s.limit, s.limit + 1} {
			body, err := s.send(t, "", notify.Message{Title: strings.Repeat("h", n), Body: "the body"})
			if err != nil {
				t.Errorf("%s title of %d: %v", s.provider, n, err)
				continue
			}
			if got, _ := field(t, body, s.text).(string); got != "the body" {
				t.Errorf("%s title of %d: got %d bytes, want the body alone", s.provider, n, len(got))
			}
		}
	}
}

func TestTitleLengthLimits(t *testing.T) {
	const title = "T\n" // two units
	for _, s := range titledServices {
		limit := s.limit
		if limit == 0 {
			// Slack shortens long text itself, so nothing is cut here.
			limit = 40000
		}
		a := func(n int) string { return strings.Repeat("a", n) }
		tests := map[string]struct{ body, want string }{
			"both within the limit": {a(limit - 2), title + a(limit-2)},
			"only the body within":  {a(limit), title + a(limit-2)},
			"a surrogate pair":      {a(limit-3) + "😀", title + a(limit-3)},
			"counted in UTF-16":     {strings.Repeat("😀", limit/2), title + strings.Repeat("😀", limit/2-1)},
			"body over the limit":   {a(limit + 1), a(limit + 1)},
			"over in units only":    {strings.Repeat("😀", limit/2+1), strings.Repeat("😀", limit/2+1)},
		}
		for name, tt := range tests {
			want := tt.want
			if s.limit == 0 {
				want = title + tt.body
			}
			body, err := s.send(t, "", notify.Message{Title: "T", Body: tt.body})
			if err != nil {
				t.Errorf("%s %s: %v", s.provider, name, err)
				continue
			}
			if got, _ := field(t, body, s.text).(string); got != want {
				t.Errorf("%s %s: got %d bytes, want %d", s.provider, name, len(got), len(want))
			}
		}
	}
}
