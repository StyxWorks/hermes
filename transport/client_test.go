package transport

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	neturl "net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// hitServer records every request. handle, if not nil, writes the response. It
// stops calling handle after maxHits requests, so that a redirect loop ends even
// without a limit in the client.
type hitServer struct {
	*httptest.Server
	mu   sync.Mutex
	hits []serverHit
}

type serverHit struct {
	method, path, host, body string
	header                   http.Header
}

const maxHits = 50

func newHitServer(t *testing.T, handle http.HandlerFunc) *hitServer {
	t.Helper()
	s := &hitServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			t.Error(err)
		}
		s.mu.Lock()
		s.hits = append(s.hits, serverHit{r.Method, r.URL.RequestURI(), r.Host, string(body), r.Header.Clone()})
		n := len(s.hits)
		s.mu.Unlock()
		if handle != nil && n <= maxHits {
			handle(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *hitServer) requests() []serverHit {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.hits)
}

func (s *hitServer) host() string { return strings.TrimPrefix(s.URL, "http://") }

// closeTracker is a request body of unknown length that records Close.
type closeTracker struct {
	io.Reader
	closed atomic.Bool
}

func (c *closeTracker) Close() error {
	c.closed.Store(true)
	return nil
}

func newBody(s string) *closeTracker { return &closeTracker{Reader: strings.NewReader(s)} }

func mustClient(t *testing.T, w *Wrapper, baseURL string, limits HTTPClientLimits) *http.Client {
	t.Helper()
	client, err := w.HTTPClient(baseURL, limits)
	if err != nil {
		t.Fatalf("HTTPClient: %v", err)
	}
	return client
}

func mustRequest(t *testing.T, method, url string, body io.Reader) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// do sends req and returns the status and body, or the first error.
func do(client *http.Client, req *http.Request) (int, string, error) {
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), err
}

func TestHTTPClientRejectsBadBaseURL(t *testing.T) {
	w := newTestWrapper()
	for name, baseURL := range map[string]string{
		"empty":              "",
		"unparseable":        "https://zzsecret example.org",
		"other scheme":       "ftp://zzsecret.example.org",
		"no scheme":          "zzsecret.example.org",
		"opaque":             "https:zzsecret",
		"no host":            "https:///zzsecret",
		"port only":          "https://:443/zzsecret",
		"userinfo":           "https://zzsecret:pw@example.org",
		"user only":          "https://zzsecret@example.org",
		"query":              "https://example.org?a=zzsecret",
		"bare question mark": "https://example.org?",
		"fragment":           "https://example.org#zzsecret",
		"bare hash":          "https://example.org#",
	} {
		client, err := w.HTTPClient(baseURL, HTTPClientLimits{})
		if err == nil || client != nil {
			t.Errorf("%s: want an error and no client, got %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), "zzsecret") {
			t.Errorf("%s: error quotes the URL: %v", name, err)
		}
	}
}

func TestHTTPClientAcceptsBaseURL(t *testing.T) {
	for _, baseURL := range []string{"http://example.org", "HTTPS://Example.org:8448/hs/", "https://[2001:db8::1]:443"} {
		if _, err := newTestWrapper().HTTPClient(baseURL, HTTPClientLimits{}); err != nil {
			t.Errorf("%s: %v", baseURL, err)
		}
	}
}

func TestHTTPClientRejectsNilFactoryClient(t *testing.T) {
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return nil }))
	client, err := w.HTTPClient("https://example.org", HTTPClientLimits{})
	if err == nil || client != nil {
		t.Fatalf("want an error and no client, got %v", err)
	}
}

func TestHTTPClientKeepsFactoryClient(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	shared := &http.Client{Timeout: 3 * time.Second, Jar: jar}
	var calls, redirects int
	var allowed bool
	w := newTestWrapper(WithMaxRedirects(4), WithClientFactory(func(allowHTTP bool, maxRedirects int) *http.Client {
		calls, allowed, redirects = calls+1, allowHTTP, maxRedirects
		return shared
	}))
	srv := newHitServer(t, nil)

	client := mustClient(t, w, srv.URL, HTTPClientLimits{})
	// The factory's transport is nil, so http.DefaultTransport is used.
	for range 2 {
		if status, _, err := do(client, mustRequest(t, http.MethodGet, srv.URL, nil)); err != nil || status != http.StatusOK {
			t.Fatalf("status %d, err %v", status, err)
		}
	}

	if calls != 1 || !allowed || redirects != 4 {
		t.Errorf("factory called %d times with (%v, %d)", calls, allowed, redirects)
	}
	if client == shared || client.Timeout != shared.Timeout || client.Jar != jar {
		t.Errorf("client = %+v, want a copy with the factory's Timeout and Jar", client)
	}
	if shared.Transport != nil || shared.CheckRedirect != nil {
		t.Error("the factory's client was modified")
	}
}

