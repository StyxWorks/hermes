package zulip

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"
	"time"
	"unicode/utf8"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

const (
	testBaseURL   = "https://zulip.example.test"
	testBotEmail  = "alerts-bot@zulip.example.test"
	testAPIKey    = "zk9-not-a-real-zulip-api-key"
	testChannel   = "alerts"
	testTargetURL = testBaseURL + "/api/v1/messages"
	rejectedText  = `zulip rejected the notification (result was not "success")`
)

type capturingRoundTripper struct {
	lastRequest *http.Request
	lastBody    []byte
	statuses    []int // consumed in order; last one repeats
	respBody    string
	calls       int
	maxCalls    int
}

func (c *capturingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	c.calls++
	if c.maxCalls > 0 && c.calls > c.maxCalls {
		return nil, errors.New("test round-tripper exceeded maxCalls")
	}
	c.lastRequest = req
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		c.lastBody = b
	}
	status := http.StatusOK
	if len(c.statuses) > 0 {
		status = c.statuses[min(c.calls, len(c.statuses))-1]
	}
	return response(status, c.respBody), nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func passthroughValidator(rawURL string, _ bool) (string, error) { return rawURL, nil }

func newTestWrapper(rt http.RoundTripper, attempts int) *transport.Wrapper {
	return transport.NewWrapper(
		transport.WithURLValidator(passthroughValidator),
		transport.WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Transport: rt}
		}),
		transport.WithRetryPolicy(transport.RetryPolicy{
			MaxAttempts: attempts,
			BaseDelay:   time.Millisecond,
			MaxDelay:    time.Millisecond,
		}),
	)
}

func channelCfg() Config {
	return Config{
		BaseURL:  testBaseURL,
		BotEmail: testBotEmail,
		APIKey:   testAPIKey,
		Channel:  testChannel,
	}
}

func dmCfg(recipients ...string) Config {
	return Config{
		BaseURL:    testBaseURL,
		BotEmail:   testBotEmail,
		APIKey:     testAPIKey,
		Recipients: recipients,
	}
}

func customCfg(base Config, tmpl string) Config {
	base.Template = "custom"
	base.CustomTemplate = tmpl
	return base
}

func send(t *testing.T, cfg Config, msg notify.Message) (*capturingRoundTripper, error) {
	t.Helper()
	rt := &capturingRoundTripper{maxCalls: 5, respBody: `{"result":"success","msg":"","id":1}`}
	err := New(cfg, newTestWrapper(rt, 1)).Send(context.Background(), msg)
	return rt, err
}

func parseForm(t *testing.T, body []byte) url.Values {
	t.Helper()
	form, err := url.ParseQuery(string(body))
	if err != nil {
		t.Fatalf("parse form %q: %v", body, err)
	}
	return form
}

func wantSettingError(t *testing.T, cfg Config, wantKey, wantMsg, secret string) {
	t.Helper()
	rt, err := send(t, cfg, notify.Message{Body: "x"})
	if err == nil {
		t.Fatalf("expected error %q for key %q, got nil", wantMsg, wantKey)
	}
	var se *notify.SettingError
	if !errors.As(err, &se) {
		t.Fatalf("error %T (%v) is not *notify.SettingError", err, err)
	}
	if se.Provider != "zulip" {
		t.Errorf("SettingError.Provider = %q, want %q", se.Provider, "zulip")
	}
	if se.Key != wantKey {
		t.Errorf("SettingError.Key = %q, want %q", se.Key, wantKey)
	}
	if se.Err == nil || se.Err.Error() != wantMsg {
		t.Errorf("SettingError.Err = %v, want %q", se.Err, wantMsg)
	}
	if secret != "" && strings.Contains(err.Error(), secret) {
		t.Errorf("error leaks configured value %q: %v", secret, err)
	}
	if rt.calls != 0 {
		t.Errorf("made %d requests, want 0", rt.calls)
	}
}

