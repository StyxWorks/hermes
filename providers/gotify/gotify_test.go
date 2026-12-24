package gotify

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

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

const validURL = "https://gotify.example.com"

func TestClientSendBuildsMessageURL(t *testing.T) {
	for _, tt := range []struct{ baseURL, want string }{
		{"https://g.example", "https://g.example/message"},
		{"https://g.example/", "https://g.example/message"},
		{"https://g.example/message", "https://g.example/message"},
		{"https://g.example/message/", "https://g.example/message"},
		{"https://g.example/gotify/", "https://g.example/gotify/message"},
		{"https://g.example/gotify/message", "https://g.example/gotify/message"},
		{"https://g.example/a%2Fb", "https://g.example/a%2Fb/message"},
		{"https://g.example?a=1", "https://g.example/message?a=1"},
		{"https://g.example/message?", "https://g.example/message"},
		{" https://g.example:8443//\n", "https://g.example:8443/message"},
		{"https://g.example/message//", "https://g.example/message"},
		{"https://g.example/message/message", "https://g.example/message/message"},
		{"https://g.example/messages", "https://g.example/messages/message"},
		{"https://g.example/Message", "https://g.example/Message/message"},
		{"https://g.example/a%2Fmessage", "https://g.example/a%2Fmessage/message"},
		{"https://g.example/%6Dessage", "https://g.example/%6Dessage"},
		{"https://g.example/message?b=2&a=%20", "https://g.example/message?b=2&a=%20"},
		{"https://[fe80::1%25eth0]:8080/gotify", "https://[fe80::1%25eth0]:8080/gotify/message"},
	} {
		rt := &capturingRoundTripper{}
		client := New(Config{BaseURL: tt.baseURL}, newTestWrapper(rt))

		if err := client.Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Errorf("%q: unexpected error: %v", tt.baseURL, err)
			continue
		}
		if got := rt.lastRequest.URL.String(); got != tt.want {
			t.Errorf("%q: request URL = %q, want %q", tt.baseURL, got, tt.want)
		}
	}
}

// The round tripper cannot show a bare "?": parsing keeps it apart from the
// query, so assert on the resolved URL itself.
func TestMessageURLDropsBareQuestionMark(t *testing.T) {
	const want = "https://g.example/message"
	got, err := messageURL("https://g.example/message?")
	if err != nil || got != want {
		t.Fatalf("messageURL = %q, %v; want %q", got, err, want)
	}
}

func TestClientSendRejectsBadBaseURL(t *testing.T) {
	const (
		marker        = "zzsecret"
		notConfigured = "gotify base URL is not configured"
		invalid       = "gotify base URL is invalid"
		notAllowed    = "gotify base URL must not contain userinfo or a fragment"
	)
	for name, tt := range map[string]struct{ baseURL, want string }{
		"empty":           {"", notConfigured},
		"blank":           {" \t\n", notConfigured},
		"parse error":     {"https://g.example/" + marker + "%zz", invalid},
		"no scheme":       {marker + ".example/message", invalid},
		"scheme relative": {"//" + marker + ".example", invalid},
		"no host":         {"https:///" + marker, invalid},
		"opaque":          {marker + ":8080", invalid},
		"userinfo":        {"https://user:" + marker + "@g.example", notAllowed},
		"empty userinfo":  {"https://@g.example/" + marker, notAllowed},
		"fragment":        {"https://g.example/#" + marker, notAllowed},
		"empty fragment":  {"https://g.example/" + marker + "/message#", notAllowed},
	} {
		rt := &capturingRoundTripper{}
		// The template is broken too: the base URL is checked before rendering.
		client := New(Config{BaseURL: tt.baseURL, Template: "custom", CustomTemplate: `{{.Unclosed`}, newTestWrapper(rt))

		err := client.Send(context.Background(), notify.Message{Body: "x"})
		if err == nil || err.Error() != tt.want {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
		}
		if rt.lastRequest != nil {
			t.Errorf("%s: a request was sent", name)
		}
	}
}

func TestClientSendRejectsQueryToken(t *testing.T) {
	const marker = "zzsecret"
	rt := &capturingRoundTripper{}
	client := New(Config{BaseURL: validURL + "?token=" + marker}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "query authentication is not allowed") {
		t.Fatalf("expected query authentication error, got: %v", err)
	}
	if strings.Contains(err.Error(), marker) {
		t.Fatal("error quotes the token")
	}
	if rt.lastRequest != nil {
		t.Fatal("a request was sent")
	}
}

func TestClientSendSendsGotifyKeyHeader(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{BaseURL: validURL, Token: "secret-token"}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Title: "t", Body: "hello"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rt.lastRequest.Header.Get("X-Gotify-Key"); got != "secret-token" {
		t.Fatalf("expected X-Gotify-Key header, got %q", got)
	}
}

func TestClientSendOmitsGotifyKeyHeaderWhenTokenEmpty(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{BaseURL: validURL}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Body: "hello"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rt.lastRequest.Header.Get("X-Gotify-Key"); got != "" {
		t.Fatalf("expected no X-Gotify-Key header, got %q", got)
	}
}

func TestClientSendRejectsMissingMessageField(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{
		BaseURL:        validURL,
		Template:       "custom",
		CustomTemplate: `{"foo": "bar"}`,
	}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "requires 'message' field") {
		t.Fatalf("expected message-field requirement error, got: %v", err)
	}
}

func TestClientSendRejectsInvalidTemplate(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{
		BaseURL:        validURL,
		Template:       "custom",
		CustomTemplate: `{{.Unclosed`,
	}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Body: "x"}); err == nil {
		t.Fatal("expected template parse error")
	}
}

func TestClientSendRejectsNonJSONTemplateOutput(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{
		BaseURL:        validURL,
		Template:       "custom",
		CustomTemplate: `not json`,
	}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "invalid JSON payload") {
		t.Fatalf("expected invalid JSON payload error, got: %v", err)
	}
}

func TestClientSendPropagatesWrapperError(t *testing.T) {
	rt := &capturingRoundTripper{statusCode: http.StatusInternalServerError}
	client := New(Config{BaseURL: validURL}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "hello"})
	if err == nil || !strings.Contains(err.Error(), "failed to send webhook") {
		t.Fatalf("expected wrapped send error, got: %v", err)
	}
}
