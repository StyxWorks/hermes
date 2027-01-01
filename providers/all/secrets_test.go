package all

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webpush"
	"github.com/styxworks/hermes/transport"
)

// secretCase is one provider configuration with a marker in every secret. The
// table is written by hand, so that it does not follow the code it checks.
type secretCase struct {
	name     string // for the failure message
	provider string
	config   map[string]any
	secrets  []string         // the keys of config that are secret
	parts    []string         // the parts of those values that must not be shown alone
	invalid  map[string][]any // unusable values of a secret key, each holding invalidMarker
}

const invalidMarker = "Mk1"

func secretCases(t *testing.T) []secretCase {
	t.Helper()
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

	badURLs := []any{"://Mk1invalid", "https://example.test/%zzMk1invalid", "https://user:Mk1invalid@example.test/x"}
	badKeys := []any{"Mk1\ninvalid", "Mk1 %zz#invalid"}

	return []secretCase{
		{
			name: "apprise urls", provider: "apprise",
			config: map[string]any{
				"base_url":        "https://apprise.example.test",
				"urls":            []string{"discord://Zq7x/FAKEdiscordToken?to=Wm4v&Jk2p", " mailto://Hb5n:p%407q@mail.example.test "},
				"basic_auth_user": "u", "basic_auth_password": "Pw9z",
			},
			secrets: []string{"urls", "basic_auth_password"},
			parts:   []string{"Zq7x", "FAKEdiscordToken", "Wm4v", "Jk2p", "Hb5n", "p%407q", "p@7q"},
			invalid: map[string][]any{"urls": {[]string{"://%zz Mk1invalid"}}, "basic_auth_password": badKeys},
		},
		{
			name: "apprise config key", provider: "apprise",
			config:  map[string]any{"base_url": "https://apprise.example.test", "config_key": "Kc8r"},
			secrets: []string{"config_key"},
			invalid: map[string][]any{"config_key": {"Mk1/invalid"}},
		},
		{
			name: "discord", provider: "discord",
			config:  map[string]any{"webhook_url": "https://discord.com/api/webhooks/000000/Zq7x"},
			secrets: []string{"webhook_url"},
			parts:   []string{"Zq7x"},
			invalid: map[string][]any{"webhook_url": badURLs},
		},
		{
			name: "discord other path", provider: "discord",
			config:  map[string]any{"webhook_url": "https://discord.com/api/other/Zq7x?k=Wm4v"},
			secrets: []string{"webhook_url"},
			parts:   []string{"Zq7x", "Wm4v"},
		},
		{
			name: "gotify", provider: "gotify",
			config:  map[string]any{"base_url": "https://gotify.example.test", "token": "Gt6y"},
			secrets: []string{"token"},
			invalid: map[string][]any{"token": badKeys},
		},
		{
			name: "matrix", provider: "matrix",
			config: map[string]any{
				"base_url": "https://matrix.example.org", "room_id": "!not-a-real-room:example.org",
				"access_token": "Mx3k",
			},
			secrets: []string{"access_token"},
			invalid: map[string][]any{"access_token": badKeys},
		},
		{
			name: "notifiarr", provider: "notifiarr",
			config:  map[string]any{"api_key": "FAKE-notifiarr-key-Qp9z", "channel_id": "123"},
			secrets: []string{"api_key"},
			invalid: map[string][]any{"api_key": {"Mk1invalid/../x"}},
		},
		{
			name: "ntfy", provider: "ntfy",
			config:  map[string]any{"url": "https://ntfy.example.test/Sb2m/Zq7x?k=Wm4v", "token": "Nt4u"},
			secrets: []string{"url", "token"},
			parts:   []string{"Sb2m", "Zq7x", "Wm4v"},
			invalid: map[string][]any{
				"url":   append([]any{"https://ntfy.example.test/Mk1.invalid"}, badURLs...),
				"token": badKeys,
			},
		},
		{
			name: "pinglet", provider: "pinglet",
			config:  map[string]any{"namespace": "acme", "topic": "alerts", "api_key": "Pk7d"},
			secrets: []string{"api_key"},
			invalid: map[string][]any{"api_key": badKeys},
		},
		{
			name: "pushover", provider: "pushover",
			config:  map[string]any{"user_key": "Uk5s", "api_token": "At8f"},
			secrets: []string{"user_key", "api_token"},
			invalid: map[string][]any{"user_key": badKeys, "api_token": badKeys},
		},
		{
			name: "slack", provider: "slack",
			config:  map[string]any{"webhook_url": "https://hooks.slack.com/services/T00/B00/Zq7x"},
			secrets: []string{"webhook_url"},
			parts:   []string{"Zq7x"},
			invalid: map[string][]any{"webhook_url": badURLs},
		},
		{
			name: "telegram", provider: "telegram",
			config:  map[string]any{"bot_token": "1234:Zq7x", "chat_id": "42"},
			secrets: []string{"bot_token"},
			parts:   []string{"Zq7x"},
			invalid: map[string][]any{"bot_token": badKeys},
		},
		{
			name: "trigv", provider: "trigv",
			// '9' is outside crand.Text's alphabet, so the random
			// idempotency key cannot contain this one.
			config:  map[string]any{"channel": "general", "api_key": "Tv9q"},
			secrets: []string{"api_key"},
			invalid: map[string][]any{"api_key": badKeys},
		},
		{
			name: "twilio", provider: "twilio",
			config: map[string]any{
				"account_sid": "AC00000000000000000000000000000001", "auth_token": "Tw7p",
				"from": "+15550100100", "to": "+15550100199",
			},
			secrets: []string{"auth_token"},
			invalid: map[string][]any{"auth_token": badKeys},
		},
		{
			name: "twilio api key", provider: "twilio",
			config: map[string]any{
				"account_sid": "AC00000000000000000000000000000001",
				"api_key_sid": "SK" + strings.Repeat("0", 31) + "2", "auth_token": "Tk9q",
				"messaging_service_sid": "MG00000000000000000000000000000003", "to": "+15550100199",
			},
			secrets: []string{"auth_token"},
			invalid: map[string][]any{"auth_token": badKeys},
		},
		{
			name: "webhook", provider: "webhook",
			config: map[string]any{
				"url":     "https://hook.example.test/api/Zq7x/Sb2m%40n?sig=Wm4v%40r&Jk2p",
				"headers": "Authorization: Bearer Hd3q\nX-Api-Key: Xk8w\nCookie: s=Ck5v",
			},
			secrets: []string{"url", "headers"},
			parts: []string{
				"Zq7x", "Sb2m%40n", "Sb2m@n", "Wm4v%40r", "Wm4v@r", "Jk2p",
				"Hd3q", "Xk8w", "Ck5v",
			},
			invalid: map[string][]any{
				"url":     badURLs,
				"headers": {"Mk1invalid", "Host: Mk1invalid", "Mk1 invalid: x", "X-A: Mk1\x01invalid"},
			},
		},
		{
			name: "webhook form", provider: "webhook",
			config: map[string]any{
				"body_format": "form",
				"url":         "https://hook.example.test/api/Zq7x/Sb2m%40n?sig=Wm4v%40r&Jk2p",
				"headers":     "Authorization: Bearer Hd3q\nX-Api-Key: Xk8w\nCookie: s=Ck5v",
			},
			secrets: []string{"url", "headers"},
			parts: []string{
				"Zq7x", "Sb2m%40n", "Sb2m@n", "Wm4v%40r", "Wm4v@r", "Jk2p",
				"Hd3q", "Xk8w", "Ck5v",
			},
			invalid: map[string][]any{
				"url":     badURLs,
				"headers": {"Mk1invalid", "Host: Mk1invalid", "Mk1 invalid: x", "X-A: Mk1\x01invalid"},
			},
		},
		{
			name: "webpush", provider: "webpush",
			config: map[string]any{
				"vapid_public_key": vapidPublic, "vapid_private_key": vapidPrivate,
				"vapid_subject": "mailto:ops@example.com",
				"endpoint":      "https://push.example.test/wpush/v2/Zq7x",
				"p256dh":        base64.RawURLEncoding.EncodeToString(subscriber.PublicKey().Bytes()),
				"auth":          base64.RawURLEncoding.EncodeToString(auth),
			},
			secrets: []string{"vapid_private_key", "endpoint", "auth"},
			parts:   []string{"Zq7x"},
			invalid: map[string][]any{
				"vapid_private_key": {"Mk1!invalid"},
				"endpoint":          badURLs,
				"auth":              {"Mk1!invalid"},
			},
		},
		{
			name: "zulip", provider: "zulip",
			config: map[string]any{
				"base_url": "https://zulip.example.test", "bot_email": "alerts-bot@zulip.example.test",
				"api_key": "Zk7p", "channel": "alerts",
			},
			secrets: []string{"api_key"},
			invalid: map[string][]any{"api_key": badKeys},
		},
	}
}

