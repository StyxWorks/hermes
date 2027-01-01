package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	neturl "net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
)

// passthroughValidator is a fake URLValidator that accepts every URL
// unchanged. Tests that don't care about SSRF policy use this so they can
// focus on wrapper behavior (retries, size caps, header handling, etc).
func passthroughValidator(rawURL string, _ bool) (string, error) {
	return rawURL, nil
}

// rejectSchemeValidator is a fake URLValidator that rejects any URL whose
// scheme is not http/https — enough to exercise the redirect-guard path
// without depending on DefaultURLValidator (tested separately).
func rejectSchemeValidator(rawURL string, _ bool) (string, error) {
	u, err := neturl.Parse(rawURL)
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("disallowed scheme %q", u.Scheme)
	}
	return rawURL, nil
}

func newTestWrapper(opts ...Option) *Wrapper {
	base := []Option{
		WithURLValidator(passthroughValidator),
		WithAllowHTTP(true),
	}
	return NewWrapper(append(base, opts...)...)
}

func TestWrapperSendRejectsOversizedRequestBody(t *testing.T) {
	wrapper := newTestWrapper()

	payload := make([]byte, MaxRequestBodyBytes+1)
	_, err := wrapper.Send(context.Background(), Request{
		URL:  "http://example.com/hook",
		Body: payload,
	})
	if err == nil || !strings.Contains(err.Error(), "request payload exceeds") {
		t.Fatalf("expected oversized request body error, got: %v", err)
	}
}

func TestWrapperSendRejectsTokenizedQueryURL(t *testing.T) {
	wrapper := newTestWrapper()

	_, err := wrapper.Send(context.Background(), Request{
		URL:  "http://example.com/hook?token=secret",
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "query authentication is not allowed") {
		t.Fatalf("expected query token rejection, got: %v", err)
	}
}

func TestWrapperSendRejectsQueryAuthCaseVariants(t *testing.T) {
	testCases := []string{
		"http://example.com/hook?Token=secret",
		"http://example.com/hook?AUTH=secret",
		"http://example.com/hook?apiKey=secret",
	}

	for _, testURL := range testCases {
		t.Run(testURL, func(t *testing.T) {
			wrapper := newTestWrapper()

			_, err := wrapper.Send(context.Background(), Request{
				URL:  testURL,
				Body: []byte(`{"message":"hello"}`),
			})
			if err == nil || !strings.Contains(err.Error(), "query authentication is not allowed") {
				t.Fatalf("expected query auth rejection for %q, got: %v", testURL, err)
			}
		})
	}
}

func TestWrapperSendNoURLValidatorConfigured(t *testing.T) {
	// NewWrapper always defaults to DefaultURLValidator, so exercising the
	// "no validator" defensive branch in Send requires constructing a
	// Wrapper directly with its zero-value urlValidator (only possible
	// from within this package, since the field is unexported).
	wrapper := &Wrapper{
		clientFactory: defaultClientFactory,
		retryPolicy:   RetryPolicy{MaxAttempts: 1},
		allowHTTP:     true,
	}

	_, err := wrapper.Send(context.Background(), Request{
		URL:  "http://example.com/hook",
		Body: []byte(`{"message":"hi"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "no URL validator configured") {
		t.Fatalf("expected explicit no-validator error, got: %v", err)
	}
}

func TestNewWrapperDefaultsToDefaultURLValidator(t *testing.T) {
	wrapper := NewWrapper()
	if wrapper.urlValidator == nil {
		t.Fatal("expected NewWrapper() to default urlValidator to DefaultURLValidator")
	}
}

func TestWrapperSendRejectsUserInfoInDestinationURL(t *testing.T) {
	wrapper := newTestWrapper()

	_, err := wrapper.Send(context.Background(), Request{ //nolint:gosec // test verifies rejection of credentials in URL
		URL:  "https://user:pass@example.com/hook",
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "destination URL validation failed") {
		t.Fatalf("expected destination validation failure, got: %v", err)
	}
}

func TestWrapperSendRejectsFragmentInDestinationURL(t *testing.T) {
	wrapper := newTestWrapper()

	_, err := wrapper.Send(context.Background(), Request{
		URL:  "https://example.com/hook#fragment",
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "destination URL validation failed") {
		t.Fatalf("expected destination validation failure, got: %v", err)
	}
}

func TestWrapperSendRejectsEmptyHostname(t *testing.T) {
	wrapper := newTestWrapper()

	_, err := wrapper.Send(context.Background(), Request{
		URL:  "file:///etc/passwd",
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "destination URL validation failed") {
		t.Fatalf("expected empty-hostname rejection, got: %v", err)
	}
}

func TestWrapperSendRejectsWhenValidatorErrors(t *testing.T) {
	wrapper := newTestWrapper(WithURLValidator(func(string, bool) (string, error) {
		return "", fmt.Errorf("blocked by policy")
	}))

	_, err := wrapper.Send(context.Background(), Request{
		URL:  "https://example.com/hook",
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "destination URL validation failed") {
		t.Fatalf("expected validator error to surface as destination validation failure, got: %v", err)
	}
}

func TestWrapperSendRejectsInvalidValidatedURL(t *testing.T) {
	wrapper := newTestWrapper(WithURLValidator(func(string, bool) (string, error) {
		return "http://[::1", nil // malformed, will fail neturl.Parse
	}))

	_, err := wrapper.Send(context.Background(), Request{
		URL:  "https://example.com/hook",
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "destination URL validation failed") {
		t.Fatalf("expected malformed validated URL rejection, got: %v", err)
	}
}

func TestWrapperSendRejectsInvalidRequestURL(t *testing.T) {
	wrapper := newTestWrapper()

	_, err := wrapper.Send(context.Background(), Request{
		URL:  "http://[::1", // malformed
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "invalid destination URL") {
		t.Fatalf("expected invalid destination URL error, got: %v", err)
	}
}

func TestWrapperSendRejectsRedirectTargetWithDisallowedScheme(t *testing.T) {
	var attempts int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		http.Redirect(w, r, "ftp://example.com/redirected", http.StatusFound)
	}))
	defer server.Close()

	wrapper := newTestWrapper(WithURLValidator(rejectSchemeValidator), WithRetryPolicy(RetryPolicy{MaxAttempts: 1}))

	_, err := wrapper.Send(context.Background(), Request{
		URL:  server.URL,
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "outbound request failed") {
		t.Fatalf("expected outbound failure due to redirect target validation, got: %v", err)
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("expected only initial request due to blocked redirect, got %d attempts", got)
	}
}

func TestWrapperSendRejectsRedirectTargetWithQueryAuth(t *testing.T) {
	var attempts int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		http.Redirect(w, r, "https://example.com/redirected?Token=secret", http.StatusFound)
	}))
	defer server.Close()

	wrapper := newTestWrapper(WithRetryPolicy(RetryPolicy{MaxAttempts: 1}))

	_, err := wrapper.Send(context.Background(), Request{
		URL:  server.URL,
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "outbound request failed") {
		t.Fatalf("expected outbound failure due to redirect query auth validation, got: %v", err)
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("expected only initial request due to blocked redirect, got %d attempts", got)
	}
}

func TestWrapperRetriesOn429ThenSucceeds(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := atomic.AddInt32(&calls, 1)
		if current == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	wrapper := newTestWrapper()
	wrapper.sleep = func(time.Duration) {}
	wrapper.jitterNanos = func(int64) int64 { return 0 }

	result, err := wrapper.Send(context.Background(), Request{
		URL:  server.URL,
		Body: []byte(`{"message":"hello"}`),
	})
	if err != nil {
		t.Fatalf("expected success after retry, got error: %v", err)
	}
	if result.Attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", result.Attempts)
	}
}

func TestWrapperSendSuccessWithValidatedDestination(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Fatalf("expected default content-type, got %q", got)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	wrapper := newTestWrapper(
		WithRetryPolicy(RetryPolicy{MaxAttempts: 1}),
		WithClientFactory(func(bool, int) *http.Client { return server.Client() }),
	)

	result, err := wrapper.Send(context.Background(), Request{
		URL:  server.URL,
		Body: []byte(`{"message":"hello"}`),
	})
	if err != nil {
		t.Fatalf("expected successful send, got error: %v", err)
	}
	if result.Attempts != 1 {
		t.Fatalf("expected 1 attempt, got %d", result.Attempts)
	}
	if result.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, result.StatusCode)
	}
}

func TestWrapperDoesNotRetryOn400(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	wrapper := newTestWrapper()
	wrapper.sleep = func(time.Duration) {}
	wrapper.jitterNanos = func(int64) int64 { return 0 }

	_, err := wrapper.Send(context.Background(), Request{
		URL:  server.URL,
		Body: []byte(`{"message":"hello"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "status 400") {
		t.Fatalf("expected non-retryable 400 error, got: %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected exactly one request attempt, got %d", calls)
	}
}

// replyBody starts every reply in the tests below. It is a complete JSON object,
// so a hint or a Result built from part of a longer body would show it.
const replyBody = `{"message":"zq9-hint"}`

// smallReply answers with replyBody alone.
func smallReply(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, replyBody)
	}
}

// oversizedReply answers with a body over the size limit that is still valid JSON.
func oversizedReply(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, replyBody+strings.Repeat(" ", MaxResponseBodyBytes))
	}
}

// cutOffReply drops the connection before the declared end of the body.
func cutOffReply(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, replyBody)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
}

// stalledReply sends the headers and part of the body, then waits for the
// client to go away.
func stalledReply(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// The server notices a closed connection only once the body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, replyBody)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}
}

// incompleteReplies are the replies whose body cannot be returned.
var incompleteReplies = map[string]func(status int) http.HandlerFunc{
	"oversized": oversizedReply,
	"cut off":   cutOffReply,
}

// newReplyServer answers with replies in order, repeating the last one. After 10
// requests it answers 400, which ends any retry loop.
func newReplyServer(t *testing.T, replies ...http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	requests := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(requests.Add(1))
		if n > 10 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		replies[min(n, len(replies))-1](w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, requests
}

// assertIncomplete fails unless Send succeeded and marked the body incomplete.
func assertIncomplete(t *testing.T, res *Result, err error, status int) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.StatusCode != status || res.Attempts != 1 {
		t.Errorf("status = %d after %d attempts, want %d after 1", res.StatusCode, res.Attempts, status)
	}
	if res.ResponseBody != nil || !res.ResponseBodyIncomplete {
		t.Errorf("body of %d bytes, incomplete = %t, want a nil body marked incomplete", len(res.ResponseBody), res.ResponseBodyIncomplete)
	}
}

// assertComplete fails unless Send succeeded with the whole of replyBody.
func assertComplete(t *testing.T, res *Result, err error, attempts int) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.StatusCode != http.StatusOK || res.Attempts != attempts {
		t.Errorf("status = %d after %d attempts, want 200 after %d", res.StatusCode, res.Attempts, attempts)
	}
	if string(res.ResponseBody) != replyBody || res.ResponseBodyIncomplete {
		t.Errorf("body of %d bytes, incomplete = %t, want %q marked complete", len(res.ResponseBody), res.ResponseBodyIncomplete, replyBody)
	}
}

