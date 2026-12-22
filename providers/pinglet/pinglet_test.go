package pinglet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

const testKey = "pinglet_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type capturingRoundTripper struct {
	lastRequest *http.Request
	lastBody    []byte
	statuses    []int // consumed in order; last one repeats
	respBody    string
	calls       int
}

func (c *capturingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	c.calls++
	c.lastRequest = req
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		c.lastBody = b
	}
	status := http.StatusOK
	if len(c.statuses) > 0 {
		idx := c.calls - 1
		if idx >= len(c.statuses) {
			idx = len(c.statuses) - 1
		}
		status = c.statuses[idx]
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(c.respBody)),
		Header:     make(http.Header),
	}, nil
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

func validCfg() Config {
	return Config{Namespace: "acme", Topic: "alerts", APIKey: testKey}
}

func send(t *testing.T, cfg Config, msg notify.Message) (*capturingRoundTripper, error) {
	t.Helper()
	rt := &capturingRoundTripper{}
	err := New(cfg, newTestWrapper(rt, 1)).Send(context.Background(), msg)
	return rt, err
}

func TestSendRejectsMissingRequiredFields(t *testing.T) {
	tests := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"namespace", func(c *Config) { c.Namespace = " " }, "pinglet namespace is not configured"},
		{"topic", func(c *Config) { c.Topic = "" }, "pinglet topic is not configured"},
		{"key", func(c *Config) { c.APIKey = "" }, "pinglet API key is not configured"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCfg()
			tt.mut(&cfg)
			rt, err := send(t, cfg, notify.Message{Body: "x"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
			if rt.calls != 0 {
				t.Fatal("no request should be made")
			}
		})
	}
}

func TestTopicGrammar(t *testing.T) {
	valid := []string{"a", "prod-errors", "a_b", "a1", strings.Repeat("a", 32), "0"}
	invalid := []string{"", strings.Repeat("a", 33), "Upper", "-a", "a-", "_a", "a_", "a/b", "a b", "..", "a.b", "é"}
	for _, topic := range valid {
		cfg := validCfg()
		cfg.Topic = topic
		if _, err := send(t, cfg, notify.Message{Body: "x"}); err != nil {
			t.Errorf("topic %q should be valid: %v", topic, err)
		}
	}
	for _, topic := range invalid {
		cfg := validCfg()
		cfg.Topic = topic
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err == nil || rt.calls != 0 {
			t.Errorf("topic %q should be rejected without a request (err=%v)", topic, err)
		}
	}
}

func TestNamespaceValidation(t *testing.T) {
	for _, ns := range []string{"acme", "a.b", "my-team_1"} {
		cfg := validCfg()
		cfg.Namespace = ns
		if _, err := send(t, cfg, notify.Message{Body: "x"}); err != nil {
			t.Errorf("namespace %q should be accepted: %v", ns, err)
		}
	}
	for _, ns := range []string{"a/b", "a b", "a\tb", "a\nb", "a\x00b", ".", ".."} {
		cfg := validCfg()
		cfg.Namespace = ns
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err == nil || rt.calls != 0 {
			t.Errorf("namespace %q should be rejected without a request (err=%v)", ns, err)
		}
	}
}

func TestPriorityLevelEnums(t *testing.T) {
	for _, v := range []string{"silent", "NORMAL", "Urgent"} {
		cfg := validCfg()
		cfg.Priority = v
		if _, err := send(t, cfg, notify.Message{Body: "x"}); err != nil {
			t.Errorf("priority %q: %v", v, err)
		}
	}
	for _, v := range []string{"info", "SUCCESS", "Warning", "error"} {
		cfg := validCfg()
		cfg.Level = v
		if _, err := send(t, cfg, notify.Message{Body: "x"}); err != nil {
			t.Errorf("level %q: %v", v, err)
		}
	}
	cfg := validCfg()
	cfg.Priority = "high"
	if _, err := send(t, cfg, notify.Message{Body: "x"}); err == nil {
		t.Error("bad priority should fail")
	}
	cfg = validCfg()
	cfg.Level = "fatal"
	if _, err := send(t, cfg, notify.Message{Body: "x"}); err == nil {
		t.Error("bad level should fail")
	}
}

func TestRequestShape(t *testing.T) {
	rt, err := send(t, validCfg(), notify.Message{Body: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	r := rt.lastRequest
	if r.Method != http.MethodPost {
		t.Errorf("method %s", r.Method)
	}
	if got := r.URL.String(); got != "https://pinglet.dev/acme/alerts" {
		t.Errorf("url %s", got)
	}
	if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
		t.Errorf("auth %q", got)
	}
	if r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("content-type %q", r.Header.Get("Content-Type"))
	}
	if r.Header.Get("User-Agent") == "" {
		t.Error("missing user agent")
	}
}