// values returns every secret value of c, trimmed, and every secret part.
func (c secretCase) values(t *testing.T) []string {
	t.Helper()
	var values []string
	for _, key := range c.secrets {
		switch v := c.config[key].(type) {
		case string:
			values = append(values, strings.TrimSpace(v))
		case []string:
			for _, item := range v {
				values = append(values, strings.TrimSpace(item))
			}
		default:
			t.Fatalf("%s: secret %q is not set", c.name, key)
		}
	}
	return append(values, c.parts...)
}

// sendOnce builds c's provider, with override applied, and sends one message
// through a wrapper that answers with rt. It never retries.
func (c secretCase) sendOnce(t *testing.T, override map[string]any, rt roundTripFunc, opts ...transport.Option) error {
	t.Helper()
	opts = append([]transport.Option{
		transport.WithURLValidator(func(raw string, _ bool) (string, error) { return raw, nil }),
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
	}, opts...)
	config := maps.Clone(c.config)
	maps.Copy(config, override)
	config["transport"] = transport.NewWrapper(opts...)
	sender, err := notify.New(c.provider, config)
	if err != nil {
		return err
	}
	return sender.Send(context.Background(), notify.Message{Title: "t", Body: "b"})
}

// reply answers 400 with the error message that of makes from the request.
func reply(of func(*http.Request, string) string) roundTripFunc {
	return func(r *http.Request) (*http.Response, error) {
		var body []byte
		if r.Body != nil {
			var err error
			if body, err = io.ReadAll(r.Body); err != nil {
				return nil, err
			}
		}
		response, err := json.Marshal(map[string]string{"message": of(r, string(body))})
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader(string(response))),
			Header:     make(http.Header),
		}, nil
	}
}

