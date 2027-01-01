package twilio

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

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

const (
	testAccountSID          = "AC00000000000000000000000000000001"
	testAccountSIDUpper     = "AC00000000000000000000000000ABCDEF"
	testAPIKeySID           = "SK00000000000000000000000000000002"
	testMessagingServiceSID = "MG00000000000000000000000000000003"
	testAuthToken           = "not-a-real-twilio-auth-token"
	testFrom                = "+15550100100"
	testTo                  = "+15550100199"
	testWAFrom              = "whatsapp:+15550100100"
	testWATo                = "whatsapp:+15550100199"
	testDefaultTargetURL    = "https://api.twilio.com/2010-04-01/Accounts/" + testAccountSID + "/Messages.json"
	rejectedText            = "twilio rejected the notification (message failed or error_code was set)"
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
	status := http.StatusCreated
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

func smsCfg() Config {
	return Config{
		AccountSID: testAccountSID,
		AuthToken:  testAuthToken,
		From:       testFrom,
		To:         testTo,
	}
}

func messagingServiceCfg() Config {
	return Config{
		AccountSID:          testAccountSID,
		AuthToken:           testAuthToken,
		MessagingServiceSID: testMessagingServiceSID,
		To:                  testTo,
	}
}

func customCfg(base Config, tmpl string) Config {
	base.Template = "custom"
	base.CustomTemplate = tmpl
	return base
}

func send(t *testing.T, cfg Config, msg notify.Message) (*capturingRoundTripper, error) {
	t.Helper()
	rt := &capturingRoundTripper{
		maxCalls: 5,
		respBody: `{"sid":"SM00000000000000000000000000000000","status":"queued","error_code":null}`,
	}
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

func wantSettingError(t *testing.T, cfg Config, wantKey, wantMsg string) {
	t.Helper()
	rt, err := send(t, cfg, notify.Message{Body: "x"})
	if err == nil {
		t.Fatalf("expected error %q for key %q, got nil", wantMsg, wantKey)
	}
	var se *notify.SettingError
	if !errors.As(err, &se) {
		t.Fatalf("error %T (%v) is not *notify.SettingError", err, err)
	}
	if se.Provider != "twilio" {
		t.Errorf("SettingError.Provider = %q, want %q", se.Provider, "twilio")
	}
	if se.Key != wantKey {
		t.Errorf("SettingError.Key = %q, want %q", se.Key, wantKey)
	}
	if se.Err == nil || se.Err.Error() != wantMsg {
		t.Errorf("SettingError.Err = %v, want %q", se.Err, wantMsg)
	}
	if strings.Contains(err.Error(), "Mk1") {
		t.Errorf("error leaks marker value %q: %v", "Mk1", err)
	}
	if rt.calls != 0 {
		t.Errorf("made %d requests, want 0", rt.calls)
	}
}

func TestDispatchHeadersAndBaseURL(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		wantURL string
	}{
		{"default empty", "", testDefaultTargetURL},
		{"whitespace-only defaults", "   \t  ", testDefaultTargetURL},
		{"regional endpoint", "https://api.dublin.ie1.twilio.com", "https://api.dublin.ie1.twilio.com/2010-04-01/Accounts/" + testAccountSID + "/Messages.json"},
		{"trimmed with trailing slash", " https://twilio.example.test/ ", "https://twilio.example.test/2010-04-01/Accounts/" + testAccountSID + "/Messages.json"},
		{"sub-path", "https://twilio.example.test/proxy/twilio/", "https://twilio.example.test/proxy/twilio/2010-04-01/Accounts/" + testAccountSID + "/Messages.json"},
		{"percent-escaped sub-path", "https://twilio.example.test/team%20ops/twilio/", "https://twilio.example.test/team%20ops/twilio/2010-04-01/Accounts/" + testAccountSID + "/Messages.json"},
		{"http scheme", "http://twilio.internal:8080", "http://twilio.internal:8080/2010-04-01/Accounts/" + testAccountSID + "/Messages.json"},
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testAccountSID+":"+testAuthToken))

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := smsCfg()
			cfg.BaseURL = tc.baseURL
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
			if raw := string(rt.lastBody); !strings.Contains(raw, "To=%2B15550100199") || !strings.Contains(raw, "From=%2B15550100100") {
				t.Errorf("expected percent-encoded + in form body, got %q", raw)
			}
			form := parseForm(t, rt.lastBody)
			if got := form.Get("To"); got != testTo {
				t.Errorf("To = %q, want %q", got, testTo)
			}
			if got := form.Get("From"); got != testFrom {
				t.Errorf("From = %q, want %q", got, testFrom)
			}
			if _, hasMSID := form["MessagingServiceSid"]; hasMSID {
				t.Errorf("unexpected MessagingServiceSid in form: %v", form)
			}
			if got := form.Get("Body"); got != "Deploy\nv1.2.3 live" {
				t.Errorf("Body = %q, want %q", got, "Deploy\nv1.2.3 live")
			}
		})
	}
}