func TestWrapperSendStatusDecidesOutcome(t *testing.T) {
	replies := map[string]func(status int) http.HandlerFunc{"small": smallReply}
	for kind, reply := range incompleteReplies {
		replies[kind] = reply
	}
	tests := []struct {
		status       int
		onlyIfUnsent bool
		wantRequests int32
	}{
		{http.StatusOK, false, 1},
		{http.StatusOK, true, 1},
		{http.StatusBadRequest, false, 1},
		{http.StatusBadRequest, true, 1},
		{http.StatusTooManyRequests, false, 3},
		{http.StatusTooManyRequests, true, 3},
		{http.StatusServiceUnavailable, false, 3},
		{http.StatusServiceUnavailable, true, 1},
	}
	for kind, reply := range replies {
		for _, tc := range tests {
			t.Run(fmt.Sprintf("%s/%d/onlyIfUnsent=%t", kind, tc.status, tc.onlyIfUnsent), func(t *testing.T) {
				srv, requests := newReplyServer(t, reply(tc.status))

				_, res, err := sendCounted(context.Background(), srv.Client().Transport, srv.URL, tc.onlyIfUnsent)

				if got := requests.Load(); got != tc.wantRequests {
					t.Errorf("requests = %d, want %d", got, tc.wantRequests)
				}
				if tc.status == http.StatusOK {
					if kind == "small" {
						assertComplete(t, res, err, 1)
					} else {
						assertIncomplete(t, res, err, tc.status)
					}
					return
				}
				want := fmt.Sprintf("provider returned status %d", tc.status)
				if kind == "small" {
					want += ": zq9-hint"
				}
				if err == nil || err.Error() != want {
					t.Errorf("err = %v, want %q", err, want)
				}
			})
		}
	}
}

func TestWrapperSendRecoversAfterIncompleteBody(t *testing.T) {
	for kind, reply := range incompleteReplies {
		for _, tc := range []struct {
			status       int
			onlyIfUnsent bool
		}{
			{http.StatusServiceUnavailable, false},
			{http.StatusTooManyRequests, false},
			{http.StatusTooManyRequests, true},
		} {
			t.Run(fmt.Sprintf("%s/%d/onlyIfUnsent=%t", kind, tc.status, tc.onlyIfUnsent), func(t *testing.T) {
				srv, requests := newReplyServer(t, reply(tc.status), smallReply(http.StatusOK))

				_, res, err := sendCounted(context.Background(), srv.Client().Transport, srv.URL, tc.onlyIfUnsent)

				assertComplete(t, res, err, 2)
				if got := requests.Load(); got != 2 {
					t.Errorf("requests = %d, want 2", got)
				}
			})
		}
	}
}

func TestRetryOnlyIfUnsentIncompleteBodyAfterRedirect(t *testing.T) {
	redirect := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
	}
	for kind, reply := range incompleteReplies {
		t.Run(kind, func(t *testing.T) {
			srv, requests := newReplyServer(t, redirect, reply(http.StatusTooManyRequests))

			attempts, _, err := sendCounted(context.Background(), srv.Client().Transport, srv.URL, true)

			if err == nil || err.Error() != "provider returned status 429" {
				t.Errorf("err = %v, want status 429", err)
			}
			if got := requests.Load(); got != 2 || attempts != 1 {
				t.Errorf("requests = %d in %d attempts, want 2 in 1", got, attempts)
			}
		})
	}
}

func TestWrapperSendStatusOutlivesClientTimeout(t *testing.T) {
	tests := map[string]struct {
		status       int
		wantRequests int
	}{
		"success":       {http.StatusOK, 1},
		"not retryable": {http.StatusBadRequest, 1},
		"retryable":     {http.StatusServiceUnavailable, 3},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// The bubble's clock moves only while every goroutine waits, so the
			// timeout cannot fire before the client has the status.
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					requests++
					if requests > 10 {
						return statusResponse(req, http.StatusBadRequest, ""), nil // ends any retry loop
					}
					return bodyStub(tc.status, func([]byte) (int, error) {
						select {
						case <-req.Context().Done():
							return 0, req.Context().Err()
						case <-time.After(5 * time.Second):
							t.Error("the client timeout did not end the body read")
							return 0, io.EOF
						}
					})(req)
				})
				factory := WithClientFactory(func(bool, int) *http.Client {
					return &http.Client{Transport: rt, Timeout: 20 * time.Millisecond}
				})

				_, res, err := sendCounted(context.Background(), nil, "http://example.com/", false, factory)

				if requests != tc.wantRequests {
					t.Errorf("requests = %d, want %d", requests, tc.wantRequests)
				}
				if tc.status == http.StatusOK {
					assertIncomplete(t, res, err, tc.status)
					return
				}
				if want := fmt.Sprintf("provider returned status %d", tc.status); err == nil || err.Error() != want {
					t.Fatalf("err = %v, want %q", err, want)
				}
				if errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("err = %v matches context.DeadlineExceeded", err)
				}
			})
		})
	}
}

func TestWrapperSendSuccessOutlivesCancelDuringStalledBody(t *testing.T) {
	for _, onlyIfUnsent := range []bool{false, true} {
		t.Run(fmt.Sprintf("onlyIfUnsent=%t", onlyIfUnsent), func(t *testing.T) {
			srv, requests := newReplyServer(t, stalledReply(http.StatusOK))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// Cancel on the client's first read of the body: only then is it
			// certain that the client has the status.
			rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				resp, err := srv.Client().Transport.RoundTrip(req)
				if err != nil {
					return nil, err
				}
				body := resp.Body
				resp.Body = struct {
					io.Reader
					io.Closer
				}{readFunc(func(p []byte) (int, error) {
					cancel()
					return body.Read(p)
				}), body}
				return resp, nil
			})

			_, res, err := sendCounted(ctx, rt, srv.URL, onlyIfUnsent)

			assertIncomplete(t, res, err, http.StatusOK)
			if ctx.Err() == nil {
				t.Error("ctx did not end")
			}
			if got := requests.Load(); got != 1 {
				t.Errorf("requests = %d, want 1", got)
			}
		})
	}
}

func TestWrapperSendIgnoresCloseError(t *testing.T) {
	tests := map[string]struct {
		statuses     []int // consumed in order; the last one repeats
		wantRequests int
		wantErr      string
	}{
		"success":         {[]int{200}, 1, ""},
		"hint kept":       {[]int{400}, 1, "provider returned status 400: zq9-hint"},
		"retried":         {[]int{503, 200}, 2, ""},
		"retries used up": {[]int{503}, 3, "provider returned status 503: zq9-hint"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			requests := 0
			rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				resp := statusResponse(req, tc.statuses[min(requests, len(tc.statuses))-1], "")
				resp.Body = closeErrorBody{strings.NewReader(replyBody), errors.New("close failed")}
				return resp, nil
			})

			_, res, err := sendCounted(context.Background(), rt, "http://example.com/", false)

			if requests != tc.wantRequests {
				t.Errorf("requests = %d, want %d", requests, tc.wantRequests)
			}
			if tc.wantErr == "" {
				assertComplete(t, res, err, tc.wantRequests)
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// closeRecorder is a response body that records how it is used.
type closeRecorder struct {
	io.Reader
	reads, closes  int
	readAfterClose bool
}

func (b *closeRecorder) Read(p []byte) (int, error) {
	b.reads++
	b.readAfterClose = b.readAfterClose || b.closes > 0
	return b.Reader.Read(p)
}

func (b *closeRecorder) Close() error {
	b.closes++
	return nil
}

func TestWrapperSendClosesEveryBody(t *testing.T) {
	readers := map[string]func() io.Reader{
		"complete":  func() io.Reader { return strings.NewReader(replyBody) },
		"oversized": func() io.Reader { return strings.NewReader(strings.Repeat(" ", MaxResponseBodyBytes+1)) },
		"failing":   func() io.Reader { return iotest.ErrReader(errors.New("read failed")) },
	}
	statuses := map[string][]int{ // one per expected attempt; the last one repeats
		"success":       {http.StatusOK},
		"not retryable": {http.StatusBadRequest},
		"retried":       {http.StatusServiceUnavailable, http.StatusOK},
	}
	for kind, newReader := range readers {
		for name, sequence := range statuses {
			t.Run(kind+"/"+name, func(t *testing.T) {
				var bodies []*closeRecorder
				rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					body := &closeRecorder{Reader: newReader()}
					bodies = append(bodies, body)
					resp := statusResponse(req, sequence[min(len(bodies), len(sequence))-1], "")
					resp.Body = body
					return resp, nil
				})

				// Only the use of the bodies matters here, not the outcome.
				_, _, _ = sendCounted(context.Background(), rt, "http://example.com/", false)

				if len(bodies) != len(sequence) {
					t.Errorf("attempts = %d, want %d", len(bodies), len(sequence))
				}
				for i, body := range bodies {
					if body.closes != 1 {
						t.Errorf("attempt %d: body closed %d times, want once", i+1, body.closes)
					}
					if body.reads == 0 || body.readAfterClose {
						t.Errorf("attempt %d: %d reads, read after close = %t, want the close after the read", i+1, body.reads, body.readAfterClose)
					}
				}
			})
		}
	}
}

// newSwitchingServer answers every request with a 101 and holds the connection
// until the client closes it, but at most 5 seconds.
func newSwitchingServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	requests := &atomic.Int32{}
	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer conn.Close()
		timer := time.AfterFunc(5*time.Second, func() { _ = conn.Close() })
		defer timer.Stop()
		_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		_, _ = io.Copy(io.Discard, conn)
	}))
	return srv, requests
}

func TestWrapperSendDoesNotWaitAfterSwitchingProtocols(t *testing.T) {
	tests := map[string]struct{ ctxTimeout, clientTimeout time.Duration }{
		"no time limit":  {},
		"ctx deadline":   {ctxTimeout: 200 * time.Millisecond},
		"client timeout": {clientTimeout: 200 * time.Millisecond},
	}
	for name, tc := range tests {
		for _, onlyIfUnsent := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/onlyIfUnsent=%t", name, onlyIfUnsent), func(t *testing.T) {
				// The bubble's clock moves only while every goroutine waits, so
				// any wait in Send shows in the elapsed time.
				synctest.Test(t, func(t *testing.T) {
					srv, requests := newSwitchingServer(t)
					client := srv.Client()
					client.Timeout = tc.clientTimeout
					ctx := context.Background()
					if tc.ctxTimeout > 0 {
						var cancel context.CancelFunc
						ctx, cancel = context.WithTimeout(ctx, tc.ctxTimeout)
						defer cancel()
					}
					start := time.Now()

					_, _, err := sendCounted(ctx, nil, "http://example.com/", onlyIfUnsent,
						WithClientFactory(func(bool, int) *http.Client { return client }))

					if elapsed := time.Since(start); elapsed != 0 {
						t.Errorf("Send waited %v", elapsed)
					}
					if err == nil || err.Error() != "provider returned status 101" {
						t.Errorf("err = %v, want status 101", err)
					}
					if got := requests.Load(); got != 1 {
						t.Errorf("requests = %d, want 1", got)
					}
				})
			})
		}
	}
}

func TestWrapperSendClosesSwitchingProtocolsBodyUnread(t *testing.T) {
	for _, onlyIfUnsent := range []bool{false, true} {
		t.Run(fmt.Sprintf("onlyIfUnsent=%t", onlyIfUnsent), func(t *testing.T) {
			requests := 0
			body := &closeRecorder{Reader: strings.NewReader(replyBody)}
			rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				resp := statusResponse(req, http.StatusSwitchingProtocols, "")
				resp.Body = body
				return resp, nil
			})

			_, _, err := sendCounted(context.Background(), rt, "http://example.com/", onlyIfUnsent)

			if err == nil || err.Error() != "provider returned status 101" {
				t.Errorf("err = %v, want status 101", err)
			}
			if requests != 1 || body.reads != 0 || body.closes != 1 {
				t.Errorf("requests = %d, reads = %d, closes = %d, want 1, 0 and 1", requests, body.reads, body.closes)
			}
		})
	}
}