func TestBaseURL(t *testing.T) {
	for _, base := range []string{"https://pinglet.example.test", "https://pinglet.example.test/"} {
		cfg := validCfg()
		cfg.BaseURL = base
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		if got := rt.lastRequest.URL.String(); got != "https://pinglet.example.test/acme/alerts" {
			t.Errorf("%s -> %s", base, got)
		}
	}
	for _, base := range []string{
		"https://pinglet.example.test?x=1",
		"https://pinglet.example.test/#frag",
		"https://zed:hunter2@pinglet.example.test",
		"://bad",
	} {
		cfg := validCfg()
		cfg.BaseURL = base
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err == nil || rt.calls != 0 {
			t.Errorf("base %q should be rejected without a request (err=%v)", base, err)
			continue
		}
		if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), testKey) {
			t.Errorf("error leaks credentials: %v", err)
		}
	}
}

func TestBaseURLUserinfoRejectedEvenIfPassedThrough(t *testing.T) {
	// Defense in depth: even if a caller-built wrapper passes userinfo
	// through, no request is made and credentials are not echoed.
	rt := &capturingRoundTripper{}
	cfg := validCfg()
	cfg.BaseURL = "https://zed:hunter2@pinglet.example.test"
	err := New(cfg, newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || rt.calls != 0 {
		t.Fatalf("expected rejection with no request, err=%v calls=%d", err, rt.calls)
	}
	if strings.Contains(err.Error(), "zed") || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error leaks userinfo: %v", err)
	}
}

func TestPayloadMinimal(t *testing.T) {
	rt, err := send(t, validCfg(), notify.Message{Title: "T", Body: "B", EventType: "e", Data: map[string]any{"k": "v"}})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(rt.lastBody, &got); err != nil {
		t.Fatalf("invalid JSON %s: %v", rt.lastBody, err)
	}
	if len(got) != 2 || got["message"] != "B" || got["title"] != "T" {
		t.Errorf("payload %s", rt.lastBody)
	}
}

