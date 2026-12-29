package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

type capturingRoundTripper struct {
	lastRequest *http.Request
	lastBody    []byte
	statusCode  int
	respBody    string
}

func (c *capturingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	c.lastRequest = req
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		c.lastBody = b
	}
	status := c.statusCode
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(c.respBody)),
		Header:     make(http.Header),
	}, nil
}

func passthroughValidator(rawURL string, _ bool) (string, error) { return rawURL, nil }

func newTestWrapper(rt *capturingRoundTripper) *transport.Wrapper {
	return transport.NewWrapper(
		transport.WithURLValidator(passthroughValidator),
		transport.WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Transport: rt}
		}),
		transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
	)
}

const validURL = "https://example.com/my-webhook"

func TestClientSendRejectsEmptyURL(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "is not configured") {
		t.Fatalf("expected not-configured error, got: %v", err)
	}
}

func TestClientSendPassesThroughMinimalTemplate(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{URL: validURL}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Title: "t", Body: "hello", EventType: "test"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(rt.lastBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal dispatched payload: %v", err)
	}
	if payload["message"] != "hello" || payload["title"] != "t" || payload["event"] != "test" {
		t.Fatalf("unexpected payload: %#v", payload)
	}
}

func TestClientSendAllowsArbitraryCustomShapeWithNoFieldRequirements(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{
		URL:            validURL,
		Template:       "custom",
		CustomTemplate: `{"anything": "goes", "no": "required fields"}`,
	}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClientSendRejectsNonJSONOutput(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{
		URL:            validURL,
		Template:       "custom",
		CustomTemplate: `not json`,
	}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "invalid JSON payload") {
		t.Fatalf("expected invalid JSON payload error, got: %v", err)
	}
}

func TestClientSendRejectsInvalidTemplate(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{
		URL:            validURL,
		Template:       "custom",
		CustomTemplate: `{{.Unclosed`,
	}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Body: "x"}); err == nil {
		t.Fatal("expected template parse error")
	}
}

func TestClientSendPropagatesWrapperError(t *testing.T) {
	rt := &capturingRoundTripper{statusCode: http.StatusInternalServerError}
	client := New(Config{URL: validURL}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "hello"})
	if err == nil || !strings.Contains(err.Error(), "failed to send webhook") {
		t.Fatalf("expected wrapped send error, got: %v", err)
	}
}

func TestClientSendSetsDefaultUserAgent(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{URL: validURL}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Body: "hello"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rt.lastRequest.Header.Get("User-Agent"); got != "notify-transport/1.0" {
		t.Fatalf("expected the neutral, unbranded default User-Agent, got %q", got)
	}
}

func TestClientSendSendsConfiguredHeaders(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{
		URL: validURL,
		Headers: "\r\n  Authorization :  Bearer not-a-real-token \r\n\r\n" +
			"X-API-KEY: a:b:c\r\nUser-Agent: custom-agent/1\n",
	}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Body: "hello"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for name, want := range map[string]string{
		"Authorization": "Bearer not-a-real-token",
		"X-Api-Key":     "a:b:c",
		"User-Agent":    "custom-agent/1",
		"Content-Type":  "application/json",
	} {
		if got := rt.lastRequest.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// numberedHeaders returns n distinct header lines.
func numberedHeaders(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "X-Mk1-%d: v\n", i)
	}
	return b.String()
}

func TestUnusableSettingsFailFromBothConstructors(t *testing.T) {
	const noColon = ` must be "Name: value"`
	for name, tt := range map[string]struct {
		headers, method, key, want string
	}{
		"missing colon": {headers: "X-A: 1\n\nMk1", key: "headers", want: "webhook header line 3" + noColon},
		"duplicate": {headers: "X-Mk1: a\nx-mk1: b", key: "headers",
			want: "webhook header line 2: header name is repeated"},
		"forbidden": {headers: "Host: Mk1", key: "headers", want: "webhook header line 1: header is not allowed"},
		"bad name":  {headers: "Mk1 x: v", key: "headers", want: "webhook header line 1: header name is invalid"},
		"no name":   {headers: ": Mk1", key: "headers", want: "webhook header line 1: header name is invalid"},
		"no value":  {headers: "X-Mk1:  ", key: "headers", want: "webhook header line 1: header value is empty"},
		"bare CR": {headers: "X-A: Mk1\rX-B: 2", key: "headers",
			want: "webhook header line 1: header value holds a control character"},
		"too many": {headers: numberedHeaders(33), key: "headers", want: "webhook headers: too many headers"},
		"too large": {headers: "X-A: Mk1" + strings.Repeat("v", 8*1024), key: "headers",
			want: "webhook headers: headers are too large"},
		"lower-case method": {method: "put", key: "method", want: `webhook method must be "POST" or "PUT"`},
		"other method":      {method: "Mk1", key: "method", want: `webhook method must be "POST" or "PUT"`},
		"padded method":     {method: " PUT", key: "method", want: `webhook method must be "POST" or "PUT"`},
	} {
		t.Run(name, func(t *testing.T) {
			rt := &capturingRoundTripper{}
			w := newTestWrapper(rt)
			sender, newErr := notify.New("webhook", map[string]any{
				"transport": w, "url": validURL, "headers": tt.headers, "method": tt.method,
			})
			if sender != nil {
				t.Error("got a sender with the error")
			}
			sendErr := New(Config{URL: validURL, Headers: tt.headers, Method: tt.method}, w).
				Send(context.Background(), notify.Message{Body: "x"})
			for how, err := range map[string]error{"New": newErr, "Send": sendErr} {
				var settingErr *notify.SettingError
				if !errors.As(err, &settingErr) {
					t.Fatalf("%s: got %v, want a *notify.SettingError", how, err)
				}
				if settingErr.Provider != "webhook" || settingErr.Key != tt.key || err.Error() != tt.want {
					t.Errorf("%s: got key %q and %q, want key %q and %q",
						how, settingErr.Key, err, tt.key, tt.want)
				}
				if strings.Contains(err.Error(), "Mk1") {
					t.Errorf("%s: the error quotes input: %v", how, err)
				}
			}
			if rt.lastRequest != nil {
				t.Error("a request was sent")
			}
		})
	}
}

func TestClientSendUsesTheConfiguredMethodOnEveryAttempt(t *testing.T) {
	for configured, want := range map[string]string{"": "POST", "POST": "POST", "PUT": "PUT"} {
		var methods []string
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			methods = append(methods, r.Method)
			// Only the first request fails, so retries end on their own.
			status := http.StatusOK
			if len(methods) == 1 {
				status = http.StatusServiceUnavailable
			}
			return &http.Response{StatusCode: status, Body: http.NoBody, Header: make(http.Header)}, nil
		})
		w := transport.NewWrapper(
			transport.WithURLValidator(passthroughValidator),
			transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
			transport.WithRetryPolicy(transport.RetryPolicy{
				MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond,
			}),
		)
		client := New(Config{URL: validURL, Method: configured}, w)

		if err := client.Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Fatalf("%q: unexpected error: %v", configured, err)
		}
		if !slices.Equal(methods, []string{want, want}) {
			t.Errorf("%q: methods %v, want %s twice", configured, methods, want)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
