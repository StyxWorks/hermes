package transport

import (
	"bytes"
	"errors"
	"io"
	"math"
	"net/http"
	neturl "net/url"
	"strings"
)

// HTTPClientLimits bounds the bodies of a client returned by HTTPClient.
type HTTPClientLimits struct {
	// MaxRequestBytes caps a request body. Zero or less means
	// MaxRequestBodyBytes.
	MaxRequestBytes int64
	// MaxResponseBytes caps a response body as the client receives it, after
	// decompression. Zero or less means MaxResponseBodyBytes.
	MaxResponseBytes int64
}

var (
	errRequestTooLarge  = errors.New("request payload exceeds maximum size")
	errResponseTooLarge = errors.New("response payload exceeds maximum size")
	errResponseEncoded  = errors.New("response content encoding is not supported")
)

// HTTPClient returns an *http.Client, bound to the origin of baseURL, for code
// that speaks a provider's API itself. Prefer Send for delivering a
// notification.
//
// baseURL must be an http or https URL with a host and no userinfo, query or
// fragment; its path is not used. The URLValidator is not asked about it here,
// but about every request. An error is also returned if the ClientFactory
// returns nil.
//
// The client is built from one call to the ClientFactory, on a copy. Its
// Timeout, Jar, transport and CheckRedirect are kept; a nil transport means
// http.DefaultTransport.
//
// A request outside the origin of baseURL is refused before the validator is
// asked. A redirect target outside the origin is validated first and then
// refused. The origin rule is the one for redirects in Send: the same host
// name, ignoring ASCII case only, with the same scheme and port, or an upgrade
// from http to https on the default ports.
//
// Each request, and each redirect target, gets the checks of Send: query
// authentication keys are rejected, the URLValidator must accept the URL, and
// the URL it returns must have no userinfo or fragment. The request is cloned
// and sent to that returned URL, with Host set from it, overriding any Host the
// caller set. The caller's request is not modified. A relative redirect
// resolves against the URL as requested, and the result is checked and
// rewritten again. Redirects follow the rules of Send: only 307 and 308 within
// the origin, whatever the request method. The validator may be asked twice
// about each redirect target.
//
// The headers Host, Content-Length, Transfer-Encoding, Trailer, Connection,
// Upgrade and Accept-Encoding are removed, in any letter case, as are the
// request's TransferEncoding and Trailer fields: they could change how the
// request is framed or routed. Without Accept-Encoding the transport
// decompresses transparently, so the response limit applies to the
// decompressed bytes. A response still marked with a Content-Encoding other
// than identity fails.
//
// A Jar picks cookies for the host the request names. If the validator returns
// a URL of another origin, or the caller set another Host, Cookie headers are
// removed from the request and Set-Cookie from the response.
//
// A request body, of known or unknown length, is read into memory, up to the
// limit, before anything is sent. A longer one fails and nothing is sent. The
// body of a refused request is closed. Reading a response body past its limit
// returns an error. A response with status 101 (Switching Protocols) has an
// empty body, and its connection is closed.
//
// There are no retries, no header allowlist and no error sanitising: errors
// from the client can quote URLs, so do not show or log them if a URL holds a
// secret.
//
// Wrap the returned client's Transport; never replace it, as the checks live
// there. A wrapper should forward CloseIdleConnections. Keep the client's
// CheckRedirect too, which applies the redirect rules. As for Send, the
// ClientFactory's client must check IP addresses at dial time: URL validation
// alone does not stop DNS rebinding.
func (w *Wrapper) HTTPClient(baseURL string, limits HTTPClientLimits) (*http.Client, error) {
	base, err := parseBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	factoryClient := w.clientFactory(w.allowHTTP, w.maxRedirects)
	if factoryClient == nil {
		return nil, errors.New("client factory returned no HTTP client")
	}

	// The factory may share one client, so change a copy.
	client := *factoryClient
	next := client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	if limits.MaxRequestBytes <= 0 {
		limits.MaxRequestBytes = MaxRequestBodyBytes
	}
	if limits.MaxResponseBytes <= 0 {
		limits.MaxResponseBytes = MaxResponseBodyBytes
	}
	client.Transport = &guardedTransport{wrapper: w, base: base, next: next, limits: limits}
	w.applyRedirectGuard(&client)
	return &client, nil
}

// parseBaseURL checks the URL that HTTPClient binds to. No error quotes raw.
func parseBaseURL(raw string) (*neturl.URL, error) {
	u, err := neturl.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, errors.New("base URL must be an http or https URL with a host")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return nil, errors.New("base URL must not contain userinfo, a query or a fragment")
	}
	return u, nil
}

// guardedTransport applies the checks documented on HTTPClient to every
// request, redirected ones included.
type guardedTransport struct {
	wrapper *Wrapper
	base    *neturl.URL
	next    http.RoundTripper
	limits  HTTPClientLimits
}

