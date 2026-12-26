package trigv

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

const testKey = "trgv_fake0000_0123456789abcdef0123456789abcdef"

// recorder is a fake round tripper that records every request body.
type recorder struct {
	requests []*http.Request
	bodies   [][]byte
	statuses []int // consumed in order; the last one repeats
	respBody string
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	r.requests = append(r.requests, req)
	r.bodies = append(r.bodies, body)
	status := http.StatusAccepted
	if len(r.statuses) > 0 {
		status = r.statuses[min(len(r.requests), len(r.statuses))-1]
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(r.respBody)),
		Header:     make(http.Header),
	}, nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("connection reset for " + testKey)
}

func passthroughValidator(rawURL string, _ bool) (string, error) { return rawURL, nil }

func newTestWrapper(rt http.RoundTripper, attempts int) *transport.Wrapper {
	return transport.NewWrapper(
		transport.WithURLValidator(passthroughValidator),
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		transport.WithRetryPolicy(transport.RetryPolicy{
			MaxAttempts: attempts,
			BaseDelay:   time.Millisecond,
			MaxDelay:    time.Millisecond,
		}),
	)
}

func validCfg() Config {
	return Config{APIKey: testKey, Channel: "general"}
}

func customCfg(tmpl string) Config {
	cfg := validCfg()
	cfg.Template = "custom"
	cfg.CustomTemplate = tmpl
	return cfg
}

func send(cfg Config, msg notify.Message) (*recorder, error) {
	rt := &recorder{}
	err := New(cfg, newTestWrapper(rt, 1)).Send(context.Background(), msg)
	return rt, err
}

// requireRequests stops the test unless exactly n requests were recorded.
func requireRequests(t *testing.T, rt *recorder, n int) {
	t.Helper()
	if len(rt.requests) != n {
		t.Fatalf("requests = %d, want %d", len(rt.requests), n)
	}
}

func decode(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", body, err)
	}
	return got
}

// sendPayload sends once, requires success and returns the payload without its
// random idempotency key and, for brevity in the tables, without the channel.
func sendPayload(t *testing.T, cfg Config, msg notify.Message) map[string]any {
	t.Helper()
	rt, err := send(cfg, msg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	requireRequests(t, rt, 1)
	got := decode(t, rt.bodies[0])
	if key, _ := got["idempotency_key"].(string); key == "" {
		t.Errorf("missing idempotency_key in %s", rt.bodies[0])
	}
	if got["channel"] != "general" {
		t.Errorf("channel = %v", got["channel"])
	}
	delete(got, "idempotency_key")
	delete(got, "channel")
	return got
}

func assertRejected(t *testing.T, cfg Config, msg notify.Message, want string) {
	t.Helper()
	rt, err := send(cfg, msg)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want error containing %q, got %v", want, err)
	}
	if len(rt.requests) != 0 {
		t.Errorf("requests = %d, want 0", len(rt.requests))
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("error leaks the key: %v", err)
	}
}