func TestPayloadMinimalEmptyTitleOmitsTitle(t *testing.T) {
	rt, err := send(t, validCfg(), notify.Message{Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(rt.lastBody, &got); err != nil {
		t.Fatalf("invalid JSON %s: %v", rt.lastBody, err)
	}
	if _, ok := got["title"]; ok || got["message"] != "B" || len(got) != 1 {
		t.Errorf("payload %s", rt.lastBody)
	}
}

func TestPayloadDetailed(t *testing.T) {
	cfg := validCfg()
	cfg.Template = "detailed"
	rt, err := send(t, cfg, notify.Message{Title: "T", Body: "B", Data: map[string]any{"k": "v"}})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(rt.lastBody, &got); err != nil {
		t.Fatal(err)
	}
	data, _ := got["data"].(map[string]any)
	if got["title"] != "T" || got["message"] != "B" || data["k"] != "v" {
		t.Errorf("payload %s", rt.lastBody)
	}
	if _, ok := got["time"]; ok {
		t.Error("time must not be sent")
	}
	if _, ok := got["event"]; ok {
		t.Error("event must not be sent")
	}

	rt, err = send(t, cfg, notify.Message{Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	if err := json.Unmarshal(rt.lastBody, &got); err != nil {
		t.Fatalf("invalid JSON %s: %v", rt.lastBody, err)
	}
	if _, ok := got["title"]; ok {
		t.Error("empty title must be omitted in detailed template")
	}
}

func TestCustomTemplate(t *testing.T) {
	cfg := validCfg()
	cfg.Template = "custom"
	cfg.CustomTemplate = `{"message": {{toJSON .Message}}, "priority": "urgent"}`
	cfg.Priority = "silent"
	cfg.Level = "error"
	rt, err := send(t, cfg, notify.Message{Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(rt.lastBody, &got)
	if got["priority"] != "urgent" {
		t.Errorf("template priority must win: %s", rt.lastBody)
	}
	if got["level"] != "error" {
		t.Errorf("config level must be injected: %s", rt.lastBody)
	}
}

func TestConfigPriorityLevelInjected(t *testing.T) {
	cfg := validCfg()
	cfg.Priority = "URGENT"
	cfg.Level = "Warning"
	rt, err := send(t, cfg, notify.Message{Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(rt.lastBody, &got)
	if got["priority"] != "urgent" || got["level"] != "warning" {
		t.Errorf("payload %s", rt.lastBody)
	}
}

func TestBodyAliasAccepted(t *testing.T) {
	cfg := validCfg()
	cfg.Template = "custom"
	cfg.CustomTemplate = `{"body": {{toJSON .Message}}}`
	if _, err := send(t, cfg, notify.Message{Body: "B"}); err != nil {
		t.Fatalf("body alias should be accepted: %v", err)
	}
}

func TestCustomTemplateRejections(t *testing.T) {
	tests := []struct {
		name, tmpl, want string
	}{
		{"missing message", `{"foo": "bar"}`, "must include a 'message' field"},
		{"empty message", `{"message": ""}`, "must include a 'message' field"},
		{"non-string message", `{"message": 5}`, "must include a 'message' field"},
		{"numeric priority", `{"message": "x", "priority": 3}`, "priority"},
		{"bad priority", `{"message": "x", "priority": "high"}`, "priority"},
		{"non-string level", `{"message": "x", "level": 1}`, "level"},
		{"bad level", `{"message": "x", "level": "fatal"}`, "level"},
		{"not json", `not json`, "invalid JSON payload"},
		{"bad template", `{{.Unclosed`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCfg()
			cfg.Template = "custom"
			cfg.CustomTemplate = tt.tmpl
			rt, err := send(t, cfg, notify.Message{Body: "x"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
			if rt.calls != 0 {
				t.Error("no request expected")
			}
			if strings.Contains(err.Error(), testKey) {
				t.Error("error leaks key")
			}
		})
	}
}

func TestStatusBehavior(t *testing.T) {
	for _, code := range []int{200, 201, 202} {
		rt := &capturingRoundTripper{statuses: []int{code}}
		if err := New(validCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Errorf("%d should succeed: %v", code, err)
		}
	}

	rt := &capturingRoundTripper{statuses: []int{429, 200}}
	if err := New(validCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatalf("429 then 200: %v", err)
	}
	if rt.calls != 2 {
		t.Errorf("calls %d", rt.calls)
	}

	rt = &capturingRoundTripper{statuses: []int{500}}
	if err := New(validCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err == nil {
		t.Error("persistent 500 should fail")
	}
	if rt.calls != 3 {
		t.Errorf("500 should retry: calls %d", rt.calls)
	}

	for _, code := range []int{400, 401, 402, 403, 404, 413} {
		rt := &capturingRoundTripper{statuses: []int{code}}
		err := New(validCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"})
		want := fmt.Sprintf("provider returned status %d", code)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: want %q, got %v", code, want, err)
		}
		if rt.calls != 1 {
			t.Errorf("%d: expected exactly one attempt, got %d", code, rt.calls)
		}
		if err != nil && !strings.Contains(err.Error(), "failed to send pinglet notification") {
			t.Errorf("%d: error not wrapped: %v", code, err)
		}
	}
}

func TestSecretHygiene(t *testing.T) {
	// 401 with a normal body.
	rt := &capturingRoundTripper{statuses: []int{401}, respBody: `{"error":"invalid or revoked key"}`}
	err := New(validCfg(), newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || strings.Contains(err.Error(), testKey) {
		t.Errorf("401 error must exist and not contain key: %v", err)
	}

	// Transport failure.
	failing := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed for Bearer " + testKey)
	})
	err = New(validCfg(), newTestWrapper(failing, 1)).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || strings.Contains(err.Error(), testKey) {
		t.Errorf("transport error must exist and not contain key: %v", err)
	}

	// Invalid template.
	cfg := validCfg()
	cfg.Template = "custom"
	cfg.CustomTemplate = `{{.Unclosed`
	_, err = send(t, cfg, notify.Message{Body: "x"})
	if err == nil || strings.Contains(err.Error(), testKey) {
		t.Errorf("template error must exist and not contain key: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSuccessBodyNotEchoed(t *testing.T) {
	body := `{"message_id":"m1","url":"https://pinglet.dev/s/SHARELINK","note":"` + testKey + `"}`

	t.Run("2xx returns nil", func(t *testing.T) {
		rt := &capturingRoundTripper{statuses: []int{200}, respBody: body}
		if err := New(validCfg(), newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Fatalf("2xx must return nil: %v", err)
		}
	})

	t.Run("later failure never contains earlier 2xx body", func(t *testing.T) {
		rt := &capturingRoundTripper{statuses: []int{200, 500}, respBody: body}
		c := New(validCfg(), newTestWrapper(rt, 1))
		if err := c.Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Fatalf("first send: %v", err)
		}
		rt.respBody = `{"error":"boom"}`
		err := c.Send(context.Background(), notify.Message{Body: "x"})
		if err == nil {
			t.Fatal("expected error")
		}
		for _, s := range []string{"SHARELINK", testKey, "m1"} {
			if strings.Contains(err.Error(), s) {
				t.Errorf("error contains 2xx body text %q: %v", s, err)
			}
		}
	})
}

func Test4xxHintHygiene(t *testing.T) {
	// Provider-supplied hints are surfaced (module does not scrub them,
	// matching every other provider), but a normal 401 body carries no key.
	rt := &capturingRoundTripper{statuses: []int{401}, respBody: `{"message":"invalid key"}`}
	err := New(validCfg(), newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "invalid key") {
		t.Fatalf("expected hint in error, got %v", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("error leaks key: %v", err)
	}
}

func TestSSRFValidatorRejection(t *testing.T) {
	rt := &capturingRoundTripper{}
	w := transport.NewWrapper(
		transport.WithURLValidator(func(string, bool) (string, error) { return "", errors.New("blocked") }),
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
	)
	err := New(validCfg(), w).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || rt.calls != 0 {
		t.Fatalf("expected rejection and no request, err=%v calls=%d", err, rt.calls)
	}
}

// TestNamespaceRejectsReservedCharacters covers the unreserved-only rule:
// the transport escapes the request path twice, so anything needing
// percent-escaping must be rejected before a request is built.
func TestNamespaceRejectsReservedCharacters(t *testing.T) {
	bad := []string{"a b", "a%b", "a%b?c", "a?b", "a#b", "a/b", "a\tb", "a\nb", "a\x00b", ".", "..", "a\u00e9"}
	for _, ns := range bad {
		cfg := validCfg()
		cfg.Namespace = ns
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err == nil || rt.calls != 0 {
			t.Errorf("namespace %q should be rejected without a request (err=%v)", ns, err)
		}
	}
	for _, ns := range []string{"team-1", "a.b", "A_b~c"} {
		cfg := validCfg()
		cfg.Namespace = ns
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err != nil {
			t.Errorf("namespace %q should be accepted: %v", ns, err)
			continue
		}
		if got := rt.lastRequest.URL.Path; !strings.HasPrefix(got, "/"+ns+"/") {
			t.Errorf("namespace %q: path %q not verbatim", ns, got)
		}
	}
}

// TestCrossHostRedirectDoesNotForwardAuthorization verifies, with the
// standard-library client, that the API key is not delivered to a second
// host after a cross-host redirect (spec section 5 item 9). A 307 or 308 is
// followed; a 302 would turn the POST into a GET, so it is refused and the
// second host is never contacted. A same-host redirect is the control
// proving the detector sees Authorization when it is forwarded.
func TestCrossHostRedirectDoesNotForwardAuthorization(t *testing.T) {
	newWrapper := func() *transport.Wrapper {
		return transport.NewWrapper(
			transport.WithURLValidator(passthroughValidator),
			transport.WithAllowHTTP(true),
			transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{} }),
			transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
		)
	}

	for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		var secondHits int32
		var gotAuth, gotHost atomic.Value
		second := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&secondHits, 1)
			gotAuth.Store(r.Header.Get("Authorization"))
			gotHost.Store(r.Host)
		}))
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+testKey {
				t.Error("first host did not receive the key")
			}
			http.Redirect(w, r, strings.Replace(second.URL, "127.0.0.1", "localhost", 1)+"/x", code)
		}))

		cfg := validCfg()
		cfg.BaseURL = first.URL
		err := New(cfg, newWrapper()).Send(context.Background(), notify.Message{Body: "x"})
		first.Close()
		second.Close()

		if code == http.StatusFound {
			if n := atomic.LoadInt32(&secondHits); err == nil || n != 0 {
				t.Fatalf("redirect %d: second host hit %d times, want 0 and an error (err=%v)", code, n, err)
			}
			continue
		}
		if n := atomic.LoadInt32(&secondHits); err != nil || n != 1 {
			t.Fatalf("redirect %d: second host hit %d times, want 1 (err=%v)", code, n, err)
		}
		if a, _ := gotAuth.Load().(string); a != "" {
			t.Fatalf("redirect %d: Authorization forwarded to second host: %q", code, a)
		}
		if h, _ := gotHost.Load().(string); !strings.HasPrefix(h, "localhost:") {
			t.Fatalf("redirect %d: second host saw Host %q", code, h)
		}
	}

	// Control: same-host redirect to a different path keeps Authorization.
	var sameAuth atomic.Value
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			sameAuth.Store(r.Header.Get("Authorization"))
			return
		}
		http.Redirect(w, r, srv.URL+"/moved", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	cfg := validCfg()
	cfg.BaseURL = srv.URL
	if err := New(cfg, newWrapper()).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatalf("same-host control: %v", err)
	}
	if a, _ := sameAuth.Load().(string); a != "Bearer "+testKey {
		t.Fatalf("same-host control: Authorization = %q, want it forwarded", a)
	}
}

