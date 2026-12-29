package transport

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestCustomHeadersAreSentOnEveryAttempt(t *testing.T) {
	attempts := 0
	server := newHitServer(t, func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})

	res, err := newRetryingWrapper().Send(context.Background(), Request{
		URL:           server.URL,
		Headers:       map[string]string{"X-Unknown": "dropped", "X-Request-ID": "req-1"},
		CustomHeaders: map[string]string{"x-api-key": " not-a-real-key\n", "Cookie": "a=1"},
		Body:          []byte(`{}`),
	})

	if err != nil || res.Attempts != 3 {
		t.Fatalf("result = %+v, err = %v, want 3 attempts", res, err)
	}
	hits := server.requests()
	if len(hits) != 3 {
		t.Fatalf("server received %d requests", len(hits))
	}
	for i, hit := range hits {
		for name, want := range map[string]string{
			"X-Api-Key":    "not-a-real-key",
			"Cookie":       "a=1",
			"X-Request-Id": "req-1",
			"Content-Type": "application/json",
			"X-Unknown":    "",
		} {
			if got := hit.header.Get(name); got != want {
				t.Errorf("attempt %d: %s = %q, want %q", i+1, name, got, want)
			}
		}
	}
}

func TestCustomHeadersOverride(t *testing.T) {
	server := newHitServer(t, nil)

	_, err := newTestWrapper().Send(context.Background(), Request{
		URL: server.URL,
		Headers: map[string]string{
			"Content-Type":  "application/json",
			"authorization": "Bearer from-headers",
		},
		CustomHeaders: map[string]string{
			"content-type":  "application/vnd.test+json",
			"Accept":        "text/plain",
			"user-agent":    "test-agent/1",
			"AUTHORIZATION": "Bearer from-custom",
		},
	})

	if err != nil {
		t.Fatal(err)
	}
	header := server.requests()[0].header
	for name, want := range map[string]string{
		"Content-Type":  "application/vnd.test+json",
		"Accept":        "text/plain",
		"User-Agent":    "test-agent/1",
		"Authorization": "Bearer from-custom",
	} {
		if got := header.Values(name); !slices.Equal(got, []string{want}) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestCustomHeadersRejectedBeforeAnything(t *testing.T) {
	tooMany := map[string]string{}
	for i := range 33 {
		tooMany[fmt.Sprintf("X-Key-%d", i)] = "v"
	}
	cases := map[string]struct {
		headers map[string]string
		want    string
	}{
		"forbidden":   {map[string]string{"Host": "other.test"}, "header is not allowed"},
		"bad name":    {map[string]string{"X Key": "v"}, "header name is invalid"},
		"empty value": {map[string]string{"X-Key": " "}, "header value is empty"},
		"injection":   {map[string]string{"X-Key": "a\r\nHost: b"}, "header value holds a control character"},
		"repeated":    {map[string]string{"X-Key": "a", "x-key": "b"}, "header name is repeated"},
		"too many":    {tooMany, "too many headers"},
		"too large":   {map[string]string{"X-Key": strings.Repeat("a", 8192)}, "headers are too large"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			validated, built := 0, 0
			w := newTestWrapper(
				WithURLValidator(func(rawURL string, _ bool) (string, error) {
					validated++
					return rawURL, nil
				}),
				WithClientFactory(func(bool, int) *http.Client {
					built++
					return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						return statusResponse(req, http.StatusOK, ""), nil
					})}
				}),
			)

			res, err := w.Send(context.Background(), Request{URL: hintURL, CustomHeaders: tc.headers})

			want := "invalid custom header: " + tc.want
			if res != nil || err == nil || err.Error() != want {
				t.Errorf("result = %+v, err = %v, want %q", res, err, want)
			}
			if validated != 0 || built != 0 {
				t.Errorf("validator calls = %d, client factory calls = %d, want 0 and 0", validated, built)
			}
		})
	}
}

