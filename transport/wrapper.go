// Package transport provides the SSRF-safe outbound HTTP delivery
// primitive shared by every provider package in this module. It never
// makes assumptions about the host application's HTTP client or SSRF
// policy — both are supplied by the caller via the ClientFactory and
// URLValidator seams (see Option, WithClientFactory, WithURLValidator).
//
// Headers chosen by a caller's user go in Request.CustomHeaders. Their values
// are treated as secrets, and they reach only the origin of the destination.
package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	neturl "net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/styxworks/hermes/internal/headerrule"
)

// MaxRequestBodyBytes is the maximum outbound request payload size accepted
// by Send.
const MaxRequestBodyBytes = 256 * 1024

// MaxResponseBodyBytes is the maximum response payload size Send reads from a
// provider. A longer body is not returned: see Result.ResponseBodyIncomplete.
const MaxResponseBodyBytes = 1024 * 1024

// ClientFactory builds the *http.Client used for outbound provider
// requests. The host application is responsible for SSRF hardening
// (private-IP blocking, DNS-rebinding protection, redirect limits) inside
// its implementation.
type ClientFactory func(allowHTTP bool, maxRedirects int) *http.Client

// URLValidator validates and normalizes a destination URL before dispatch,
// returning the (possibly normalized) URL or an error if the destination is
// disallowed. Implementations are expected to enforce the host
// application's SSRF policy in full: scheme allowlisting, host/IP-literal
// checks, and DNS-resolved IP checks. It receives no context, so
// implementations should bound their own lookups with a timeout.
type URLValidator func(rawURL string, allowHTTP bool) (string, error)

// Request is a single outbound notification dispatch request.
type Request struct {
	// URL is the destination to send Body to. Percent escapes in its path are
	// sent as written. A path holding a character that must be escaped, such
	// as a space or "é", is re-encoded as a whole, so an escaped "/" (%2F) in
	// that path is sent as "/". Write such a URL fully escaped.
	URL string

	// Headers are additional outbound headers. Only Content-Type, User-Agent,
	// Accept, X-Request-ID, X-Gotify-Key, Authorization, Content-Encoding,
	// TTL, Urgency and Topic are sent. Names match ignoring case; others are
	// dropped. CustomHeaders is not limited to these names.
	Headers map[string]string

	// CustomHeaders are extra headers chosen by the caller's user. Unlike Headers,
	// they are not limited to the allowlist. Send returns an error and sends
	// nothing if one is not allowed or malformed. The name must be an HTTP token,
	// and names that control the connection or the framing of the request, change
	// how the body is encoded or the reply read, or unlock cloud metadata
	// services are rejected. The value must be non-empty and free of control
	// characters. At most 32 headers and 8 KiB of names and values are accepted.
	// A custom header replaces the one of the same name in Headers. Every value
	// is treated as part of Secrets, except those of Content-Type, Accept and
	// User-Agent.
	CustomHeaders map[string]string

	// Body is the raw request payload (typically JSON).
	Body []byte

	// RetryOnlyIfUnsent restricts retries for requests that are not safe to
	// repeat. When true, the Wrapper does not re-send after an ambiguous
	// failure: it retries only if the connection could not be dialled or the
	// response was HTTP 429, and never once a redirect has been followed.
	// Any failure that cannot be classified is not retried. RetryPolicy
	// still sets the attempt count and backoff. The zero value keeps the
	// default behaviour: retry network errors, 429 and 5xx.
	//
	// Classification assumes that the ClientFactory's transport does not
	// retry requests or follow redirects itself, and that it reports a
	// *net.OpError with Op "dial" only before any byte of the request is
	// sent.
	RetryOnlyIfUnsent bool

	// Method is the HTTP method: "POST" or "PUT", matched exactly. Empty
	// means "POST". Send returns an error for any other value and sends
	// nothing. Retries repeat the same method, URL and Body, so a caller
	// that needs a repeated PUT to be idempotent must make the URL identify
	// the operation.
	Method string

	// Secrets holds secret values of this request, such as a token or the secret part of a URL. If the
	// provider's error message contains one, ignoring case, no excerpt of it is reported. A value shorter
	// than 8 characters counts only where no letter or digit is directly next to it. Empty strings are
	// ignored.
	Secrets []string
}