// An oversized body is not a failed read, so the status decides even if ctx
// ended in the meantime.
func TestWrapperSendOversizedBodyAfterContextEnds(t *testing.T) {
	tests := map[string]struct {
		status, maxAttempts int
		wantErr             string
	}{
		"success":                  {http.StatusOK, 3, ""},
		"not retryable":            {http.StatusBadRequest, 3, "provider returned status 400"},
		"retryable, last attempt":  {http.StatusServiceUnavailable, 1, "provider returned status 503"},
		"retryable, attempts left": {http.StatusServiceUnavailable, 3, "outbound request cancelled: context canceled"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			body := strings.NewReader(replyBody + strings.Repeat(" ", MaxResponseBodyBytes))
			requests := 0
			stub := bodyStub(tc.status, func(p []byte) (int, error) {
				cancel()
				return body.Read(p)
			})
			w := newBackoffWrapper(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				return stub(req)
			}), tc.maxAttempts)

			res, err := sendGuarded(ctx, t, w, false)

			if requests != 1 {
				t.Errorf("requests = %d, want 1", requests)
			}
			if tc.wantErr == "" {
				assertIncomplete(t, res, err, tc.status)
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestWrapperSendReturnsBodyOfExactlyTheCap(t *testing.T) {
	want := strings.Repeat("x", MaxResponseBodyBytes-1) + "y"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, want)
	}))
	defer server.Close()

	result, err := newTestWrapper().Send(context.Background(), Request{URL: server.URL})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Not printed: the body is 1 MiB.
	if string(result.ResponseBody) != want {
		t.Fatalf("body of %d bytes differs from the %d bytes sent", len(result.ResponseBody), len(want))
	}
}

func TestWrapperSendStopsReadingResponseAtTheCap(t *testing.T) {
	// The body ends on its own, so a missing cap cannot exhaust memory.
	const offered = 4 * 1024 * 1024
	read := 0
	w := newBackoffWrapper(bodyStub(http.StatusOK, func(p []byte) (int, error) {
		if read == offered {
			return 0, io.EOF
		}
		n := min(len(p), offered-read)
		read += n
		return n, nil
	}), 1)

	// Only the amount read matters here, not what Send makes of the body.
	_, _ = sendGuarded(context.Background(), t, w, false)

	if read == 0 || read > MaxResponseBodyBytes+1 {
		t.Fatalf("read %d bytes of the response body, want 1 to %d", read, MaxResponseBodyBytes+1)
	}
}

func TestSanitizeOutboundHeadersAllowlist(t *testing.T) {
	headers := sanitizeOutboundHeaders(map[string]string{
		"Content-Type":  "application/json",
		"User-Agent":    "notify-transport/1.0",
		"X-Request-ID":  "abc",
		"X-Gotify-Key":  "secret",
		"Authorization": "Bearer token",
		"Cookie":        "sid=1",
	})

	if len(headers) != 5 {
		t.Fatalf("expected 5 allowed headers, got %d", len(headers))
	}
	if _, ok := headers["Authorization"]; !ok {
		t.Fatalf("authorization header must be allowed for ntfy Bearer auth")
	}
	if _, ok := headers["Cookie"]; ok {
		t.Fatalf("cookie header must be stripped")
	}
}

func TestSanitizeOutboundHeadersAllowsWebPushHeaders(t *testing.T) {
	headers := sanitizeOutboundHeaders(map[string]string{
		"Content-Encoding": "aes128gcm",
		"TTL":              "2419200",
		"Urgency":          "high",
		"Topic":            "my-topic",
		"X-Foo":            "should-be-stripped",
	})

	if len(headers) != 4 {
		t.Fatalf("expected 4 allowed headers, got %d: %#v", len(headers), headers)
	}
	for _, key := range []string{"Content-Encoding", "Ttl", "Urgency", "Topic"} {
		if _, ok := headers[key]; !ok {
			t.Fatalf("expected %q to be allowed, got %#v", key, headers)
		}
	}
	if _, ok := headers["X-Foo"]; ok {
		t.Fatalf("expected non-allowlisted header to be stripped, got %#v", headers)
	}
}