// customRedirect sends custom headers to from, which redirects to to. It returns
// the headers of each request made and the error of Send.
func customRedirect(from, to string, status int, hook func(*http.Request, []*http.Request) error) ([]http.Header, error) {
	var seen []http.Header
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seen = append(seen, req.Header.Clone())
		// Only the first request is redirected.
		if len(seen) == 1 {
			return statusResponse(req, status, to), nil
		}
		return statusResponse(req, http.StatusOK, ""), nil
	})
	w := newTestWrapper(WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{Transport: rt, CheckRedirect: hook}
	}))
	_, err := w.Send(context.Background(), Request{
		URL: from,
		CustomHeaders: map[string]string{
			"X-Api-Key":     "not-a-real-key",
			"Authorization": "Bearer not-a-real-token",
			"Cookie":        "a=not-a-real-cookie",
		},
	})
	return seen, err
}

func TestCustomHeadersStayWithTheirOrigin(t *testing.T) {
	cases := map[string]struct {
		from, to string
		follow   bool
	}{
		"same origin":   {"https://example.com/a", "/b", true},
		"upgrade":       {"http://example.com/a", "https://example.com/a", true},
		"other host":    {"https://example.com/a", "https://other.test/a", false},
		"subdomain":     {"https://example.com/a", "https://api.example.com/a", false},
		"other port":    {"https://example.com/a", "https://example.com:8443/a", false},
		"https to http": {"https://example.com/a", "http://example.com/a", false},
	}
	hooks := map[string]func(*http.Request, []*http.Request) error{
		"no hook":     nil,
		"lenient one": func(*http.Request, []*http.Request) error { return nil },
	}
	for name, tc := range cases {
		for hookName, hook := range hooks {
			for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
				t.Run(fmt.Sprintf("%s %s %d", name, hookName, status), func(t *testing.T) {
					seen, err := customRedirect(tc.from, tc.to, status, hook)

					if !tc.follow {
						assertCrossOriginRefused(t, err, status)
						if len(seen) != 1 {
							t.Errorf("requests = %d, want 1", len(seen))
						}
						return
					}
					if err != nil || len(seen) != 2 {
						t.Fatalf("requests = %d, err = %v, want 2 and success", len(seen), err)
					}
					for name, want := range map[string]string{
						"X-Api-Key":     "not-a-real-key",
						"Authorization": "Bearer not-a-real-token",
						"Cookie":        "a=not-a-real-cookie",
					} {
						if got := seen[1].Get(name); got != want {
							t.Errorf("%s = %q, want %q", name, got, want)
						}
					}
				})
			}
		}
	}
}

func customRequest(headers map[string]string) Request {
	return Request{URL: "https://api.example.test/h", CustomHeaders: headers}
}