// Result describes a successful dispatch.
type Result struct {
	// StatusCode is the HTTP status code returned by the provider.
	StatusCode int

	// ResponseBody is the whole response body, at most MaxResponseBodyBytes
	// long. It is nil if ResponseBodyIncomplete is true.
	ResponseBody []byte

	// Attempts is how many HTTP requests were made, including retries.
	Attempts int

	// ResponseBodyIncomplete is true if the response body was longer than
	// MaxResponseBodyBytes or could not be read to its end. The status still
	// reports success, but whatever the body said is unknown.
	ResponseBodyIncomplete bool
}

// wrapperConfig accumulates Option values before a Wrapper is constructed.
type wrapperConfig struct {
	clientFactory ClientFactory
	urlValidator  URLValidator
	retryPolicy   RetryPolicy
	allowHTTP     bool
	maxRedirects  int
}

// Option configures a Wrapper at construction time.
type Option func(*wrapperConfig)

// WithClientFactory overrides the default *http.Client construction.
func WithClientFactory(f ClientFactory) Option {
	return func(c *wrapperConfig) { c.clientFactory = f }
}

// WithURLValidator overrides the destination URL validator. If never
// supplied, or if v is nil, NewWrapper falls back to DefaultURLValidator, whose
// DNS lookup then stops when the context passed to Send ends. A supplied
// validator is not interrupted, and that includes DefaultURLValidator itself:
// omit the option to keep context awareness.
func WithURLValidator(v URLValidator) Option {
	return func(c *wrapperConfig) { c.urlValidator = v }
}

// WithRetryPolicy overrides the default retry/backoff policy.
func WithRetryPolicy(p RetryPolicy) Option {
	return func(c *wrapperConfig) { c.retryPolicy = p }
}

// WithAllowHTTP allows plain-HTTP (non-TLS) destinations, and loopback
// destinations resolving to "localhost". Intended for local development
// and tests, never for production traffic to untrusted destinations.
func WithAllowHTTP(allow bool) Option {
	return func(c *wrapperConfig) { c.allowHTTP = allow }
}

// WithMaxRedirects sets the maximum number of redirects the supplied
// ClientFactory is told to honor. The Wrapper does not itself enforce this
// value; it is passed through to ClientFactory, whose *http.Client is
// expected to implement the limit in its CheckRedirect. A client with a nil
// CheckRedirect stops after 10 redirects, as net/http does. 301, 302 and 303
// redirects, and redirects that leave the current origin, are never followed,
// whatever the limit.
func WithMaxRedirects(n int) Option {
	return func(c *wrapperConfig) { c.maxRedirects = n }
}

// Wrapper dispatches outbound notification payloads with SSRF-safe
// destination validation, retry/backoff, and response-size caps.
type Wrapper struct {
	clientFactory ClientFactory
	urlValidator  URLValidator
	retryPolicy   RetryPolicy
	allowHTTP     bool
	maxRedirects  int

	// useDefaultValidator is set when the caller supplied no validator, so the
	// built-in checks can run with a context. Function values cannot be
	// compared, so this is recorded at construction.
	useDefaultValidator bool

	// sleep and jitterNanos are test seams; production callers never set
	// them and get a context-aware timer and crypto/rand-backed jitter.
	sleep       func(time.Duration)
	jitterNanos func(int64) int64
}

// defaultClientFactory returns a plain *http.Client with a sane timeout.
// It performs no SSRF hardening of its own — production callers should
// always supply a real ClientFactory via WithClientFactory.
func defaultClientFactory(bool, int) *http.Client {
	return &http.Client{Timeout: 10 * time.Second}
}