func TestWrapperSendPassesThroughWebPushHeaders(t *testing.T) {
	var captured http.Header
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = r.Header.Clone()
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	wrapper := newTestWrapper(
		WithRetryPolicy(RetryPolicy{MaxAttempts: 1}),
		WithClientFactory(func(bool, int) *http.Client { return server.Client() }),
	)

	_, err := wrapper.Send(context.Background(), Request{
		URL: server.URL,
		Headers: map[string]string{
			"Content-Encoding": "aes128gcm",
			"TTL":              "2419200",
			"Urgency":          "high",
			"Topic":            "my-topic",
			"X-Foo":            "should-be-stripped",
		},
		Body: []byte("ciphertext"),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := captured.Get("Content-Encoding"); got != "aes128gcm" {
		t.Fatalf("expected Content-Encoding to pass through, got %q", got)
	}
	if got := captured.Get("TTL"); got != "2419200" {
		t.Fatalf("expected TTL to pass through, got %q", got)
	}
	if got := captured.Get("Urgency"); got != "high" {
		t.Fatalf("expected Urgency to pass through, got %q", got)
	}
	if got := captured.Get("Topic"); got != "my-topic" {
		t.Fatalf("expected Topic to pass through, got %q", got)
	}
	if got := captured.Get("X-Foo"); got != "" {
		t.Fatalf("expected non-allowlisted header to be stripped, got %q", got)
	}
}

func TestSanitizeOutboundHeadersAllowsAccept(t *testing.T) {
	for _, name := range []string{"Accept", "accept"} {
		t.Run(name, func(t *testing.T) {
			headers := sanitizeOutboundHeaders(map[string]string{name: "application/json"})

			if got := headers["Accept"]; got != "application/json" {
				t.Fatalf("expected %q to be allowed as Accept, got %#v", name, headers)
			}
		})
	}
}

func TestWrapperSendAcceptHeader(t *testing.T) {
	tests := map[string]struct {
		headers map[string]string
		want    []string
	}{
		"set":   {map[string]string{"Accept": "application/json"}, []string{"application/json"}},
		"unset": {nil, nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var captured http.Header
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				captured = r.Header.Clone()
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()

			wrapper := newTestWrapper(
				WithRetryPolicy(RetryPolicy{MaxAttempts: 1}),
				WithClientFactory(func(bool, int) *http.Client { return server.Client() }),
			)

			if _, err := wrapper.Send(context.Background(), Request{URL: server.URL, Headers: tt.headers}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got := captured.Values("Accept"); !slices.Equal(got, tt.want) {
				t.Fatalf("Accept = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWrapperApplyRedirectGuardNilClient(t *testing.T) {
	wrapper := newTestWrapper()
	wrapper.applyRedirectGuard(nil)
}

func TestWrapperApplyRedirectGuardPreservesOriginalBehavior(t *testing.T) {
	wrapper := newTestWrapper()
	baseErr := fmt.Errorf("base redirect policy")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return baseErr
	}}

	wrapper.applyRedirectGuard(client)
	err := client.CheckRedirect(&http.Request{URL: &neturl.URL{Scheme: "https", Host: "example.com"}}, nil)
	if !errors.Is(err, baseErr) {
		t.Fatalf("expected original redirect policy error, got: %v", err)
	}
}

func TestWrapperApplyRedirectGuardRejectsNilRequestURL(t *testing.T) {
	wrapper := newTestWrapper()
	client := &http.Client{}
	wrapper.applyRedirectGuard(client)

	err := client.CheckRedirect(&http.Request{}, nil)
	if err == nil || !strings.Contains(err.Error(), "destination URL validation failed") {
		t.Fatalf("expected validation failure for nil request URL, got: %v", err)
	}
}

func TestWrapperApplyRedirectGuardAllowsValidatedDestination(t *testing.T) {
	wrapper := newTestWrapper()
	client := &http.Client{}
	wrapper.applyRedirectGuard(client)

	err := client.CheckRedirect(&http.Request{URL: &neturl.URL{Scheme: "https", Host: "example.com", Path: "/hook"}}, nil)
	if err != nil {
		t.Fatalf("expected validated destination to pass guard, got: %v", err)
	}
}

func TestBuildSafeRequestURLPreservesHostnameForTLS(t *testing.T) {
	destinationURL := &neturl.URL{
		Scheme: "https",
		Host:   "example.com",
		Path:   "/webhook",
	}

	safeURL := buildSafeRequestURL(destinationURL)

	if safeURL.Hostname() != "example.com" {
		t.Fatalf("expected hostname 'example.com' preserved in URL for TLS SNI, got %q", safeURL.Hostname())
	}
	if safeURL.Scheme != "https" {
		t.Fatalf("expected scheme 'https', got %q", safeURL.Scheme)
	}
	if safeURL.Path != "/webhook" {
		t.Fatalf("expected path '/webhook', got %q", safeURL.Path)
	}
}

func TestBuildSafeRequestURLDefaultsEmptyPathToSlash(t *testing.T) {
	destinationURL := &neturl.URL{Scheme: "http", Host: "localhost"}

	safeURL := buildSafeRequestURL(destinationURL)
	if safeURL.Path != "/" {
		t.Fatalf("expected default path '/', got %q", safeURL.Path)
	}
}

func TestBuildSafeRequestURLPreservesQueryString(t *testing.T) {
	destinationURL := &neturl.URL{
		Scheme:   "https",
		Host:     "example.com",
		Path:     "/hook",
		RawQuery: "key=value",
	}

	safeURL := buildSafeRequestURL(destinationURL)
	if safeURL.RawQuery != "key=value" {
		t.Fatalf("expected query 'key=value', got %q", safeURL.RawQuery)
	}
}

// ===== Additional coverage for uncovered paths =====

type errReader struct{}

func (errReader) Read([]byte) (int, error) {
	return 0, errors.New("simulated read error")
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestShouldRetryComprehensive(t *testing.T) {
	tests := []struct {
		name     string
		resp     *http.Response
		err      error
		expected bool
	}{
		{"nil resp nil err", nil, nil, false},
		{"timeout error string", nil, errors.New("operation timeout"), true},
		{"connection error string", nil, errors.New("connection reset"), true},
		{"unrelated error", nil, errors.New("json parse error"), false},
		{"500 response", &http.Response{StatusCode: 500}, nil, true},
		{"502 response", &http.Response{StatusCode: 502}, nil, true},
		{"503 response", &http.Response{StatusCode: 503}, nil, true},
		{"429 response", &http.Response{StatusCode: 429}, nil, true},
		{"200 response", &http.Response{StatusCode: 200}, nil, false},
		{"400 response", &http.Response{StatusCode: 400}, nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldRetry(tt.resp, tt.err); got != tt.expected {
				t.Fatalf("shouldRetry = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestShouldRetryNetError(t *testing.T) {
	netErr := &net.DNSError{Err: "no such host", Name: "example.invalid"}
	if !shouldRetry(nil, netErr) {
		t.Fatal("expected net.Error to trigger retry via errors.As fallback")
	}
}

func TestReadCappedResponseBodyReadError(t *testing.T) {
	want := errors.New("simulated read error")
	body := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(want))
	content, err := readCappedResponseBody(body)
	if err != want || content != nil {
		t.Fatalf("got %q, %v, want a nil body and the reader's own error", content, err)
	}
}

func TestReadCappedResponseBodyOversize(t *testing.T) {
	oversized := strings.NewReader(strings.Repeat("x", MaxResponseBodyBytes+10))
	content, err := readCappedResponseBody(oversized)
	if !errors.Is(err, errResponseTooLarge) || content != nil {
		t.Fatalf("got %d bytes, %v, want a nil body and errResponseTooLarge", len(content), err)
	}
}

func TestReadCappedResponseBodySuccess(t *testing.T) {
	content, err := readCappedResponseBody(strings.NewReader("hello"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(content) != "hello" {
		t.Fatalf("expected 'hello', got %q", string(content))
	}
}

func TestHasDisallowedQueryAuthKeyAllVariants(t *testing.T) {
	tests := []struct {
		name     string
		key      string
		expected bool
	}{
		{"token", "token", true},
		{"auth", "auth", true},
		{"apikey", "apikey", true},
		{"api_key", "api_key", true},
		{"TOKEN uppercase", "TOKEN", true},
		{"Api_Key mixed", "Api_Key", true},
		{"safe key", "callback", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasDisallowedQueryAuthKey(tt.key + "=secret"); got != tt.expected {
				t.Fatalf("hasDisallowedQueryAuthKey with key %q = %v, want %v", tt.key, got, tt.expected)
			}
		})
	}
}

func TestHasDisallowedQueryAuthKeyEmptyQuery(t *testing.T) {
	if hasDisallowedQueryAuthKey("") {
		t.Fatal("expected empty query to be safe")
	}
}

func TestWaitBeforeRetryBasic(t *testing.T) {
	wrapper := newTestWrapper()
	var sleptDuration time.Duration
	wrapper.sleep = func(d time.Duration) { sleptDuration = d }
	wrapper.jitterNanos = func(int64) int64 { return 0 }
	wrapper.retryPolicy.BaseDelay = 100 * time.Millisecond
	wrapper.retryPolicy.MaxDelay = 1 * time.Second

	if err := wrapper.waitBeforeRetry(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if sleptDuration != 100*time.Millisecond {
		t.Fatalf("expected 100ms delay for attempt 1, got %v", sleptDuration)
	}

	if err := wrapper.waitBeforeRetry(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	if sleptDuration != 200*time.Millisecond {
		t.Fatalf("expected 200ms delay for attempt 2, got %v", sleptDuration)
	}
}

func TestWaitBeforeRetryClampedToMax(t *testing.T) {
	wrapper := newTestWrapper()
	var sleptDuration time.Duration
	wrapper.sleep = func(d time.Duration) { sleptDuration = d }
	wrapper.jitterNanos = func(int64) int64 { return 0 }
	wrapper.retryPolicy.BaseDelay = 1 * time.Second
	wrapper.retryPolicy.MaxDelay = 2 * time.Second

	if err := wrapper.waitBeforeRetry(context.Background(), 5); err != nil {
		t.Fatal(err)
	}
	if sleptDuration != 2*time.Second {
		t.Fatalf("expected clamped delay of 2s, got %v", sleptDuration)
	}
}

func TestWaitBeforeRetryDefaults(t *testing.T) {
	wrapper := newTestWrapper()
	wrapper.jitterNanos = nil
	wrapper.sleep = nil
	wrapper.retryPolicy.BaseDelay = 1 * time.Millisecond
	wrapper.retryPolicy.MaxDelay = 2 * time.Millisecond
	if err := wrapper.waitBeforeRetry(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
}

func TestWaitBeforeRetryContextAlreadyDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wrapper := newTestWrapper()
	wrapper.sleep = func(time.Duration) { t.Error("waited although the context had ended") }

	if err := wrapper.waitBeforeRetry(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestWrapperSendExhaustsRetriesOnTransportError(t *testing.T) {
	var calls int32
	wrapper := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				atomic.AddInt32(&calls, 1)
				return nil, errors.New("connection timeout failure")
			}),
		}
	}))
	wrapper.sleep = func(time.Duration) {}
	wrapper.jitterNanos = func(int64) int64 { return 0 }

	_, err := wrapper.Send(context.Background(), Request{
		URL:  "http://localhost:19999/hook",
		Body: []byte(`{"msg":"test"}`),
	})
	if err == nil {
		t.Fatal("expected error after transport failures")
	}
	if !strings.Contains(err.Error(), "outbound request failed") {
		t.Fatalf("expected outbound request failed message, got: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("expected 3 attempts, got %d", got)
	}
}

func TestWrapperSendExhaustsRetriesOn500(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	wrapper := newTestWrapper()
	wrapper.sleep = func(time.Duration) {}
	wrapper.jitterNanos = func(int64) int64 { return 0 }

	_, err := wrapper.Send(context.Background(), Request{
		URL:  server.URL,
		Body: []byte(`{"msg":"test"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("expected 500 status error, got: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("expected 3 attempts for 500 retries, got %d", got)
	}
}

func TestWrapperSendTransportErrorNoRetry(t *testing.T) {
	wrapper := newTestWrapper(
		WithRetryPolicy(RetryPolicy{MaxAttempts: 1}),
		WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					return nil, errors.New("some unretryable error")
				}),
			}
		}),
	)

	_, err := wrapper.Send(context.Background(), Request{
		URL:  "http://localhost:19999/hook",
		Body: []byte(`{"msg":"test"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "outbound request failed") {
		t.Fatalf("expected outbound request failed, got: %v", err)
	}
}

func TestSanitizeTransportErrorReason(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected string
	}{
		{name: "nil error", err: nil, expected: "connection failed"},
		{name: "dns error", err: errors.New("dial tcp: lookup gotify.example: no such host"), expected: "dns lookup failed"},
		{name: "connection refused", err: errors.New("connect: connection refused"), expected: "connection refused"},
		{name: "network unreachable", err: errors.New("connect: no route to host"), expected: "network unreachable"},
		{name: "timeout", err: errors.New("context deadline exceeded"), expected: "request timed out"},
		{name: "tls failure", err: errors.New("tls: handshake failure"), expected: "tls handshake failed"},
		{name: "fallback", err: errors.New("some unexpected transport error"), expected: "connection failed"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			actual := sanitizeTransportErrorReason(testCase.err)
			if actual != testCase.expected {
				t.Fatalf("expected %q, got %q", testCase.expected, actual)
			}
		})
	}
}

func TestSanitizeTransportErrorReasonNetworkUnreachable(t *testing.T) {
	result := sanitizeTransportErrorReason(errors.New("connect: network is unreachable"))
	if result != "network unreachable" {
		t.Fatalf("expected 'network unreachable', got %q", result)
	}
}

func TestSanitizeTransportErrorReasonCertificate(t *testing.T) {
	result := sanitizeTransportErrorReason(errors.New("x509: certificate signed by unknown authority"))
	if result != "tls handshake failed" {
		t.Fatalf("expected 'tls handshake failed', got %q", result)
	}
}

func TestExtractProviderErrorHint(t *testing.T) {
	tests := []struct {
		name     string
		body     []byte
		expected string
	}{
		{
			name:     "description field",
			body:     []byte(`{"description":"Not Found: chat not found"}`),
			expected: "Not Found: chat not found",
		},
		{
			name:     "message field",
			body:     []byte(`{"message":"Unauthorized"}`),
			expected: "Unauthorized",
		},
		{
			name:     "error field",
			body:     []byte(`{"error":"rate limited"}`),
			expected: "rate limited",
		},
		{
			name:     "error_description field",
			body:     []byte(`{"error_description":"invalid token"}`),
			expected: "invalid token",
		},
		{
			name:     "msg field",
			body:     []byte(`{"msg":"Stream 'alerts' does not exist"}`),
			expected: "Stream 'alerts' does not exist",
		},
		{
			name:     "empty msg ignored",
			body:     []byte(`{"msg":""}`),
			expected: "",
		},
		{
			name:     "whitespace-only msg ignored",
			body:     []byte(`{"msg":"   "}`),
			expected: "",
		},
		{
			name:     "non-string msg ignored",
			body:     []byte(`{"msg":42}`),
			expected: "",
		},
		{
			name:     "priority order: description before msg",
			body:     []byte(`{"msg":"fifth","description":"first"}`),
			expected: "first",
		},
		{
			name:     "priority order: message before msg",
			body:     []byte(`{"msg":"fifth","message":"second"}`),
			expected: "second",
		},
		{
			name:     "priority order: error before msg",
			body:     []byte(`{"msg":"fifth","error":"third"}`),
			expected: "third",
		},
		{
			name:     "priority order: error_description before msg",
			body:     []byte(`{"msg":"fifth","error_description":"fourth"}`),
			expected: "fourth",
		},
		{
			name:     "empty body",
			body:     []byte{},
			expected: "",
		},
		{
			name:     "non-JSON body",
			body:     []byte(`<html>Server Error</html>`),
			expected: "",
		},
		{
			name:     "string over 100 chars truncated",
			body:     []byte(`{"description":"` + strings.Repeat("x", 120) + `"}`),
			expected: strings.Repeat("x", 100) + "...",
		},
		{
			name:     "empty string value ignored",
			body:     []byte(`{"description":"","message":"fallback hint"}`),
			expected: "fallback hint",
		},
		{
			name:     "whitespace-only value ignored",
			body:     []byte(`{"description":"   ","message":"real hint"}`),
			expected: "real hint",
		},
		{
			name:     "non-string value ignored",
			body:     []byte(`{"description":42,"message":"string hint"}`),
			expected: "string hint",
		},
		{
			name:     "priority order: description before message",
			body:     []byte(`{"message":"second","description":"first"}`),
			expected: "first",
		},
		{
			name:     "no recognized fields",
			body:     []byte(`{"status":"error","code":500}`),
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractProviderErrorHint(tt.body)
			if result != tt.expected {
				t.Errorf("extractProviderErrorHint(%q) = %q, want %q", string(tt.body), result, tt.expected)
			}
		})
	}
}

func TestWrapperSendCanceledContext(t *testing.T) {
	wrapper := newTestWrapper()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := wrapper.Send(ctx, Request{
		URL:  "https://example.com/hook",
		Body: []byte(`{"msg":"test"}`),
	})
	if err == nil {
		t.Fatal("expected error for canceled context")
	}
}

// --- Request.RetryOnlyIfUnsent ---

// sendCounted sends to url through rt with three attempts available and
// reports how many attempts were made, counted via the backoff sleeps.
func sendCounted(ctx context.Context, rt http.RoundTripper, url string, onlyIfUnsent bool, opts ...Option) (int, *Result, error) {
	base := []Option{
		WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 3}),
	}
	w := newTestWrapper(append(base, opts...)...)
	attempts := 1
	w.sleep = func(time.Duration) { attempts++ }
	res, err := w.Send(ctx, Request{URL: url, Body: []byte(`{}`), RetryOnlyIfUnsent: onlyIfUnsent})
	return attempts, res, err
}

func statusResponse(req *http.Request, status int, location string) *http.Response {
	header := make(http.Header)
	if location != "" {
		header.Set("Location", location)
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader("")), Request: req}
}

// closedAddr returns a loopback address with nothing listening on it.
func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func dialError() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
}

func TestRetryOnlyIfUnsentRetriesDialFailures(t *testing.T) {
	tests := map[string]struct {
		rt  http.RoundTripper
		url string
	}{
		"refused connection": {&http.Transport{}, "http://" + closedAddr(t) + "/"},
		"dialer timeout": {
			&http.Transport{DialContext: (&net.Dialer{Timeout: time.Nanosecond}).DialContext},
			"http://" + closedAddr(t) + "/",
		},
		"stub dial OpError": {
			roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, dialError() }),
			"http://example.com/",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			attempts, _, err := sendCounted(context.Background(), tt.rt, tt.url, true)
			if err == nil || attempts != 3 {
				t.Fatalf("attempts = %d, want 3 (err=%v)", attempts, err)
			}
		})
	}
}

func TestRetryOnlyIfUnsentRetries429(t *testing.T) {
	calls := 0
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return statusResponse(req, http.StatusTooManyRequests, ""), nil
		}
		return statusResponse(req, http.StatusOK, ""), nil
	})
	attempts, res, err := sendCounted(context.Background(), rt, "http://example.com/", true)
	if err != nil || attempts != 2 || res.Attempts != 2 {
		t.Fatalf("attempts = %d, res = %+v, err = %v", attempts, res, err)
	}
}