func TestHTTPClientUsesFactoryTransportAndTimeout(t *testing.T) {
	var deadline bool
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		_, deadline = req.Context().Deadline()
		return statusResponse(req, http.StatusTeapot, ""), nil
	})
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{Transport: rt, Timeout: time.Minute}
	}))
	client := mustClient(t, w, "https://api.example.com", HTTPClientLimits{})

	status, _, err := do(client, mustRequest(t, http.MethodGet, "https://api.example.com/x", nil))

	if err != nil || status != http.StatusTeapot || !deadline {
		t.Errorf("status %d, deadline %v, err %v", status, deadline, err)
	}
}

func TestHTTPClientRefusesForeignOrigin(t *testing.T) {
	own, other := newHitServer(t, nil), newHitServer(t, nil)
	var validated atomic.Int32
	w := newTestWrapper(WithURLValidator(func(rawURL string, _ bool) (string, error) {
		validated.Add(1)
		return rawURL, nil
	}))
	client := mustClient(t, w, own.URL, HTTPClientLimits{})
	body := newBody("x")

	_, _, err := do(client, mustRequest(t, http.MethodPost, other.URL, body))

	if err == nil {
		t.Fatal("want an error")
	}
	if n := len(other.requests()); n != 0 || validated.Load() != 0 {
		t.Errorf("hits = %d, validator calls = %d, want none", n, validated.Load())
	}
	if !body.closed.Load() {
		t.Error("the refused request's body was not closed")
	}
}

func TestHTTPClientOriginRule(t *testing.T) {
	tests := []struct {
		base, url string
		allowed   bool
	}{
		{"https://api.example.com", "https://API.example.com:443/y", true},
		{"https://api.example.com/hs", "https://api.example.com/elsewhere", true},
		{"http://api.example.com", "https://api.example.com/x", true},
		{"https://api.example.com", "http://api.example.com/x", false},
		{"https://api.example.com", "https://api.example.com:8443/x", false},
		{"https://api.example.com", "https://sub.api.example.com/x", false},
		{"https://api.example.com", "https://api.example.com.evil.test/x", false},
		{"https://api.example.com", "ftp://api.example.com:443/x", false},
	}
	for _, tt := range tests {
		var sent int
		rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			sent++
			return statusResponse(req, http.StatusOK, ""), nil
		})
		w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }))

		_, _, err := do(mustClient(t, w, tt.base, HTTPClientLimits{}), mustRequest(t, http.MethodGet, tt.url, nil))

		if (err == nil) != tt.allowed || (sent == 1) != tt.allowed {
			t.Errorf("base %s, url %s: sent %d, err %v, want allowed %v", tt.base, tt.url, sent, err, tt.allowed)
		}
	}
}

// A caller that calls the transport itself gets an error, not a panic.
func TestHTTPClientTransportRejectsNilURL(t *testing.T) {
	client := mustClient(t, newTestWrapper(), "https://api.example.com", HTTPClientLimits{})
	body := newBody("x")

	resp, err := client.Transport.RoundTrip(&http.Request{Method: http.MethodPost, Body: body})

	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("want an error")
	}
	if !body.closed.Load() {
		t.Error("body was not closed")
	}
}

// The request goes to the URL the validator returned, with its host, and the
// caller's request is left alone. A relative redirect resolves against the URL
// as requested, and its result is rewritten again.
func TestHTTPClientSendsToValidatedURL(t *testing.T) {
	srv := newHitServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/validated/hs/start" {
			w.Header().Set("Location", "next%2Fpart?q=1")
			w.WriteHeader(http.StatusTemporaryRedirect)
		}
	})
	const requested = "http://api.example.invalid/hs/start"
	var validated []string
	w := newTestWrapper(WithURLValidator(func(rawURL string, _ bool) (string, error) {
		validated = append(validated, rawURL)
		return strings.Replace(rawURL, "http://api.example.invalid", srv.URL+"/validated", 1), nil
	}))
	client := mustClient(t, w, "http://api.example.invalid/hs", HTTPClientLimits{})
	req := mustRequest(t, http.MethodPut, requested, strings.NewReader("payload"))
	req.Host = "evil.example.com"
	req.Header.Set("Accept-Encoding", "br")
	req.Header.Set("X-Custom", "kept")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	hits := srv.requests()
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want 2", hits)
	}
	for i, path := range []string{"/validated/hs/start", "/validated/hs/next%2Fpart?q=1"} {
		got := hits[i]
		if got.method != http.MethodPut || got.path != path || got.host != srv.host() || got.body != "payload" {
			t.Errorf("hit %d = %+v", i, got)
		}
		if got.header.Get("X-Custom") != "kept" || got.header.Get("Accept-Encoding") != "gzip" {
			t.Errorf("hit %d headers = %v", i, got.header)
		}
	}
	if req.URL.String() != requested || req.Host != "evil.example.com" || req.Header.Get("Accept-Encoding") != "br" {
		t.Errorf("the caller's request was modified: %s %s %v", req.URL, req.Host, req.Header)
	}
	if got, want := resp.Request.URL.String(), "http://api.example.invalid/hs/next%2Fpart?q=1"; got != want {
		t.Errorf("response URL = %q, want %q", got, want)
	}
	if !slices.Contains(validated, "http://api.example.invalid/hs/next%2Fpart?q=1") {
		t.Errorf("validated = %q, want the redirect target", validated)
	}
}