// NewWrapper constructs a Wrapper. With no options, it uses
// DefaultURLValidator (a conservative, dependency-free SSRF check), a plain
// *http.Client with no additional SSRF hardening of its own, and a
// 3-attempt retry policy with 200ms/2s backoff. Production hosts should
// supply their own WithClientFactory and, typically, their own
// WithURLValidator backed by their existing SSRF infrastructure.
func NewWrapper(opts ...Option) *Wrapper {
	cfg := wrapperConfig{
		clientFactory: defaultClientFactory,
		retryPolicy: RetryPolicy{
			MaxAttempts: 3,
			BaseDelay:   200 * time.Millisecond,
			MaxDelay:    2 * time.Second,
		},
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	useDefaultValidator := cfg.urlValidator == nil
	if useDefaultValidator {
		cfg.urlValidator = DefaultURLValidator
	}

	return &Wrapper{
		clientFactory: cfg.clientFactory,
		urlValidator:  cfg.urlValidator,
		retryPolicy:   cfg.retryPolicy,
		allowHTTP:     cfg.allowHTTP,
		maxRedirects:  cfg.maxRedirects,

		useDefaultValidator: useDefaultValidator,
	}
}

// Send dispatches req, validating the destination, retrying transient
// failures per the configured RetryPolicy, and capping request/response
// sizes.
//
// Redirects are followed only for 307 and 308, which keep the method and
// body, and only if each hop stays in the origin of the one before it: the
// same host name, ignoring ASCII case only, with the same scheme and port, or
// an upgrade from http to https on the default ports.
// A redirect that is refused, whether because it is a 301, 302 or 303, leaves
// the origin, fails destination validation, is rejected by the client's
// CheckRedirect or has a Location that cannot be parsed, is not retried. Redirect
// errors never include the target.
// req.CustomHeaders are sent on every attempt and followed redirect, so these
// rules are what keep them from any other origin. A ClientFactory whose
// transport follows redirects itself is outside this guarantee. With
// WithAllowHTTP they can travel in clear text.
// A nil error means the final response status was below 300 and not 101.
// It does not mean that the response body was read: see
// Result.ResponseBodyIncomplete. Send can return it although ctx has ended.
//
// A final status of 300 or more is reported as "provider returned status N",
// followed by ": " and a short excerpt of the response's error message when
// there is one.
// The excerpt is left out if the response body is incomplete, and in the two
// cases below. Both comparisons ignore case and read the text as written,
// percent-decoded, and with every "+" read as a space before percent-decoding.
//
//   - The whole message, not only the excerpt cut from it, contains a value of
//     req.Secrets or of req.CustomHeaders. A value shorter than 8 characters counts only where no letter
//     or digit is directly next to it.
//   - The excerpt shares a run of 8 or more characters with a secret found in
//     the request: a path segment, query value or userinfo of the URL (as given,
//     as validated and, when the response names it, after a redirect), a
//     value of req.CustomHeaders, an
//     Authorization or X-Gotify-Key value (for Basic, also the decoded user name
//     and password), a whitespace-separated word of a string value in a JSON
//     body, or a value of a form body.
//
// A body is also read as a form when the Content-Type sent is
// application/x-www-form-urlencoded, in any case and with any parameters. Each
// value counts as sent and, decoded, by its whitespace-separated words; a pair
// without "=" counts whole, and field names are not compared. In a value that is
// a JSON object or array, the words are those of its strings. Each word counts
// also as Go's encoding/json writes it.
//
// The values of req.CustomHeaders named Content-Type, Accept and User-Agent are
// ordinary text and are not compared. From the other values these parts count
// too: the credential of Authorization (for Basic, also the decoded string, user
// name and password), each value in Cookie (also without surrounding quotes),
// the second word of a two-word value, and the percent-decoded form of each.
//
// This is not a complete guarantee. A value of req.Secrets shorter than 8
// characters that is echoed directly against other letters or digits is shown,
// and a longer one is matched only whole: a part of it is left to the second
// comparison. That one does not cover values shorter than 8 characters, anything
// the ClientFactory's client adds, bodies that are neither JSON nor form bodies
// sent with the form Content-Type, JSON object keys and all but the last value of
// a duplicated key, form field names, or host names, and up to 7 characters of a
// longer secret can pass it. Neither covers a server that transforms a secret
// before echoing it, such as with HTML entities or a split value.
//
// A status of 101 (Switching Protocols) is reported as "provider returned status
// 101" and is not retried. Its body is the raw connection, and neither ctx nor
// the client's timeout interrupts reading it, so Send closes it unread.
//
// The status decides the outcome even if the response body is longer than
// MaxResponseBodyBytes or reading it fails, for example because of a client
// timeout. A retryable status is retried as usual, a final status of 300 or
// more is reported without an excerpt, and any other status is a success with
// Result.ResponseBodyIncomplete set, even if ctx ended during the read. The
// exception is a status of 300 or more whose body cannot be read after ctx has
// ended, described next. The underlying read error is never returned, and an
// error from closing the body is ignored.
//
// Send stops waiting and retrying once ctx ends. After ctx has ended, a wait that
// is interrupted, an attempt that gets no response, or a failure to read the body
// of a response with a status of 300 or more returns an error that errors.Is
// matches to context.Canceled or context.DeadlineExceeded. A refused redirect
// keeps its own error, except that when ctx has ended before the built-in
// validator can resolve the target's host name, Send reports the cancellation
// instead. A response with status 101 keeps its status error, and one with any
// other status below 300 is a success. A response with a status of 300 or more
// whose body was read to its end, or up to the size limit, keeps its status error
// unless a retry was about to wait.
//
// The built-in validator's DNS lookup, for the destination or a redirect
// target, stops when ctx ends. A validator supplied with WithURLValidator is
// not interrupted, so Send waits for it to return.
//
// A context error means that ctx ended, not that the notification was not
// delivered: the provider may have accepted a request whose response did not
// arrive in time. A client timeout is not reported as a context error.
func (w *Wrapper) Send(ctx context.Context, req Request) (*Result, error) {
	method := req.Method
	switch method {
	case "":
		method = http.MethodPost
	case http.MethodPost, http.MethodPut:
	default:
		return nil, errors.New("unsupported request method")
	}

	if len(req.Body) > MaxRequestBodyBytes {
		return nil, fmt.Errorf("request payload exceeds maximum size")
	}

	custom, err := headerrule.CheckAll(req.CustomHeaders)
	if err != nil {
		return nil, fmt.Errorf("invalid custom header: %w", err)
	}

	destURL, hostHeader, err := w.validateDestination(ctx, req.URL)
	if err != nil {
		return nil, err
	}

	safeRequestURL := buildSafeRequestURL(destURL)
	headers := sanitizeOutboundHeaders(req.Headers)
	// Both sets have canonical names, so a custom header replaces its namesake.
	maps.Copy(headers, custom)

	client := w.clientFactory(w.allowHTTP, w.maxRedirects)
	if client != nil {
		// The factory may share one client between sends, so guard a copy.
		guarded := *client
		client = &guarded
	}
	w.applyRedirectGuard(client)

	var lastErr error
	for attempt := 1; attempt <= w.retryPolicy.MaxAttempts; attempt++ {
		attemptCtx := ctx
		var state *attemptState
		if req.RetryOnlyIfUnsent {
			attemptCtx, state = withAttemptState(ctx)
		}

		httpReq, reqErr := http.NewRequestWithContext(attemptCtx, method, safeRequestURL.String(), bytes.NewReader(req.Body))
		if reqErr != nil {
			// reqErr can quote the URL, so it is not wrapped.
			return nil, errors.New("create outbound request failed")
		}

		httpReq.Host = hostHeader

		for key, value := range headers {
			httpReq.Header.Set(key, value)
		}
		if httpReq.Header.Get("Content-Type") == "" {
			httpReq.Header.Set("Content-Type", "application/json")
		}

		resp, doErr := executeRequest(client, httpReq)
		if doErr != nil {
			// Do returns a response together with an error only when
			// CheckRedirect failed, which is final. The body is already
			// closed, and Location may carry secrets so is never reported.
			if resp != nil {
				// The redirect guard was interrupted. doErr quotes Location,
				// so it is not wrapped.
				if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(doErr, ctxErr) {
					return nil, cancelledError(ctxErr)
				}
				if errors.Is(doErr, errMethodChangingRedirect) {
					return nil, fmt.Errorf("provider returned status %d: %w and was not followed", resp.StatusCode, errMethodChangingRedirect)
				}
				if errors.Is(doErr, errCrossOriginRedirect) {
					return nil, fmt.Errorf("provider returned status %d: %w was not followed", resp.StatusCode, errCrossOriginRedirect)
				}
				// doErr quotes Location, so no reason is derived from it.
				return nil, errRedirectNotFollowed
			}
			// A refused redirect too, though net/http returns no response. Its
			// error quotes Location.
			if isUnparseableLocation(doErr) {
				return nil, errRedirectNotFollowed
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, cancelledError(ctxErr)
			}
			lastErr = doErr
			if attempt < w.retryPolicy.MaxAttempts && retryAllowed(ctx, state, nil, doErr) {
				if err := w.waitBeforeRetry(ctx, attempt); err != nil {
					return nil, cancelledError(err)
				}
				continue
			}
			return nil, fmt.Errorf("outbound request failed: %s", sanitizeTransportErrorReason(doErr))
		}

		// The body of a 101 is the raw connection: neither ctx nor the client's
		// timeout would interrupt reading it.
		if resp.StatusCode == http.StatusSwitchingProtocols {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("provider returned status %d", resp.StatusCode)
		}

		body, bodyErr := readCappedResponseBody(resp.Body)
		_ = resp.Body.Close() // The status decides the outcome.
		if resp.StatusCode >= http.StatusMultipleChoices && bodyErr != nil && !errors.Is(bodyErr, errResponseTooLarge) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, cancelledError(ctxErr)
			}
		}

		if retryAllowed(ctx, state, resp, nil) && attempt < w.retryPolicy.MaxAttempts {
			if err := w.waitBeforeRetry(ctx, attempt); err != nil {
				return nil, cancelledError(err)
			}
			continue
		}

		if resp.StatusCode >= http.StatusMultipleChoices {
			customValues := customHeaderSecrets(custom)
			hint := extractProviderErrorHint(body, slices.Concat(req.Secrets, customValues)...)
			if hint != "" && !hintRepeatsSecret(hint, requestSecrets(req.URL, destURL, resp.Request, headers, req.Body, customValues)) {
				return nil, fmt.Errorf("provider returned status %d: %s", resp.StatusCode, hint)
			}
			return nil, fmt.Errorf("provider returned status %d", resp.StatusCode)
		}

		return &Result{
			StatusCode:             resp.StatusCode,
			ResponseBody:           body,
			Attempts:               attempt,
			ResponseBodyIncomplete: bodyErr != nil,
		}, nil
	}

	if lastErr != nil {
		return nil, fmt.Errorf("provider request failed after retries: %s", sanitizeTransportErrorReason(lastErr))
	}

	return nil, fmt.Errorf("provider request failed")
}

