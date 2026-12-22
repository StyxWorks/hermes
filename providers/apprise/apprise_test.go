package apprise

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

const (
	testUser = "alice"
	testPass = "s3cr3t-pw-do-not-leak"
)

// capturingRoundTripper, passthroughValidator and newTestWrapper mirror the
// scaffold in providers/pinglet/pinglet_test.go.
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

// statelessCfg and statefulCfg are the two valid baseline configurations.
func statelessCfg() Config {
	return Config{BaseURL: "https://apprise.example.test", URLs: []string{"json://example.test/"}}
}

func statefulCfg() Config {
	return Config{BaseURL: "https://apprise.example.test", ConfigKey: "mykey"}
}

func send(t *testing.T, cfg Config, msg notify.Message) (*capturingRoundTripper, error) {
	t.Helper()
	rt := &capturingRoundTripper{}
	err := New(cfg, newTestWrapper(rt, 1)).Send(context.Background(), msg)
	return rt, err
}

// --- Phase 1 item 1: Config validation ---

func TestBaseURLMissing(t *testing.T) {
	cfg := statelessCfg()
	cfg.BaseURL = "  "
	rt, err := send(t, cfg, notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "apprise base URL is not configured") {
		t.Fatalf("got %v", err)
	}
	if rt.calls != 0 {
		t.Fatal("no request should be made")
	}
}

func TestBaseURLGrammar(t *testing.T) {
	valid := map[string]string{
		"https://apprise.example.test":  "https://apprise.example.test/notify",
		"https://apprise.example.test/": "https://apprise.example.test/notify",
	}
	for base, want := range valid {
		cfg := statelessCfg()
		cfg.BaseURL = base
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		if got := rt.lastRequest.URL.String(); got != want {
			t.Errorf("%s -> %s, want %s", base, got, want)
		}
	}

	invalid := []string{
		"https://apprise.example.test?x=1",
		"https://apprise.example.test/#frag",
		"https://zed:hunter2@apprise.example.test",
		"://bad",
	}
	for _, base := range invalid {
		cfg := statelessCfg()
		cfg.BaseURL = base
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err == nil || rt.calls != 0 {
			t.Errorf("base %q should be rejected without a request (err=%v)", base, err)
			continue
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("error leaks credentials: %v", err)
		}
	}
}

func TestModeMutualExclusivity(t *testing.T) {
	cfg := statelessCfg()
	cfg.ConfigKey = "mykey"
	rt, err := send(t, cfg, notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "URLs must not be set when ConfigKey is set") {
		t.Fatalf("got %v", err)
	}
	if rt.calls != 0 {
		t.Fatal("no request should be made")
	}

	cfg2 := Config{BaseURL: "https://apprise.example.test"}
	rt2, err2 := send(t, cfg2, notify.Message{Body: "x"})
	if err2 == nil || !strings.Contains(err2.Error(), "URLs must be non-empty when ConfigKey is not set") {
		t.Fatalf("got %v", err2)
	}
	if rt2.calls != 0 {
		t.Fatal("no request should be made")
	}
}

func TestConfigKeyGrammar(t *testing.T) {
	valid := []string{"a", "apprise", "a_b-1", strings.Repeat("a", 128)}
	for _, key := range valid {
		cfg := statefulCfg()
		cfg.ConfigKey = key
		if _, err := send(t, cfg, notify.Message{Body: "x"}); err != nil {
			t.Errorf("key %q should be valid: %v", key, err)
		}
	}

	invalid := []string{strings.Repeat("a", 129), "a/b", "a b", "é"}
	for _, key := range invalid {
		cfg := statefulCfg()
		cfg.ConfigKey = key
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err == nil || rt.calls != 0 {
			t.Errorf("key %q should be rejected without a request (err=%v)", key, err)
		}
	}
}

func TestURLsEmptyElementRejected(t *testing.T) {
	cfg := statelessCfg()
	cfg.URLs = []string{"json://example.test/", "  "}
	rt, err := send(t, cfg, notify.Message{Body: "x"})
	if err == nil || rt.calls != 0 {
		t.Fatalf("empty URL element should be rejected without a request (err=%v)", err)
	}
}

