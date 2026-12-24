package transport

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
)

// sentRequest is what a fake server or round tripper saw of one request.
type sentRequest struct {
	method, path, body string
}

func readSentRequest(t *testing.T, r *http.Request) sentRequest {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Error(err)
	}
	return sentRequest{r.Method, r.URL.EscapedPath(), string(body)}
}

// statusListServer answers the nth request with the nth status, and 200 once
// the list is used up.
type statusListServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen []sentRequest
}

func newStatusListServer(t *testing.T, statuses ...int) *statusListServer {
	t.Helper()
	s := &statusListServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := readSentRequest(t, r)
		s.mu.Lock()
		s.seen = append(s.seen, got)
		n := len(s.seen)
		s.mu.Unlock()
		if n <= len(statuses) {
			w.WriteHeader(statuses[n-1])
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *statusListServer) requests() []sentRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

// The path holds escapes, so that a retry that rebuilt it would show.
const putPath = "/rooms/%21room%3Aexample.org/send/m.room.message/txn1"

func newRetryingWrapper(opts ...Option) *Wrapper {
	w := newTestWrapper(append([]Option{WithRetryPolicy(RetryPolicy{MaxAttempts: 3})}, opts...)...)
	w.sleep = func(time.Duration) {}
	return w
}

func TestWrapperSendUsesRequestMethod(t *testing.T) {
	cases := map[string]struct{ method, want string }{
		"empty": {"", http.MethodPost},
		"POST":  {"POST", http.MethodPost},
		"PUT":   {"PUT", http.MethodPut},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var got sentRequest
			var header http.Header
			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got, header = readSentRequest(t, r), r.Header.Clone()
			}))
			defer srv.Close()

			_, err := newTestWrapper().Send(context.Background(), Request{
				Method:  tc.method,
				URL:     srv.URL + "/hook",
				Headers: map[string]string{"Authorization": "Bearer not-a-real-token", "X-Request-ID": "req-1"},
				Body:    []byte(`{"msg":"x"}`),
			})
			// The handler has returned by the time Send does.
			if err != nil {
				t.Fatal(err)
			}
			if want := (sentRequest{tc.want, "/hook", `{"msg":"x"}`}); got != want {
				t.Errorf("request = %+v, want %+v", got, want)
			}
			for key, want := range map[string]string{
				"Authorization": "Bearer not-a-real-token",
				"X-Request-Id":  "req-1",
				"Content-Type":  "application/json",
			} {
				if v := header.Get(key); v != want {
					t.Errorf("header %s = %q, want %q", key, v, want)
				}
			}
		})
	}
}

func TestWrapperSendRejectsUnsupportedMethod(t *testing.T) {
	srv := newStatusListServer(t)
	for _, method := range []string{"GET", "HEAD", "PATCH", "DELETE", "put", "Post", " PUT"} {
		t.Run(method, func(t *testing.T) {
			validated, built := 0, 0
			w := newTestWrapper(
				WithURLValidator(func(rawURL string, _ bool) (string, error) {
					validated++
					return rawURL, nil
				}),
				WithClientFactory(func(bool, int) *http.Client {
					built++
					return &http.Client{}
				}),
			)

			// The method is checked first, even before the size of the body.
			for _, body := range [][]byte{[]byte(`{}`), make([]byte, MaxRequestBodyBytes+1)} {
				res, err := w.Send(context.Background(), Request{Method: method, URL: srv.URL, Body: body})
				if res != nil || err == nil || err.Error() != "unsupported request method" {
					t.Errorf("result = %+v, err = %v, want %q", res, err, "unsupported request method")
				}
			}
			if validated != 0 || built != 0 {
				t.Errorf("validator calls = %d, client factory calls = %d, want 0 and 0", validated, built)
			}
		})
	}
	if got := srv.requests(); len(got) != 0 {
		t.Errorf("server received %+v", got)
	}
}