func TestSenderModesAndAPIKeyAuth(t *testing.T) {
	t.Run("messaging service and API key", func(t *testing.T) {
		cfg := messagingServiceCfg()
		cfg.AccountSID = " " + testAccountSIDUpper + " "
		cfg.APIKeySID = " " + testAPIKeySID + " "
		cfg.AuthToken = " short "
		rt, err := send(t, cfg, notify.Message{Body: "hello"})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		wantURL := "https://api.twilio.com/2010-04-01/Accounts/" + testAccountSIDUpper + "/Messages.json"
		if got := rt.lastRequest.URL.String(); got != wantURL {
			t.Errorf("URL = %q, want %q", got, wantURL)
		}
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testAPIKeySID+":short"))
		if got := rt.lastRequest.Header.Get("Authorization"); got != wantAuth {
			t.Errorf("Authorization = %q, want %q", got, wantAuth)
		}
		form := parseForm(t, rt.lastBody)
		if got := form.Get("MessagingServiceSid"); got != testMessagingServiceSID {
			t.Errorf("MessagingServiceSid = %q, want %q", got, testMessagingServiceSID)
		}
		if _, hasFrom := form["From"]; hasFrom {
			t.Errorf("unexpected From in form: %v", form)
		}
	})

	t.Run("whatsapp pair encoding", func(t *testing.T) {
		cfg := smsCfg()
		cfg.From = testWAFrom
		cfg.To = testWATo
		rt, err := send(t, cfg, notify.Message{Body: "wa alert"})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		raw := string(rt.lastBody)
		if !strings.Contains(raw, "From=whatsapp%3A%2B15550100100") || !strings.Contains(raw, "To=whatsapp%3A%2B15550100199") {
			t.Errorf("expected encoded whatsapp: prefix and +, got %q", raw)
		}
		form := parseForm(t, rt.lastBody)
		if form.Get("From") != testWAFrom || form.Get("To") != testWATo {
			t.Errorf("got From=%q To=%q", form.Get("From"), form.Get("To"))
		}
	})

	t.Run("messaging service with whatsapp to", func(t *testing.T) {
		cfg := messagingServiceCfg()
		cfg.To = testWATo
		rt, err := send(t, cfg, notify.Message{Body: "wa ms"})
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		if got := parseForm(t, rt.lastBody).Get("To"); got != testWATo {
			t.Errorf("To = %q, want %q", got, testWATo)
		}
	})

	t.Run("valid From variants", func(t *testing.T) {
		validFroms := []string{
			"+15005550006",
			"+1234567",
			"+123456789012345",
			"123",
			"12345",
			"1234567",
			"A",
			"HermesOps11",
			"My App",
			"A+B",
			"A-B",
			"A_B",
			"A&B",
			"A.B",
			"123a456",
		}
		for _, from := range validFroms {
			t.Run(from, func(t *testing.T) {
				cfg := smsCfg()
				cfg.From = from
				rt, err := send(t, cfg, notify.Message{Body: "hi"})
				if err != nil {
					t.Fatalf("From %q rejected: %v", from, err)
				}
				if got := parseForm(t, rt.lastBody).Get("From"); got != from {
					t.Errorf("From = %q, want %q", got, from)
				}
			})
		}
	})
}

