package transport

import (
	"context"
	crand "crypto/rand"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"time"
)

// RetryPolicy controls how many times Send retries a transient failure and
// how long it waits between attempts.
type RetryPolicy struct {
	// MaxAttempts is the total number of HTTP requests Send will attempt,
	// including the first (non-retry) attempt.
	MaxAttempts int

	// BaseDelay is the wait before the first retry. Each subsequent retry
	// doubles the previous delay (capped at MaxDelay), plus jitter.
	BaseDelay time.Duration

	// MaxDelay caps the backoff delay, before jitter is added.
	MaxDelay time.Duration
}

// shouldRetry reports whether a request should be retried given the
// response and/or transport error from the most recent attempt. Retries on
// network-level errors, 429 Too Many Requests, and 5xx server errors.
func shouldRetry(resp *http.Response, err error) bool {
	if err != nil {
		errText := strings.ToLower(err.Error())
		if strings.Contains(errText, "timeout") || strings.Contains(errText, "connection") {
			return true
		}
		var netErr net.Error
		return errors.As(err, &netErr)
	}

	if resp == nil {
		return false
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}

	return resp.StatusCode >= http.StatusInternalServerError
}

// errMethodChangingRedirect marks a redirect refused because following it
// would turn the POST into a bodyless GET.
var errMethodChangingRedirect = errors.New("redirect would change the request method")

// errCrossOriginRedirect marks a redirect refused because following it would
// send the request, its headers and the original URL (as Referer) elsewhere.
var errCrossOriginRedirect = errors.New("redirect to another host")

// attemptState records what happened during one attempt of a request with
// RetryOnlyIfUnsent set. It travels in the request context, which net/http
// carries over to redirect requests.
type attemptState struct {
	wrote      atomic.Bool // request headers were written
	redirected atomic.Bool // a redirect was followed
}

type attemptStateKey struct{}

// withAttemptState returns a context for a single attempt that records into
// the returned attemptState.
func withAttemptState(ctx context.Context) (context.Context, *attemptState) {
	state := &attemptState{}
	ctx = context.WithValue(ctx, attemptStateKey{}, state)
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteHeaders: func() { state.wrote.Store(true) },
	}), state
}

// markRedirected records that the attempt owning req followed a redirect.
func markRedirected(req *http.Request) {
	if req == nil {
		return
	}
	if state, ok := req.Context().Value(attemptStateKey{}).(*attemptState); ok {
		state.redirected.Store(true)
	}
}

// retryAllowed applies the default retry rule when state is nil, and the
// RetryOnlyIfUnsent rule otherwise.
func retryAllowed(ctx context.Context, state *attemptState, resp *http.Response, err error) bool {
	if state == nil {
		return shouldRetry(resp, err)
	}
	if ctx.Err() != nil || state.redirected.Load() {
		return false
	}
	if err != nil {
		var opErr *net.OpError
		return !state.wrote.Load() && errors.As(err, &opErr) && opErr.Op == "dial"
	}
	return resp != nil && resp.StatusCode == http.StatusTooManyRequests
}

// defaultJitterNanos returns a random duration (as nanoseconds) in
// [0, maxNanos), used to spread out retries and avoid a thundering herd.
func defaultJitterNanos(maxNanos int64) int64 {
	if maxNanos <= 0 {
		return 0
	}
	n, err := crand.Int(crand.Reader, big.NewInt(maxNanos))
	if err != nil {
		return 0
	}
	return n.Int64()
}