func replyText(message string) roundTripFunc {
	return reply(func(*http.Request, string) string { return message })
}

// requestEchoes are what a server might quote of the request.
var requestEchoes = map[string]func(*http.Request, string) string{
	"url":     func(r *http.Request, _ string) string { return r.URL.String() },
	"headers": func(r *http.Request, _ string) string { return fmt.Sprint(r.Header) },
	"body":    func(_ *http.Request, body string) string { return body },
	"all": func(r *http.Request, body string) string {
		return fmt.Sprint(r.Method, " ", r.URL, " ", r.Header, " ", body)
	},
}

var escapes = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

// assertNoLeak fails if err quotes one of values, as written or percent-encoded.
func assertNoLeak(t *testing.T, name string, err error, values []string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: expected an error", name)
		return
	}
	text := strings.ToLower(err.Error())
	decoded := escapes.ReplaceAllStringFunc(text, func(escape string) string {
		var b byte
		_, _ = fmt.Sscanf(escape[1:], "%02x", &b)
		return string([]byte{b})
	})
	for _, v := range values {
		v = strings.ToLower(v)
		if strings.Contains(text, v) || strings.Contains(decoded, v) {
			t.Errorf("%s: error quotes %q: %v", name, v, err)
		}
	}
}

func percentEncodeAll(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func TestSecretCasesCoverEveryProvider(t *testing.T) {
	// email has no secret of its own: the host's Mailer holds the credentials.
	covered := []string{"email"}
	for _, c := range secretCases(t) {
		covered = append(covered, c.provider)
	}
	slices.Sort(covered)
	covered = slices.Compact(covered)
	registered := notify.RegisteredTypes()
	slices.Sort(registered)
	if !slices.Equal(covered, registered) {
		t.Errorf("secret cases cover %v, registered are %v", covered, registered)
	}
}

func TestEchoedRequestsDoNotShowSecrets(t *testing.T) {
	for _, c := range secretCases(t) {
		values := c.values(t)
		for what, echo := range requestEchoes {
			assertNoLeak(t, c.name+" "+what, c.sendOnce(t, nil, reply(echo)), values)
		}
	}
}

func TestEchoedSecretValuesWithholdTheExcerpt(t *testing.T) {
	const statusOnly = ": provider returned status 400"
	for _, c := range secretCases(t) {
		for _, v := range c.values(t) {
			for form, message := range map[string]string{
				"plain":            v,
				"key=value":        "bad key=" + v,
				"percent-encoded":  "bad " + percentEncodeAll(v),
				"split by the cut": strings.Repeat("x", 95) + " " + v,
			} {
				err := c.sendOnce(t, nil, replyText(message))
				if err == nil || !strings.HasSuffix(err.Error(), statusOnly) {
					t.Errorf("%s: %q %s: got %v", c.name, v, form, err)
				}
			}
		}
	}
}

func TestUnrelatedExcerptsAreShown(t *testing.T) {
	for _, c := range secretCases(t) {
		for _, message := range []string{"invalid_payload", "no_service", "chat not found", "invalid api version"} {
			err := c.sendOnce(t, nil, replyText(message))
			want := ": provider returned status 400: " + message
			if err == nil || !strings.HasSuffix(err.Error(), want) {
				t.Errorf("%s: got %v, want suffix %q", c.name, err, want)
			}
		}
	}
}

func TestTransportAndValidatorErrorsDoNotShowSecrets(t *testing.T) {
	broken := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		return nil, fmt.Errorf("dial %s %v %s", r.URL, r.Header, body)
	})
	refusing := transport.WithURLValidator(func(raw string, _ bool) (string, error) {
		return "", errors.New("refused " + raw)
	})
	for _, c := range secretCases(t) {
		values := c.values(t)
		assertNoLeak(t, c.name+" transport", c.sendOnce(t, nil, broken), values)
		assertNoLeak(t, c.name+" validator", c.sendOnce(t, nil, broken, refusing), values)
	}
}