func TestHTTPClientRemovesAcceptEncodingInAnyCase(t *testing.T) {
	srv := newHitServer(t, nil)
	client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{})
	req := mustRequest(t, http.MethodGet, srv.URL, nil)
	req.Header["accept-encoding"] = []string{"br"}

	if _, _, err := do(client, req); err != nil {
		t.Fatal(err)
	}
	if got := srv.requests()[0].header.Values("Accept-Encoding"); !slices.Equal(got, []string{"gzip"}) {
		t.Errorf("Accept-Encoding = %q", got)
	}
}

func TestHTTPClientAppliesSendChecks(t *testing.T) {
	srv := newHitServer(t, nil)
	rejectBlocked := func(rawURL string, _ bool) (string, error) {
		if strings.Contains(rawURL, "blocked") {
			return "", errors.New("blocked")
		}
		if strings.Contains(rawURL, "addfragment") {
			return rawURL + "#f", nil
		}
		return rawURL, nil
	}
	client := mustClient(t, newTestWrapper(WithURLValidator(rejectBlocked)), srv.URL, HTTPClientLimits{})
	for name, url := range map[string]string{
		"query token":       srv.URL + "/x?token=zzsecret",
		"query api key":     srv.URL + "/x?API_KEY=zzsecret",
		"userinfo":          strings.Replace(srv.URL, "http://", "http://user:pw@", 1),
		"fragment":          srv.URL + "/x#f",
		"validator":         srv.URL + "/blocked",
		"returned fragment": srv.URL + "/addfragment",
	} {
		body := newBody("x")
		if _, _, err := do(client, mustRequest(t, http.MethodPost, url, body)); err == nil {
			t.Errorf("%s: want an error", name)
		}
		if !body.closed.Load() {
			t.Errorf("%s: the body was not closed", name)
		}
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("hits = %d, want 0", n)
	}
}

// The origin is checked on the URL as the validator would read it, which for an
// opaque URL is not URL.Host.
func TestHTTPClientRefusesOpaqueForeignTarget(t *testing.T) {
	var sent, validated int
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		sent++
		return statusResponse(req, http.StatusOK, ""), nil
	})
	w := newTestWrapper(
		WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		WithURLValidator(func(rawURL string, _ bool) (string, error) {
			validated++
			return rawURL, nil
		}),
	)
	client := mustClient(t, w, "https://api.example.com", HTTPClientLimits{})

	for _, opaque := range []string{"//other.example.com/x", "other.example.com"} {
		req := mustRequest(t, http.MethodGet, "https://api.example.com", nil)
		req.URL.Opaque = opaque
		if _, _, err := do(client, req); err == nil {
			t.Errorf("%s: want an error", opaque)
		}
	}
	if sent != 0 || validated != 0 {
		t.Errorf("sent %d, validator calls %d, want none", sent, validated)
	}
}

// The built-in validator still decides what is allowed.
func TestHTTPClientUsesDefaultValidator(t *testing.T) {
	srv := newHitServer(t, nil)
	client := mustClient(t, NewWrapper(), srv.URL, HTTPClientLimits{})
	if _, _, err := do(client, mustRequest(t, http.MethodGet, srv.URL, nil)); err == nil {
		t.Error("plain HTTP must be refused by default")
	}
	if n := len(srv.requests()); n != 0 {
		t.Fatalf("hits = %d, want 0", n)
	}

	client = mustClient(t, NewWrapper(WithAllowHTTP(true)), srv.URL, HTTPClientLimits{})
	if _, _, err := do(client, mustRequest(t, http.MethodGet, srv.URL, nil)); err != nil {
		t.Errorf("loopback with plain HTTP allowed: %v", err)
	}
}

func TestHTTPClientValidatesRedirectTargets(t *testing.T) {
	srv := newHitServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/blocked", http.StatusTemporaryRedirect)
		}
	})
	w := newTestWrapper(WithURLValidator(func(rawURL string, _ bool) (string, error) {
		if strings.HasSuffix(rawURL, "/blocked") {
			return "", errors.New("blocked")
		}
		return rawURL, nil
	}))

	_, _, err := do(mustClient(t, w, srv.URL, HTTPClientLimits{}), mustRequest(t, http.MethodGet, srv.URL+"/start", nil))

	if err == nil || len(srv.requests()) != 1 {
		t.Errorf("err = %v, hits = %d, want an error and 1 hit", err, len(srv.requests()))
	}
}

