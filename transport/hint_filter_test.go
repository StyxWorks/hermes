package transport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strings"
	"testing"
	"testing/iotest"
)

const (
	hintToken = "0000:FAKE-NotARealBotToken"
	hintURL   = "https://api.example.test/bot" + hintToken + "/sendMessage"
)

// sendForHint dispatches req to a server that answers 404 with responseBody and
// returns the error text.
func sendForHint(t *testing.T, req Request, responseBody string, opts ...Option) string {
	t.Helper()
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		resp := statusResponse(r, http.StatusNotFound, "")
		resp.Body = io.NopCloser(strings.NewReader(responseBody))
		return resp, nil
	})
	opts = append([]Option{WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{Transport: rt}
	})}, opts...)
	_, err := newTestWrapper(opts...).Send(context.Background(), req)
	if err == nil {
		t.Fatal("expected an error")
	}
	return err.Error()
}

// hintBody is a JSON error body carrying value in field.
func hintBody(t *testing.T, field, value string) string {
	t.Helper()
	body, err := json.Marshal(map[string]string{field: value})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

const statusOnly = "provider returned status 404"

func wantDropped(t *testing.T, name string, req Request, hint string) {
	t.Helper()
	if got := sendForHint(t, req, hintBody(t, "message", hint)); got != statusOnly {
		t.Errorf("%s: hint %q: got %q, want %q", name, hint, got, statusOnly)
	}
}

func wantShown(t *testing.T, name string, req Request, hint string) {
	t.Helper()
	want := statusOnly + ": " + hint
	if got := sendForHint(t, req, hintBody(t, "message", hint)); got != want {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
}

func TestHintDroppedForPathEchoInEveryField(t *testing.T) {
	for _, field := range []string{"description", "message", "error", "error_description"} {
		body := hintBody(t, field, "Not Found: /bot"+hintToken+"/sendMessage")
		if got := sendForHint(t, Request{URL: hintURL}, body); got != statusOnly {
			t.Errorf("%s: got %q, want %q", field, got, statusOnly)
		}
	}
}

func TestHintDroppedForURLEchoes(t *testing.T) {
	req := Request{URL: hintURL}
	wantDropped(t, "partial token", req, "bad token ARealBot")
	wantDropped(t, "upper-cased", req, "NO ROUTE FOR "+strings.ToUpper(hintToken))
	wantDropped(t, "lower-cased", req, "no route for "+strings.ToLower(hintToken))
	wantDropped(t, "other segment", req, "unknown method sendMessage")

	short := Request{URL: "https://api.example.test/hook/jkmnozjz"}
	const encoded = "%6a%6B%6d%6E%6f%7A%6A%7a" // jkmnozjz, hex digits in both cases
	wantDropped(t, "percent-encoded", short, "no route "+encoded)
	wantDropped(t, "percent-encoded beside a bad escape", short, "100% %zz "+encoded+" %4")

	spaced := Request{URL: "https://api.example.test/hook/open%20se%20same"}
	wantDropped(t, "unescaped segment", spaced, "no route open se same")

	// Only the escaped form of this segment is eight characters long.
	escaped := Request{URL: "https://api.example.test/hook/%C3%A9%C3%A9%C3%A9"}
	wantDropped(t, "escaped segment", escaped, "no route %C3%A9%C3%A9%C3%A9")
}

func TestHintDroppedForQueryAndUserinfo(t *testing.T) {
	req := Request{URL: "https://api.example.test/h?sig=abc%2Fdef%2Fghi&plain=qrstuvwxyz"}
	wantDropped(t, "decoded query value", req, "bad signature abc/def/ghi")
	wantDropped(t, "escaped query value", req, "bad signature abc%2Fdef%2Fghi")
	wantDropped(t, "second query value", req, "bad qrstuvwxyz")
	wantDropped(t, "pair without a value",
		Request{URL: "https://api.example.test/h?a=1&zyxwvutsrq"}, "bad zyxwvutsrq")

	// A validator may remove userinfo; the caller's URL still names it.
	strip := WithURLValidator(func(raw string, _ bool) (string, error) {
		u, err := neturl.Parse(raw)
		if err != nil {
			return "", err
		}
		u.User = nil
		return u.String(), nil
	})
	withUser := Request{URL: "https://user%40name01:pass%40word99@api.example.test/h"}
	for _, secret := range []string{"user@name01", "pass@word99", "pass%40word99"} {
		got := sendForHint(t, withUser, hintBody(t, "message", "denied "+secret), strip)
		if got != statusOnly {
			t.Errorf("userinfo %q: got %q", secret, got)
		}
	}
}

func TestHintDroppedForSentURL(t *testing.T) {
	rewrite := WithURLValidator(func(string, bool) (string, error) {
		return "https://proxy.example.test/relay/rewrittenSecret", nil
	})
	got := sendForHint(t, Request{URL: "https://api.example.test/h"},
		hintBody(t, "message", "no route /relay/rewrittenSecret"), rewrite)
	if got != statusOnly {
		t.Errorf("got %q", got)
	}
}

func TestHintChecksTheTruncatedText(t *testing.T) {
	req := Request{URL: hintURL}
	// Eight characters of the token survive the cut at 100.
	wantDropped(t, "eight shown", req, strings.Repeat("x", 92)+hintToken)

	// Seven survive, so the text as shown is safe.
	got := sendForHint(t, req, hintBody(t, "message", strings.Repeat("x", 93)+hintToken))
	want := statusOnly + ": " + strings.Repeat("x", 93) + hintToken[:7] + "..."
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHintDroppedForHeaderEchoes(t *testing.T) {
	basic := base64.StdEncoding.EncodeToString([]byte("alice:pa:ss-w0rd-9"))
	keyAsUser := base64.StdEncoding.EncodeToString([]byte("FAKE-KEY-AS-USER:"))
	for name, tt := range map[string]struct {
		header, value, echo string
	}{
		"bearer credential":  {"Authorization", "Bearer tk_0123456789", "bad tk_0123456789"},
		"whole value":        {"Authorization", "Bearer abc", "bad Bearer abc"},
		"no scheme":          {"Authorization", "rawtoken12345678", "bad rawtoken12345678"},
		"basic credential":   {"Authorization", "Basic " + basic, "bad " + basic},
		"basic password":     {"Authorization", "Basic " + basic, "bad password pa:ss-w0rd-9"},
		"basic any case":     {"authorization", "basic " + basic, "bad password PA:SS-W0RD-9"},
		"basic user name":    {"Authorization", "Basic " + keyAsUser, "bad key FAKE-KEY-AS-USER"},
		"gotify key":         {"X-Gotify-Key", "AbCdEfGh.12345", "unknown AbCdEfGh.12345"},
		"gotify header case": {"x-gotify-key", "AbCdEfGh.12345", "unknown AbCdEfGh.12345"},
	} {
		req := Request{URL: "https://api.example.test/h", Headers: map[string]string{tt.header: tt.value}}
		wantDropped(t, name, req, tt.echo)
	}
}

func TestHintDroppedForBodyEchoes(t *testing.T) {
	req := Request{
		URL: "https://api.example.test/h",
		Body: []byte(`{"token":"FAKE-APP-TOKEN-NOT-REAL","priority":1,
			"urls":["discord://123/abcdefghijk"],"nested":{"deep":[{"user":"FAKE-USER-KEY"}]},
			"short":"abc1234"}`),
	}
	wantDropped(t, "top-level value", req, "token FAKE-APP-TOKEN-NOT-REAL is invalid")
	wantDropped(t, "value in array", req, "bad url discord://123/abcdefghijk")
	wantDropped(t, "nested value", req, "user FAKE-USER-KEY unknown")
	wantShown(t, "seven-character value", req, "no such abc1234")

	wantDropped(t, "bare string body",
		Request{URL: req.URL, Body: []byte(`"bare-string-secret"`)}, "bad bare-string-secret")
	wantShown(t, "non-JSON body",
		Request{URL: req.URL, Body: []byte("\x00binary-payload-bytes")}, "bad binary-payload-bytes")
}

func TestHintBodyStringsAreComparedByWord(t *testing.T) {
	req := Request{
		URL:  "https://api.example.test/h",
		Body: []byte(`{"text":"the disk request failed","note":"use token\tabcdefgh12345678\nto continue"}`),
	}
	wantShown(t, "prose overlap", req, "Bad Request: chat not found")
	wantDropped(t, "token within a longer string", req, "bad abcdefgh12345678")
}

func TestHintBodyWithOutOfRangeNumber(t *testing.T) {
	req := Request{
		URL:  "https://api.example.test/h",
		Body: []byte(`{"a":1e400,"token":"abcdefgh12345678","z":-1e400}`),
	}
	wantDropped(t, "string beside the number", req, "bad abcdefgh12345678")
}

func TestHintDroppedAfterRedirect(t *testing.T) {
	const start = "/h"
	for _, value := range []string{"finalPathValue", "finalQueryValue"} {
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			// Only the first path redirects, so the chain ends by itself.
			if r.URL.Path == start {
				return statusResponse(r, http.StatusTemporaryRedirect,
					"/moved/finalPathValue?s=finalQueryValue"), nil
			}
			resp := statusResponse(r, http.StatusNotFound, "")
			resp.Body = io.NopCloser(strings.NewReader(`{"message":"no route ` + value + `"}`))
			return resp, nil
		})
		w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }))
		_, err := w.Send(context.Background(), Request{URL: "https://api.example.test" + start})
		if err == nil || err.Error() != statusOnly {
			t.Errorf("%s: got %v, want %q", value, err, statusOnly)
		}
	}
}

