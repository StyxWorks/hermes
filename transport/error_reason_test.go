package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// sendReason sends to url through client once and returns Send's error text.
func sendReason(t *testing.T, client *http.Client, url string) string {
	t.Helper()
	w := NewWrapper(
		WithURLValidator(passthroughValidator),
		WithClientFactory(func(bool, int) *http.Client { return client }),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 1}),
	)
	_, err := w.Send(context.Background(), Request{URL: url})
	if err == nil {
		t.Fatal("expected an error")
	}
	return err.Error()
}

// failingDialClient returns a real *http.Client whose dialer fails with err.
func failingDialClient(err error) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, err },
	}}
}

// Words in the request URL or host name must not choose the reason.
func TestWrapperSendReasonIgnoresURLAndHostWords(t *testing.T) {
	dnsError := func(host, reason string) error {
		return &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: reason, Name: host, Server: "127.0.0.53:53"}}
	}
	urls := []string{
		"http://example.com/timeout",
		"http://example.com/tls/certificate/x509",
	}
	for _, url := range urls {
		got := sendReason(t, failingDialClient(io.ErrUnexpectedEOF), url)
		if want := "outbound request failed: connection failed"; got != want {
			t.Errorf("%s: got %q, want %q", url, got, want)
		}
	}

	tests := []struct {
		host, dnsReason, want string
	}{
		{"tls.example.com", "server misbehaving", "connection failed"},
		{"timeout.example.com", "server misbehaving", "connection failed"},
		{"tls.example.com", "no such host", "dns lookup failed"},
		{"tls.example.com", "i/o timeout", "request timed out"},
		{"timeout.example.com", "dial udp 127.0.0.53:53: connect: connection refused", "connection refused"},
		{"timeout.example.com", "dial udp 127.0.0.53:53: connect: network is unreachable", "network unreachable"},
	}
	for _, tt := range tests {
		got := sendReason(t, failingDialClient(dnsError(tt.host, tt.dnsReason)), "http://"+tt.host+"/")
		if want := "outbound request failed: " + tt.want; got != want {
			t.Errorf("%s (%s): got %q, want %q", tt.host, tt.dnsReason, got, want)
		}
	}
}

// Certificate errors quote names, which must not choose the reason either.
func TestWrapperSendReasonForCertificateErrors(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()

	// A real handshake: the test certificate does not cover *.test names.
	client := srv.Client()
	transport := client.Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	client.Transport = transport

	const want = "outbound request failed: tls handshake failed"
	if got := sendReason(t, client, "https://timeout.test/"); got != want {
		t.Errorf("handshake: got %q, want %q", got, want)
	}

	cert := srv.Certificate()
	named := &x509.Certificate{DNSNames: []string{"timeout.example.com"}}
	for name, err := range map[string]error{
		"hostname":          x509.HostnameError{Certificate: named, Host: "other.example.com"},
		"unknown authority": x509.UnknownAuthorityError{Cert: cert},
		"invalid":           x509.CertificateInvalidError{Cert: cert, Reason: x509.CANotAuthorizedForThisName, Detail: "timeout.example.com"},
		"verification":      &tls.CertificateVerificationError{Err: errors.New("timeout.example.com rejected")},
	} {
		if got := sendReason(t, failingDialClient(err), "https://example.com/"); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

// URL words do not change how often a failed request is attempted: every error
// from (*http.Client).Do is a *url.Error, which is a net.Error.
func TestWrapperSendURLWordsDoNotChangeAttempts(t *testing.T) {
	for _, url := range []string{"http://example.com/", "http://timeout.example.com/connection/tls"} {
		attempts, _, err := sendCounted(context.Background(), roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("some failure")
		}), url, false)
		if err == nil || attempts != 3 {
			t.Errorf("%s: attempts = %d, want 3 (err=%v)", url, attempts, err)
		}
	}
}