func TestHTTPClientRedirectRules(t *testing.T) {
	other := newHitServer(t, nil)
	tests := []struct {
		name     string
		status   int
		location string
		want     error // nil means the redirect is followed
	}{
		{"301", http.StatusMovedPermanently, "/next", errMethodChangingRedirect},
		{"302", http.StatusFound, "/next", errMethodChangingRedirect},
		{"303", http.StatusSeeOther, "/next", errMethodChangingRedirect},
		{"307", http.StatusTemporaryRedirect, "/next", nil},
		{"308", http.StatusPermanentRedirect, "/next", nil},
		{"cross-origin 307", http.StatusTemporaryRedirect, other.URL + "/next", errCrossOriginRedirect},
		{"cross-origin 308", http.StatusPermanentRedirect, other.URL + "/next", errCrossOriginRedirect},
	}
	for _, tt := range tests {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			srv := newHitServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/start" {
					w.Header().Set("Location", tt.location)
					w.WriteHeader(tt.status)
				}
			})
			client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{})

			_, _, err := do(client, mustRequest(t, method, srv.URL+"/start", strings.NewReader("b")))

			wantHits := 2
			if tt.want != nil {
				wantHits = 1
			}
			if !errors.Is(err, tt.want) || len(srv.requests()) != wantHits {
				t.Errorf("%s %s: err = %v, hits = %d, want %v and %d", method, tt.name, err, len(srv.requests()), tt.want, wantHits)
			}
		}
	}
	if n := len(other.requests()); n != 0 {
		t.Errorf("the other origin got %d requests", n)
	}
}

// An upgrade to https cannot be undone later in a redirect chain.
func TestHTTPClientRefusesDowngradeRedirect(t *testing.T) {
	var urls []string
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		urls = append(urls, req.URL.String())
		switch len(urls) {
		case 1:
			return statusResponse(req, http.StatusTemporaryRedirect, "https://api.example.com/b"), nil
		case 2:
			return statusResponse(req, http.StatusTemporaryRedirect, "http://api.example.com/c"), nil
		}
		return statusResponse(req, http.StatusOK, ""), nil
	})
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }))
	client := mustClient(t, w, "http://api.example.com", HTTPClientLimits{})

	_, _, err := do(client, mustRequest(t, http.MethodGet, "http://api.example.com/a", nil))

	if !errors.Is(err, errCrossOriginRedirect) || len(urls) != 2 {
		t.Errorf("err = %v, requests = %q", err, urls)
	}
}

// The factory's CheckRedirect can move the target; the transport still binds it
// to the origin.
func TestHTTPClientRefusesTargetMovedByCheckRedirect(t *testing.T) {
	other := newHitServer(t, nil)
	srv := newHitServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
	})
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			// The redirect guard checks what this leaves behind.
			req.URL.Host = other.host()
			return nil
		}}
	}))

	_, _, err := do(mustClient(t, w, srv.URL, HTTPClientLimits{}), mustRequest(t, http.MethodGet, srv.URL, nil))

	if err == nil || len(other.requests()) != 0 {
		t.Errorf("err = %v, hits on the other origin = %d", err, len(other.requests()))
	}
}

func TestHTTPClientStopsRedirectLoop(t *testing.T) {
	srv := newHitServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
	})
	client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{})

	_, _, err := do(client, mustRequest(t, http.MethodGet, srv.URL, nil))

	if err == nil || len(srv.requests()) != 10 {
		t.Errorf("err = %v, hits = %d, want an error after 10", err, len(srv.requests()))
	}
}

func TestHTTPClientKeepsFactoryCheckRedirect(t *testing.T) {
	srv := newHitServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
	})
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}))

	status, _, err := do(mustClient(t, w, srv.URL, HTTPClientLimits{}), mustRequest(t, http.MethodGet, srv.URL, nil))

	if err != nil || status != http.StatusTemporaryRedirect || len(srv.requests()) != 1 {
		t.Errorf("status %d, hits %d, err %v", status, len(srv.requests()), err)
	}
}

func TestHTTPClientRequestLimit(t *testing.T) {
	const limit = 8
	bodies := map[string]func(string) io.Reader{
		"known length":   func(s string) io.Reader { return strings.NewReader(s) },
		"unknown length": func(s string) io.Reader { return newBody(s) },
	}
	for name, body := range bodies {
		srv := newHitServer(t, nil)
		client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{MaxRequestBytes: limit})

		if _, _, err := do(client, mustRequest(t, http.MethodPost, srv.URL, body("12345678"))); err != nil {
			t.Errorf("%s: at the limit: %v", name, err)
		}
		tooLong := body("123456789")
		if _, _, err := do(client, mustRequest(t, http.MethodPost, srv.URL, tooLong)); !errors.Is(err, errRequestTooLarge) {
			t.Errorf("%s: over the limit: %v", name, err)
		}
		if tracker, ok := tooLong.(*closeTracker); ok && !tracker.closed.Load() {
			t.Errorf("%s: the refused body was not closed", name)
		}
		hits := srv.requests()
		if len(hits) != 1 || hits[0].body != "12345678" {
			t.Errorf("%s: hits = %+v, want only the body at the limit", name, hits)
		}
	}
}