func TestHintKeptForSevenCharacters(t *testing.T) {
	req := Request{URL: hintURL, Body: []byte(`{"text":"абвгдежзик"}`)}
	wantShown(t, "seven of the token", req, "bad "+hintToken[10:17]+" here")
	// Seven characters are more than eight bytes.
	wantShown(t, "seven non-ASCII characters", req, "bad абвгдеж here")
}

func TestOrdinaryHintsKept(t *testing.T) {
	telegram := Request{
		URL:     hintURL,
		Headers: map[string]string{"Content-Type": "application/json", "User-Agent": "notify-transport/1.0"},
		Body:    []byte(`{"chat_id":"-1001234567890","text":"disk usage is high","title":"Alert"}`),
	}
	wantShown(t, "telegram", telegram, "Bad Request: chat not found")

	slack := Request{
		URL:  "https://hooks.slack.com/services/T-FAKE-TEST/B-FAKE-TEST/FAKE-NOT-A-REAL-SECRET",
		Body: []byte(`{"text":"disk usage is high"}`),
	}
	wantShown(t, "slack payload", slack, "invalid_payload")
	wantShown(t, "slack service", slack, "no_service")
}

// closeErrorBody reads normally and fails to close with err.
type closeErrorBody struct {
	io.Reader
	err error
}