func TestConfigValidation(t *testing.T) {
	const (
		badBaseHost   = "twilio dispatch URL validation failed: invalid hostname"
		badBaseScheme = "twilio base URL must use http or https"
		dirtyBaseURL  = "twilio base URL must not contain userinfo, a query or a fragment"
		noAccountSID  = "twilio account SID is not configured"
		badAccountSID = `twilio account SID must be "AC" followed by 32 hex characters`
		noAuthToken   = "twilio auth token is not configured"
		badAuthToken  = "twilio auth token must not contain control characters"
		badAPIKeySID  = `twilio API key SID must be "SK" followed by 32 hex characters`
		noSender      = "twilio: either from or messaging_service_sid must be configured"
		bothSenders   = "twilio: messaging_service_sid must not be set when from is set"
		badFromCtrl   = "twilio from must not contain control characters"
		badFromFmt    = "twilio from must be an E.164 number, whatsapp: E.164 number, short code, or alphanumeric sender ID"
		badMSID       = `twilio messaging service SID must be "MG" followed by 32 hex characters`
		noTo          = "twilio to is not configured"
		badToCtrl     = "twilio to must not contain control characters"
		badToFmt      = "twilio to must be an E.164 number or whatsapp: E.164 number"
		waMismatch    = `twilio to and from must both use or both omit the "whatsapp:" prefix`
	)

	cases := []struct {
		name    string
		mutate  func(*Config)
		wantKey string
		wantMsg string
	}{
		{"invalid base URL parse", func(c *Config) { c.BaseURL = "://Mk1-bad" }, "base_url", badBaseHost},
		{"base URL missing scheme", func(c *Config) { c.BaseURL = "Mk1.example.test" }, "base_url", badBaseScheme},
		{"base URL non-HTTP scheme", func(c *Config) { c.BaseURL = "ftp://Mk1.example.test" }, "base_url", badBaseScheme},
		{"base URL missing host", func(c *Config) { c.BaseURL = "https:///Mk1" }, "base_url", badBaseScheme},
		{"base URL userinfo", func(c *Config) { c.BaseURL = "https://u:Mk1@twilio.example.test" }, "base_url", dirtyBaseURL},
		{"base URL query", func(c *Config) { c.BaseURL = "https://twilio.example.test?k=Mk1" }, "base_url", dirtyBaseURL},
		{"base URL bare question mark", func(c *Config) { c.BaseURL = "https://twilio.example.test?" }, "base_url", dirtyBaseURL},
		{"base URL fragment", func(c *Config) { c.BaseURL = "https://twilio.example.test/#Mk1" }, "base_url", dirtyBaseURL},
		{"base URL bare hash", func(c *Config) { c.BaseURL = "https://twilio.example.test#" }, "base_url", dirtyBaseURL},

		{"empty account SID", func(c *Config) { c.AccountSID = "  \t " }, "account_sid", noAccountSID},
		{"account SID SK prefix", func(c *Config) { c.AccountSID = "SK00000000000000000000000000000Mk1" }, "account_sid", badAccountSID},
		{"account SID MG prefix", func(c *Config) { c.AccountSID = "MG00000000000000000000000000000Mk1" }, "account_sid", badAccountSID},
		{"account SID short", func(c *Config) { c.AccountSID = "AC0000Mk1" }, "account_sid", badAccountSID},
		{"account SID non-hex", func(c *Config) { c.AccountSID = "AC00000000000000000000000000000Mk1" }, "account_sid", badAccountSID},
		{"account SID path injection", func(c *Config) { c.AccountSID = "AC00000000000000000000000000000001/Mk1" }, "account_sid", badAccountSID},

		{"empty auth token", func(c *Config) { c.AuthToken = " \t " }, "auth_token", noAuthToken},
		{"auth token control char", func(c *Config) { c.AuthToken = "Mk1\ntoken" }, "auth_token", badAuthToken},

		{"API key SID AC prefix", func(c *Config) { c.APIKeySID = "AC00000000000000000000000000000001" }, "api_key_sid", badAPIKeySID},
		{"API key SID MG prefix", func(c *Config) { c.APIKeySID = "MG00000000000000000000000000000003" }, "api_key_sid", badAPIKeySID},
		{"API key SID non-hex", func(c *Config) { c.APIKeySID = "SK00000000000000000000000000000Mk1" }, "api_key_sid", badAPIKeySID},

		{"neither from nor messaging service", func(c *Config) { c.From = "  "; c.MessagingServiceSID = " " }, "from", noSender},
		{"both from and messaging service", func(c *Config) { c.MessagingServiceSID = testMessagingServiceSID }, "from", bothSenders},
		{"both from and invalid messaging service reports from", func(c *Config) { c.MessagingServiceSID = "Mk1" }, "from", bothSenders},

		{"from control char", func(c *Config) { c.From = "Mk1\nOps" }, "from", badFromCtrl},
		{"from 2-digit short code", func(c *Config) { c.From = "12" }, "from", badFromFmt},
		{"from 8-digit no plus no letter", func(c *Config) { c.From = "12345678" }, "from", badFromFmt},
		{"from truncated E.164", func(c *Config) { c.From = "+123456" }, "from", badFromFmt},
		{"from leading zero E.164", func(c *Config) { c.From = "+0123456" }, "from", badFromFmt},
		{"from overlong E.164", func(c *Config) { c.From = "+1234567890123456" }, "from", badFromFmt},
		{"from symbols only", func(c *Config) { c.From = "---" }, "from", badFromFmt},
		{"from digits and space only", func(c *Config) { c.From = "123 456" }, "from", badFromFmt},
		{"from alpha over 11 chars", func(c *Config) { c.From = "HermesOps123" }, "from", badFromFmt},
		{"from exclamation", func(c *Config) { c.From = "Mk1!" }, "from", badFromFmt},
		{"from at sign", func(c *Config) { c.From = "Mk1@ops" }, "from", badFromFmt},
		{"from colon", func(c *Config) { c.From = "Mk1:ops" }, "from", badFromFmt},
		{"from slash", func(c *Config) { c.From = "Mk1/ops" }, "from", badFromFmt},
		{"from non-ASCII letter", func(c *Config) { c.From = "Café" }, "from", badFromFmt},
		{"from uppercase whatsapp prefix", func(c *Config) { c.From = "WHATSAPP:+15550100100" }, "from", badFromFmt},
		{"from whatsapp non-E164", func(c *Config) { c.From = "whatsapp:Mk1" }, "from", badFromFmt},

		{"messaging service SID wrong prefix", func(c *Config) { c.From = ""; c.MessagingServiceSID = "AC00000000000000000000000000000001" }, "messaging_service_sid", badMSID},
		{"messaging service SID non-hex", func(c *Config) { c.From = ""; c.MessagingServiceSID = "MG00000000000000000000000000000Mk1" }, "messaging_service_sid", badMSID},

		{"empty to", func(c *Config) { c.To = "  " }, "to", noTo},
		{"to control char", func(c *Config) { c.To = "+15550100199\nMk1" }, "to", badToCtrl},
		{"to missing plus", func(c *Config) { c.To = "15550100199" }, "to", badToFmt},
		{"to short code", func(c *Config) { c.To = "12345" }, "to", badToFmt},
		{"to alphanumeric", func(c *Config) { c.To = "Mk1Ops" }, "to", badToFmt},
		{"to truncated E.164", func(c *Config) { c.To = "+123456" }, "to", badToFmt},
		{"to leading zero E.164", func(c *Config) { c.To = "+05550100199" }, "to", badToFmt},
		{"to overlong E.164", func(c *Config) { c.To = "+1234567890123456" }, "to", badToFmt},
		{"to uppercase whatsapp prefix", func(c *Config) { c.To = "WHATSAPP:+15550100199" }, "to", badToFmt},
		{"to whatsapp non-E164", func(c *Config) { c.To = "whatsapp:15550100199" }, "to", badToFmt},
		{"whatsapp mismatch from only", func(c *Config) { c.From = testWAFrom; c.To = testTo }, "to", waMismatch},
		{"whatsapp mismatch to only", func(c *Config) { c.From = testFrom; c.To = testWATo }, "to", waMismatch},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := smsCfg()
			tc.mutate(&cfg)
			wantSettingError(t, cfg, tc.wantKey, tc.wantMsg)
		})
	}
}