func TestChannelDispatchAndHeaders(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		wantURL string
	}{
		{"root", "https://zulip.example.test", "https://zulip.example.test/api/v1/messages"},
		{"trailing slash", "https://zulip.example.test/", "https://zulip.example.test/api/v1/messages"},
		{"sub-path", "https://zulip.example.test/chat/zulip/", "https://zulip.example.test/chat/zulip/api/v1/messages"},
		{"percent-escaped sub-path", "https://zulip.example.test/team%20ops/zulip/", "https://zulip.example.test/team%20ops/zulip/api/v1/messages"},
		{"trimmed", "  https://zulip.example.test/  ", "https://zulip.example.test/api/v1/messages"},
		{"http scheme", "http://zulip.internal:9991", "http://zulip.internal:9991/api/v1/messages"},
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testBotEmail+":"+testAPIKey))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := channelCfg()
			cfg.BaseURL = tc.baseURL
			cfg.Topic = "Alerts"
			rt, err := send(t, cfg, notify.Message{Title: "Deploy", Body: "v1.2.3 live"})
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			req := rt.lastRequest
			if req.Method != http.MethodPost {
				t.Errorf("Method = %q, want POST", req.Method)
			}
			if got := req.URL.String(); got != tc.wantURL {
				t.Errorf("URL = %q, want %q", got, tc.wantURL)
			}
			if got := req.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
				t.Errorf("Content-Type = %q", got)
			}
			if got := req.Header.Get("Accept"); got != "application/json" {
				t.Errorf("Accept = %q", got)
			}
			if got := req.Header.Get("User-Agent"); got != "notify-transport/1.0" {
				t.Errorf("User-Agent = %q", got)
			}
			if got := req.Header.Get("Authorization"); got != wantAuth {
				t.Errorf("Authorization = %q, want %q", got, wantAuth)
			}
			form := parseForm(t, rt.lastBody)
			if got := form.Get("type"); got != "stream" {
				t.Errorf("type = %q, want stream", got)
			}
			if got := form.Get("to"); got != `"alerts"` {
				t.Errorf("to = %q, want %q", got, `"alerts"`)
			}
			if got := form.Get("topic"); got != "Alerts" {
				t.Errorf("topic = %q, want Alerts", got)
			}
			if got := form.Get("content"); got != "Deploy\nv1.2.3 live" {
				t.Errorf("content = %q, want %q", got, "Deploy\nv1.2.3 live")
			}
		})
	}
}

func TestChannelToEncoding(t *testing.T) {
	cases := []struct {
		channel string
		wantTo  string
	}{
		{"42", "42"},
		{" 42 ", "42"},
		{"1", "1"},
		{"9223372036854775807", "9223372036854775807"},
		{"0", `"0"`},
		{"007", `"007"`},
		{"-1", `"-1"`},
		{"9223372036854775808", `"9223372036854775808"`},
		{"true", `"true"`},
		{"false", `"false"`},
		{"null", `"null"`},
		{"1.5", `"1.5"`},
		{"[a,b]", `"[a,b]"`},
		{"ops alerts", `"ops alerts"`},
	}
	for _, tc := range cases {
		t.Run(tc.channel, func(t *testing.T) {
			cfg := channelCfg()
			cfg.Channel = tc.channel
			cfg.Topic = "T"
			rt, err := send(t, cfg, notify.Message{Body: "hi"})
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			if got := parseForm(t, rt.lastBody).Get("to"); got != tc.wantTo {
				t.Errorf("to = %q, want %q", got, tc.wantTo)
			}
		})
	}
}

func TestDirectMessageDispatch(t *testing.T) {
	t.Run("emails", func(t *testing.T) {
		cfg := dmCfg(" alice@example.com ", "bob@example.com")
		cfg.Topic = "Ignored topic"
		rt, err := send(t, cfg, notify.Message{Title: "Hi", Body: "there"})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		form := parseForm(t, rt.lastBody)
		if got := form.Get("type"); got != "direct" {
			t.Errorf("type = %q, want direct", got)
		}
		if got := form.Get("to"); got != `["alice@example.com","bob@example.com"]` {
			t.Errorf("to = %q", got)
		}
		if form.Has("topic") {
			t.Errorf("topic must be omitted in DM mode, got %q", form.Get("topic"))
		}
		if got := form.Get("content"); got != "Hi\nthere" {
			t.Errorf("content = %q, want %q", got, "Hi\nthere")
		}
	})

	t.Run("user IDs", func(t *testing.T) {
		cfg := dmCfg(" 9 ", "10")
		rt, err := send(t, cfg, notify.Message{Body: "ping"})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		form := parseForm(t, rt.lastBody)
		if got := form.Get("type"); got != "direct" {
			t.Errorf("type = %q, want direct", got)
		}
		if got := form.Get("to"); got != "[9,10]" {
			t.Errorf("to = %q, want [9,10]", got)
		}
		if form.Has("topic") {
			t.Errorf("topic must be omitted in DM mode")
		}
		if got := form.Get("content"); got != "ping" {
			t.Errorf("content = %q, want ping", got)
		}
	})

	t.Run("empty slice beside channel treated as unset", func(t *testing.T) {
		cfg := channelCfg()
		cfg.Recipients = []string{}
		rt, err := send(t, cfg, notify.Message{Title: "T", Body: "b"})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		if got := parseForm(t, rt.lastBody).Get("type"); got != "stream" {
			t.Errorf("type = %q, want stream", got)
		}
	})
}