// endless is a body that never ends, capped so that a missing limit still ends.
func endless() io.Reader {
	return io.LimitReader(readerFunc(func(p []byte) (int, error) { return len(p), nil }), 4<<20)
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// A body that is too long is not read into memory beyond the limit.
func TestHTTPClientStopsReadingAtRequestLimit(t *testing.T) {
	srv := newHitServer(t, nil)
	client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{MaxRequestBytes: 8})
	var read int
	rest := endless()
	body := readerFunc(func(p []byte) (int, error) {
		n, err := rest.Read(p)
		read += n
		return n, err
	})

	_, _, err := do(client, mustRequest(t, http.MethodPost, srv.URL, body))

	if !errors.Is(err, errRequestTooLarge) || read != 9 {
		t.Errorf("read %d bytes, err %v, want 9 and %v", read, err, errRequestTooLarge)
	}
}

func TestHTTPClientDefaultRequestLimit(t *testing.T) {
	srv := newHitServer(t, nil)
	for _, limit := range []int64{0, -1} {
		client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{MaxRequestBytes: limit})
		ok := strings.NewReader(strings.Repeat("a", MaxRequestBodyBytes))
		if _, _, err := do(client, mustRequest(t, http.MethodPost, srv.URL, ok)); err != nil {
			t.Errorf("limit %d: at the default: %v", limit, err)
		}
		if _, _, err := do(client, mustRequest(t, http.MethodPost, srv.URL, endless())); !errors.Is(err, errRequestTooLarge) {
			t.Errorf("limit %d: endless body: %v", limit, err)
		}
	}
	if n := len(srv.requests()); n != 2 {
		t.Errorf("hits = %d, want 2", n)
	}
}

func TestHTTPClientLargeLimits(t *testing.T) {
	srv := newHitServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "response") })
	client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{MaxRequestBytes: math.MaxInt64, MaxResponseBytes: math.MaxInt64})

	_, got, err := do(client, mustRequest(t, http.MethodPost, srv.URL, newBody("request")))

	if err != nil || got != "response" || srv.requests()[0].body != "request" {
		t.Errorf("response %q, err %v, hits %+v", got, err, srv.requests())
	}
}

func TestHTTPClientRejectsUnreadableBody(t *testing.T) {
	srv := newHitServer(t, nil)
	client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{})

	_, _, err := do(client, mustRequest(t, http.MethodPost, srv.URL, errReader{}))
	if err == nil {
		t.Error("want an error for a body that cannot be read")
	}

	short := mustRequest(t, http.MethodPost, srv.URL, newBody("ab"))
	short.ContentLength = 3
	if _, _, err := do(client, short); err == nil {
		t.Error("want an error for a body shorter than its ContentLength")
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("hits = %d, want 0", n)
	}
}

func TestHTTPClientSendsEmptyBody(t *testing.T) {
	srv := newHitServer(t, nil)
	client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{})

	if _, _, err := do(client, mustRequest(t, http.MethodPost, srv.URL, newBody(""))); err != nil {
		t.Fatal(err)
	}
	if got := srv.requests()[0]; got.body != "" || got.header.Get("Content-Length") != "0" {
		t.Errorf("hit = %+v, want an empty body of known length", got)
	}
}

// The request's GetBody lets net/http replay the body.
func TestHTTPClientGivesReplayableBody(t *testing.T) {
	var replayed []byte
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		replayed, err = io.ReadAll(body)
		return statusResponse(req, http.StatusOK, ""), err
	})
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }))
	client := mustClient(t, w, "https://api.example.com", HTTPClientLimits{})

	_, _, err := do(client, mustRequest(t, http.MethodPost, "https://api.example.com", newBody("again")))

	if err != nil || string(replayed) != "again" {
		t.Errorf("replayed %q, err %v", replayed, err)
	}
}

func gzipped(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := io.WriteString(zw, s); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The limit applies to the decompressed bytes.
func TestHTTPClientResponseLimit(t *testing.T) {
	text := strings.Repeat("a", 1000)
	compressed := gzipped(t, text)
	if len(compressed) >= 100 {
		t.Fatalf("compressed size = %d, want under the limit", len(compressed))
	}
	srv := newHitServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(compressed)
	})

	for _, tt := range []struct {
		limit int64
		want  error
	}{{1000, nil}, {999, errResponseTooLarge}, {100, errResponseTooLarge}} {
		client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{MaxResponseBytes: tt.limit})
		_, got, err := do(client, mustRequest(t, http.MethodGet, srv.URL, nil))
		if !errors.Is(err, tt.want) {
			t.Errorf("limit %d: err = %v, want %v", tt.limit, err, tt.want)
		}
		if want := text[:min(int(tt.limit), len(text))]; got != want {
			t.Errorf("limit %d: read %d bytes", tt.limit, len(got))
		}
	}
}