// The stubs below fire no httptrace hooks, so only the redirect rule stops
// the retry.
func TestRetryOnlyIfUnsentNeverRetriesAfterRedirect(t *testing.T) {
	tests := map[string]struct {
		status int
		next   func(*http.Request) (*http.Response, error)
	}{
		"307 then dial error": {http.StatusTemporaryRedirect, func(*http.Request) (*http.Response, error) {
			return nil, dialError()
		}},
		"308 then 429": {http.StatusPermanentRedirect, func(req *http.Request) (*http.Response, error) {
			return statusResponse(req, http.StatusTooManyRequests, ""), nil
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/next" {
					return tt.next(req)
				}
				return statusResponse(req, tt.status, "/next"), nil
			})
			attempts, _, err := sendCounted(context.Background(), rt, "http://example.com/", true)
			if err == nil || attempts != 1 {
				t.Fatalf("attempts = %d, want 1 (err=%v)", attempts, err)
			}
		})
	}
}

func TestRetryOnlyIfUnsentAmbiguousFailuresNotRetried(t *testing.T) {
	stubErr := func(err error) http.RoundTripper {
		return roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, err })
	}
	stubStatus := func(code int) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return statusResponse(req, code, ""), nil
		})
	}

	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer tlsServer.Close()

	proxyURL := func(scheme string) func(*http.Request) (*neturl.URL, error) {
		return http.ProxyURL(&neturl.URL{Scheme: scheme, Host: closedAddr(t)})
	}

	const target = "http://example.com/"
	tests := map[string]struct {
		rt  http.RoundTripper
		url string
	}{
		"500":                     {stubStatus(500), target},
		"502":                     {stubStatus(502), target},
		"503":                     {stubStatus(503), target},
		"504":                     {stubStatus(504), target},
		"424":                     {stubStatus(424), target},
		"read OpError":            {stubErr(&net.OpError{Op: "read", Err: errors.New("connection reset")}), target},
		"proxyconnect":            {stubErr(&net.OpError{Op: "proxyconnect", Err: dialError()}), target},
		"socks connect":           {stubErr(&net.OpError{Op: "socks connect", Err: dialError()}), target},
		"unwrapped DNS error":     {stubErr(&net.DNSError{Err: "no such host"}), target},
		"plain error":             {stubErr(errors.New("connection timeout")), target},
		"unreachable HTTP proxy":  {&http.Transport{Proxy: proxyURL("http")}, target},
		"unreachable SOCKS proxy": {&http.Transport{Proxy: proxyURL("socks5")}, target},
		"TLS failure":             {&http.Transport{}, tlsServer.URL},
		"dial error after headers were written": {roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if trace := httptrace.ContextClientTrace(req.Context()); trace != nil && trace.WroteHeaders != nil {
				trace.WroteHeaders()
			}
			return nil, dialError()
		}), target},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			attempts, _, err := sendCounted(context.Background(), tt.rt, tt.url, true)
			if err == nil || attempts != 1 {
				t.Fatalf("attempts = %d, want 1 (err=%v)", attempts, err)
			}
		})
	}
}

// Each attempt gets its own state: headers written during one attempt must
// not stop the retry of a later dial failure.
func TestRetryOnlyIfUnsentStateIsPerAttempt(t *testing.T) {
	calls := 0
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			if trace := httptrace.ContextClientTrace(req.Context()); trace != nil && trace.WroteHeaders != nil {
				trace.WroteHeaders()
			}
			return statusResponse(req, http.StatusTooManyRequests, ""), nil
		case 2:
			return nil, dialError()
		default:
			return statusResponse(req, http.StatusOK, ""), nil
		}
	})
	attempts, res, err := sendCounted(context.Background(), rt, "http://example.com/", true)
	if err != nil || attempts != 3 || res.Attempts != 3 {
		t.Fatalf("attempts = %d, res = %+v, err = %v", attempts, res, err)
	}
}

// http.Client.Timeout flattens the cause to text, even while dialling.
func TestRetryOnlyIfUnsentClientTimeoutNotRetried(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)

	transports := map[string]http.RoundTripper{
		"awaiting response": &http.Transport{},
		"while dialling": &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			<-release
			return nil, dialError()
		}},
	}
	for name, rt := range transports {
		t.Run(name, func(t *testing.T) {
			factory := WithClientFactory(func(bool, int) *http.Client {
				return &http.Client{Transport: rt, Timeout: 50 * time.Millisecond}
			})
			attempts, _, err := sendCounted(context.Background(), nil, srv.URL, true, factory)
			if err == nil || !strings.Contains(err.Error(), "timed out") || attempts != 1 {
				t.Fatalf("attempts = %d, want 1 (err=%v)", attempts, err)
			}
		})
	}
}

func TestRetryOnlyIfUnsentRedirectToClosedPort(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
		}
	}))
	defer srv.Close()

	// The redirect stays on the same origin, so only the first dial reaches
	// the server: the dial for the redirected request is really refused.
	closed := closedAddr(t)
	var dials atomic.Int32
	rt := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if dials.Add(1) > 1 {
				addr = closed
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}

	attempts, _, err := sendCounted(context.Background(), rt, srv.URL, true)
	if err == nil || attempts != 1 || hits.Load() != 1 || dials.Load() != 2 {
		t.Fatalf("attempts = %d, hits = %d, dials = %d, want 1, 1, 2 (err=%v)", attempts, hits.Load(), dials.Load(), err)
	}
}

func TestRetryOnlyIfUnsentCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		cancel()
		return nil, dialError()
	})
	attempts, _, err := sendCounted(ctx, rt, "http://example.com/", true)
	if err == nil || attempts != 1 {
		t.Fatalf("attempts = %d, want 1 (err=%v)", attempts, err)
	}
}

// Run with -race: the per-attempt flags must not be shared between sends.
func TestRetryOnlyIfUnsentConcurrentSends(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/limited", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	var redirects, limited atomic.Int32
	w := newTestWrapper(
		WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				switch req.Header.Get("X-Request-ID") {
				case "redirect":
					redirects.Add(1)
				case "limited":
					limited.Add(1)
				}
				return http.DefaultTransport.RoundTrip(req)
			})}
		}),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 3}),
	)
	w.sleep = func(time.Duration) {}

	const n = 20
	var wg sync.WaitGroup
	for range n {
		for _, path := range []string{"redirect", "limited"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := w.Send(context.Background(), Request{
					URL:               srv.URL + "/" + path,
					Headers:           map[string]string{"X-Request-ID": path},
					RetryOnlyIfUnsent: true,
				})
				if err == nil {
					t.Error("expected an error")
				}
			}()
		}
	}
	wg.Wait()

	// Redirected sends make one attempt of two hops; the others three attempts.
	if redirects.Load() != 2*n || limited.Load() != 3*n {
		t.Fatalf("round trips: redirect %d (want %d), limited %d (want %d)", redirects.Load(), 2*n, limited.Load(), 3*n)
	}
}

// The zero value keeps retrying after a followed redirect and on 5xx.
func TestRetryDefaultUnchangedAfterRedirect(t *testing.T) {
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/next" {
			return statusResponse(req, http.StatusBadGateway, ""), nil
		}
		return statusResponse(req, http.StatusTemporaryRedirect, "/next"), nil
	})
	attempts, _, err := sendCounted(context.Background(), rt, "http://example.com/", false)
	if err == nil || attempts != 3 {
		t.Fatalf("attempts = %d, want 3 (err=%v)", attempts, err)
	}
}

// --- redirect statuses ---

// sendRedirectStatus sends once through a stub that answers with status and
// location, using a client with the given CheckRedirect and three attempts
// available. It returns the number of requests made.
func sendRedirectStatus(status int, location string, checkRedirect func(*http.Request, []*http.Request) error, onlyIfUnsent bool) (int, *Result, error) {
	requests := 0
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		// Stop redirecting eventually so an unlimited client terminates.
		if requests >= 50 {
			return statusResponse(req, http.StatusOK, ""), nil
		}
		return statusResponse(req, status, location), nil
	})
	_, res, err := sendCounted(context.Background(), rt, "http://example.com/", onlyIfUnsent,
		WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Transport: rt, CheckRedirect: checkRedirect}
		}))
	return requests, res, err
}

func assertRedirectStatusFails(t *testing.T, status int, location string, checkRedirect func(*http.Request, []*http.Request) error) {
	t.Helper()
	want := fmt.Sprintf("provider returned status %d", status)
	for _, onlyIfUnsent := range []bool{false, true} {
		requests, res, err := sendRedirectStatus(status, location, checkRedirect, onlyIfUnsent)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("onlyIfUnsent=%v: result = %+v, err = %v, want %q", onlyIfUnsent, res, err, want)
		}
		if requests != 1 {
			t.Errorf("onlyIfUnsent=%v: requests = %d, want 1", onlyIfUnsent, requests)
		}
	}
}

func TestWrapperSendFailsOnUnfollowedRedirect(t *testing.T) {
	useLastResponse := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			assertRedirectStatusFails(t, status, "http://example.com/moved", useLastResponse)
		})
	}
}

func TestWrapperSendFailsOn3xxThatCannotBeFollowed(t *testing.T) {
	// 300 and 304-306 are never followed; the rest have no Location header.
	for _, status := range []int{300, 301, 302, 303, 304, 305, 306, 307, 308} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			assertRedirectStatusFails(t, status, "", nil)
		})
	}
}

// sendToServer posts body to url through a plain client with three attempts
// available. checkRedirect may be nil.
func sendToServer(url string, checkRedirect func(*http.Request, []*http.Request) error, onlyIfUnsent bool) (*Result, error) {
	return sendMethodToServer("", url, checkRedirect, onlyIfUnsent)
}

// sendMethodToServer is sendToServer with the Request.Method to use.
func sendMethodToServer(method, url string, checkRedirect func(*http.Request, []*http.Request) error, onlyIfUnsent bool) (*Result, error) {
	w := newTestWrapper(
		WithClientFactory(func(bool, int) *http.Client { return &http.Client{CheckRedirect: checkRedirect} }),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 3}),
	)
	w.sleep = func(time.Duration) {}
	return w.Send(context.Background(), Request{Method: method, URL: url, Body: []byte(`{"msg":"x"}`), RetryOnlyIfUnsent: onlyIfUnsent})
}

// redirectServer redirects each path in hops to its location with its status.
// Every other path answers 200. It records the requests made to each path.
type redirectServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen map[string][]string // path -> "METHOD body"
}