func TestTopicAndContentResolution(t *testing.T) {
	long65 := strings.Repeat("a", 65)
	long60 := strings.Repeat("a", 60)
	emoji61 := strings.Repeat("🚨", 61)
	emoji60 := strings.Repeat("🚨", 60)
	trailingSpaceCut := strings.Repeat("a", 59) + " bbbbb"

	cases := []struct {
		name        string
		cfg         Config
		msg         notify.Message
		wantTopic   string
		wantHasTop  bool
		wantContent string
	}{
		{
			name:        "fixed topic with title and body",
			cfg:         func() Config { c := channelCfg(); c.Topic = "Ops"; return c }(),
			msg:         notify.Message{Title: "Deploy", Body: "done"},
			wantTopic:   "Ops",
			wantHasTop:  true,
			wantContent: "Deploy\ndone",
		},
		{
			name:        "fixed topic overrides template topic",
			cfg:         customCfg(func() Config { c := channelCfg(); c.Topic = "Fixed"; return c }(), `{"message": {{toJSON .Message}}, "title": {{toJSON .Title}}, "topic": "FromTmpl"}`),
			msg:         notify.Message{Title: "Deploy", Body: "done"},
			wantTopic:   "Fixed",
			wantHasTop:  true,
			wantContent: "Deploy\ndone",
		},
		{
			name:        "template topic used when config topic empty",
			cfg:         customCfg(channelCfg(), `{"message": {{toJSON .Message}}, "title": {{toJSON .Title}}, "topic": "FromTmpl"}`),
			msg:         notify.Message{Title: "Deploy", Body: "done"},
			wantTopic:   "FromTmpl",
			wantHasTop:  true,
			wantContent: "Deploy\ndone",
		},
		{
			name:        "template content sent verbatim with config topic",
			cfg:         customCfg(func() Config { c := channelCfg(); c.Topic = "Fixed"; return c }(), `{"content": "**bold** body", "title": "Ignored"}`),
			msg:         notify.Message{Title: "Deploy", Body: "done"},
			wantTopic:   "Fixed",
			wantHasTop:  true,
			wantContent: "**bold** body",
		},
		{
			name:        "template content sent verbatim with derived topic from content",
			cfg:         customCfg(channelCfg(), `{"content": "first line\nsecond line"}`),
			msg:         notify.Message{Title: "Ignored", Body: "ignored"},
			wantTopic:   "first line",
			wantHasTop:  true,
			wantContent: "first line\nsecond line",
		},
		{
			name:        "template content with title derives topic from title while sending content verbatim",
			cfg:         customCfg(channelCfg(), `{"content": "raw body", "title": "Alert Title"}`),
			msg:         notify.Message{},
			wantTopic:   "Alert Title",
			wantHasTop:  true,
			wantContent: "raw body",
		},
		{
			name:        "whitespace-only title in DM mode",
			cfg:         dmCfg("alice@example.com"),
			msg:         notify.Message{Title: "   \t ", Body: "hello"},
			wantHasTop:  false,
			wantContent: "hello",
		},
		{
			name:        "whitespace-only title in fixed topic mode",
			cfg:         func() Config { c := channelCfg(); c.Topic = "Ops"; return c }(),
			msg:         notify.Message{Title: "   \t ", Body: "hello"},
			wantTopic:   "Ops",
			wantHasTop:  true,
			wantContent: "hello",
		},
		{
			name:        "whitespace-only title in template topic mode",
			cfg:         customCfg(channelCfg(), `{"message": "hello", "title": "   \t ", "topic": "FromTmpl"}`),
			msg:         notify.Message{},
			wantTopic:   "FromTmpl",
			wantHasTop:  true,
			wantContent: "hello",
		},
		{
			name:        "single-line title <= 60 runes deduplicated",
			cfg:         channelCfg(),
			msg:         notify.Message{Title: "  Deploy finished  ", Body: "api v1.4.2 live"},
			wantTopic:   "Deploy finished",
			wantHasTop:  true,
			wantContent: "api v1.4.2 live",
		},
		{
			name:        "exact 60-rune title deduplicated",
			cfg:         channelCfg(),
			msg:         notify.Message{Title: long60, Body: "body"},
			wantTopic:   long60,
			wantHasTop:  true,
			wantContent: "body",
		},
		{
			name:        "multi-line title preserves full title in content",
			cfg:         channelCfg(),
			msg:         notify.Message{Title: "\nLine 1\r\nLine 2", Body: "body"},
			wantTopic:   "Line 1",
			wantHasTop:  true,
			wantContent: "\nLine 1\r\nLine 2\nbody",
		},
		{
			name:        "over 60-rune title truncated and preserved in content",
			cfg:         channelCfg(),
			msg:         notify.Message{Title: long65, Body: "body"},
			wantTopic:   long60,
			wantHasTop:  true,
			wantContent: long65 + "\nbody",
		},
		{
			name:        "multi-byte emoji title cut at 60 runes",
			cfg:         channelCfg(),
			msg:         notify.Message{Title: emoji61, Body: "body"},
			wantTopic:   emoji60,
			wantHasTop:  true,
			wantContent: emoji61 + "\nbody",
		},
		{
			name:        "title cut trims trailing whitespace",
			cfg:         channelCfg(),
			msg:         notify.Message{Title: trailingSpaceCut, Body: "body"},
			wantTopic:   strings.Repeat("a", 59),
			wantHasTop:  true,
			wantContent: trailingSpaceCut + "\nbody",
		},
		{
			name:        "title with tab and control chars sanitized and preserved in content",
			cfg:         channelCfg(),
			msg:         notify.Message{Title: "foo\tbar\x00\x07\x7fbaz", Body: "body"},
			wantTopic:   "foo barbaz",
			wantHasTop:  true,
			wantContent: "foo\tbar\x00\x07\x7fbaz\nbody",
		},
		{
			name:        "title only without body",
			cfg:         channelCfg(),
			msg:         notify.Message{Title: "Single title", Body: ""},
			wantTopic:   "Single title",
			wantHasTop:  true,
			wantContent: "Single title",
		},
		{
			name:        "body only derives topic from first non-blank sanitized line",
			cfg:         channelCfg(),
			msg:         notify.Message{Body: "\x00\n  \t \r\n  first\tline\x07  \nsecond line"},
			wantTopic:   "first line",
			wantHasTop:  true,
			wantContent: "\x00\n  \t \r\n  first\tline\x07  \nsecond line",
		},
		{
			name:        "control-only title falls back to body for topic and preserves title",
			cfg:         channelCfg(),
			msg:         notify.Message{Title: "\x00\x07", Body: "real message"},
			wantTopic:   "real message",
			wantHasTop:  true,
			wantContent: "\x00\x07\nreal message",
		},
		{
			name:        "fixed topic longer than 60 runes is accepted verbatim",
			cfg:         func() Config { c := channelCfg(); c.Topic = long65; return c }(),
			msg:         notify.Message{Body: "body"},
			wantTopic:   long65,
			wantHasTop:  true,
			wantContent: "body",
		},
		{
			name:        "control chars in template topic ignored in DM mode",
			cfg:         customCfg(dmCfg("alice@example.com"), `{"message": "hi", "topic": "bad\ntopic"}`),
			msg:         notify.Message{},
			wantHasTop:  false,
			wantContent: "hi",
		},
		{
			name:        "control chars in template topic ignored when config topic is set",
			cfg:         customCfg(func() Config { c := channelCfg(); c.Topic = "Override"; return c }(), `{"message": "hi", "topic": "bad\ntopic"}`),
			msg:         notify.Message{},
			wantTopic:   "Override",
			wantHasTop:  true,
			wantContent: "hi",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt, err := send(t, tc.cfg, tc.msg)
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			form := parseForm(t, rt.lastBody)
			if form.Has("topic") != tc.wantHasTop {
				t.Fatalf("form.Has(topic) = %v, want %v (topic=%q)", form.Has("topic"), tc.wantHasTop, form.Get("topic"))
			}
			if tc.wantHasTop {
				if got := form.Get("topic"); got != tc.wantTopic {
					t.Errorf("topic = %q (len=%d runes), want %q (len=%d runes)",
						got, utf8.RuneCountInString(got), tc.wantTopic, utf8.RuneCountInString(tc.wantTopic))
				}
				if !utf8.ValidString(form.Get("topic")) {
					t.Errorf("topic is not valid UTF-8: %q", form.Get("topic"))
				}
			}
			if got := form.Get("content"); got != tc.wantContent {
				t.Errorf("content = %q, want %q", got, tc.wantContent)
			}
		})
	}
}