// errRedirectNotFollowed reports a refused redirect with no more specific
// reason.
var errRedirectNotFollowed = errors.New("outbound request failed: redirect was not followed")

// isUnparseableLocation reports whether err, returned by (*http.Client).Do, is
// net/http's failure to parse a redirect's Location header. net/http gives it no
// type or sentinel, so it is recognized by how its message starts. Only the
// start is compared, so text quoted later in an error cannot match.
func isUnparseableLocation(err error) bool {
	var urlErr *neturl.Error
	return errors.As(err, &urlErr) && urlErr.Err != nil &&
		strings.HasPrefix(urlErr.Err.Error(), "failed to parse Location header ")
}

// validateDestination runs rawURL through query-auth-key rejection and the
// configured URLValidator (which owns all scheme/host/IP-classification
// SSRF decisions), then rejects userinfo and fragments, which are generic
// URL-hygiene checks unrelated to any specific SSRF policy. ctx bounds the
// built-in validator's DNS lookup only.
func (w *Wrapper) validateDestination(ctx context.Context, rawURL string) (destURL *neturl.URL, hostHeader string, err error) {
	parsedURL, err := neturl.Parse(rawURL)
	if err != nil {
		return nil, "", fmt.Errorf("invalid destination URL")
	}

	if hasDisallowedQueryAuthKey(parsedURL.RawQuery) {
		return nil, "", fmt.Errorf("destination URL query authentication is not allowed")
	}

	if w.urlValidator == nil {
		return nil, "", fmt.Errorf("no URL validator configured")
	}

	var validatedURL string
	var validateErr error
	if w.useDefaultValidator {
		validatedURL, validateErr = validateDefaultURL(ctx, rawURL, w.allowHTTP)
	} else {
		validatedURL, validateErr = w.urlValidator(rawURL, w.allowHTTP)
	}
	if validateErr != nil {
		if ctxErr := ctx.Err(); w.useDefaultValidator && ctxErr != nil && errors.Is(validateErr, ctxErr) {
			return nil, "", cancelledError(ctxErr)
		}
		return nil, "", fmt.Errorf("destination URL validation failed")
	}

	destURL, err = neturl.Parse(validatedURL)
	if err != nil {
		return nil, "", fmt.Errorf("destination URL validation failed")
	}

	if destURL.User != nil || destURL.Fragment != "" {
		return nil, "", fmt.Errorf("destination URL validation failed")
	}

	hostname := strings.TrimSpace(destURL.Hostname())
	if hostname == "" {
		return nil, "", fmt.Errorf("destination URL validation failed")
	}

	return destURL, destURL.Host, nil
}