type hop struct {
	status   int
	location string
}

func newRedirectServer(t *testing.T, hops map[string]hop) *redirectServer {
	t.Helper()
	s := &redirectServer{seen: map[string][]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		s.mu.Lock()
		s.seen[r.URL.Path] = append(s.seen[r.URL.Path], r.Method+" "+string(body))
		s.mu.Unlock()
		if h, ok := hops[r.URL.Path]; ok {
			w.Header().Set("Location", h.location)
			w.WriteHeader(h.status)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *redirectServer) requests(path string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen[path]
}

func assertMethodChangeRefused(t *testing.T, err error, status int) {
	t.Helper()
	want := fmt.Sprintf("provider returned status %d: redirect would change the request method and was not followed", status)
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestWrapperSendRefusesMethodChangingRedirect(t *testing.T) {
	for _, status := range []int{301, 302, 303} {
		for _, onlyIfUnsent := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d onlyIfUnsent=%v", status, onlyIfUnsent), func(t *testing.T) {
				srv := newRedirectServer(t, map[string]hop{"/": {status, "/target?secret=s3cr3t"}})

				_, err := sendToServer(srv.URL, nil, onlyIfUnsent)

				assertMethodChangeRefused(t, err, status)
				if n := len(srv.requests("/")); n != 1 {
					t.Errorf("first handler hit %d times, want 1", n)
				}
				if n := len(srv.requests("/target")); n != 0 {
					t.Errorf("target hit %d times, want 0", n)
				}
			})
		}
	}
}

func TestWrapperSendRefusesMethodChangeOnLaterHop(t *testing.T) {
	for _, onlyIfUnsent := range []bool{false, true} {
		srv := newRedirectServer(t, map[string]hop{
			"/":       {http.StatusTemporaryRedirect, "/middle"},
			"/middle": {http.StatusFound, "/target"},
		})

		_, err := sendToServer(srv.URL, nil, onlyIfUnsent)

		assertMethodChangeRefused(t, err, http.StatusFound)
		if first, target := len(srv.requests("/")), len(srv.requests("/target")); first != 1 || target != 0 {
			t.Errorf("onlyIfUnsent=%v: first = %d, target = %d, want 1 and 0", onlyIfUnsent, first, target)
		}
	}
}

func TestWrapperSendRefusesMethodChangeRewrittenByHook(t *testing.T) {
	srv := newRedirectServer(t, map[string]hop{"/": {http.StatusFound, "/target"}})
	restorePost := func(req *http.Request, _ []*http.Request) error {
		req.Method = http.MethodPost
		return nil
	}

	_, err := sendToServer(srv.URL, restorePost, false)

	assertMethodChangeRefused(t, err, http.StatusFound)
	if n := len(srv.requests("/target")); n != 0 {
		t.Errorf("target hit %d times, want 0", n)
	}
}

// Every CheckRedirect failure is final, whatever the redirect status.
func TestWrapperSendDoesNotRetryRejectedRedirect(t *testing.T) {
	hookErr := func(*http.Request, []*http.Request) error { return errors.New("redirects forbidden") }
	cases := map[string]struct {
		location      string
		checkRedirect func(*http.Request, []*http.Request) error
	}{
		"destination rejected": {"/x?token=a", nil},
		"caller hook error":    {"/x", hookErr},
	}
	for name, tc := range cases {
		for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
			for _, onlyIfUnsent := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s %d onlyIfUnsent=%v", name, status, onlyIfUnsent), func(t *testing.T) {
					srv := newRedirectServer(t, map[string]hop{"/": {status, tc.location}})

					_, err := sendToServer(srv.URL, tc.checkRedirect, onlyIfUnsent)

					// Exact match: the underlying error quotes Location, which may
					// carry secrets.
					want := "outbound request failed: redirect was not followed"
					if err == nil || err.Error() != want {
						t.Errorf("err = %v, want %q", err, want)
					}
					if first, target := len(srv.requests("/")), len(srv.requests("/x")); first != 1 || target != 0 {
						t.Errorf("first = %d, target = %d, want 1 and 0", first, target)
					}
				})
			}
		}
	}
}

// The reason is fixed: it must not be derived from the Location text, which the
// underlying error quotes.
func TestWrapperSendRejectedRedirectReasonIgnoresLocation(t *testing.T) {
	srv := newRedirectServer(t, map[string]hop{"/": {http.StatusTemporaryRedirect, "/tls?token=a"}})

	_, err := sendToServer(srv.URL, nil, false)

	want := "outbound request failed: redirect was not followed"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestWrapperSendFollowsBodyPreservingRedirect(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			srv := newRedirectServer(t, map[string]hop{"/": {status, "/target"}})

			if _, err := sendMethodToServer(method, srv.URL, nil, false); err != nil {
				t.Fatalf("%s %d: %v", method, status, err)
			}
			want := method + ` {"msg":"x"}`
			if got := srv.requests("/target"); len(got) != 1 || got[0] != want {
				t.Errorf("%s %d: target requests = %q, want [%q]", method, status, got, want)
			}
		}
	}
}

// A client with no CheckRedirect of its own keeps net/http's limit of 10.
func TestWrapperSendStopsRedirectLoopWithoutCheckRedirect(t *testing.T) {
	for _, onlyIfUnsent := range []bool{false, true} {
		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Stop redirecting eventually so an unlimited client terminates.
			if requests.Add(1) < 50 {
				http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
			}
		}))

		_, err := sendToServer(srv.URL, nil, onlyIfUnsent)
		srv.Close()

		want := "outbound request failed: redirect was not followed"
		if err == nil || err.Error() != want {
			t.Errorf("onlyIfUnsent=%v: err = %v, want %q", onlyIfUnsent, err, want)
		}
		if n := requests.Load(); n != 10 {
			t.Errorf("onlyIfUnsent=%v: requests = %d, want 10", onlyIfUnsent, n)
		}
	}
}

// A client with its own CheckRedirect sets its own limit, not net/http's 10.
func TestWrapperSendLeavesRedirectLimitToCheckRedirect(t *testing.T) {
	permit := func(*http.Request, []*http.Request) error { return nil }
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 15 redirects, then 200.
		if requests.Add(1) <= 15 {
			http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
		}
	}))
	defer srv.Close()

	res, err := sendToServer(srv.URL, permit, false)

	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("result = %+v, err = %v, want status 200", res, err)
	}
	if n := requests.Load(); n != 16 {
		t.Errorf("requests = %d, want 16", n)
	}
}

// A ClientFactory may hand out one shared client, so Send must not write to it.
func TestWrapperSendDoesNotModifySharedClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	shared := &http.Client{}
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return shared }))

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := w.Send(context.Background(), Request{URL: srv.URL, Body: []byte(`{}`)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	if shared.CheckRedirect != nil {
		t.Error("Send installed a CheckRedirect on the factory's client")
	}
}

// --- redirects that leave the original origin ---

func assertCrossOriginRefused(t *testing.T, err error, status int) {
	t.Helper()
	want := fmt.Sprintf("provider returned status %d: redirect to another host was not followed", status)
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestWrapperSendFollowsOnlySameOriginRedirects(t *testing.T) {
	cases := []struct {
		from, to string
		follow   bool
	}{
		{"http://example.com/a", "/b", true},
		{"http://example.com/a", "http://example.com/b", true},
		{"http://example.com/a", "http://EXAMPLE.com/b", true},
		{"http://example.com/a", "http://example.com:80/b", true},
		{"https://example.com:443/a", "https://example.com/b", true},
		{"https://example.com:8443/a", "https://example.com:8443/b", true},
		{"http://example.com/a", "https://example.com/a", true},
		{"http://example.com:80/a", "https://example.com:443/a", true},

		{"https://example.com/a", "https://other.test/a", false},
		{"https://example.com/a", "https://api.example.com/a", false},
		{"https://api.example.com/a", "https://example.com/a", false},
		{"https://example.com/a", "https://example.com.other.test/a", false},
		{"https://example.com/a", "//other.test/a", false},
		{"https://example.com/a", "https://example.com:8443/a", false},
		{"https://example.com:8443/a", "https://example.com/a", false},
		{"https://example.com/a", "http://example.com/a", false},
		{"https://example.com/a", "http://example.com:443/a", false},
		{"http://example.com/a", "https://example.com:8443/a", false},
		{"http://example.com:8080/a", "https://example.com/a", false},
		{"http://example.com:8080/a", "https://example.com:8080/a", false},
		{"http://example.com/a", "https://other.test/a", false},
		{"https://example.com:80/a", "http://example.com:443/a", false},

		// Unicode case folding must not equate different host names.
		{"https://slack.test/a", "https://\u017flack.test/a", false},
		{"https://kube.test/a", "https://\u212aube.test/a", false},
		{"https://βόλος.test/a", "https://βόλοσ.test/a", false},
		{"https://βόλος.test/a", "https://βόλος.test/b", true},
	}
	for _, tc := range cases {
		for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			for _, onlyIfUnsent := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s to %s %d onlyIfUnsent=%v", tc.from, tc.to, status, onlyIfUnsent), func(t *testing.T) {
					requests := 0
					rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
						requests++
						if requests == 1 {
							return statusResponse(req, status, tc.to), nil
						}
						return statusResponse(req, http.StatusOK, ""), nil
					})

					_, _, err := sendCounted(context.Background(), rt, tc.from, onlyIfUnsent)

					if tc.follow {
						if err != nil || requests != 2 {
							t.Errorf("requests = %d, err = %v, want 2 and success", requests, err)
						}
						return
					}
					assertCrossOriginRefused(t, err, status)
					if requests != 1 {
						t.Errorf("requests = %d, want 1", requests)
					}
				})
			}
		}
	}
}

// Neither the custom header, the body nor the first URL may reach a second
// server, whether it differs by port or by host name.
func TestWrapperSendNeverContactsAnotherOrigin(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost"} {
		for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			for _, onlyIfUnsent := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s %d onlyIfUnsent=%v", host, status, onlyIfUnsent), func(t *testing.T) {
					second := newRedirectServer(t, nil)
					target := strings.Replace(second.URL, "127.0.0.1", host, 1) + "/target"
					first := newRedirectServer(t, map[string]hop{"/path-secret": {status, target}})
					w := newTestWrapper(WithRetryPolicy(RetryPolicy{MaxAttempts: 3}))
					w.sleep = func(time.Duration) {}

					_, err := w.Send(context.Background(), Request{
						URL:               first.URL + "/path-secret",
						Headers:           map[string]string{"X-Gotify-Key": "key-secret"},
						Body:              []byte(`{"msg":"body-secret"}`),
						RetryOnlyIfUnsent: onlyIfUnsent,
					})

					assertCrossOriginRefused(t, err, status)
					if n := len(first.requests("/path-secret")); n != 1 {
						t.Errorf("first server hit %d times, want 1", n)
					}
					if got := second.requests("/target"); len(got) != 0 {
						t.Errorf("second server received %q", got)
					}
				})
			}
		}
	}
}

func TestWrapperSendRefusesOriginChangeOnLaterHop(t *testing.T) {
	second := newRedirectServer(t, nil)
	first := newRedirectServer(t, map[string]hop{
		"/":       {http.StatusTemporaryRedirect, "/middle"},
		"/middle": {http.StatusPermanentRedirect, second.URL + "/target"},
	})

	_, err := sendToServer(first.URL, nil, false)

	assertCrossOriginRefused(t, err, http.StatusPermanentRedirect)
	if a, b, c := len(first.requests("/")), len(first.requests("/middle")), len(second.requests("/target")); a != 1 || b != 1 || c != 0 {
		t.Errorf("requests = %d, %d, %d, want 1, 1, 0", a, b, c)
	}
}