func TestTemplateErrorsDoNotShowSecrets(t *testing.T) {
	for _, c := range secretCases(t) {
		for what, tmpl := range map[string]string{"parse": "{{.Unclosed", "execute": "{{.Title.Missing}}"} {
			override := map[string]any{"template": "custom", "custom_template": tmpl}
			err := c.sendOnce(t, override, replyText("unused"))
			assertNoLeak(t, c.name+" "+what, err, c.values(t))
			if err != nil && !strings.Contains(err.Error(), "template") {
				t.Errorf("%s %s: not a template error: %v", c.name, what, err)
			}
		}
	}
}

func TestUnusableSecretsAreNotShown(t *testing.T) {
	for _, c := range secretCases(t) {
		for key, values := range c.invalid {
			for i, v := range values {
				for what, echo := range requestEchoes {
					err := c.sendOnce(t, map[string]any{key: v}, reply(echo))
					name := fmt.Sprintf("%s %s[%d] %s", c.name, key, i, what)
					assertNoLeak(t, name, err, []string{invalidMarker})
				}
			}
		}
	}
}

func TestErrorsDoNotQuoteSettings(t *testing.T) {
	cases := map[string]secretCase{}
	for _, c := range secretCases(t) {
		cases[c.name] = c
	}
	for _, tt := range []struct {
		name, key, want string
	}{
		{"apprise config key", "notify_type", "apprise type is not supported"},
		{"apprise config key", "format", "apprise format is not supported"},
		{"pinglet", "priority", "pinglet priority is not supported"},
		{"pinglet", "level", "pinglet level is not supported"},
		{"trigv", "level", "trigv level is not supported"},
		{"trigv", "delivery_urgency", "trigv delivery_urgency is not supported"},
		{"webpush", "urgency", "webpush: invalid urgency"},
		{"webpush", "topic", "webpush: invalid topic: must be 1-32 URL-safe base64 characters"},
	} {
		c, ok := cases[tt.name]
		if !ok {
			t.Fatalf("no case %q", tt.name)
		}
		err := c.sendOnce(t, map[string]any{tt.key: "Mk1 value"}, replyText("unused"))
		if err == nil || err.Error() != tt.want {
			t.Errorf("%s %s: got %v, want %q", tt.name, tt.key, err, tt.want)
		}
	}
}