// buildSafeRequestURL preserves the original hostname in the URL so Go's
// TLS layer derives the correct ServerName for SNI and certificate
// verification, while dropping any parts (userinfo, fragment) already
// rejected by validateDestination. Path and RawPath are copied together, so
// the path is escaped once, as net/url escapes destURL.
func buildSafeRequestURL(destURL *neturl.URL) *neturl.URL {
	safe := &neturl.URL{
		Scheme:   destURL.Scheme,
		Host:     destURL.Host,
		Path:     destURL.Path,
		RawPath:  destURL.RawPath,
		RawQuery: destURL.RawQuery,
	}
	if safe.Path == "" {
		safe.Path = "/"
	}
	return safe
}

// defaultMaxRedirects is net/http's limit for a client with no
// CheckRedirect, which installing the guard would otherwise remove.
const defaultMaxRedirects = 10

// applyRedirectGuard wraps client's CheckRedirect (preserving any existing
// policy) so every redirect target is re-validated through the same
// destination checks as the initial request. Redirects that would drop the
// request body, or that leave the origin of the previous request, are refused.
func (w *Wrapper) applyRedirectGuard(client *http.Client) {
	if client == nil {
		return
	}

	originalCheckRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		markRedirected(req)

		if originalCheckRedirect != nil {
			if err := originalCheckRedirect(req, via); err != nil {
				return err
			}
		} else if len(via) >= defaultMaxRedirects {
			return fmt.Errorf("stopped after %d redirects", defaultMaxRedirects)
		}

		if req == nil || req.URL == nil {
			return fmt.Errorf("destination URL validation failed")
		}

		if _, _, err := w.validateDestination(req.Context(), req.URL.String()); err != nil {
			return err
		}

		// Check the status that caused this hop, not req.Method: the
		// caller's hook may have rewritten the method after net/http had
		// already dropped the body.
		if req.Response != nil {
			switch req.Response.StatusCode {
			case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther:
				return errMethodChangingRedirect
			}
		}

		// Compare with the previous hop, so that an upgrade to https cannot
		// be undone later in the chain.
		if len(via) > 0 && !sameOrigin(via[len(via)-1].URL, req.URL) {
			return errCrossOriginRedirect
		}
		return nil
	}
}

