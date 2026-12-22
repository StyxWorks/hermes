package transport

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type lookupFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

var errLookupNotInterrupted = errors.New("lookup was not interrupted")

// stubLookup replaces the resolver for one test. Tests using it must not run in
// parallel.
func stubLookup(t *testing.T, fake lookupFunc) {
	t.Helper()
	original := lookupIPAddr
	lookupIPAddr = fake
	t.Cleanup(func() { lookupIPAddr = original })
}

// blockingLookup calls entered, then blocks until its context ends.
func blockingLookup(entered func()) lookupFunc {
	return func(ctx context.Context, _ string) ([]net.IPAddr, error) {
		entered()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
			return nil, errLookupNotInterrupted
		}
	}
}

// countingClient records how many requests reach rt.
func countingClient(requests *int, rt roundTripFunc) Option {
	return WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			*requests++
			return rt(req)
		})}
	})
}

func okResponse(req *http.Request) (*http.Response, error) {
	return statusResponse(req, http.StatusOK, ""), nil
}

func send(ctx context.Context, w *Wrapper, url string) error {
	_, err := w.Send(ctx, Request{URL: url, Body: []byte(`{}`)})
	return err
}

func TestWrapperSendCancelInterruptsValidationLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stubLookup(t, blockingLookup(cancel))

	requests := 0
	w := NewWrapper(countingClient(&requests, okResponse))
	err := send(ctx, w, "https://slow.example.test/hook")

	assertCancelled(t, err, context.Canceled)
	if requests != 0 {
		t.Errorf("requests = %d, want 0", requests)
	}
}

func TestWrapperSendDeadlineInterruptsValidationLookup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	stubLookup(t, blockingLookup(func() {}))

	requests := 0
	w := NewWrapper(countingClient(&requests, okResponse))
	err := send(ctx, w, "https://slow.example.test/hook")

	assertCancelled(t, err, context.DeadlineExceeded)
	if requests != 0 {
		t.Errorf("requests = %d, want 0", requests)
	}
}

func TestWrapperSendKeepsCancelCauseAndHostOutOfError(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	stubLookup(t, blockingLookup(func() { cancel(errors.New("secret-cause")) }))

	err := send(ctx, NewWrapper(), "https://secret-host.example.test/hook")

	assertCancelled(t, err, context.Canceled)
	for _, leak := range []string{"secret-cause", "secret-host"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("err = %q leaks %q", err, leak)
		}
	}
}

func TestWrapperSendCancelInterruptsRedirectValidationLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lookups := 0
	block := blockingLookup(cancel)
	stubLookup(t, func(lookupCtx context.Context, host string) ([]net.IPAddr, error) {
		lookups++
		if lookups == 1 {
			return []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}}, nil
		}
		return block(lookupCtx, host)
	})

	requests := 0
	w := NewWrapper(WithAllowHTTP(true), countingClient(&requests, func(req *http.Request) (*http.Response, error) {
		return statusResponse(req, http.StatusTemporaryRedirect, "http://localhost:1234/next?sig=secret"), nil
	}))
	err := send(ctx, w, "http://localhost:1234/hook")

	assertCancelled(t, err, context.Canceled)
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("err = %q leaks the redirect target", err)
	}
	if requests != 1 {
		t.Errorf("requests = %d, want 1", requests)
	}
	if lookups != 2 {
		t.Errorf("lookups = %d, want 2", lookups)
	}
}

func TestWrapperSendLookupFailureWithLiveContext(t *testing.T) {
	stubLookup(t, func(context.Context, string) ([]net.IPAddr, error) {
		return nil, errors.New("no such host")
	})

	err := send(context.Background(), NewWrapper(), "https://missing.example.test/hook")

	if err == nil || err.Error() != "destination URL validation failed" {
		t.Fatalf("err = %v, want destination URL validation failed", err)
	}
}

func TestWrapperSendRejectsEmptyLookupResult(t *testing.T) {
	stubLookup(t, func(context.Context, string) ([]net.IPAddr, error) { return nil, nil })

	err := send(context.Background(), NewWrapper(), "https://empty.example.test/hook")

	if err == nil || err.Error() != "destination URL validation failed" {
		t.Fatalf("err = %v, want destination URL validation failed", err)
	}
	if got, err := DefaultURLValidator("https://empty.example.test/hook", false); err == nil {
		t.Fatalf("DefaultURLValidator = %q, nil; want an error", got)
	}
}