func TestSendRejectsInvalidSettings(t *testing.T) {
	const (
		noChannel = "trigv channel is not configured"
		noKey     = "trigv API key is not configured"
		longChan  = "trigv channel must be at most 120 characters"
		badLevel  = "trigv level is not supported"
		badUrg    = "trigv delivery_urgency is not supported"
	)
	tests := []struct {
		name string
		mut  func(*Config)
		key  string
		want string
	}{
		{"no channel", func(c *Config) { c.Channel = "" }, "channel", noChannel},
		{"blank channel", func(c *Config) { c.Channel = " \t " }, "channel", noChannel},
		{"no key", func(c *Config) { c.APIKey = "" }, "api_key", noKey},
		{"blank key", func(c *Config) { c.APIKey = "  " }, "api_key", noKey},
		{"channel before key", func(c *Config) { c.Channel, c.APIKey = "", "" }, "channel", noChannel},
		{"key before length", func(c *Config) { c.Channel, c.APIKey = strings.Repeat("a", 121), "" }, "api_key", noKey},
		{"long channel", func(c *Config) { c.Channel = strings.Repeat("\u00e9", 121) }, "channel", longChan},
		{"bad level", func(c *Config) { c.Level = "fatal" }, "level", badLevel},
		{"bad urgency", func(c *Config) { c.DeliveryUrgency = "urgent" }, "delivery_urgency", badUrg},
		{"level before urgency", func(c *Config) { c.Level, c.DeliveryUrgency = "x", "y" }, "level", badLevel},
		{"base url scheme", func(c *Config) { c.BaseURL = "ftp://trigv.example.test" }, "base_url", "trigv base URL must use http or https"},
		{"base url no host", func(c *Config) { c.BaseURL = "https://" }, "base_url", "trigv base URL must use http or https"},
		{"base url unparseable", func(c *Config) { c.BaseURL = "://bad" }, "base_url", "trigv dispatch URL validation failed"},
		{"base url userinfo", func(c *Config) { c.BaseURL = "https://zed:hunter2@trigv.example.test" }, "base_url", "must not contain userinfo"},
		{"base url query", func(c *Config) { c.BaseURL = "https://trigv.example.test?x=1" }, "base_url", "must not contain userinfo"},
		{"base url empty query", func(c *Config) { c.BaseURL = "https://trigv.example.test?" }, "base_url", "must not contain userinfo"},
		{"base url fragment", func(c *Config) { c.BaseURL = "https://trigv.example.test/#f" }, "base_url", "must not contain userinfo"},
		{"base url empty fragment", func(c *Config) { c.BaseURL = "https://trigv.example.test/#" }, "base_url", "must not contain userinfo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCfg()
			tt.mut(&cfg)
			rt, err := send(cfg, notify.Message{Body: "x"})
			var setting *notify.SettingError
			if !errors.As(err, &setting) {
				t.Fatalf("want a *notify.SettingError, got %v", err)
			}
			if setting.Provider != "trigv" || setting.Key != tt.key {
				t.Errorf("provider %q key %q, want trigv %q", setting.Provider, setting.Key, tt.key)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("want %q, got %v", tt.want, err)
			}
			if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), testKey) {
				t.Errorf("error leaks a value: %v", err)
			}
			if len(rt.requests) != 0 {
				t.Error("no request expected")
			}
		})
	}
}