func TestCustomHeaderValuesWithholdTheExcerpt(t *testing.T) {
	key := customRequest(map[string]string{"X-Api-Key": "FAKE-Key-Value-123"})
	wantDropped(t, "whole value", key, "bad fake-key-value-123")
	wantDropped(t, "percent-encoded echo", key, "bad FAKE%2DKey%2DValue%2D123")
	wantDropped(t, "run of 8", key, "bad key starting FAKE-Key")
	wantShown(t, "unrelated message", key, "chat not found")

	short := customRequest(map[string]string{"X-Api-Key": "ab1"})
	wantDropped(t, "short value alone", short, "unknown key ab1")

	encoded := customRequest(map[string]string{"X-Api-Key": "ab%2Bcd"})
	wantDropped(t, "value echoed decoded", encoded, "unknown key ab+cd")

	for name, value := range map[string]string{
		"Bearer":               "Bearer s3c",
		"extra spaces":         "Bearer    s3c",
		"tab":                  "Bearer\ts3c",
		"encoded credential":   "Bearer s%33c",
		"credential of a word": "s3c",
	} {
		req := customRequest(map[string]string{"authorization": value})
		wantDropped(t, name, req, "unknown token s3c")
	}

	basic := customRequest(map[string]string{
		"Authorization": "bAsIc  " + base64.StdEncoding.EncodeToString([]byte("someone:pw:1")),
	})
	wantDropped(t, "short Basic password", basic, "wrong password pw:1")
	wantShown(t, "Basic unrelated", basic, "chat not found")

	long := customRequest(map[string]string{
		"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("u:FAKE-password-value")),
	})
	wantDropped(t, "run of a Basic password", long, "bad FAKE-pas")

	// A tab after the scheme, and no password: the user name is the credential.
	tabbed := customRequest(map[string]string{
		"Authorization": "Basic\t" + base64.StdEncoding.EncodeToString([]byte("k3y:")),
	})
	wantDropped(t, "tab, user name", tabbed, "unknown k3y")
	wantDropped(t, "tab, decoded", tabbed, "unknown k3y: here")

	unpadded := customRequest(map[string]string{
		"Authorization": "Basic " + base64.RawStdEncoding.EncodeToString([]byte("u9:pw12")),
	})
	wantDropped(t, "unpadded, password", unpadded, "wrong password pw12")
	wantDropped(t, "unpadded, user name", unpadded, "unknown user u9")
	wantDropped(t, "unpadded, decoded", unpadded, "bad u9:pw12")
	wantShown(t, "unpadded, unrelated", unpadded, "chat not found")

	notBase64 := customRequest(map[string]string{"Authorization": "Basic !!!not-base64"})
	wantShown(t, "not base64", notBase64, "chat not found")

	scheme := customRequest(map[string]string{"X-Auth": "Token t0k"})
	wantDropped(t, "credential of another header", scheme, "unknown t0k")

	cookie := customRequest(map[string]string{"Cookie": `a=ab1; b = zz9 ;c=q%3Dr; nameless; d=FAKE-cookie-value`})
	for name, hint := range map[string]string{
		"first cookie":   "unknown ab1",
		"spaced cookie":  "unknown zz9",
		"decoded cookie": "unknown q=r",
		"nameless":       "unknown nameless",
		"run of cookie":  "bad FAKE-coo",
	} {
		wantDropped(t, name, cookie, hint)
	}

	quoted := customRequest(map[string]string{"Cookie": `a="ab1"; b= "q%3Dr" ; c="`})
	for name, hint := range map[string]string{
		"as written":       `unknown "ab1"`,
		"without quotes":   "unknown xx ab1",
		"decoded unquoted": "unknown q=r",
	} {
		wantDropped(t, name, quoted, hint)
	}
	wantShown(t, "quoted unrelated", quoted, "chat not found")
}

func TestCustomHeaderExemptValuesAreShown(t *testing.T) {
	req := customRequest(map[string]string{
		"Content-Type": "application/json",
		"accept":       "text/plain",
		"User-Agent":   "test-agent with-a-long-version",
	})
	wantShown(t, "content type", req, "expected application/json")
	wantShown(t, "accept", req, "cannot produce text/plain")
	wantShown(t, "user agent", req, "blocked test-agent with-a-long-version")
}

// Secrets has spare capacity, so an append to it would show.
func TestCustomHeadersLeaveTheCallerValuesAlone(t *testing.T) {
	secrets := make([]string, 1, 8)
	secrets[0] = "first-secret"
	headers := map[string]string{"authorization": " Bearer not-a-real-token\n"}
	before := maps.Clone(headers)
	req := customRequest(headers)
	req.Secrets = secrets

	wantDropped(t, "custom", req, "bad not-a-real-token")
	wantDropped(t, "caller's", req, "bad first-secret")

	if want := []string{"first-secret", "", "", "", "", "", "", ""}; !slices.Equal(secrets[:cap(secrets)], want) {
		t.Errorf("Secrets = %q", secrets[:cap(secrets)])
	}
	if !maps.Equal(headers, before) {
		t.Errorf("CustomHeaders = %q", headers)
	}
}