func TestCappedBodyStaysFailed(t *testing.T) {
	body := &cappedBody{ReadCloser: io.NopCloser(strings.NewReader("abcdef")), remaining: 2}
	p := make([]byte, 10)
	if n, err := body.Read(p); n != 2 || !errors.Is(err, errResponseTooLarge) {
		t.Fatalf("first read = %d, %v", n, err)
	}
	if n, err := body.Read(p); n != 0 || !errors.Is(err, errResponseTooLarge) {
		t.Errorf("second read = %d, %v", n, err)
	}
}

func TestHTTPClientDefaultResponseLimit(t *testing.T) {
	srv := newHitServer(t, func(w http.ResponseWriter, r *http.Request) {
		size := MaxResponseBodyBytes
		if r.URL.Path == "/over" {
			size++
		}
		_, _ = w.Write(bytes.Repeat([]byte("a"), size))
	})
	for _, limit := range []int64{0, -1} {
		client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{MaxResponseBytes: limit})
		if _, _, err := do(client, mustRequest(t, http.MethodGet, srv.URL, nil)); err != nil {
			t.Errorf("limit %d: at the default: %v", limit, err)
		}
		if _, _, err := do(client, mustRequest(t, http.MethodGet, srv.URL+"/over", nil)); !errors.Is(err, errResponseTooLarge) {
			t.Errorf("limit %d: over the default: %v", limit, err)
		}
	}
}

func TestHTTPClientContentEncoding(t *testing.T) {
	tests := map[string]struct {
		values []string
		ok     bool
	}{
		"identity":               {[]string{"identity"}, true},
		"identity in any case":   {[]string{"Identity"}, true},
		"br":                     {[]string{"br"}, false},
		"deflate":                {[]string{"deflate"}, false},
		"stacked":                {[]string{"br, gzip"}, false},
		"identity and then br":   {[]string{"identity", "br"}, false},
		"gzip next to something": {[]string{"br", "gzip"}, false},
	}
	for name, tt := range tests {
		srv := newHitServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Content-Encoding"] = tt.values
			_, _ = io.WriteString(w, "plain")
		})
		client := mustClient(t, newTestWrapper(), srv.URL, HTTPClientLimits{})

		_, _, err := do(client, mustRequest(t, http.MethodGet, srv.URL, nil))

		if (err == nil) != tt.ok {
			t.Errorf("%s: err = %v, want success %v", name, err, tt.ok)
		}
	}
}

// Without the transport's decompression, a gzip response is still marked.
func TestHTTPClientFailsOnResponseLeftCompressed(t *testing.T) {
	compressed := gzipped(t, "x")
	srv := newHitServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(compressed)
	})
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{Transport: &http.Transport{DisableCompression: true}}
	}))

	_, _, err := do(mustClient(t, w, srv.URL, HTTPClientLimits{}), mustRequest(t, http.MethodGet, srv.URL, nil))

	if !errors.Is(err, errResponseEncoded) {
		t.Errorf("err = %v, want %v", err, errResponseEncoded)
	}
}

// http.Client tolerates these from a RoundTripper, so the wrapper must too.
func TestHTTPClientToleratesBrokenRoundTripper(t *testing.T) {
	for name, tt := range map[string]struct {
		resp *http.Response
		ok   bool
	}{
		"nil body":     {&http.Response{StatusCode: http.StatusOK, Header: http.Header{}}, true},
		"nil response": {nil, false},
	} {
		w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return tt.resp, nil
			})}
		}))
		client := mustClient(t, w, "https://api.example.com", HTTPClientLimits{})

		_, body, err := do(client, mustRequest(t, http.MethodGet, "https://api.example.com", nil))

		if (err == nil) != tt.ok || body != "" {
			t.Errorf("%s: body %q, err %v", name, body, err)
		}
	}
}

// rawRequest sends a POST with the body "payload", changed by prepare, to a
// server that records the bytes on the wire. It returns them and the server's
// address. The connection is read for at most 2 seconds and 64 KiB.
func rawRequest(t *testing.T, body string, prepare func(*http.Request)) (wire, addr string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	received := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		var got bytes.Buffer
		buf := make([]byte, 4096)
		answered := false
		for got.Len() < 64<<10 {
			n, err := conn.Read(buf)
			got.Write(buf[:n])
			if !answered && bytes.Contains(got.Bytes(), []byte("\r\n\r\n")) {
				answered = true
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			}
			if err != nil {
				break
			}
		}
		received <- got.String()
	}()

	addr = listener.Addr().String()
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	}))
	client := mustClient(t, w, "http://"+addr, HTTPClientLimits{})
	req := mustRequest(t, http.MethodPost, "http://"+addr+"/x", strings.NewReader(body))
	prepare(req)
	if _, _, err := do(client, req); err != nil {
		t.Fatalf("Do: %v", err)
	}
	select {
	case wire = <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("the server received nothing")
	}
	return wire, addr
}