func (b closeErrorBody) Close() error { return b.err }

func TestResponseBodyErrorsUseFixedReason(t *testing.T) {
	// Neither the underlying error nor its text is passed on.
	underlying := errors.New("underlying detail /bot" + hintToken)
	timeout := fmt.Errorf("%w: %w", underlying, context.DeadlineExceeded)
	cancelled := fmt.Errorf("%w: %w", underlying, context.Canceled)
	for name, tt := range map[string]struct {
		body     io.ReadCloser
		want     string
		sentinel error
	}{
		"read":            {io.NopCloser(iotest.ErrReader(underlying)), "read response body: connection failed", nil},
		"close":           {closeErrorBody{strings.NewReader("{}"), underlying}, "close response body: connection failed", nil},
		"read timeout":    {io.NopCloser(iotest.ErrReader(timeout)), "read response body: request timed out", context.DeadlineExceeded},
		"close cancelled": {closeErrorBody{strings.NewReader("{}"), cancelled}, "close response body: connection failed", context.Canceled},
	} {
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			resp := statusResponse(r, http.StatusNotFound, "")
			resp.Body = tt.body
			return resp, nil
		})
		w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }))
		_, err := w.Send(context.Background(), Request{URL: hintURL})
		if err == nil || err.Error() != tt.want {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
			continue
		}
		if errors.Is(err, underlying) {
			t.Errorf("%s: the underlying error must not be wrapped", name)
		}
		if tt.sentinel != nil && !errors.Is(err, tt.sentinel) {
			t.Errorf("%s: got %v, want a match for %v", name, err, tt.sentinel)
		}
		if tt.sentinel == nil && errors.Unwrap(err) != nil {
			t.Errorf("%s: unexpected wrapped error %v", name, errors.Unwrap(err))
		}
	}
}