// A 301, 302 or 303 is reported as a method change wherever it points.
func TestWrapperSendReportsMethodChangeBeforeOrigin(t *testing.T) {
	second := newRedirectServer(t, nil)
	first := newRedirectServer(t, map[string]hop{"/": {http.StatusFound, second.URL + "/target"}})

	_, err := sendToServer(first.URL, nil, false)

	assertMethodChangeRefused(t, err, http.StatusFound)
	if n := len(second.requests("/target")); n != 0 {
		t.Errorf("second server hit %d times, want 0", n)
	}
}

// Each hop is compared with the one before it, so an upgrade to https cannot
// be undone by a later hop back to the original http URL.
func TestWrapperSendRefusesDowngradeAfterUpgrade(t *testing.T) {
	for _, onlyIfUnsent := range []bool{false, true} {
		requests := 0
		rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			switch requests {
			case 1:
				return statusResponse(req, http.StatusTemporaryRedirect, "https://example.com/a"), nil
			case 2:
				return statusResponse(req, http.StatusPermanentRedirect, "http://example.com/a"), nil
			}
			return statusResponse(req, http.StatusOK, ""), nil
		})

		_, _, err := sendCounted(context.Background(), rt, "http://example.com/a", onlyIfUnsent)

		assertCrossOriginRefused(t, err, http.StatusPermanentRedirect)
		if requests != 2 {
			t.Errorf("onlyIfUnsent=%v: requests = %d, want 2", onlyIfUnsent, requests)
		}
	}
}

func TestWrapperSendRefusesHostRewrittenByHook(t *testing.T) {
	second := newRedirectServer(t, nil)
	first := newRedirectServer(t, map[string]hop{"/": {http.StatusTemporaryRedirect, "/next"}})
	other, err := neturl.Parse(strings.Replace(second.URL, "127.0.0.1", "localhost", 1) + "/target")
	if err != nil {
		t.Fatal(err)
	}
	rewrite := func(req *http.Request, _ []*http.Request) error {
		req.URL, req.Host = other, ""
		return nil
	}

	_, err = sendToServer(first.URL, rewrite, false)

	assertCrossOriginRefused(t, err, http.StatusTemporaryRedirect)
	if n := len(second.requests("/target")); n != 0 {
		t.Errorf("second server hit %d times, want 0", n)
	}
}

// --- Cancellable backoff ---

// newBackoffWrapper returns a Wrapper that answers through rt and waits
// hour-long delays on the real timer, so only the context can end a wait.
func newBackoffWrapper(rt http.RoundTripper, maxAttempts int) *Wrapper {
	w := newTestWrapper(
		WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		WithRetryPolicy(RetryPolicy{MaxAttempts: maxAttempts, BaseDelay: time.Hour, MaxDelay: time.Hour}),
	)
	w.sleep = nil
	return w
}

// sendGuarded sends through w and fails the test, rather than hanging, if Send
// does not return promptly.
func sendGuarded(ctx context.Context, t *testing.T, w *Wrapper, onlyIfUnsent bool) (*Result, error) {
	t.Helper()
	type outcome struct {
		res *Result
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := w.Send(ctx, Request{URL: "http://example.com/", Body: []byte(`{}`), RetryOnlyIfUnsent: onlyIfUnsent})
		done <- outcome{res, err}
	}()
	select {
	case o := <-done:
		return o.res, o.err
	case <-time.After(5 * time.Second):
		t.Fatal("Send did not return after the context ended")
		return nil, nil
	}
}

// countingStatus returns a stub that answers every request with status.
func countingStatus(requests *int, status int) roundTripFunc {
	return func(req *http.Request) (*http.Response, error) {
		*requests++
		return statusResponse(req, status, ""), nil
	}
}

func assertCancelled(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want errors.Is %v", err, want)
	}
	if got := "outbound request cancelled: " + want.Error(); err.Error() != got {
		t.Errorf("err = %q, want %q", err, got)
	}
}

func TestWrapperSendCancelInterruptsBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requests := 0
	w := newBackoffWrapper(countingStatus(&requests, http.StatusServiceUnavailable), 3)
	w.jitterNanos = func(int64) int64 {
		cancel()
		return 0
	}

	_, err := sendGuarded(ctx, t, w, false)

	assertCancelled(t, err, context.Canceled)
	if requests != 1 {
		t.Errorf("requests = %d, want 1", requests)
	}
}

func TestWrapperSendDeadlineInterruptsBackoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	requests := 0
	w := newBackoffWrapper(countingStatus(&requests, http.StatusServiceUnavailable), 3)
	w.jitterNanos = func(int64) int64 {
		<-ctx.Done()
		return 0
	}

	_, err := sendGuarded(ctx, t, w, false)

	assertCancelled(t, err, context.DeadlineExceeded)
	if requests != 1 {
		t.Errorf("requests = %d, want 1", requests)
	}
}

func TestWrapperSendReportsCancellationDuringAttempt(t *testing.T) {
	tests := map[string]struct {
		maxAttempts  int
		onlyIfUnsent bool
		cause        error
	}{
		"last attempt":         {1, false, nil},
		"attempts remaining":   {3, false, nil},
		"retry only if unsent": {3, true, nil},
		"cancel with cause":    {3, false, errors.New("secret-cause")},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			requests := 0
			w := newBackoffWrapper(roundTripFunc(func(*http.Request) (*http.Response, error) {
				requests++
				cancel(tc.cause)
				return nil, dialError()
			}), tc.maxAttempts)

			_, err := sendGuarded(ctx, t, w, tc.onlyIfUnsent)

			assertCancelled(t, err, context.Canceled)
			if tc.cause != nil && (errors.Is(err, tc.cause) || strings.Contains(err.Error(), tc.cause.Error())) {
				t.Errorf("err = %q leaks the context cause", err)
			}
			if requests != 1 {
				t.Errorf("requests = %d, want 1", requests)
			}
		})
	}
}

func TestWrapperSendStopsAfterSleepSeamCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requests := 0
	w := newBackoffWrapper(countingStatus(&requests, http.StatusServiceUnavailable), 3)
	w.sleep = func(time.Duration) { cancel() }

	_, err := sendGuarded(ctx, t, w, false)

	assertCancelled(t, err, context.Canceled)
	if requests != 1 {
		t.Errorf("requests = %d, want 1", requests)
	}
}

func TestWrapperSendContextEndedBeforeSend(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	requests := 0
	w := newBackoffWrapper(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		return nil, req.Context().Err()
	}), 3)

	_, err := sendGuarded(ctx, t, w, false)

	assertCancelled(t, err, context.Canceled)
	if requests != 1 {
		t.Errorf("requests = %d, want 1", requests)
	}
}

func TestWrapperSendKeepsReceivedResultAfterCancel(t *testing.T) {
	tests := map[string]struct {
		status       int
		maxAttempts  int
		onlyIfUnsent bool
		wantErr      string
	}{
		"success":                      {http.StatusOK, 3, false, ""},
		"not retried":                  {http.StatusBadRequest, 3, false, "provider returned status 400"},
		"retryable on last attempt":    {http.StatusServiceUnavailable, 1, false, "provider returned status 503"},
		"429 and retry only if unsent": {http.StatusTooManyRequests, 3, true, "provider returned status 429"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			w := newBackoffWrapper(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				cancel()
				return statusResponse(req, tc.status, ""), nil
			}), tc.maxAttempts)

			res, err := sendGuarded(ctx, t, w, tc.onlyIfUnsent)

			if tc.wantErr == "" {
				if err != nil || res == nil || res.StatusCode != tc.status {
					t.Fatalf("result = %+v, err = %v, want status %d", res, err, tc.status)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestWrapperSendRetriesAfterTimerExpires(t *testing.T) {
	requests := 0
	w := newBackoffWrapper(countingStatus(&requests, http.StatusServiceUnavailable), 3)
	const delay = 10 * time.Millisecond
	w.retryPolicy.BaseDelay, w.retryPolicy.MaxDelay = delay, delay

	start := time.Now()
	_, err := sendGuarded(context.Background(), t, w, false)
	// Jitter only adds to the delay, so two waits take at least twice as long.
	if elapsed := time.Since(start); elapsed < 2*delay {
		t.Errorf("elapsed = %v, want at least %v", elapsed, 2*delay)
	}

	if err == nil || err.Error() != "provider returned status 503" {
		t.Fatalf("err = %v, want status 503", err)
	}
	if requests != 3 {
		t.Errorf("requests = %d, want 3", requests)
	}
}

// readFunc adapts a function to a response body.
type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

// bodyStub returns a stub that answers status with a body read through read.
func bodyStub(status int, read readFunc) roundTripFunc {
	return func(req *http.Request) (*http.Response, error) {
		res := statusResponse(req, status, "")
		res.Body = io.NopCloser(read)
		return res, nil
	}
}

func TestWrapperSendSuccessStatusOutlivesContext(t *testing.T) {
	cause := errors.New("secret-cause")
	tests := map[string]struct {
		newContext func(t *testing.T) (context.Context, func())
		want       error
	}{
		"cancel with cause": {
			newContext: func(t *testing.T) (context.Context, func()) {
				ctx, cancel := context.WithCancelCause(context.Background())
				t.Cleanup(func() { cancel(nil) })
				return ctx, func() { cancel(cause) }
			},
			want: context.Canceled,
		},
		"deadline with cause": {
			newContext: func(t *testing.T) (context.Context, func()) {
				ctx, cancel := context.WithTimeoutCause(context.Background(), 20*time.Millisecond, cause)
				t.Cleanup(cancel)
				return ctx, func() { <-ctx.Done() }
			},
			want: context.DeadlineExceeded,
		},
	}
	for name, tc := range tests {
		for _, onlyIfUnsent := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/onlyIfUnsent=%t", name, onlyIfUnsent), func(t *testing.T) {
				// The bubble's clock moves only while every goroutine waits, so
				// the deadline cannot pass before the body is read.
				synctest.Test(t, func(t *testing.T) {
					ctx, end := tc.newContext(t)
					requests := 0
					stub := bodyStub(http.StatusOK, func([]byte) (int, error) {
						if ctx.Err() != nil {
							t.Error("ctx ended before the body was read")
						}
						end()
						return 0, context.Cause(ctx)
					})
					w := newBackoffWrapper(roundTripFunc(func(req *http.Request) (*http.Response, error) {
						requests++
						return stub(req)
					}), 3)

					res, err := sendGuarded(ctx, t, w, onlyIfUnsent)

					assertIncomplete(t, res, err, http.StatusOK)
					if !errors.Is(ctx.Err(), tc.want) {
						t.Errorf("ctx.Err() = %v, want %v", ctx.Err(), tc.want)
					}
					if requests != 1 {
						t.Errorf("requests = %d, want 1", requests)
					}
				})
			})
		}
	}
}