// assertCleanWire checks that the request holds nothing the caller injected,
// and one Host and Content-Length, both chosen by the client.
func assertCleanWire(t *testing.T, name, wire, addr string) {
	t.Helper()
	head, body, _ := strings.Cut(wire, "\r\n\r\n")
	lower := strings.ToLower(head)
	if strings.Contains(strings.ToLower(wire), "zzinjected") || strings.Contains(lower, "chunked") ||
		strings.Count(lower, "\r\nhost:") != 1 || !strings.Contains(head, "\r\nHost: "+addr) ||
		strings.Count(lower, "\r\ncontent-length:") != 1 || !strings.Contains(head, "\r\nContent-Length: 7") ||
		body != "payload" {
		t.Errorf("%s: wire = %q", name, wire)
	}
}

// net/http writes header keys that are not in canonical form as they are, next
// to the ones it controls.
func TestHTTPClientRemovesControlledHeaders(t *testing.T) {
	for _, key := range []string{
		"accept-encoding", "ACCEPT-ENCODING",
		"host", "HOST",
		"content-length", "CONTENT-LENGTH",
		"transfer-encoding", "TRANSFER-ENCODING",
		"trailer", "TRAILER",
		"connection", "Connection",
		"upgrade", "Upgrade",
	} {
		wire, addr := rawRequest(t, "payload", func(req *http.Request) {
			req.Header[key] = []string{"zzinjected"}
		})
		assertCleanWire(t, key, wire, addr)
	}
}

func TestHTTPClientIgnoresCallerTrailerAndTransferEncoding(t *testing.T) {
	wire, addr := rawRequest(t, "payload", func(req *http.Request) {
		req.TransferEncoding = []string{"chunked"}
		req.Trailer = http.Header{"X-Trail": {"zzinjected"}}
	})
	assertCleanWire(t, "fields", wire, addr)
	if strings.Contains(strings.ToLower(wire), "x-trail") {
		t.Errorf("wire = %q, want no trailer", wire)
	}
}

// HTTP/2 sends a request's trailers without the chunked encoding that HTTP/1.1
// needs for them, so clearing TransferEncoding alone would not stop them.
func TestHTTPClientIgnoresCallerTrailerOverHTTP2(t *testing.T) {
	type received struct {
		proto   int
		body    string
		trailer http.Header
	}
	got := make(chan received, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// Trailers are filled in only once the body has been read to its end.
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<10))
		if err != nil {
			t.Error(err)
		}
		got <- received{r.ProtoMajor, string(body), r.Trailer.Clone()}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)

	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{Transport: srv.Client().Transport, Timeout: 5 * time.Second}
	}))
	client := mustClient(t, w, srv.URL, HTTPClientLimits{})
	t.Cleanup(client.CloseIdleConnections)
	req := mustRequest(t, http.MethodPost, srv.URL+"/x", strings.NewReader("payload"))
	req.Trailer = http.Header{"X-Trail": {"zzinjected"}}

	if status, _, err := do(client, req); err != nil || status != http.StatusOK {
		t.Fatalf("status %d, err %v", status, err)
	}

	r := <-got
	if r.proto != 2 || r.body != "payload" {
		t.Fatalf("proto %d, body %q, want HTTP/2 and the payload", r.proto, r.body)
	}
	if len(r.trailer) != 0 {
		t.Errorf("trailer = %v, want none", r.trailer)
	}
}

// A body that reads as chunked must not become a second request.
func TestHTTPClientDoesNotSmuggleRequests(t *testing.T) {
	const body = "0\r\n\r\nGET /smuggled HTTP/1.1\r\nHost: api.example.com\r\n\r\n"
	paths := make(chan string, maxHits)
	srv := newHitServer(t, func(_ http.ResponseWriter, r *http.Request) { paths <- r.URL.Path })
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	}))
	client := mustClient(t, w, srv.URL, HTTPClientLimits{})
	t.Cleanup(client.CloseIdleConnections)
	req := mustRequest(t, http.MethodPost, srv.URL+"/x", strings.NewReader(body))
	req.Header["transfer-encoding"] = []string{"chunked"}

	if _, _, err := do(client, req); err != nil {
		t.Fatal(err)
	}

	if path := <-paths; path != "/x" {
		t.Fatalf("first request = %q", path)
	}
	select {
	case path := <-paths:
		t.Errorf("a second request reached the server: %q", path)
	case <-time.After(300 * time.Millisecond):
	}
	if got := srv.requests()[0].body; got != body {
		t.Errorf("body = %q", got)
	}
}

// idleCloser is a transport that counts CloseIdleConnections.
type idleCloser struct {
	roundTripFunc
	closed int
}

func (c *idleCloser) CloseIdleConnections() { c.closed++ }

func TestHTTPClientClosesIdleConnections(t *testing.T) {
	closer := &idleCloser{}
	for _, transport := range []http.RoundTripper{closer, roundTripFunc(nil)} {
		w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: transport} }))
		// A transport without the method is left alone.
		mustClient(t, w, "https://api.example.com", HTTPClientLimits{}).CloseIdleConnections()
	}
	if closer.closed != 1 {
		t.Errorf("CloseIdleConnections reached the transport %d times, want 1", closer.closed)
	}
}

