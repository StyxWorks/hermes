package transport_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/styxworks/hermes/transport"
)

// Configure a Wrapper with your own HTTP client and retry policy, then POST a
// payload through it. Providers do the Send call for you.
func ExampleNewWrapper() {
	// This client only sets a timeout and a redirect limit. In production,
	// add your own dial-time address checks here: see ClientFactory.
	clients := func(_ bool, maxRedirects int) *http.Client {
		return &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(_ *http.Request, via []*http.Request) error {
				if len(via) > maxRedirects {
					return http.ErrUseLastResponse
				}
				return nil
			},
		}
	}

	w := transport.NewWrapper(
		transport.WithClientFactory(clients),
		transport.WithMaxRedirects(2),
		transport.WithRetryPolicy(transport.RetryPolicy{
			MaxAttempts: 4,
			BaseDelay:   500 * time.Millisecond,
			MaxDelay:    5 * time.Second,
		}),
	)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	result, err := w.Send(ctx, transport.Request{
		URL:     "https://hooks.example.com/notify",
		Headers: map[string]string{"Content-Type": "application/json"},
		Body:    []byte(`{"message":"hello"}`),
	})
	if err != nil {
		log.Printf("send: %v", err)
		return
	}
	log.Printf("status %d after %d attempt(s)", result.StatusCode, result.Attempts)
}

// Restrict destinations to an allowlist, keeping the built-in SSRF checks for
// the hosts that pass.
func ExampleWithURLValidator() {
	allowlist := func(rawURL string, allowHTTP bool) (string, error) {
		u, err := url.Parse(rawURL)
		if err != nil || u.Hostname() != "hooks.example.com" {
			return "", errors.New("destination host is not allowed")
		}
		return transport.DefaultURLValidator(rawURL, allowHTTP)
	}

	w := transport.NewWrapper(transport.WithURLValidator(allowlist))

	// Rejected before any request is made.
	_, err := w.Send(context.Background(), transport.Request{URL: "https://other.example.net/hook"})
	fmt.Println(err)
	// Output: destination URL validation failed
}

// The default validator refuses plain HTTP and private or reserved addresses.
func ExampleDefaultURLValidator() {
	for _, rawURL := range []string{
		"http://example.com/hook",
		"https://127.0.0.1/hook",
		"https://169.254.169.254/latest/meta-data/",
	} {
		_, err := transport.DefaultURLValidator(rawURL, false)
		fmt.Println(err)
	}
	// Output:
	// plain HTTP destinations are not allowed
	// destination IP "127.0.0.1" is not allowed
	// destination IP "169.254.169.254" is not allowed
}