func TestTemplatesAndBodyLimits(t *testing.T) {
	t.Run("minimal and detailed identical and omit Data", func(t *testing.T) {
		msg := notify.Message{
			Title:     "Alert",
			Body:      "disk full",
			EventType: "infra.disk",
			Timestamp: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
			Data:      map[string]any{"secret_host": "db-internal-01"},
		}
		var bodies []string
		for _, sel := range []string{"", "minimal", "detailed"} {
			cfg := smsCfg()
			cfg.Template = sel
			rt, err := send(t, cfg, msg)
			if err != nil {
				t.Fatalf("selector %q: %v", sel, err)
			}
			body := parseForm(t, rt.lastBody).Get("Body")
			if body != "Alert\ndisk full" {
				t.Errorf("selector %q body = %q, want %q", sel, body, "Alert\ndisk full")
			}
			if strings.Contains(body, "db-internal-01") || strings.Contains(body, "infra.disk") {
				t.Errorf("selector %q leaked metadata into SMS body: %q", sel, body)
			}
			bodies = append(bodies, body)
		}
		if bodies[0] != bodies[1] || bodies[1] != bodies[2] {
			t.Errorf("bodies differ: %q", bodies)
		}
	})

	t.Run("title and body combinations", func(t *testing.T) {
		cases := []struct {
			name string
			msg  notify.Message
			want string
		}{
			{"title only", notify.Message{Title: "Only Title"}, "Only Title"},
			{"body only", notify.Message{Body: "Only Body"}, "Only Body"},
			{"whitespace title ignored", notify.Message{Title: "  \t\n ", Body: "Body"}, "Body"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rt, err := send(t, smsCfg(), tc.msg)
				if err != nil {
					t.Fatalf("Send: %v", err)
				}
				if got := parseForm(t, rt.lastBody).Get("Body"); got != tc.want {
					t.Errorf("Body = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("custom templates", func(t *testing.T) {
		cases := []struct {
			name string
			tmpl string
			msg  notify.Message
			want string
		}{
			{
				name: "body verbatim without title",
				tmpl: `{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}`,
				msg:  notify.Message{Title: "Ignored", Body: "Raw body"},
				want: "Raw body",
			},
			{
				name: "message and title combined",
				tmpl: `{"message": {{toJSON .Message}}, "title": {{toJSON .Title}}}`,
				msg:  notify.Message{Title: "Head", Body: "Text"},
				want: "Head\nText",
			},
			{
				name: "null body treated as unset",
				tmpl: `{"body": null, "message": "ok", "title": null}`,
				msg:  notify.Message{},
				want: "ok",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rt, err := send(t, customCfg(smsCfg(), tc.tmpl), tc.msg)
				if err != nil {
					t.Fatalf("Send: %v", err)
				}
				if got := parseForm(t, rt.lastBody).Get("Body"); got != tc.want {
					t.Errorf("Body = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("UTF-16 body length boundary", func(t *testing.T) {
		emoji := "😀" // 2 UTF-16 code units
		cases := []struct {
			name   string
			msg    notify.Message
			wantOK bool
		}{
			{"1600 ASCII accepted", notify.Message{Body: strings.Repeat("a", 1600)}, true},
			{"1601 ASCII rejected", notify.Message{Body: strings.Repeat("a", 1601)}, false},
			{"800 emoji accepted", notify.Message{Body: strings.Repeat(emoji, 800)}, true},
			{"801 emoji rejected", notify.Message{Body: strings.Repeat(emoji, 801)}, false},
			{"title pushes over 1600 rejected", notify.Message{Title: "T", Body: strings.Repeat("a", 1599)}, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rt, err := send(t, smsCfg(), tc.msg)
				if tc.wantOK {
					if err != nil {
						t.Fatalf("Send: %v", err)
					}
					if rt.calls != 1 {
						t.Errorf("calls = %d, want 1", rt.calls)
					}
					return
				}
				const wantErr = "twilio message body exceeds 1600 UTF-16 code units"
				if err == nil || err.Error() != wantErr {
					t.Fatalf("err = %v, want %q", err, wantErr)
				}
				if rt.calls != 0 {
					t.Errorf("calls = %d, want 0", rt.calls)
				}
			})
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
			{"JSON null", `null`, "twilio payload must be a JSON object"},
			{"JSON array", `["hi"]`, "invalid JSON payload"},
			{"disallowed to", `{"to": "+15550100111", "message": "hi"}`, `twilio payload key "to" is not allowed (allowed: body, message, title)`},
			{"disallowed from", `{"from": "+15550100111", "message": "hi"}`, `twilio payload key "from" is not allowed (allowed: body, message, title)`},
			{"disallowed messaging_service_sid", `{"messaging_service_sid": "MG00000000000000000000000000000003", "message": "hi"}`, `twilio payload key "messaging_service_sid" is not allowed (allowed: body, message, title)`},
			{"disallowed media_url", `{"media_url": "https://example.test/a.png", "message": "hi"}`, `twilio payload key "media_url" is not allowed (allowed: body, message, title)`},
			{"disallowed status_callback", `{"status_callback": "https://example.test/cb", "message": "hi"}`, `twilio payload key "status_callback" is not allowed (allowed: body, message, title)`},
			{"disallowed sorted first", `{"to": "x", "media_url": "y", "message": "hi"}`, `twilio payload key "media_url" is not allowed (allowed: body, message, title)`},
			{"non-string body", `{"body": 42}`, `twilio payload "body" must be a string`},
			{"non-string message", `{"message": true}`, `twilio payload "message" must be a string`},
			{"non-string title", `{"message": "hi", "title": ["t"]}`, `twilio payload "title" must be a string`},
			{"both body and message", `{"body": "a", "message": "b"}`, `twilio payload must not set both "body" and "message"`},
			{"neither body nor message", `{"title": "only"}`, "twilio payload must include a 'body' or 'message' field"},
			{"both null", `{"body": null, "message": null}`, "twilio payload must include a 'body' or 'message' field"},
			{"blank body", `{"body": "  \t\n "}`, "twilio message body is empty"},
			{"blank message and whitespace title", `{"message": "", "title": "   "}`, "twilio message body is empty"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rt, err := send(t, customCfg(smsCfg(), tc.tmpl), notify.Message{})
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

func TestRetries(t *testing.T) {
	for name, tc := range map[string]struct {
		statuses []int
		calls    int
		ok       bool
	}{
		"429 then 201": {[]int{429, 201}, 2, true},
		"500":          {[]int{500, 201}, 1, false},
		"502":          {[]int{502, 201}, 1, false},
		"503":          {[]int{503, 201}, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			rt := &capturingRoundTripper{statuses: tc.statuses, maxCalls: 5}
			err := New(smsCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"})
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
			return response(http.StatusCreated, `{"sid":"SM00000000000000000000000000000000","status":"queued"}`), nil
		})
		if err := New(smsCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Fatalf("dial failure should be retried: %v", err)
		}
		if calls != 2 {
			t.Errorf("calls = %d, want 2", calls)
		}
	})
}

func TestResponsesAndSecretRedaction(t *testing.T) {
	sendWith := func(t *testing.T, cfg Config, status int, body string) error {
		t.Helper()
		rt := &capturingRoundTripper{statuses: []int{status}, respBody: body, maxCalls: 3}
		return New(cfg, newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"})
	}

	t.Run("2xx success bodies", func(t *testing.T) {
		for _, body := range []string{
			``,
			`{}`,
			`{"sid":"SM00000000000000000000000000000000","status":"queued","error_code":null}`,
			`{"status":"accepted"}`,
			`{"status":"sending"}`,
			`{"status":"sent"}`,
			`{"status":"delivered"}`,
			`{"error_code":0}`,
			`{"error_code":""}`,
			`{"error_code":"0"}`,
			`{"error_code":"foo"}`,
			`{"error_code":false}`,
			`[]`,
			`<html>ok</html>`,
		} {
			if err := sendWith(t, smsCfg(), http.StatusCreated, body); err != nil {
				t.Errorf("%q: %v", body, err)
			}
		}
	})

	t.Run("2xx rejections do not echo error_message", func(t *testing.T) {
		for _, body := range []string{
			`{"status":"failed","error_message":"secret detail for +15550100199"}`,
			`{"status":"FAILED","error_message":"secret detail"}`,
			`{"status":" undelivered ","error_message":"secret detail"}`,
			`{"status":"queued","error_code":30007,"error_message":"secret detail"}`,
			`{"status":"queued","error_code":"30007","error_message":"secret detail"}`,
			`{"status":"queued","error_code":" 30007 ","error_message":"secret detail"}`,
		} {
			err := sendWith(t, smsCfg(), http.StatusCreated, body)
			if err == nil || err.Error() != rejectedText {
				t.Errorf("%s: got %v, want %q", body, err, rejectedText)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Errorf("%s: error echoed error_message: %v", body, err)
			}
		}
	})

	t.Run("2xx incomplete body counts as sent", func(t *testing.T) {
		const rejection = `{"status":"failed"}`
		cases := map[string]struct {
			after func() io.Reader
		}{
			"read error": {func() io.Reader {
				return iotest.ErrReader(errors.New("reset"))
			}},
			"over size limit": {func() io.Reader {
				return strings.NewReader(strings.Repeat(" ", transport.MaxResponseBodyBytes))
			}},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				calls := 0
				rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
					calls++
					resp := response(http.StatusCreated, "")
					resp.Body = io.NopCloser(io.MultiReader(strings.NewReader(rejection), tc.after()))
					return resp, nil
				})
				if err := New(smsCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
					t.Errorf("got %v, want nil", err)
				}
				if calls != 1 {
					t.Errorf("calls = %d, want 1", calls)
				}
			})
		}
	})

	t.Run("400 message hint surfaced and wrapped", func(t *testing.T) {
		err := sendWith(t, smsCfg(), http.StatusBadRequest, `{"code":21211,"message":"invalid_payload"}`)
		if err == nil || !strings.HasPrefix(err.Error(), "failed to send twilio notification: ") || errors.Unwrap(err) == nil {
			t.Fatalf("got %v", err)
		}
		if !strings.Contains(err.Error(), "invalid_payload") {
			t.Errorf("expected message hint in %q", err.Error())
		}
	})

	t.Run("400 echoing secrets or identifiers withholds excerpt", func(t *testing.T) {
		cfg := messagingServiceCfg()
		cfg.APIKeySID = testAPIKeySID
		cfg.AuthToken = "Tw7p"
		authHeader := "Basic " + base64.StdEncoding.EncodeToString([]byte(testAPIKeySID+":Tw7p"))

		for _, echo := range []string{
			"Tw7p",
			authHeader,
			testTo,
			testAccountSID,
			testAPIKeySID,
			testMessagingServiceSID,
		} {
			body, err := json.Marshal(map[string]any{"code": 21211, "message": "bad value: " + echo})
			if err != nil {
				t.Fatal(err)
			}
			got := sendWith(t, cfg, http.StatusBadRequest, string(body))
			want := "failed to send twilio notification: provider returned status 400"
			if got == nil || got.Error() != want {
				t.Errorf("echo %q: got %v, want %q", echo, got, want)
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
		return response(http.StatusCreated, ""), nil
	})
	for _, tc := range []struct {
		ctx  context.Context
		want error
	}{
		{cancelled, context.Canceled},
		{expired, context.DeadlineExceeded},
	} {
		err := New(smsCfg(), newTestWrapper(rt, 3)).Send(tc.ctx, notify.Message{Body: "x"})
		if !errors.Is(err, tc.want) {
			t.Errorf("got %v, want %v", err, tc.want)
		}
	}
}