// sameOrigin reports whether a redirect from origin to target stays with the
// same server: an equal host name, and either an equal scheme and port or an
// upgrade from http to https on the default ports.
func sameOrigin(origin, target *neturl.URL) bool {
	// strings.EqualFold also folds Unicode, which would equate different host
	// names, so case is ignored only when both are ASCII.
	o, t := origin.Hostname(), target.Hostname()
	if o != t && !(isASCII(o) && isASCII(t) && strings.EqualFold(o, t)) {
		return false
	}
	from, to := effectivePort(origin), effectivePort(target)
	if strings.EqualFold(origin.Scheme, target.Scheme) {
		return from == to
	}
	return strings.EqualFold(origin.Scheme, "http") && strings.EqualFold(target.Scheme, "https") &&
		from == "80" && to == "443"
}

// isASCII reports whether s contains only ASCII bytes.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// effectivePort returns u's port, or the default port of its scheme.
func effectivePort(u *neturl.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

// hasDisallowedQueryAuthKey reports whether rawQuery names an authentication
// parameter. It reads the raw query because url.Values leaves out pairs holding
// ";" or a bad percent escape, which are still sent. Servers differ on whether
// ";" separates pairs, so it is treated as a separator here.
func hasDisallowedQueryAuthKey(rawQuery string) bool {
	isSeparator := func(r rune) bool { return r == '&' || r == ';' }
	for pair := range strings.FieldsFuncSeq(rawQuery, isSeparator) {
		key, _, _ := strings.Cut(pair, "=")
		// A key that does not unescape is checked as written.
		if unescaped, err := neturl.QueryUnescape(key); err == nil {
			key = unescaped
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "token", "auth", "apikey", "api_key":
			return true
		}
	}
	return false
}

func sanitizeOutboundHeaders(headers map[string]string) map[string]string {
	allowed := map[string]struct{}{
		"content-type":     {},
		"user-agent":       {},
		"accept":           {},
		"x-request-id":     {},
		"x-gotify-key":     {},
		"authorization":    {},
		"content-encoding": {},
		"ttl":              {},
		"urgency":          {},
		"topic":            {},
	}

	sanitized := make(map[string]string)
	for key, value := range headers {
		normalizedKey := strings.ToLower(strings.TrimSpace(key))
		if _, ok := allowed[normalizedKey]; !ok {
			continue
		}
		sanitized[http.CanonicalHeaderKey(normalizedKey)] = strings.TrimSpace(value)
	}
	return sanitized
}

// sanitizeTransportErrorReason maps err to a fixed reason string. It never
// reads the request URL, and ignores host names where the error's type allows,
// so that neither can choose the reason.
func sanitizeTransportErrorReason(err error) string {
	if err == nil {
		return "connection failed"
	}

	// The text of a *url.Error includes the request URL.
	var urlErr *neturl.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		err = urlErr.Err
	}

	// Certificate errors quote the names in the certificate and the host.
	if isCertificateError(err) {
		return "tls handshake failed"
	}

	errText := err.Error()
	// A DNS error's text includes the host name; its Err field does not.
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		errText = dnsErr.Err
	}
	errText = strings.ToLower(strings.TrimSpace(errText))

	switch {
	case strings.Contains(errText, "no such host"):
		return "dns lookup failed"
	case strings.Contains(errText, "connection refused"):
		return "connection refused"
	case strings.Contains(errText, "no route to host") || strings.Contains(errText, "network is unreachable"):
		return "network unreachable"
	case strings.Contains(errText, "timeout") || strings.Contains(errText, "deadline exceeded"):
		return "request timed out"
	case strings.Contains(errText, "tls") || strings.Contains(errText, "certificate") || strings.Contains(errText, "x509"):
		return "tls handshake failed"
	default:
		return "connection failed"
	}
}