func TestChannelOf120CharactersAccepted(t *testing.T) {
	cfg := validCfg()
	cfg.Channel = " " + strings.Repeat("\u00e9", 120) + " "
	rt, err := send(cfg, notify.Message{Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	requireRequests(t, rt, 1)
	if got := decode(t, rt.bodies[0])["channel"]; got != strings.Repeat("\u00e9", 120) {
		t.Errorf("channel = %v", got)
	}
}

func TestRequestShape(t *testing.T) {
	cfg := Config{APIKey: "  " + testKey + " ", Channel: "  Ops-Alerts "}
	rt, err := send(cfg, notify.Message{Title: "T", Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	requireRequests(t, rt, 1)
	r := rt.requests[0]
	if r.Method != http.MethodPost {
		t.Errorf("method %s", r.Method)
	}
	if got := r.URL.String(); got != "https://api.trigv.com/v1/events" {
		t.Errorf("url %s", got)
	}
	for name, want := range map[string]string{
		"Content-Type":  "application/json",
		"Accept":        "application/json",
		"User-Agent":    "notify-transport/1.0",
		"Authorization": "Bearer " + testKey,
	} {
		if got := r.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if got := decode(t, rt.bodies[0])["channel"]; got != "Ops-Alerts" {
		t.Errorf("channel = %v", got)
	}
}

func TestBaseURL(t *testing.T) {
	for base, want := range map[string]string{
		"":                                 "https://api.trigv.com/v1/events",
		"   ":                              "https://api.trigv.com/v1/events",
		"https://trigv.example.test":       "https://trigv.example.test/v1/events",
		" https://trigv.example.test/// ":  "https://trigv.example.test/v1/events",
		"https://example.test:8443/trigv/": "https://example.test:8443/trigv/v1/events",
		"http://trigv.example.test":        "http://trigv.example.test/v1/events",
	} {
		cfg := validCfg()
		cfg.BaseURL = base
		rt, err := send(cfg, notify.Message{Body: "x"})
		if err != nil {
			t.Errorf("%q: %v", base, err)
			continue
		}
		requireRequests(t, rt, 1)
		if got := rt.requests[0].URL.String(); got != want {
			t.Errorf("%q -> %s, want %s", base, got, want)
		}
	}
}

func TestBuiltInTemplates(t *testing.T) {
	long := strings.Repeat("e", 121)
	full := notify.Message{
		Title: "T", Body: "B \"quoted\"\n", EventType: "deploy",
		Data: map[string]any{"k": "v"}, Timestamp: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	tests := []struct {
		name, template, custom string
		msg                    notify.Message
		want                   map[string]any
	}{
		{"default", "", "", full, map[string]any{"title": "T", "description": full.Body}},
		{"minimal", "minimal", "", full, map[string]any{"title": "T", "description": full.Body}},
		{"minimal ignores custom", "minimal", `{"message":"no"}`, full, map[string]any{"title": "T", "description": full.Body}},
		{"custom empty", "custom", "", full, map[string]any{"title": "T", "description": full.Body}},
		{"detailed", "detailed", "", full, map[string]any{"title": "T", "description": full.Body, "event_type": "deploy"}},
		{"detailed no event type", "detailed", "", notify.Message{Title: "T", Body: "B"}, map[string]any{"title": "T", "description": "B"}},
		{"detailed long event type", "detailed", "", notify.Message{Title: "T", Body: "B", EventType: long},
			map[string]any{"title": "T", "description": "B", "event_type": long}},
		{"minimal long event type", "minimal", "", notify.Message{Title: "T", Body: "B", EventType: long},
			map[string]any{"title": "T", "description": "B"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCfg()
			cfg.Template, cfg.CustomTemplate = tt.template, tt.custom
			if got := sendPayload(t, cfg, tt.msg); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("payload %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTitle(t *testing.T) {
	runes255 := strings.Repeat("\u4e2d", 255)
	runes256 := strings.Repeat("\u4e2d", 256)
	a254 := strings.Repeat("a", 254)
	tests := []struct {
		name, title, body, wantTitle string
	}{
		{"caller's unchanged", "  Caller title  ", "B", "  Caller title  "},
		{"caller's of 256", strings.Repeat("t", 256), "B", strings.Repeat("t", 256)},
		{"caller's multi-line", "a\nb", "B", "a\nb"},
		{"one line", "", "hello", "hello"},
		{"trimmed", "", "  hello  ", "hello"},
		{"several lines", "", "first \nsecond\nthird", "first"},
		{"leading blank lines", "", "\n \n\t first\nsecond", "first"},
		{"CRLF", "", "first\r\nsecond", "first"},
		{"CR", "", "first\rsecond", "first"},
		{"blank title replaced", " \t\n ", "hello", "hello"},
		{"255 runes", "", runes255, runes255},
		{"256 runes", "", runes256, runes255},
		{"cut ends in a space", "", a254 + " bcd", a254},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sendPayload(t, validCfg(), notify.Message{Title: tt.title, Body: tt.body})
			if got["title"] != tt.wantTitle {
				t.Errorf("title %q, want %q", got["title"], tt.wantTitle)
			}
			if got["description"] != tt.body {
				t.Errorf("description %q, want %q", got["description"], tt.body)
			}
		})
	}
}

func TestTemplateWithoutTitleIgnoresMessageTitle(t *testing.T) {
	got := sendPayload(t, customCfg(`{"message": "redacted\nmore"}`), notify.Message{Title: "caller", Body: "secret body"})
	want := map[string]any{"title": "redacted", "description": "redacted\nmore"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("payload %v, want %v", got, want)
	}
}

func TestLongDescriptionSentWhole(t *testing.T) {
	body := strings.Repeat("d", 1001)
	if got := sendPayload(t, validCfg(), notify.Message{Title: "T", Body: body}); got["description"] != body {
		t.Errorf("description was altered: %d bytes", len(got["description"].(string)))
	}
}

func TestRequiredContent(t *testing.T) {
	got := sendPayload(t, validCfg(), notify.Message{Title: "only title"})
	if want := (map[string]any{"title": "only title"}); !reflect.DeepEqual(got, want) {
		t.Errorf("title only: %v", got)
	}
	got = sendPayload(t, validCfg(), notify.Message{Body: "only body"})
	if want := (map[string]any{"title": "only body", "description": "only body"}); !reflect.DeepEqual(got, want) {
		t.Errorf("body only: %v", got)
	}

	const want = "trigv payload must include a 'title' or a 'message'"
	for _, msg := range []notify.Message{{}, {Title: "  ", Body: " \r\n\t "}} {
		assertRejected(t, validCfg(), msg, want)
		_, err := send(validCfg(), msg)
		var setting *notify.SettingError
		if errors.As(err, &setting) {
			t.Errorf("must not be a SettingError: %v", err)
		}
	}
}

func TestCustomTemplate(t *testing.T) {
	tests := []struct {
		name, tmpl string
		want       map[string]any
	}{
		{"message renamed", `{"title":"T","message":" text "}`, map[string]any{"title": "T", "description": " text "}},
		{"description kept", `{"title":"T","description":"D"}`, map[string]any{"title": "T", "description": "D"}},
		{"caller's title on request", `{"title":{{toJSON .Title}},"message":"m"}`, map[string]any{"title": "caller", "description": "m"}},
		{"null is unset", `{"title":null,"message":null,"description":"D","level":null,"delivery_urgency":null}`,
			map[string]any{"title": "D", "description": "D"}},
		{"empty is unset", `{"title":"","message":"m","description":"","level":"","delivery_urgency":""}`,
			map[string]any{"title": "m", "description": "m"}},
		{"missing data key is unset", `{"title":{{toJSON .Data.x}},"message":"m","level":{{toJSON .Data.x}}}`,
			map[string]any{"title": "m", "description": "m"}},
		{"url and image_url pass", `{"title":"T","url":"https://example.test/a","image_url":"https://example.test/i.png","event_type":"x"}`,
			map[string]any{"title": "T", "url": "https://example.test/a", "image_url": "https://example.test/i.png", "event_type": "x"}},
		{"channel overwritten", `{"title":"T","channel":"elsewhere"}`, map[string]any{"title": "T"}},
		{"body null ignored", `{"title":"T","body":null}`, map[string]any{"title": "T"}},
		{"body empty ignored", `{"title":"T","body":""}`, map[string]any{"title": "T"}},
		{"body beside message", `{"title":"T","message":"m","body":"b"}`, map[string]any{"title": "T", "description": "m", "body": "b"}},
		{"body beside description", `{"title":"T","description":"d","body":"b"}`, map[string]any{"title": "T", "description": "d", "body": "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// sendPayload checks that the channel is the configured one.
			got := sendPayload(t, customCfg(tt.tmpl), notify.Message{Title: "caller", Body: "B"})
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("payload %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCustomTemplateRejections(t *testing.T) {
	const bodyErr = `trigv payload uses "body", which Trigv ignores; use "message" or "description"`
	tests := []struct {
		name, tmpl, want string
	}{
		{"both", `{"message":"a","description":"b"}`, `trigv payload must not set both "message" and "description"`},
		{"body alone", `{"body":"b"}`, bodyErr},
		{"body with title", `{"title":"T","body":"b"}`, bodyErr},
		{"body not a string", `{"title":"T","body":1}`, bodyErr},
		{"title number", `{"title":1,"message":"m"}`, `trigv payload "title" must be a string`},
		{"message object", `{"title":"T","message":{}}`, `trigv payload "message" must be a string`},
		{"message number beside description", `{"message":5,"description":"d"}`, `trigv payload "message" must be a string`},
		{"description bool", `{"title":"T","description":false}`, `trigv payload "description" must be a string`},
		{"level case", `{"title":"T","level":"INFO"}`, `trigv payload "level" is not a supported value`},
		{"level number", `{"title":"T","level":1}`, `trigv payload "level" is not a supported value`},
		{"urgency value", `{"title":"T","delivery_urgency":"urgent"}`, `trigv payload "delivery_urgency" is not a supported value`},
		{"urgency bool", `{"title":"T","delivery_urgency":true}`, `trigv payload "delivery_urgency" is not a supported value`},
		{"null output", `null`, "trigv payload must be a JSON object"},
		{"array output", `[]`, "invalid JSON payload"},
		{"not json", `not json`, "invalid JSON payload"},
		{"bad template", `{{.Unclosed`, "failed to parse template"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertRejected(t, customCfg(tt.tmpl), notify.Message{Title: "caller", Body: "B"}, tt.want)
		})
	}
}

func TestLevelAndUrgencyDefaults(t *testing.T) {
	cfg := validCfg()
	cfg.Level, cfg.DeliveryUrgency = " WARNING ", "Time_Sensitive"
	got := sendPayload(t, cfg, notify.Message{Title: "T"})
	if got["level"] != "warning" || got["delivery_urgency"] != "time_sensitive" {
		t.Errorf("config values not applied: %v", got)
	}

	for _, v := range []string{"info", "success", "warning", "error"} {
		cfg.Level = v
		if got := sendPayload(t, cfg, notify.Message{Title: "T"}); got["level"] != v {
			t.Errorf("level %q: %v", v, got)
		}
	}
	cfg.DeliveryUrgency = "STANDARD"
	if got := sendPayload(t, cfg, notify.Message{Title: "T"}); got["delivery_urgency"] != "standard" {
		t.Errorf("urgency: %v", got)
	}

	cfg = customCfg(`{"title":"T","level":"success","delivery_urgency":"standard"}`)
	cfg.Level, cfg.DeliveryUrgency = "error", "time_sensitive"
	got = sendPayload(t, cfg, notify.Message{})
	if got["level"] != "success" || got["delivery_urgency"] != "standard" {
		t.Errorf("template values must win: %v", got)
	}

	cfg = customCfg(`{"title":"T","level":null,"delivery_urgency":""}`)
	cfg.Level, cfg.DeliveryUrgency = "error", "time_sensitive"
	got = sendPayload(t, cfg, notify.Message{})
	if got["level"] != "error" || got["delivery_urgency"] != "time_sensitive" {
		t.Errorf("unset template values must fall back: %v", got)
	}

	got = sendPayload(t, validCfg(), notify.Message{Title: "T"})
	for _, key := range []string{"level", "delivery_urgency"} {
		if _, ok := got[key]; ok {
			t.Errorf("%s must be omitted: %v", key, got)
		}
	}
}

func idempotencyKey(t *testing.T, body []byte) string {
	t.Helper()
	key, ok := decode(t, body)["idempotency_key"].(string)
	if !ok || key == "" || len(key) > 190 {
		t.Fatalf("idempotency_key must be a string of 1-190 characters: %s", body)
	}
	return key
}

func TestIdempotencyKeyReusedAcrossRetries(t *testing.T) {
	rt := &recorder{statuses: []int{503, 503, 202}}
	c := New(validCfg(), newTestWrapper(rt, 3))
	if err := c.Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatal(err)
	}
	requireRequests(t, rt, 3)
	first := idempotencyKey(t, rt.bodies[0])
	for _, body := range rt.bodies[1:] {
		if key := idempotencyKey(t, body); key != first {
			t.Errorf("retry key %q, want %q", key, first)
		}
	}
	if err := c.Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatal(err)
	}
	requireRequests(t, rt, 4)
	if idempotencyKey(t, rt.bodies[3]) == first {
		t.Error("a second Send must use a new key")
	}
}

func TestTemplateIdempotencyKeyOverwritten(t *testing.T) {
	for _, value := range []string{`"constant"`, `42`, `null`, `""`} {
		cfg := customCfg(`{"title":"T","idempotency_key":` + value + `}`)
		var keys []string
		for range 2 {
			rt, err := send(cfg, notify.Message{})
			if err != nil {
				t.Fatal(err)
			}
			requireRequests(t, rt, 1)
			keys = append(keys, idempotencyKey(t, rt.bodies[0]))
		}
		if keys[0] == "constant" || keys[0] == keys[1] {
			t.Errorf("template key %s: got %q", value, keys)
		}
	}
}

func TestStatusBehavior(t *testing.T) {
	tests := []struct {
		name     string
		statuses []int
		respBody string
		calls    int
		want     string // empty means success
	}{
		{"202", []int{202}, "", 1, ""},
		{"200 already stored", []int{200}, `{"message":"already stored"}`, 1, ""},
		{"409 not retried", []int{409}, `{"message":"This event is being delivered by another request."}`, 1,
			"provider returned status 409: This event is being delivered"},
		{"429 retried", []int{429, 202}, "", 2, ""},
		{"429 persists", []int{429}, `{"message":"Too many requests."}`, 3, "provider returned status 429: Too many requests."},
		{"503 persists", []int{503}, `{"message":"Push delivery is temporarily unavailable."}`, 3,
			"provider returned status 503: Push delivery is temporarily unavailable."},
		{"401", []int{401}, `{"message":"Unauthenticated."}`, 1, "provider returned status 401: Unauthenticated."},
		{"403", []int{403}, `{"message":"Forbidden."}`, 1, "provider returned status 403: Forbidden."},
		{"404", []int{404}, `{"message":"Channel not found."}`, 1, "provider returned status 404: Channel not found."},
		{"422", []int{422}, `{"message":"The level field is invalid.","errors":{"level":["The level field is invalid."]}}`, 1,
			"provider returned status 422: The level field is invalid."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := &recorder{statuses: tt.statuses, respBody: tt.respBody}
			err := New(validCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"})
			if len(rt.requests) != tt.calls {
				t.Errorf("requests = %d, want %d", len(rt.requests), tt.calls)
			}
			switch {
			case tt.want == "":
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
			case err == nil || !strings.Contains(err.Error(), "failed to send trigv notification: "+tt.want):
				t.Errorf("want %q, got %v", tt.want, err)
			}
		})
	}
}

func TestAcceptedResponseWithBodyReadFailure(t *testing.T) {
	calls := 0
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusAccepted, Body: io.NopCloser(failingReader{}), Header: make(http.Header)}, nil
	})
	err := New(validCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "failed to send trigv notification: read response body:") {
		t.Fatalf("want a read error, got %v", err)
	}
	if calls != 1 {
		t.Errorf("requests = %d, want 1", calls)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("error leaks the key: %v", err)
	}
}

func TestKeyNeverInErrors(t *testing.T) {
	assertNoKey := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected an error")
		}
		for _, secret := range []string{testKey, testKey[:20], testKey[len(testKey)-16:]} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error leaks the key: %v", err)
			}
		}
	}
	for _, status := range []int{400, 401, 403, 404, 409, 422} {
		for _, echo := range []string{testKey, "Bearer " + testKey, testKey[:20], testKey[len(testKey)-16:]} {
			rt := &recorder{statuses: []int{status}, respBody: `{"message":"bad key ` + echo + `"}`}
			assertNoKey(t, New(validCfg(), newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"}))
		}
	}

	failing := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed for Bearer " + testKey)
	})
	assertNoKey(t, New(validCfg(), newTestWrapper(failing, 2)).Send(context.Background(), notify.Message{Body: "x"}))

	rt := &recorder{}
	w := transport.NewWrapper(
		transport.WithURLValidator(func(string, bool) (string, error) { return "", errors.New("blocked " + testKey) }),
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
	)
	assertNoKey(t, New(validCfg(), w).Send(context.Background(), notify.Message{Body: "x"}))
	if len(rt.requests) != 0 {
		t.Errorf("validator rejection: requests = %d, want 0", len(rt.requests))
	}
}

func TestCrossOriginRedirectNotFollowed(t *testing.T) {
	const maxRedirects = 3
	for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		var firstHits, secondHits atomic.Int32
		var forwarded atomic.Value
		second := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			secondHits.Add(1)
			forwarded.Store(r.Header.Get("Authorization"))
		}))
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if firstHits.Add(1) > maxRedirects {
				return
			}
			http.Redirect(w, r, strings.Replace(second.URL, "127.0.0.1", "localhost", 1)+"/x", code)
		}))

		cfg := validCfg()
		cfg.BaseURL = first.URL
		w := transport.NewWrapper(
			transport.WithURLValidator(passthroughValidator),
			transport.WithAllowHTTP(true),
			transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Timeout: 5 * time.Second} }),
			transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
		)
		err := New(cfg, w).Send(context.Background(), notify.Message{Body: "x"})
		first.Close()
		second.Close()

		if err == nil {
			t.Errorf("redirect %d: expected an error", code)
		}
		if n := secondHits.Load(); n != 0 {
			t.Errorf("redirect %d: second origin hit %d times (Authorization %v)", code, n, forwarded.Load())
		}
		if n := firstHits.Load(); n != 1 {
			t.Errorf("redirect %d: first origin hit %d times, want 1", code, n)
		}
	}
}

func TestContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		cancel()
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody, Header: make(http.Header)}, nil
	})
	err := New(validCfg(), newTestWrapper(rt, 3)).Send(ctx, notify.Message{Body: "x"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if calls != 1 {
		t.Errorf("requests = %d, want 1", calls)
	}
}