func TestWrapperSendReportsCancellationDuringFailedStatusBodyRead(t *testing.T) {
	cause := errors.New("secret-cause")
	contexts := []struct {
		name string
		// newContext returns a context and a function that ends it.
		newContext func(t *testing.T) (context.Context, func())
		want       error
	}{
		{
			name: "cancel",
			newContext: func(t *testing.T) (context.Context, func()) {
				ctx, cancel := context.WithCancelCause(context.Background())
				t.Cleanup(func() { cancel(nil) })
				return ctx, func() { cancel(cause) }
			},
			want: context.Canceled,
		},
		{
			name: "deadline",
			newContext: func(t *testing.T) (context.Context, func()) {
				ctx, cancel := context.WithTimeoutCause(context.Background(), 20*time.Millisecond, cause)
				t.Cleanup(cancel)
				return ctx, func() { <-ctx.Done() }
			},
			want: context.DeadlineExceeded,
		},
	}
	for _, status := range []int{http.StatusBadRequest, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		for _, tc := range contexts {
			for _, onlyIfUnsent := range []bool{false, true} {
				// With attempts left, the interrupted wait before a retry also
				// reports the cancellation. A single attempt never waits.
				for _, maxAttempts := range []int{1, 3} {
					name := fmt.Sprintf("%d/%s/onlyIfUnsent=%t/attempts=%d", status, tc.name, onlyIfUnsent, maxAttempts)
					t.Run(name, func(t *testing.T) {
						// The bubble's clock moves only while every goroutine waits,
						// so the deadline cannot pass before the body is read.
						synctest.Test(t, func(t *testing.T) {
							ctx, end := tc.newContext(t)
							requests := 0
							stub := bodyStub(status, func([]byte) (int, error) {
								if ctx.Err() != nil {
									t.Error("ctx ended before the body was read")
								}
								end()
								return 0, context.Cause(ctx)
							})
							w := newBackoffWrapper(roundTripFunc(func(req *http.Request) (*http.Response, error) {
								requests++
								return stub(req)
							}), maxAttempts)

							_, err := sendGuarded(ctx, t, w, onlyIfUnsent)

							assertCancelled(t, err, tc.want)
							if strings.Contains(err.Error(), cause.Error()) || errors.Is(err, cause) {
								t.Errorf("err = %q leaks the context cause", err)
							}
							if requests != 1 {
								t.Errorf("requests = %d, want 1", requests)
							}
						})
					})
				}
			}
		}
	}
}

func TestWrapperSendStatusDecidesAfterBodyReadError(t *testing.T) {
	// A client timeout ends the body read while the caller's context is live.
	w := newBackoffWrapper(bodyStub(http.StatusOK, func([]byte) (int, error) {
		return 0, context.DeadlineExceeded
	}), 3)

	res, err := sendGuarded(context.Background(), t, w, false)

	assertIncomplete(t, res, err, http.StatusOK)
}

// 300 is the first status whose unread body is reported as a cancellation.
func TestWrapperSendCancellationDuringBodyReadBoundary(t *testing.T) {
	for _, status := range []int{299, 300} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			w := newBackoffWrapper(bodyStub(status, func([]byte) (int, error) {
				cancel()
				return 0, ctx.Err()
			}), 1)

			res, err := sendGuarded(ctx, t, w, false)

			if status < http.StatusMultipleChoices {
				assertIncomplete(t, res, err, status)
				return
			}
			assertCancelled(t, err, context.Canceled)
		})
	}
}

func TestWrapperSendCancelInterruptsBackoffAfterTransportError(t *testing.T) {
	for name, onlyIfUnsent := range map[string]bool{"default": false, "retry only if unsent": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			requests := 0
			w := newBackoffWrapper(roundTripFunc(func(*http.Request) (*http.Response, error) {
				requests++
				return nil, dialError()
			}), 3)
			w.jitterNanos = func(int64) int64 {
				cancel()
				return 0
			}

			_, err := sendGuarded(ctx, t, w, onlyIfUnsent)

			assertCancelled(t, err, context.Canceled)
			if requests != 1 {
				t.Errorf("requests = %d, want 1", requests)
			}
		})
	}
}

func TestWrapperSendReportsRejectedRedirectAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requests := 0
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		return statusResponse(req, http.StatusTemporaryRedirect, "/next"), nil
	})
	w := newBackoffWrapper(rt, 3)
	w.clientFactory = func(bool, int) *http.Client {
		return &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error {
			cancel()
			return errors.New("rejected by policy")
		}}
	}

	_, err := sendGuarded(ctx, t, w, false)

	if err == nil || err.Error() != "outbound request failed: redirect was not followed" {
		t.Fatalf("err = %v, want the redirect error", err)
	}
	if errors.Is(err, context.Canceled) || ctx.Err() == nil {
		t.Errorf("err = %v, ctx.Err() = %v: want an ended context that is not reported", err, ctx.Err())
	}
	if requests != 1 {
		t.Errorf("requests = %d, want 1", requests)
	}
}

// A large attempt number must not overflow the shift and skip the clamp.
func TestWaitBeforeRetryLargeAttemptSaturates(t *testing.T) {
	w := newTestWrapper()
	var slept time.Duration
	w.sleep = func(d time.Duration) { slept = d }
	w.jitterNanos = func(int64) int64 { return 0 }
	w.retryPolicy.BaseDelay = 200 * time.Millisecond
	w.retryPolicy.MaxDelay = 2 * time.Second

	for _, attempt := range []int{37, 60, 100} {
		slept = -1
		if err := w.waitBeforeRetry(context.Background(), attempt); err != nil {
			t.Fatal(err)
		}
		if slept != 2*time.Second {
			t.Errorf("attempt %d: delay = %v, want 2s", attempt, slept)
		}
	}
}

func TestWaitBeforeRetryZeroDelays(t *testing.T) {
	cases := map[string]RetryPolicy{
		"zero base": {BaseDelay: 0, MaxDelay: time.Second},
		"zero max":  {BaseDelay: time.Second, MaxDelay: 0},
		"both zero": {},
	}
	for name, policy := range cases {
		for _, attempt := range []int{1, 37, 100} {
			w := newTestWrapper()
			slept := time.Duration(-1)
			w.sleep = func(d time.Duration) { slept = d }
			w.jitterNanos = func(int64) int64 { return 0 }
			w.retryPolicy = policy

			if err := w.waitBeforeRetry(context.Background(), attempt); err != nil {
				t.Fatal(err)
			}
			if slept != 0 {
				t.Errorf("%s attempt %d: delay = %v, want 0", name, attempt, slept)
			}
		}
	}
}

func TestWaitBeforeRetryJitterDoesNotOverflow(t *testing.T) {
	w := newTestWrapper()
	var slept time.Duration
	w.sleep = func(d time.Duration) { slept = d }
	w.jitterNanos = func(n int64) int64 { return n - 1 }
	w.retryPolicy.BaseDelay = time.Second
	w.retryPolicy.MaxDelay = math.MaxInt64

	if err := w.waitBeforeRetry(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	if slept != math.MaxInt64 {
		t.Errorf("delay = %v, want the maximum duration", slept)
	}
}

// badLocation does not parse as a URL. Its text must not choose the error reason.
const badLocation = "http://[timeout?token=s3cr3t"

const redirectNotFollowed = "outbound request failed: redirect was not followed"

// net/http fails these itself, with no response and without calling
// CheckRedirect; they are refused redirects all the same.
func TestWrapperSendRefusesRedirectWithUnparseableLocation(t *testing.T) {
	statuses := []int{
		http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
	}
	for _, status := range statuses {
		for _, onlyIfUnsent := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d onlyIfUnsent=%v", status, onlyIfUnsent), func(t *testing.T) {
				requests, _, err := sendRedirectStatus(status, badLocation, nil, onlyIfUnsent)

				if err == nil || err.Error() != redirectNotFollowed {
					t.Errorf("err = %v, want %q", err, redirectNotFollowed)
				}
				if requests != 1 {
					t.Errorf("requests = %d, want 1", requests)
				}
			})
		}
	}
}

// As with other refused redirects, ctx ending does not replace the error.
func TestWrapperSendUnparseableLocationKeepsItsErrorWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		cancel()
		return statusResponse(req, http.StatusTemporaryRedirect, badLocation), nil
	})

	_, _, err := sendCounted(ctx, rt, "http://example.com/", false)

	if err == nil || err.Error() != redirectNotFollowed {
		t.Fatalf("err = %v, want %q", err, redirectNotFollowed)
	}
}

// Only an error that starts as net/http's does counts as a refused redirect.
func TestWrapperSendRetriesTransportErrorMentioningLocation(t *testing.T) {
	requests := 0
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests++
		return nil, errors.New("connection reset: failed to parse Location header")
	})

	_, _, err := sendCounted(context.Background(), rt, "http://example.com/", false)

	want := "outbound request failed: connection failed"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if requests != 3 {
		t.Errorf("requests = %d, want 3", requests)
	}
}

func TestWrapperSendEscapesDestinationPathOnce(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.RequestURI
	}))
	defer server.Close()

	w := newTestWrapper(WithRetryPolicy(RetryPolicy{MaxAttempts: 1}))
	for _, tc := range []struct{ name, path, want string }{
		{"empty path", "", "/"},
		{"issue example", "/my%20ntfy/topic", "/my%20ntfy/topic"},
		{"literal space", "/a b", "/a%20b"},
		{"literal non-ASCII", "/é", "/%C3%A9"},
		{"lower-case escape", "/%c3%a9", "/%c3%a9"},
		{"escaped slash", "/a%2Fb", "/a%2Fb"},
		{"escaped question mark and hash", "/a%3Fb%23c", "/a%3Fb%23c"},
		{"escaped percent", "/100%25", "/100%25"},
		{"encoded dot segment", "/x/%2e%2e/y", "/x/%2e%2e/y"},
		{"literal pipe", "/a|b", "/a%7Cb"},
		{"literal sub-delims", "/a!'()*[]", "/a!'()*[]"},
		{"unaffected characters", "/a:b@c$&+,;=~", "/a:b@c$&+,;=~"},
		{"leading double slash", "//x/y", "//x/y"},
		{"escaped path with query", "/a%20b?x=%2F+y", "/a%20b?x=%2F+y"},
		{"mixed, slash is decoded", "/a%2Fb c", "/a/b%20c"},
		{"header injection stays encoded", "/a%0D%0Ab", "/a%0D%0Ab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got = ""
			if _, err := w.Send(context.Background(), Request{URL: server.URL + tc.path}); err != nil {
				t.Fatalf("Send: %v", err)
			}
			if got != tc.want {
				t.Errorf("request URI = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWrapperSendValidatesTheRequestedRedirectPath(t *testing.T) {
	const (
		first  = "/a%2Fb/c%20d/post"
		second = "/a%2Fb/c%20d/next%2Fx"
	)

	var received, validated []string
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		received = append(received, r.RequestURI)
		// Only the first request redirects, so the test ends without the cap.
		if len(received) == 1 {
			rw.Header().Set("Location", "next%2Fx")
			rw.WriteHeader(http.StatusTemporaryRedirect)
		}
	}))
	defer server.Close()

	w := newTestWrapper(
		WithRetryPolicy(RetryPolicy{MaxAttempts: 1}),
		WithMaxRedirects(1),
		WithURLValidator(func(rawURL string, _ bool) (string, error) {
			validated = append(validated, rawURL)
			return rawURL, nil
		}),
	)

	if _, err := w.Send(context.Background(), Request{URL: server.URL + first}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if want := []string{first, second}; !slices.Equal(received, want) {
		t.Errorf("received request URIs = %q, want %q", received, want)
	}
	if want := []string{server.URL + first, server.URL + second}; !slices.Equal(validated, want) {
		t.Errorf("validated URLs = %q, want %q", validated, want)
	}
}