// isCertificateError reports whether err is a certificate verification failure.
func isCertificateError(err error) bool {
	var (
		verification     *tls.CertificateVerificationError
		hostname         x509.HostnameError
		unknownAuthority x509.UnknownAuthorityError
		invalid          x509.CertificateInvalidError
	)
	return errors.As(err, &verification) || errors.As(err, &hostname) ||
		errors.As(err, &unknownAuthority) || errors.As(err, &invalid)
}

// extractProviderErrorHint attempts to extract a short, human-readable
// error description from a JSON error response body. Only well-known
// fields are extracted to avoid accidentally surfacing sensitive or
// overlong content from arbitrary providers. It returns "" if the whole
// message, before it is cut short, holds one of secrets (see messageHoldsSecret).
func extractProviderErrorHint(body []byte, secrets ...string) string {
	if len(body) == 0 {
		return ""
	}
	var errResp map[string]any
	if err := json.Unmarshal(body, &errResp); err != nil {
		return ""
	}
	for _, key := range []string{"description", "message", "error", "error_description", "msg"} {
		v, ok := errResp[key]
		if !ok {
			continue
		}
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) == "" {
			continue
		}
		if messageHoldsSecret(s, secrets) {
			return ""
		}
		if len(s) > 100 {
			s = s[:100] + "..."
		}
		return strings.TrimSpace(s)
	}
	return ""
}