// RoundTrip implements http.RoundTripper. It does not modify req, apart from
// consuming and closing its body.
func (t *guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	destURL, hostHeader, err := t.checkDestination(req)
	if err != nil {
		closeRequestBody(req)
		return nil, err
	}

	out := req.Clone(req.Context())
	out.URL = buildSafeRequestURL(destURL)
	out.Host = hostHeader
	// Any cookies were picked for the host that req names.
	foreignCookies := !sameOrigin(req.URL, destURL) ||
		(req.Host != "" && !strings.EqualFold(req.Host, req.URL.Host))
	// net/http writes a key that is not in canonical form as it is, even next
	// to the header it writes itself, so match every letter case.
	for key := range out.Header {
		switch http.CanonicalHeaderKey(key) {
		case "Accept-Encoding", "Connection", "Content-Length", "Host", "Trailer", "Transfer-Encoding", "Upgrade":
			delete(out.Header, key)
		case "Cookie":
			if foreignCookies {
				delete(out.Header, key)
			}
		}
	}
	out.TransferEncoding = nil
	out.Trailer = nil
	if req.Body != nil {
		body, err := readRequestBody(req, t.limits.MaxRequestBytes)
		if err != nil {
			return nil, err
		}
		out.ContentLength = int64(len(body))
		out.GetBody = func() (io.ReadCloser, error) {
			if len(body) == 0 {
				return http.NoBody, nil
			}
			return io.NopCloser(bytes.NewReader(body)), nil
		}
		out.Body, _ = out.GetBody()
	}

	resp, err := t.next.RoundTrip(out)
	if err != nil {
		return nil, err
	}
	// http.Client reports a nil response and fills in a nil body, but only
	// after this returns.
	if resp == nil {
		return nil, errors.New("transport returned no response")
	}
	if resp.Body == nil {
		resp.Body = http.NoBody
	}
	// The body of a 101 is the raw connection: neither the context nor the
	// client's timeout would interrupt reading it.
	if resp.StatusCode == http.StatusSwitchingProtocols {
		_ = resp.Body.Close()
		resp.Body = http.NoBody
	}
	for _, encoding := range resp.Header.Values("Content-Encoding") {
		if encoding != "" && !strings.EqualFold(encoding, "identity") {
			_ = resp.Body.Close()
			return nil, errResponseEncoded
		}
	}
	if foreignCookies {
		resp.Header.Del("Set-Cookie")
	}
	// Report the URL as requested, not the one the validator returned.
	resp.Request = req
	resp.Body = &cappedBody{ReadCloser: resp.Body, remaining: t.limits.MaxResponseBytes}
	return resp, nil
}

// CloseIdleConnections lets (*http.Client).CloseIdleConnections reach the
// factory's transport.
func (t *guardedTransport) CloseIdleConnections() {
	if next, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		next.CloseIdleConnections()
	}
}

// checkDestination refuses a request outside the client's origin, then applies
// the destination checks of Send.
func (t *guardedTransport) checkDestination(req *http.Request) (*neturl.URL, string, error) {
	errOrigin := errors.New("request is outside the client's origin")
	if req.URL == nil {
		return nil, "", errOrigin
	}
	// Check the origin of the string that is validated and sent: with a
	// URL.Opaque it can name another host than URL.Host does.
	rawURL := req.URL.String()
	target, err := neturl.Parse(rawURL)
	if err != nil || !sameOrigin(t.base, target) {
		return nil, "", errOrigin
	}
	return t.wrapper.validateDestination(req.Context(), rawURL)
}

// closeRequestBody closes the body of a request that is not sent, as
// http.RoundTripper requires.
func closeRequestBody(req *http.Request) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
}

// readRequestBody reads and closes req's body, which must be at most maxBytes
// long and must match a declared length.
func readRequestBody(req *http.Request, maxBytes int64) ([]byte, error) {
	defer closeRequestBody(req)

	// One byte more than the limit shows that a body is too long.
	limit := maxBytes
	if limit < math.MaxInt64 {
		limit++
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, limit))
	if err != nil {
		return nil, errors.New("read request body failed")
	}
	if int64(len(body)) > maxBytes {
		return nil, errRequestTooLarge
	}
	if req.ContentLength > 0 && int64(len(body)) != req.ContentLength {
		return nil, errors.New("request body does not match its content length")
	}
	return body, nil
}

// cappedBody fails a response body that is longer than the limit.
type cappedBody struct {
	io.ReadCloser
	// remaining is how many bytes may still be read, or -1 after the limit has
	// been passed.
	remaining int64
}

func (b *cappedBody) Read(p []byte) (int, error) {
	if b.remaining < 0 {
		return 0, errResponseTooLarge
	}
	// Ask for one byte more than remains, to see whether the body goes on.
	if int64(len(p))-1 > b.remaining {
		p = p[:b.remaining+1]
	}
	n, err := b.ReadCloser.Read(p)
	if int64(n) <= b.remaining {
		b.remaining -= int64(n)
		return n, err
	}
	n = int(b.remaining)
	b.remaining = -1
	return n, errResponseTooLarge
}