func TestEmptyContentAndEmptyTopicRejected(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		msg  notify.Message
		want string
	}{
		{"blank title and body", channelCfg(), notify.Message{Title: "  ", Body: "\t\n "}, "zulip message content is empty"},
		{"blank content in template", customCfg(channelCfg(), `{"content": "   "}`), notify.Message{}, "zulip message content is empty"},
		{"blank message in DM", dmCfg("alice@example.com"), notify.Message{}, "zulip message content is empty"},
		{"control-only body in channel mode", channelCfg(), notify.Message{Body: "\x00\x07"}, "zulip topic is empty"},
		{"control-only content in channel mode", customCfg(channelCfg(), `{"content": "\u0000\u0007"}`), notify.Message{}, "zulip topic is empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt, err := send(t, tc.cfg, tc.msg)
			if err == nil || err.Error() != tc.want {
				t.Errorf("got err=%v, want %q", err, tc.want)
			}
			if rt.calls != 0 {
				t.Errorf("calls = %d, want 0", rt.calls)
			}
		})
	}
}

func TestTemplateSelectionAndValidation(t *testing.T) {
	t.Run("minimal and detailed render identically without Data", func(t *testing.T) {
		msg := notify.Message{
			Title:     "Alert",
			Body:      "disk full",
			EventType: "storage",
			Data:      map[string]any{"secret_host": "internal-01"},
		}
		for _, sel := range []string{"", "minimal", "detailed", "custom", "unknown"} {
			cfg := channelCfg()
			cfg.Template = sel
			cfg.Topic = "Ops"
			rt, err := send(t, cfg, msg)
			if err != nil {
				t.Fatalf("%q: %v", sel, err)
			}
			got := parseForm(t, rt.lastBody).Get("content")
			if got != "Alert\ndisk full" {
				t.Errorf("%q: content = %q", sel, got)
			}
			if strings.Contains(got, "internal-01") {
				t.Errorf("%q: leaked Message.Data into content: %q", sel, got)
			}
		}
	})

	t.Run("null fields treated as unset", func(t *testing.T) {
		cfg := customCfg(channelCfg(), `{"content": null, "message": "hi", "title": null, "topic": null}`)
		rt, err := send(t, cfg, notify.Message{})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		form := parseForm(t, rt.lastBody)
		if form.Get("topic") != "hi" || form.Get("content") != "hi" {
			t.Errorf("got topic=%q content=%q", form.Get("topic"), form.Get("content"))
		}
	})

	t.Run("invalid templates rejected without request", func(t *testing.T) {
		cases := []struct {
			name string
			tmpl string
			want string
		}{
			{"parse error", `{{`, "failed to parse template"},
			{"exec error", `{{template "missing"}}`, "failed to execute template"},
			{"invalid JSON", `not-json`, "invalid JSON payload"},
			{"JSON null", `null`, "zulip payload must be a JSON object"},
			{"JSON array", `["hi"]`, "invalid JSON payload"},
			{"disallowed key to", `{"to": "x", "message": "hi"}`, `zulip payload key "to" is not allowed (allowed: content, message, title, topic)`},
			{"disallowed key sorted first", `{"type": "direct", "body": "hi", "message": "hi"}`, `zulip payload key "body" is not allowed (allowed: content, message, title, topic)`},
			{"non-string message", `{"message": 42}`, `zulip payload "message" must be a string`},
			{"non-string content", `{"content": true}`, `zulip payload "content" must be a string`},
			{"non-string title", `{"message": "hi", "title": ["t"]}`, `zulip payload "title" must be a string`},
			{"non-string topic", `{"message": "hi", "topic": 1}`, `zulip payload "topic" must be a string`},
			{"both content and message", `{"content": "a", "message": "b"}`, `zulip payload must not set both "content" and "message"`},
			{"neither content nor message", `{"title": "only"}`, "zulip payload must include a 'content' or 'message' field"},
			{"both null", `{"content": null, "message": null}`, "zulip payload must include a 'content' or 'message' field"},
			{"control char in template topic", `{"message": "hi", "topic": "bad\ntopic"}`, `zulip payload "topic" must not contain control characters`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rt, err := send(t, customCfg(channelCfg(), tc.tmpl), notify.Message{})
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("got err=%v, want substring %q", err, tc.want)
				}
				if rt.calls != 0 {
					t.Errorf("calls = %d, want 0", rt.calls)
				}
			})
		}
	})
}