func TestWrapperSendRetriesPutUnchanged(t *testing.T) {
	srv := newStatusListServer(t, http.StatusServiceUnavailable, http.StatusTooManyRequests)

	res, err := newRetryingWrapper().Send(context.Background(), Request{
		Method: http.MethodPut,
		URL:    srv.URL + putPath,
		Body:   []byte(`{"msg":"x"}`),
	})

	if err != nil || res.Attempts != 3 {
		t.Fatalf("result = %+v, err = %v, want 3 attempts", res, err)
	}
	one := sentRequest{http.MethodPut, putPath, `{"msg":"x"}`}
	if got, want := srv.requests(), []sentRequest{one, one, one}; !slices.Equal(got, want) {
		t.Errorf("requests = %+v, want %+v", got, want)
	}
}

func TestWrapperSendRetriesPutAfterConnectionFailure(t *testing.T) {
	var got []sentRequest
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		got = append(got, readSentRequest(t, req))
		if len(got) == 1 {
			return nil, dialError()
		}
		return statusResponse(req, http.StatusOK, ""), nil
	})
	w := newRetryingWrapper(WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }))

	res, err := w.Send(context.Background(), Request{
		Method: http.MethodPut,
		URL:    "http://example.com" + putPath,
		Body:   []byte(`{"msg":"x"}`),
	})

	if err != nil || res.Attempts != 2 {
		t.Fatalf("result = %+v, err = %v, want 2 attempts", res, err)
	}
	one := sentRequest{http.MethodPut, putPath, `{"msg":"x"}`}
	if want := []sentRequest{one, one}; !slices.Equal(got, want) {
		t.Errorf("requests = %+v, want %+v", got, want)
	}
}

func TestWrapperSendPutRetryOnlyIfUnsent(t *testing.T) {
	send := func(statuses ...int) ([]sentRequest, *Result, error) {
		srv := newStatusListServer(t, statuses...)
		res, err := newRetryingWrapper().Send(context.Background(), Request{
			Method:            http.MethodPut,
			URL:               srv.URL,
			Body:              []byte(`{}`),
			RetryOnlyIfUnsent: true,
		})
		return srv.requests(), res, err
	}
	one := sentRequest{http.MethodPut, "/", `{}`}

	got, _, err := send(http.StatusServiceUnavailable)
	if err == nil || !slices.Equal(got, []sentRequest{one}) {
		t.Errorf("503: requests = %+v, err = %v, want one PUT and an error", got, err)
	}

	got, res, err := send(http.StatusTooManyRequests)
	if err != nil || res.Attempts != 2 || !slices.Equal(got, []sentRequest{one, one}) {
		t.Errorf("429: requests = %+v, result = %+v, err = %v, want two PUTs and success", got, res, err)
	}
}

func TestWrapperSendRefusesMethodChangingRedirectOfPut(t *testing.T) {
	for _, status := range []int{301, 302, 303} {
		srv := newRedirectServer(t, map[string]hop{"/": {status, "/target"}})

		_, err := sendMethodToServer(http.MethodPut, srv.URL, nil, false)

		assertMethodChangeRefused(t, err, status)
		if got := srv.requests("/"); !slices.Equal(got, []string{`PUT {"msg":"x"}`}) {
			t.Errorf("%d: first requests = %q, want one PUT", status, got)
		}
		if got := srv.requests("/target"); len(got) != 0 {
			t.Errorf("%d: target received %q", status, got)
		}
	}
}

func TestWrapperSendRefusesCrossOriginRedirectOfPut(t *testing.T) {
	second := newRedirectServer(t, nil)
	first := newRedirectServer(t, map[string]hop{"/": {http.StatusTemporaryRedirect, second.URL + "/target"}})

	_, err := sendMethodToServer(http.MethodPut, first.URL, nil, false)

	assertCrossOriginRefused(t, err, http.StatusTemporaryRedirect)
	if n := len(first.requests("/")); n != 1 {
		t.Errorf("first server hit %d times, want 1", n)
	}
	if got := second.requests("/target"); len(got) != 0 {
		t.Errorf("second server received %q", got)
	}
}