func TestDetailedTemplateDataGuard(t *testing.T) {
	cfg := validCfg()
	cfg.Template = "detailed"
	cases := []struct {
		name     string
		msg      notify.Message
		wantKeys []string
	}{
		{"nil data no title", notify.Message{Body: "B"}, []string{"message"}},
		{"nil data title", notify.Message{Title: "T", Body: "B"}, []string{"message", "title"}},
		{"empty map no title", notify.Message{Body: "B", Data: map[string]any{}}, []string{"message"}},
		{"empty map title", notify.Message{Title: "T", Body: "B", Data: map[string]any{}}, []string{"message", "title"}},
		{"data no title", notify.Message{Body: "B", Data: map[string]any{"k": "v"}}, []string{"data", "message"}},
		{"data title", notify.Message{Title: "T", Body: "B", Data: map[string]any{"k": "v", "n": 1.0, "b": true}}, []string{"data", "message", "title"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt, err := send(t, cfg, tc.msg)
			if err != nil {
				t.Fatal(err)
			}
			if !json.Valid(rt.lastBody) {
				t.Fatalf("invalid JSON %s", rt.lastBody)
			}
			var got map[string]any
			if err := json.Unmarshal(rt.lastBody, &got); err != nil {
				t.Fatal(err)
			}
			keys := make([]string, 0, len(got))
			for k := range got {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if !reflect.DeepEqual(keys, tc.wantKeys) {
				t.Errorf("keys %v, want %v (body %s)", keys, tc.wantKeys, rt.lastBody)
			}
			if len(tc.msg.Data) == 0 && strings.Contains(string(rt.lastBody), `"data"`) {
				t.Errorf("data must be omitted: %s", rt.lastBody)
			}
			if len(tc.msg.Data) > 0 {
				if d, _ := got["data"].(map[string]any); !reflect.DeepEqual(d, tc.msg.Data) {
					t.Errorf("data %v, want %v", got["data"], tc.msg.Data)
				}
			}
		})
	}
}

func TestPayloadInjectionEscaping(t *testing.T) {
	hostile := []string{
		`"},"level":"urgent"`,
		`x"},"level":"urgent","priority":"max","extra":{"a":"`,
		"line1\nline2\r\n\ttab",
		"sep\u2028and\u2029para",
		`quote " backslash \ end \\`,
		`</script><script>alert(1)</script>`,
		"nul\x00byte",
		"emoji \U0001F600 \u00e9 \u4e2d",
	}
	for _, tmpl := range []string{"minimal", "detailed"} {
		for i, s := range hostile {
			t.Run(fmt.Sprintf("%s/%d", tmpl, i), func(t *testing.T) {
				cfg := validCfg()
				cfg.Template = tmpl
				rt, err := send(t, cfg, notify.Message{Title: s, Body: s})
				if err != nil {
					t.Fatal(err)
				}
				if !json.Valid(rt.lastBody) {
					t.Fatalf("invalid JSON %q", rt.lastBody)
				}
				var got map[string]any
				if err := json.Unmarshal(rt.lastBody, &got); err != nil {
					t.Fatal(err)
				}
				keys := make([]string, 0, len(got))
				for k := range got {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				if want := []string{"message", "title"}; !reflect.DeepEqual(keys, want) {
					t.Errorf("keys %v, want %v (body %q)", keys, want, rt.lastBody)
				}
				if got["title"] != s || got["message"] != s {
					t.Errorf("round trip mismatch: title %q message %q, want %q", got["title"], got["message"], s)
				}
				for _, raw := range []string{"\n", "\r", "\x00", "\u2028", "\u2029", "</script>"} {
					if bytes.Contains(rt.lastBody, []byte(raw)) {
						t.Errorf("raw %q present unescaped in body %q", raw, rt.lastBody)
					}
				}
			})
		}
	}
}

func TestOversizePayloadRejectedBeforeSend(t *testing.T) {
	rt, err := send(t, validCfg(), notify.Message{Title: "T", Body: strings.Repeat("a", 300*1024)})
	if err == nil {
		t.Fatal("expected oversize error")
	}
	if !strings.Contains(err.Error(), "request payload exceeds maximum size") {
		t.Errorf("error %q", err)
	}
	if rt.calls != 0 {
		t.Errorf("round trips = %d, want 0", rt.calls)
	}
}