func TestConfigValidation(t *testing.T) {
	const (
		noURL          = "zulip base URL is not configured"
		badURL         = "zulip base URL is invalid"
		nonHTTPURL     = "zulip base URL must use http or https"
		dirtyURL       = "zulip base URL must not contain userinfo, a query or a fragment"
		noEmail        = "zulip bot email is not configured"
		badEmail       = "zulip bot email must not contain ':' or control characters"
		noKey          = "zulip API key is not configured"
		badKey         = "zulip API key must not contain control characters"
		noDest         = "zulip: either channel or recipients must be configured"
		bothDest       = "zulip: recipients must not be set when channel is set"
		badChannel     = "zulip channel must not contain control characters"
		emptyRecipient = "zulip: recipients must not contain an empty value"
		ctrlRecipient  = "zulip recipients must not contain control characters"
		badRecipient   = "zulip recipients must be positive integer user IDs or email addresses"
		mixedRecipient = "zulip recipients must be either all user IDs or all email addresses"
		badTopic       = "zulip topic must not contain control characters"
	)

	cases := []struct {
		name    string
		mutate  func(*Config)
		wantKey string
		wantMsg string
		secret  string
	}{
		{"empty base URL", func(c *Config) { c.BaseURL = "  " }, "base_url", noURL, ""},
		{"invalid base URL", func(c *Config) { c.BaseURL = "://zq9-bad" }, "base_url", badURL, "zq9-bad"},
		{"base URL without host", func(c *Config) { c.BaseURL = "zulip.example.test" }, "base_url", badURL, "zulip.example.test"},
		{"non-HTTP base URL", func(c *Config) { c.BaseURL = "ftp://zq9.example.test" }, "base_url", nonHTTPURL, "zq9"},
		{"base URL userinfo", func(c *Config) { c.BaseURL = "https://u:zq9-pass@zulip.example.test" }, "base_url", dirtyURL, "zq9-pass"},
		{"base URL query", func(c *Config) { c.BaseURL = "https://zulip.example.test?k=zq9" }, "base_url", dirtyURL, "zq9"},
		{"base URL bare question mark", func(c *Config) { c.BaseURL = "https://zulip.example.test?" }, "base_url", dirtyURL, ""},
		{"base URL fragment", func(c *Config) { c.BaseURL = "https://zulip.example.test/#zq9" }, "base_url", dirtyURL, "zq9"},
		{"base URL bare hash", func(c *Config) { c.BaseURL = "https://zulip.example.test#" }, "base_url", dirtyURL, ""},
		{"empty bot email", func(c *Config) { c.BotEmail = "  " }, "bot_email", noEmail, ""},
		{"bot email colon", func(c *Config) { c.BotEmail = "zq9:bot@example.test" }, "bot_email", badEmail, "zq9"},
		{"bot email control char", func(c *Config) { c.BotEmail = "zq9\nbot@example.test" }, "bot_email", badEmail, "zq9"},
		{"empty API key", func(c *Config) { c.APIKey = " \t " }, "api_key", noKey, ""},
		{"API key control char", func(c *Config) { c.APIKey = "zq9\x00key" }, "api_key", badKey, "zq9"},
		{"neither channel nor recipients", func(c *Config) { c.Channel = "  "; c.Recipients = nil }, "channel", noDest, ""},
		{"neither channel nor empty recipients slice", func(c *Config) { c.Channel = ""; c.Recipients = []string{} }, "channel", noDest, ""},
		{"both channel and recipients", func(c *Config) { c.Recipients = []string{"alice@example.com"} }, "channel", bothDest, "alice@example.com"},
		{"channel control char", func(c *Config) { c.Channel = "zq9\nalerts" }, "channel", badChannel, "zq9"},
		{"recipient empty", func(c *Config) { c.Channel = ""; c.Recipients = []string{"alice@example.com", "  "} }, "recipients", emptyRecipient, ""},
		{"recipient control char", func(c *Config) { c.Channel = ""; c.Recipients = []string{"zq9\x07@example.com"} }, "recipients", ctrlRecipient, "zq9"},
		{"recipient zero", func(c *Config) { c.Channel = ""; c.Recipients = []string{"0"} }, "recipients", badRecipient, ""},
		{"recipient negative", func(c *Config) { c.Channel = ""; c.Recipients = []string{"-1"} }, "recipients", badRecipient, ""},
		{"recipient leading zero", func(c *Config) { c.Channel = ""; c.Recipients = []string{"007"} }, "recipients", badRecipient, ""},
		{"recipient int64 overflow", func(c *Config) { c.Channel = ""; c.Recipients = []string{"99999999999999999999"} }, "recipients", badRecipient, "999999"},
		{"recipient bare string", func(c *Config) { c.Channel = ""; c.Recipients = []string{"zq9alice"} }, "recipients", badRecipient, "zq9alice"},
		{"recipient multiple @", func(c *Config) { c.Channel = ""; c.Recipients = []string{"zq9@b@c"} }, "recipients", badRecipient, "zq9"},
		{"recipient empty local part", func(c *Config) { c.Channel = ""; c.Recipients = []string{"@zq9.example.com"} }, "recipients", badRecipient, "zq9"},
		{"recipient empty domain part", func(c *Config) { c.Channel = ""; c.Recipients = []string{"zq9@"} }, "recipients", badRecipient, "zq9"},
		{"recipient space in email", func(c *Config) { c.Channel = ""; c.Recipients = []string{"zq9 b@example.com"} }, "recipients", badRecipient, "zq9"},
		{"recipient mixed IDs and emails", func(c *Config) { c.Channel = ""; c.Recipients = []string{"9", "zq9@example.com"} }, "recipients", mixedRecipient, "zq9"},
		{"topic control char", func(c *Config) { c.Topic = "zq9\ntopic" }, "topic", badTopic, "zq9"},
		{"topic control char in DM mode still validated", func(c *Config) { c.Channel = ""; c.Recipients = []string{"alice@example.com"}; c.Topic = "zq9\x00t" }, "topic", badTopic, "zq9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := channelCfg()
			tc.mutate(&cfg)
			wantSettingError(t, cfg, tc.wantKey, tc.wantMsg, tc.secret)
		})
	}
}