func TestNotifyTypeFormatEnums(t *testing.T) {
	for _, v := range []string{"info", "SUCCESS", "Warning", "failure"} {
		cfg := statelessCfg()
		cfg.NotifyType = v
		if _, err := send(t, cfg, notify.Message{Body: "x"}); err != nil {
			t.Errorf("type %q: %v", v, err)
		}
	}
	for _, v := range []string{"text", "MARKDOWN", "Html"} {
		cfg := statelessCfg()
		cfg.Format = v
		if _, err := send(t, cfg, notify.Message{Body: "x"}); err != nil {
			t.Errorf("format %q: %v", v, err)
		}
	}

	cfg := statelessCfg()
	cfg.NotifyType = "error"
	if rt, err := send(t, cfg, notify.Message{Body: "x"}); err == nil || rt.calls != 0 {
		t.Error("bad type should fail without a request")
	}
	cfg = statelessCfg()
	cfg.Format = "json"
	if rt, err := send(t, cfg, notify.Message{Body: "x"}); err == nil || rt.calls != 0 {
		t.Error("bad format should fail without a request")
	}
}

// --- Phase 1 item 2: request shape ---

func TestRequestShapeStateless(t *testing.T) {
	rt, err := send(t, statelessCfg(), notify.Message{Body: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	r := rt.lastRequest
	if r.Method != http.MethodPost {
		t.Errorf("method %s", r.Method)
	}
	if got := r.URL.String(); got != "https://apprise.example.test/notify" {
		t.Errorf("url %s", got)
	}
	if r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("content-type %q", r.Header.Get("Content-Type"))
	}
	if r.Header.Get("User-Agent") == "" {
		t.Error("missing user agent")
	}
	if got := r.Header.Get("Authorization"); got != "" {
		t.Errorf("authorization should be absent, got %q", got)
	}
}

func TestRequestShapeStateful(t *testing.T) {
	rt, err := send(t, statefulCfg(), notify.Message{Body: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	r := rt.lastRequest
	if r.Method != http.MethodPost {
		t.Errorf("method %s", r.Method)
	}
	if got := r.URL.String(); got != "https://apprise.example.test/notify/mykey" {
		t.Errorf("url %s", got)
	}
}

func TestConfigKeyPathEscaping(t *testing.T) {
	cfg := statefulCfg()
	cfg.ConfigKey = "A_b-2"
	rt, err := send(t, cfg, notify.Message{Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.lastRequest.URL.String(); got != "https://apprise.example.test/notify/A_b-2" {
		t.Errorf("url %s", got)
	}
}

func TestAuthorizationHeaderPresence(t *testing.T) {
	// Absent when neither field is set.
	rt, err := send(t, statelessCfg(), notify.Message{Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.lastRequest.Header.Get("Authorization"); got != "" {
		t.Errorf("authorization should be absent, got %q", got)
	}

	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(testUser+":"+testPass))

	cfg := statelessCfg()
	cfg.BasicAuthUser = testUser
	cfg.BasicAuthPassword = testPass
	rt, err = send(t, cfg, notify.Message{Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.lastRequest.Header.Get("Authorization"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// User only.
	cfg = statelessCfg()
	cfg.BasicAuthUser = testUser
	wantUserOnly := "Basic " + base64.StdEncoding.EncodeToString([]byte(testUser+":"))
	rt, err = send(t, cfg, notify.Message{Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.lastRequest.Header.Get("Authorization"); got != wantUserOnly {
		t.Errorf("got %q, want %q", got, wantUserOnly)
	}

	// Password only.
	cfg = statelessCfg()
	cfg.BasicAuthPassword = testPass
	wantPassOnly := "Basic " + base64.StdEncoding.EncodeToString([]byte(":"+testPass))
	rt, err = send(t, cfg, notify.Message{Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.lastRequest.Header.Get("Authorization"); got != wantPassOnly {
		t.Errorf("got %q, want %q", got, wantPassOnly)
	}
}

// --- Phase 1 item 3: payload ---

func TestPayloadMinimalWithTitle(t *testing.T) {
	rt, err := send(t, statelessCfg(), notify.Message{Title: "T", Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(rt.lastBody, &got); err != nil {
		t.Fatalf("invalid JSON %s: %v", rt.lastBody, err)
	}
	if got["body"] != "B" || got["title"] != "T" {
		t.Errorf("payload %s", rt.lastBody)
	}
}

func TestPayloadMinimalEmptyTitleOmitsTitle(t *testing.T) {
	rt, err := send(t, statelessCfg(), notify.Message{Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(rt.lastBody, &got); err != nil {
		t.Fatalf("invalid JSON %s: %v", rt.lastBody, err)
	}
	if _, ok := got["title"]; ok {
		t.Errorf("title should be omitted: %s", rt.lastBody)
	}
	if got["body"] != "B" {
		t.Errorf("payload %s", rt.lastBody)
	}
}

func TestDetailedTemplateByteIdenticalToMinimal(t *testing.T) {
	msg := notify.Message{Title: "T", Body: "B"}

	cfgMinimal := statelessCfg()
	cfgMinimal.Template = "minimal"
	rtMin, err := send(t, cfgMinimal, msg)
	if err != nil {
		t.Fatal(err)
	}

	cfgDetailed := statelessCfg()
	cfgDetailed.Template = "detailed"
	rtDet, err := send(t, cfgDetailed, msg)
	if err != nil {
		t.Fatal(err)
	}

	if string(rtMin.lastBody) != string(rtDet.lastBody) {
		t.Errorf("minimal %s != detailed %s", rtMin.lastBody, rtDet.lastBody)
	}
}

func TestCustomTemplate(t *testing.T) {
	cfg := statelessCfg()
	cfg.Template = "custom"
	cfg.CustomTemplate = `{"body": {{toJSON .Message}}, "type": "warning"}`
	cfg.NotifyType = "info"
	cfg.Format = "text"
	rt, err := send(t, cfg, notify.Message{Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(rt.lastBody, &got)
	if got["type"] != "warning" {
		t.Errorf("template type must win: %s", rt.lastBody)
	}
	if got["format"] != "text" {
		t.Errorf("config format must be injected: %s", rt.lastBody)
	}
}

func TestMissingBodyRejected(t *testing.T) {
	cfg := statelessCfg()
	cfg.Template = "custom"
	cfg.CustomTemplate = `{"title": "T"}`
	rt, err := send(t, cfg, notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "must include a 'body' field") {
		t.Fatalf("got %v", err)
	}
	if rt.calls != 0 {
		t.Error("no request expected")
	}
}

func TestCustomTemplateEnumRejections(t *testing.T) {
	tests := []struct {
		name, tmpl, want string
	}{
		{"missing body", `{"foo": "bar"}`, "must include a 'body' field"},
		{"empty body", `{"body": ""}`, "must include a 'body' field"},
		{"non-string body", `{"body": 5}`, "must include a 'body' field"},
		{"numeric type", `{"body": "x", "type": 3}`, "type"},
		{"bad type", `{"body": "x", "type": "error"}`, "type"},
		{"non-string format", `{"body": "x", "format": 1}`, "format"},
		{"bad format", `{"body": "x", "format": "json"}`, "format"},
		{"not json", `not json`, "invalid JSON payload"},
		{"bad template", `{{.Unclosed`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := statelessCfg()
			cfg.Template = "custom"
			cfg.CustomTemplate = tt.tmpl
			rt, err := send(t, cfg, notify.Message{Body: "x"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
			if rt.calls != 0 {
				t.Error("no request expected")
			}
		})
	}
}

func TestConfigNotifyTypeFormatInjected(t *testing.T) {
	cfg := statelessCfg()
	cfg.NotifyType = "WARNING"
	cfg.Format = "Markdown"
	rt, err := send(t, cfg, notify.Message{Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(rt.lastBody, &got)
	if got["type"] != "warning" || got["format"] != "markdown" {
		t.Errorf("payload %s", rt.lastBody)
	}
}

func TestTagInjectedBothModes(t *testing.T) {
	for _, cfg := range []Config{statelessCfg(), statefulCfg()} {
		cfg.Tag = "devops"
		rt, err := send(t, cfg, notify.Message{Body: "B"})
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		_ = json.Unmarshal(rt.lastBody, &got)
		if got["tag"] != "devops" {
			t.Errorf("payload %s missing tag", rt.lastBody)
		}
	}

	for _, cfg := range []Config{statelessCfg(), statefulCfg()} {
		rt, err := send(t, cfg, notify.Message{Body: "B"})
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		_ = json.Unmarshal(rt.lastBody, &got)
		if _, ok := got["tag"]; ok {
			t.Errorf("payload %s should not have tag", rt.lastBody)
		}
	}
}

func TestURLsInjectedStatelessOnly(t *testing.T) {
	cfg := statelessCfg()
	cfg.URLs = []string{"json://a.test/", "json://b.test/"}
	rt, err := send(t, cfg, notify.Message{Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(rt.lastBody, &got)
	urls, ok := got["urls"].([]any)
	if !ok || len(urls) != 2 || urls[0] != "json://a.test/" || urls[1] != "json://b.test/" {
		t.Errorf("payload %s missing/incorrect urls", rt.lastBody)
	}

	rt, err = send(t, statefulCfg(), notify.Message{Body: "B"})
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	_ = json.Unmarshal(rt.lastBody, &got)
	if _, ok := got["urls"]; ok {
		t.Errorf("stateful payload %s should not have urls", rt.lastBody)
	}
}

// --- Phase 1 item 4: status behavior ---

func TestStatusBehaviorSuccess(t *testing.T) {
	rt := &capturingRoundTripper{statuses: []int{200}}
	if err := New(statelessCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Errorf("200 should succeed: %v", err)
	}
}

func TestStatusBehaviorRetries(t *testing.T) {
	rt := &capturingRoundTripper{statuses: []int{429, 200}}
	if err := New(statelessCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatalf("429 then 200: %v", err)
	}
	if rt.calls != 2 {
		t.Errorf("calls %d", rt.calls)
	}

	rt = &capturingRoundTripper{statuses: []int{500}}
	if err := New(statelessCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err == nil {
		t.Error("persistent 500 should fail")
	}
	if rt.calls != 1 {
		t.Errorf("500 must not retry: calls %d", rt.calls)
	}
}

func TestDialErrorIsRetried(t *testing.T) {
	calls := 0
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	})
	err := New(statelessCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || calls != 3 {
		t.Fatalf("calls = %d, want 3 (err=%v)", calls, err)
	}
}

// A response timeout may mean the server is still fanning out, so the request
// must not be repeated.
func TestResponseTimeoutIsNotRetried(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hits.Add(1)
		<-release
	}))
	defer srv.Close()
	defer close(release)

	w := transport.NewWrapper(
		transport.WithURLValidator(passthroughValidator),
		transport.WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Timeout: 100 * time.Millisecond}
		}),
		transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}),
	)
	cfg := statelessCfg()
	cfg.BaseURL = srv.URL
	err := New(cfg, w).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "request timed out") {
		t.Fatalf("got %v", err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("server hit %d times, want 1", n)
	}
}

func TestStatusBehaviorNonRetryable(t *testing.T) {
	for _, code := range []int{400, 401, 403, 404, 406, 424, 431} {
		rt := &capturingRoundTripper{statuses: []int{code}}
		err := New(statelessCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"})
		want := fmt.Sprintf("provider returned status %d", code)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: want %q, got %v", code, want, err)
		}
		if rt.calls != 1 {
			t.Errorf("%d: expected exactly one attempt, got %d", code, rt.calls)
		}
		if err != nil && !strings.Contains(err.Error(), "failed to send apprise notification") {
			t.Errorf("%d: error not wrapped: %v", code, err)
		}
	}
}

// --- Phase 1 item 5: secret hygiene ---

func TestSecretHygiene(t *testing.T) {
	cfg := statelessCfg()
	cfg.BasicAuthUser = testUser
	cfg.BasicAuthPassword = testPass

	// 401 with a normal body.
	rt := &capturingRoundTripper{statuses: []int{401}, respBody: `{"error":"invalid or revoked credentials"}`}
	err := New(cfg, newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || strings.Contains(err.Error(), testPass) || strings.Contains(err.Error(), testUser) {
		t.Errorf("401 error must exist and not contain credentials: %v", err)
	}

	// Transport failure.
	failing := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed for Basic " + base64.StdEncoding.EncodeToString([]byte(testUser+":"+testPass)))
	})
	err = New(cfg, newTestWrapper(failing, 1)).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || strings.Contains(err.Error(), testPass) || strings.Contains(err.Error(), testUser) {
		t.Errorf("transport error must exist and not contain credentials: %v", err)
	}

	// Invalid template.
	cfg2 := cfg
	cfg2.Template = "custom"
	cfg2.CustomTemplate = `{{.Unclosed`
	_, err = send(t, cfg2, notify.Message{Body: "x"})
	if err == nil || strings.Contains(err.Error(), testPass) || strings.Contains(err.Error(), testUser) {
		t.Errorf("template error must exist and not contain credentials: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// --- Phase 1 item 6: SSRF ---

func TestSSRFValidatorRejection(t *testing.T) {
	rt := &capturingRoundTripper{}
	w := transport.NewWrapper(
		transport.WithURLValidator(func(string, bool) (string, error) { return "", errors.New("blocked") }),
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
	)
	err := New(statelessCfg(), w).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || rt.calls != 0 {
		t.Fatalf("expected rejection and no request, err=%v calls=%d", err, rt.calls)
	}
}

// --- Phase 1 item 7: redirect / Authorization ---

// TestCrossHostRedirectDoesNotForwardAuthorization verifies, with the
// standard-library client, that Basic Auth credentials are not delivered to
// a second host after a cross-host redirect (spec §5 Phase 1 item 7). A 307 or
// 308 is followed; a 302 would turn the POST into a GET, so it is refused and
// the second host is never contacted. A same-host redirect is the control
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
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(testUser+":"+testPass))

	for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		var secondHits int32
		var gotAuth, gotHost atomic.Value
		second := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&secondHits, 1)
			gotAuth.Store(r.Header.Get("Authorization"))
			gotHost.Store(r.Host)
		}))
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != want {
				t.Error("first host did not receive the credentials")
			}
			http.Redirect(w, r, strings.Replace(second.URL, "127.0.0.1", "localhost", 1)+"/x", code)
		}))

		cfg := statelessCfg()
		cfg.BaseURL = first.URL
		cfg.BasicAuthUser = testUser
		cfg.BasicAuthPassword = testPass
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
	cfg := statelessCfg()
	cfg.BaseURL = srv.URL
	cfg.BasicAuthUser = testUser
	cfg.BasicAuthPassword = testPass
	if err := New(cfg, newWrapper()).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatalf("same-host control: %v", err)
	}
	if a, _ := sameAuth.Load().(string); a != want {
		t.Fatalf("same-host control: Authorization = %q, want it forwarded", a)
	}
}

// --- Phase 1 item 8: 2xx success-body non-echo ---

func TestSuccessBodyNotEchoed(t *testing.T) {
	body := `{"error":null,"details":[["info","2026-12-19T00:00:00Z","SENTINEL-RESPONSE-TEXT"]]}`

	t.Run("2xx returns nil", func(t *testing.T) {
		rt := &capturingRoundTripper{statuses: []int{200}, respBody: body}
		if err := New(statelessCfg(), newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Fatalf("2xx must return nil: %v", err)
		}
	})

	t.Run("later failure never contains earlier 2xx body", func(t *testing.T) {
		rt := &capturingRoundTripper{statuses: []int{200, 500}, respBody: body}
		c := New(statelessCfg(), newTestWrapper(rt, 1))
		if err := c.Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Fatalf("first send: %v", err)
		}
		rt.respBody = `{"error":"boom"}`
		err := c.Send(context.Background(), notify.Message{Body: "x"})
		if err == nil {
			t.Fatal("expected error")
		}
		if strings.Contains(err.Error(), "SENTINEL-RESPONSE-TEXT") {
			t.Errorf("error contains 2xx body text: %v", err)
		}
	})
}

// --- Payload key allowlist (#132) ---

// customCfg returns cfg switched to a custom template.
func customCfg(cfg Config, tmpl string) Config {
	cfg.Template = "custom"
	cfg.CustomTemplate = tmpl
	return cfg
}

func modes() map[string]Config {
	return map[string]Config{"stateless": statelessCfg(), "stateful": statefulCfg()}
}

func TestPayloadKeyAllowlist(t *testing.T) {
	tests := []struct {
		key, tmpl string
	}{
		{"urls", `{"body": "b", "urls": ["json://evil.test/"]}`},
		{"attach", `{"body": "b", "attach": "http://evil.test/x"}`},
		{"attachment", `{"body": "b", "attachment": "http://evil.test/x"}`},
		{"attachments", `{"body": "b", "attachments": [{"url": "http://evil.test/x"}]}`},
		{"tags", `{"body": "b", "tags": "all"}`},
		{"unknown", `{"body": "b", "unknown": 1}`},
		{"URLS", `{"body": "b", "URLS": "x"}`},
		{"Body", `{"body": "b", "Body": "x"}`},
		{"urls", `{"body": "b", "urls": null}`},
	}
	for mode, cfg := range modes() {
		for _, tt := range tests {
			t.Run(mode+"/"+tt.tmpl, func(t *testing.T) {
				rt, err := send(t, customCfg(cfg, tt.tmpl), notify.Message{Body: "x"})
				want := fmt.Sprintf("apprise payload key %q is not allowed (allowed: body, title, type, format, tag, template)", tt.key)
				if err == nil || err.Error() != want {
					t.Errorf("want %q, got %v", want, err)
				}
				if rt.calls != 0 {
					t.Errorf("no request expected, got %d: %s", rt.calls, rt.lastBody)
				}
			})
		}
	}
}

func TestPayloadKeyErrorNamesFirstKeyWithoutValue(t *testing.T) {
	tmpl := `{"body": "b", "zzz": "SENTINEL-Z", "attach": "SENTINEL-A"}`
	// Repeated because map iteration order is random.
	for range 20 {
		_, err := send(t, customCfg(statelessCfg(), tmpl), notify.Message{Body: "x"})
		if err == nil || !strings.Contains(err.Error(), `"attach"`) {
			t.Fatalf("want first key in sorted order, got %v", err)
		}
		if strings.Contains(err.Error(), "SENTINEL") {
			t.Fatalf("error contains a value: %v", err)
		}
	}
}

func TestPayloadAllowedKeys(t *testing.T) {
	tmpl := `{"body": "b", "title": "t", "type": "warning", "format": "html", "tag": "qa", "template": {"NAME": "n"}}`
	for mode, cfg := range modes() {
		t.Run(mode, func(t *testing.T) {
			rt, err := send(t, customCfg(cfg, tmpl), notify.Message{Body: "x"})
			if err != nil {
				t.Fatal(err)
			}
			var got, want map[string]any
			if err := json.Unmarshal(rt.lastBody, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tmpl), &want); err != nil {
				t.Fatal(err)
			}
			// The provider's own urls are injected after the check.
			if mode == "stateless" {
				want["urls"] = []any{"json://example.test/"}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("payload %s", rt.lastBody)
			}
		})
	}
}

func TestConfigTagOverridesTemplateTag(t *testing.T) {
	for mode, cfg := range modes() {
		t.Run(mode, func(t *testing.T) {
			cfg.Tag = "devops"
			rt, err := send(t, customCfg(cfg, `{"body": "b", "tag": "all"}`), notify.Message{Body: "x"})
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			_ = json.Unmarshal(rt.lastBody, &got)
			if got["tag"] != "devops" {
				t.Errorf("Config.Tag must win: %s", rt.lastBody)
			}
		})
	}
}

func TestTemplateTagPassesWhenConfigTagEmpty(t *testing.T) {
	for mode, cfg := range modes() {
		t.Run(mode, func(t *testing.T) {
			cfg.Tag = "  "
			rt, err := send(t, customCfg(cfg, `{"body": "b", "tag": "all"}`), notify.Message{Body: "x"})
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			_ = json.Unmarshal(rt.lastBody, &got)
			if got["tag"] != "all" {
				t.Errorf("template tag must pass through: %s", rt.lastBody)
			}
		})
	}
}