func TestWrapperSendRejectsAnyDisallowedAddress(t *testing.T) {
	stubLookup(t, func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.IPv4(93, 184, 216, 34)}, {IP: net.IPv4(10, 0, 0, 1)}}, nil
	})

	requests := 0
	err := send(context.Background(), NewWrapper(countingClient(&requests, okResponse)), "https://mixed.example.test/hook")

	if err == nil || err.Error() != "destination URL validation failed" {
		t.Errorf("err = %v, want destination URL validation failed", err)
	}
	if requests != 0 {
		t.Errorf("requests = %d, want 0", requests)
	}
}

func TestWrapperSendKeepsUnrelatedLookupErrorAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stubLookup(t, func(context.Context, string) ([]net.IPAddr, error) {
		cancel()
		return nil, errors.New("no such host")
	})

	err := send(ctx, NewWrapper(), "https://missing.example.test/hook")

	if err == nil || err.Error() != "destination URL validation failed" {
		t.Fatalf("err = %v, want destination URL validation failed", err)
	}
}

func TestWrapperSendEndedContextBeforeValidation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	lookups := 0
	stubLookup(t, func(context.Context, string) ([]net.IPAddr, error) {
		lookups++
		return []net.IPAddr{{IP: net.IPv4(93, 184, 216, 34)}}, nil
	})

	err := send(ctx, NewWrapper(), "https://10.0.0.1/hook")
	if err == nil || err.Error() != "destination URL validation failed" {
		t.Errorf("IP literal: err = %v, want destination URL validation failed", err)
	}

	assertCancelled(t, send(ctx, NewWrapper(), "https://host.example.test/hook"), context.Canceled)
	if lookups != 0 {
		t.Errorf("lookups = %d, want 0", lookups)
	}
}

func TestWrapperSendEndedContextBeforeRedirectValidation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lookups := 0
	stubLookup(t, func(context.Context, string) ([]net.IPAddr, error) {
		lookups++
		return []net.IPAddr{{IP: net.IPv4(93, 184, 216, 34)}}, nil
	})

	requests := 0
	w := NewWrapper(countingClient(&requests, func(req *http.Request) (*http.Response, error) {
		cancel()
		return statusResponse(req, http.StatusTemporaryRedirect, "https://host.example.test/next?sig=secret"), nil
	}))
	err := send(ctx, w, "https://host.example.test/hook")

	assertCancelled(t, err, context.Canceled)
	if requests != 1 {
		t.Errorf("requests = %d, want 1", requests)
	}
	if lookups != 1 {
		t.Errorf("lookups = %d, want 1", lookups)
	}
}

func TestWrapperSendCustomValidatorErrorUnchangedAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := NewWrapper(WithURLValidator(func(string, bool) (string, error) {
		cancel()
		return "", context.Canceled
	}))

	err := send(ctx, w, "https://example.com/hook")

	if err == nil || err.Error() != "destination URL validation failed" {
		t.Fatalf("err = %v, want destination URL validation failed", err)
	}
}

func TestNewWrapperNilURLValidatorObservesContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stubLookup(t, blockingLookup(cancel))

	err := send(ctx, NewWrapper(WithURLValidator(nil)), "https://slow.example.test/hook")

	assertCancelled(t, err, context.Canceled)
}

func TestDefaultURLValidatorUsesCurrentDefaultResolver(t *testing.T) {
	original := net.DefaultResolver
	var dials atomic.Int32
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("dial refused by test")
		},
	}
	t.Cleanup(func() { net.DefaultResolver = original })

	if _, err := DefaultURLValidator("https://host.invalid/hook", false); err == nil {
		t.Fatal("expected a resolution error")
	}
	if dials.Load() == 0 {
		t.Error("the replaced net.DefaultResolver was not used")
	}
}

// The real resolver reports an interrupted lookup as a *net.DNSError that names
// the host, which the other tests' fake does not reproduce.
func TestWrapperSendCancelInterruptsStandardResolver(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	original := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			cancel()
			select {
			case <-dialCtx.Done():
			case <-time.After(2 * time.Second):
			}
			return nil, errors.New("dial refused by test")
		},
	}
	t.Cleanup(func() { net.DefaultResolver = original })

	err := send(ctx, NewWrapper(), "https://interrupted.invalid/hook")

	assertCancelled(t, err, context.Canceled)
}

// A zoned IP literal does not parse with net.ParseIP, so it takes the host name
// path. The resolver answers it without a query.
func TestDefaultURLValidatorRejectsZonedIPLiteral(t *testing.T) {
	_, err := DefaultURLValidator("https://[fe80::1%25eth0]/hook", false)

	if err == nil || !strings.Contains(err.Error(), "resolves to a disallowed address") {
		t.Fatalf("err = %v, want a disallowed address rejection", err)
	}
}