func TestRetries(t *testing.T) {
	for name, tc := range map[string]struct {
		statuses []int
		calls    int
		ok       bool
	}{
		"429 then 200": {[]int{429, 200}, 2, true},
		"500":          {[]int{500, 200}, 1, false},
		"502":          {[]int{502, 200}, 1, false},
		"503":          {[]int{503, 200}, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			rt := &capturingRoundTripper{statuses: tc.statuses, maxCalls: 5}
			err := New(channelCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"})
			if (err == nil) != tc.ok || rt.calls != tc.calls {
				t.Errorf("err=%v calls=%d, want ok=%v calls=%d", err, rt.calls, tc.ok, tc.calls)
			}
		})
	}

	t.Run("pre-write dial failure retried", func(t *testing.T) {
		calls := 0
		rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
			}
			return response(http.StatusOK, `{"result":"success"}`), nil
		})
		if err := New(channelCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Fatalf("dial failure should be retried: %v", err)
		}
		if calls != 2 {
			t.Errorf("calls = %d, want 2", calls)
		}
	})
}

func TestResponsesAndSecretRedaction(t *testing.T) {
	sendWith := func(t *testing.T, status int, body string) error {
		t.Helper()
		rt := &capturingRoundTripper{statuses: []int{status}, respBody: body, maxCalls: 3}
		return New(channelCfg(), newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"})
	}

	t.Run("2xx success bodies", func(t *testing.T) {
		for _, body := range []string{
			``,
			`{}`,
			`{"result":"success","msg":"","id":1}`,
			`{"result":"SUCCESS"}`,
			`{"result":""}`,
			`{"result":null}`,
			`{"result":1}`,
			`[]`,
			`<html>ok</html>`,
		} {
			if err := sendWith(t, http.StatusOK, body); err != nil {
				t.Errorf("%q: %v", body, err)
			}
		}
	})

	t.Run("2xx rejection does not echo body", func(t *testing.T) {
		err := sendWith(t, http.StatusOK, `{"result":"error","msg":"bad secret detail"}`)
		if err == nil || err.Error() != rejectedText {
			t.Fatalf("got %v, want %q", err, rejectedText)
		}
		if strings.Contains(err.Error(), "bad") {
			t.Errorf("error echoed response body: %v", err)
		}
	})

	t.Run("2xx incomplete body counts as sent", func(t *testing.T) {
		const rejection = `{"result":"error"}`
		cases := map[string]struct {
			timeout time.Duration
			after   func(ctx context.Context, cancel func()) io.Reader
		}{
			"read error": {time.Minute, func(context.Context, func()) io.Reader {
				return iotest.ErrReader(errors.New("reset"))
			}},
			"over size limit": {time.Minute, func(context.Context, func()) io.Reader {
				return strings.NewReader(strings.Repeat(" ", transport.MaxResponseBodyBytes))
			}},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
				defer cancel()
				calls := 0
				rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
					calls++
					resp := response(http.StatusOK, "")
					resp.Body = io.NopCloser(io.MultiReader(strings.NewReader(rejection), tc.after(ctx, cancel)))
					return resp, nil
				})
				if err := New(channelCfg(), newTestWrapper(rt, 3)).Send(ctx, notify.Message{Body: "x"}); err != nil {
					t.Errorf("got %v, want nil", err)
				}
				if calls != 1 {
					t.Errorf("calls = %d, want 1", calls)
				}
			})
		}
	})

	t.Run("400 msg hint surfaced and wrapped", func(t *testing.T) {
		err := sendWith(t, http.StatusBadRequest, `{"result":"error","msg":"Stream 'alerts' does not exist","code":"STREAM_DOES_NOT_EXIST"}`)
		if err == nil || !strings.HasPrefix(err.Error(), "failed to send zulip notification: ") || errors.Unwrap(err) == nil {
			t.Fatalf("got %v", err)
		}
		if !strings.Contains(err.Error(), "Stream 'alerts' does not exist") {
			t.Errorf("expected msg hint in %q", err.Error())
		}
	})

	t.Run("401 echoing API key or Authorization header withholds excerpt", func(t *testing.T) {
		authHeader := "Basic " + base64.StdEncoding.EncodeToString([]byte(testBotEmail+":"+testAPIKey))
		for _, echo := range []string{testAPIKey, authHeader} {
			body, err := json.Marshal(map[string]string{"result": "error", "msg": "bad key: " + echo})
			if err != nil {
				t.Fatal(err)
			}
			got := sendWith(t, http.StatusUnauthorized, string(body))
			want := "failed to send zulip notification: provider returned status 401"
			if got == nil || got.Error() != want {
				t.Errorf("got %v, want %q", got, want)
			}
		}
	})
}

func TestContextCancellation(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return response(http.StatusOK, ""), nil
	})
	for _, tc := range []struct {
		ctx  context.Context
		want error
	}{
		{cancelled, context.Canceled},
		{expired, context.DeadlineExceeded},
	} {
		err := New(channelCfg(), newTestWrapper(rt, 3)).Send(tc.ctx, notify.Message{Body: "x"})
		if !errors.Is(err, tc.want) {
			t.Errorf("got %v, want %v", err, tc.want)
		}
	}
}