// Cookies are chosen for the host that was requested, so they must not go to,
// or be set by, another one.
func TestHTTPClientKeepsCookiesToTheirOrigin(t *testing.T) {
	const base = "http://api.example.invalid"
	srv := newHitServer(t, func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "planted", Value: "1"})
	})
	baseURL, err := neturl.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(baseURL, []*http.Cookie{{Name: "session", Value: "zzsecret"}})
	w := newTestWrapper(
		WithClientFactory(func(bool, int) *http.Client { return &http.Client{Jar: jar} }),
		WithURLValidator(func(rawURL string, _ bool) (string, error) {
			return strings.Replace(rawURL, base, srv.URL, 1), nil
		}),
	)
	client := mustClient(t, w, base, HTTPClientLimits{})
	req := mustRequest(t, http.MethodGet, base+"/x", nil)
	req.Header["cookie"] = []string{"own=zzsecret"}

	if _, _, err := do(client, req); err != nil {
		t.Fatal(err)
	}

	if got := fmt.Sprint(srv.requests()[0].header); strings.Contains(got, "zzsecret") {
		t.Errorf("cookies reached another host: %s", got)
	}
	if got := jar.Cookies(baseURL); len(got) != 1 {
		t.Errorf("jar = %v, want the other host's cookie dropped", got)
	}
}

// Without a change of host, the factory's Jar works as usual, unless the caller
// named another host for it.
func TestHTTPClientUsesJarForItsOrigin(t *testing.T) {
	srv := newHitServer(t, func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "kept"})
	})
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(&neturl.URL{Scheme: "http", Host: "victim.example.com"}, []*http.Cookie{{Name: "v", Value: "zzsecret"}})
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return &http.Client{Jar: jar} }))
	client := mustClient(t, w, srv.URL, HTTPClientLimits{})

	for range 2 {
		if _, _, err := do(client, mustRequest(t, http.MethodGet, srv.URL, nil)); err != nil {
			t.Fatal(err)
		}
	}
	other := mustRequest(t, http.MethodGet, srv.URL, nil)
	other.Host = "victim.example.com"
	if _, _, err := do(client, other); err != nil {
		t.Fatal(err)
	}

	hits := srv.requests()
	if got := hits[1].header.Get("Cookie"); got != "session=kept" {
		t.Errorf("Cookie = %q", got)
	}
	if got := hits[2].header.Get("Cookie"); got != "" {
		t.Errorf("Cookie with a Host override = %q", got)
	}
}

func TestHTTPClientDoesNotWaitAfterSwitchingProtocols(t *testing.T) {
	tests := map[string]struct{ ctxTimeout, clientTimeout time.Duration }{
		"no time limit":  {},
		"ctx deadline":   {ctxTimeout: 200 * time.Millisecond},
		"client timeout": {clientTimeout: 200 * time.Millisecond},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// The bubble's clock moves only while every goroutine waits, so any
			// wait shows in the elapsed time.
			synctest.Test(t, func(t *testing.T) {
				srv, requests := newSwitchingServer(t)
				factoryClient := srv.Client()
				factoryClient.Timeout = tt.clientTimeout
				w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return factoryClient }))
				client := mustClient(t, w, "http://example.com", HTTPClientLimits{})
				req := mustRequest(t, http.MethodGet, "http://example.com/", nil)
				if tt.ctxTimeout > 0 {
					ctx, cancel := context.WithTimeout(req.Context(), tt.ctxTimeout)
					defer cancel()
					req = req.WithContext(ctx)
				}
				start := time.Now()

				status, body, err := do(client, req)

				if elapsed := time.Since(start); elapsed != 0 {
					t.Errorf("waited %v", elapsed)
				}
				if status != http.StatusSwitchingProtocols || body != "" || err != nil {
					t.Errorf("got %d, %q, %v, want 101 with an empty body", status, body, err)
				}
				if got := requests.Load(); got != 1 {
					t.Errorf("requests = %d, want 1", got)
				}
			})
		})
	}
}

func TestHTTPClientClosesSwitchingProtocolsBodyUnread(t *testing.T) {
	original := &closeRecorder{Reader: strings.NewReader(replyBody)}
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		resp := statusResponse(req, http.StatusSwitchingProtocols, "")
		resp.Body = original
		return resp, nil
	})
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }))
	client := mustClient(t, w, "http://example.com", HTTPClientLimits{})

	status, body, err := do(client, mustRequest(t, http.MethodGet, "http://example.com/", nil))

	if status != http.StatusSwitchingProtocols || body != "" || err != nil {
		t.Errorf("got %d, %q, %v, want 101 with an empty body", status, body, err)
	}
	if original.reads != 0 || original.closes != 1 {
		t.Errorf("reads = %d, closes = %d, want 0 and 1", original.reads, original.closes)
	}
}