// readCappedResponseBody returns the whole body, or a nil body with
// errResponseTooLarge or the raw read error. The raw error can hold any text,
// so Send must not return it.
func readCappedResponseBody(body io.Reader) ([]byte, error) {
	limited := io.LimitReader(body, MaxResponseBodyBytes+1)
	content, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}

	if len(content) > MaxResponseBodyBytes {
		return nil, errResponseTooLarge
	}

	return content, nil
}

// cancelledError reports that the context ended. It wraps only the standard
// context sentinel: the cause and the transport error may carry secrets.
func cancelledError(ctxErr error) error {
	return fmt.Errorf("outbound request cancelled: %w", ctxErr)
}

// waitBeforeRetry blocks for the backoff delay that follows attempt, or until
// ctx ends. It returns ctx.Err() if the context has ended.
func (w *Wrapper) waitBeforeRetry(ctx context.Context, attempt int) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	delay := backoffDelay(w.retryPolicy, attempt)

	jitterFn := w.jitterNanos
	if jitterFn == nil {
		jitterFn = defaultJitterNanos
	}

	jitter := time.Duration(jitterFn(int64(delay) / 2))
	wait := delay + jitter
	if delay > 0 && jitter > math.MaxInt64-delay {
		wait = math.MaxInt64
	}
	if w.sleep != nil {
		w.sleep(wait)
		return ctx.Err()
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
	// Both can be ready at once, so check the context after either case.
	return ctx.Err()
}

// backoffDelay returns BaseDelay doubled for each attempt after the first,
// capped at MaxDelay. attempt starts at 1.
func backoffDelay(p RetryPolicy, attempt int) time.Duration {
	shift := attempt - 1
	delay := p.BaseDelay << shift
	// Shifting MaxDelay down cannot overflow, unlike shifting BaseDelay up.
	if p.BaseDelay > p.MaxDelay>>shift || delay > p.MaxDelay {
		return p.MaxDelay
	}
	return delay
}
