package ntfy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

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

const validURL = "https://ntfy.sh/my-topic"

func TestClientSendRejectsEmptyURL(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "is not configured") {
		t.Fatalf("expected not-configured error, got: %v", err)
	}
}

func TestClientSendSendsBearerAuthHeader(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{URL: validURL, Token: "secret-token"}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Body: "hello"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rt.lastRequest.Header.Get("Authorization"); got != "Bearer secret-token" {
		t.Fatalf("expected Bearer auth header, got %q", got)
	}
}

func TestClientSendOmitsAuthHeaderWhenTokenEmpty(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{URL: validURL}, newTestWrapper(rt))

	if err := client.Send(context.Background(), notify.Message{Body: "hello"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rt.lastRequest.Header.Get("Authorization"); got != "" {
		t.Fatalf("expected no Authorization header, got %q", got)
	}
}

func TestClientSendRejectsMissingMessageField(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(Config{
		URL:            validURL,
		Template:       "custom",
		CustomTemplate: `{"foo": "bar"}`,
	}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "must include a 'message' field") {
		t.Fatalf("expected message-field requirement error, got: %v", err)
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

func TestClientSendRejectsNonJSONTemplateOutput(t *testing.T) {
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

func TestClientSendPropagatesWrapperError(t *testing.T) {
	rt := &capturingRoundTripper{statusCode: http.StatusInternalServerError}
	client := New(Config{URL: validURL}, newTestWrapper(rt))

	err := client.Send(context.Background(), notify.Message{Body: "hello"})
	if err == nil || !strings.Contains(err.Error(), "failed to send webhook") {
		t.Fatalf("expected wrapped send error, got: %v", err)
	}
}

// errorRoundTripper fails every request before a response is received.
type errorRoundTripper struct{ err error }

func (e errorRoundTripper) RoundTrip(*http.Request) (*http.Response, error) { return nil, e.err }

const templatedTopic = `{"message": {{toJSON .Message}}, "topic": "t1"}`

func customConfig(rawURL, tmpl string) Config {
	return Config{URL: rawURL, Template: "custom", CustomTemplate: tmpl}
}

// send dispatches msg with cfg against a fresh capturing round tripper.
func send(cfg Config, msg notify.Message) (*capturingRoundTripper, error) {
	rt := &capturingRoundTripper{}
	return rt, New(cfg, newTestWrapper(rt)).Send(context.Background(), msg)
}

func mustSend(t *testing.T, cfg Config, msg notify.Message) *capturingRoundTripper {
	t.Helper()
	rt, err := send(cfg, msg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rt.lastRequest == nil {
		t.Fatal("no request was made")
	}
	return rt
}

// mustReject sends and requires a local error containing want, with no request.
func mustReject(t *testing.T, cfg Config, msg notify.Message, want string) error {
	t.Helper()
	rt, err := send(cfg, msg)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected error containing %q, got: %v", want, err)
	}
	if rt.lastRequest != nil {
		t.Fatalf("expected no request, got %s", rt.lastRequest.URL)
	}
	return err
}

func assertURL(t *testing.T, rt *capturingRoundTripper, want string) {
	t.Helper()
	if rt.lastRequest.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", rt.lastRequest.Method)
	}
	if got := rt.lastRequest.URL.String(); got != want {
		t.Errorf("request URL = %q, want %q", got, want)
	}
}

func jsonBody(t *testing.T, rt *capturingRoundTripper) map[string]any {
	t.Helper()
	if got := rt.lastRequest.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	var body map[string]any
	if err := json.Unmarshal(rt.lastBody, &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	return body
}

func assertBody(t *testing.T, rt *capturingRoundTripper, want map[string]any) {
	t.Helper()
	if got := jsonBody(t, rt); !reflect.DeepEqual(got, want) {
		t.Errorf("body = %#v, want %#v", got, want)
	}
}

// assertPlain checks a plain-text publish and returns its query parameters.
func assertPlain(t *testing.T, rt *capturingRoundTripper, wantPrefix, wantBody string) url.Values {
	t.Helper()
	if got := rt.lastRequest.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q, want plain text", got)
	}
	u := *rt.lastRequest.URL
	u.RawQuery = ""
	if got := u.String(); got != wantPrefix {
		t.Errorf("request URL = %q, want %q", got, wantPrefix)
	}
	if string(rt.lastBody) != wantBody {
		t.Errorf("body has %d bytes, want the %d-byte message", len(rt.lastBody), len(wantBody))
	}
	return rt.lastRequest.URL.Query()
}

// literalTemplate returns a custom template that renders fields as given.
func literalTemplate(t *testing.T, fields map[string]any) string {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal template: %v", err)
	}
	return string(b)
}

func TestClientSendPublishesJSONToServerRoot(t *testing.T) {
	rt := mustSend(t, Config{URL: validURL}, notify.Message{Title: "Alert", Body: "hello", EventType: "down"})

	assertURL(t, rt, "https://ntfy.sh/")
	assertBody(t, rt, map[string]any{"topic": "my-topic", "title": "Alert", "message": "hello"})
}

func TestClientSendKeepsSubPath(t *testing.T) {
	rt := mustSend(t, Config{URL: "https://h.example/push/ntfy/my-topic"}, notify.Message{Body: "hello"})

	assertURL(t, rt, "https://h.example/push/ntfy/")
	if got := jsonBody(t, rt)["topic"]; got != "my-topic" {
		t.Errorf("topic = %v, want my-topic", got)
	}
}

func TestClientSendURLTopicReplacesTemplatedTopic(t *testing.T) {
	for name, field := range map[string]string{
		"lower":   `"topic": "other"`,
		"title":   `"Topic": "other"`,
		"upper":   `"TOPIC": "other"`,
		"numeric": `"topic": 7`,
	} {
		t.Run(name, func(t *testing.T) {
			rt := mustSend(t, customConfig(validURL, `{"message": "m", `+field+`}`), notify.Message{})
			assertURL(t, rt, "https://ntfy.sh/")
			assertBody(t, rt, map[string]any{"topic": "my-topic", "message": "m"})
		})
	}
}

// urlsWithoutTopic maps configured URLs that name no topic to the request URL.
var urlsWithoutTopic = map[string]string{
	"https://ntfy.sh":           "https://ntfy.sh/",
	"https://ntfy.sh/":          "https://ntfy.sh/",
	"https://h.example/push/":   "https://h.example/push/",
	"https://ntfy.sh/my-topic/": "https://ntfy.sh/my-topic/",
}

func TestClientSendRejectsURLWithoutTopic(t *testing.T) {
	for rawURL := range urlsWithoutTopic {
		t.Run(rawURL, func(t *testing.T) {
			mustReject(t, Config{URL: rawURL}, notify.Message{Body: "x"}, "has no topic")
		})
	}
}

func TestClientSendUsesTemplatedTopicWhenURLHasNone(t *testing.T) {
	for rawURL, want := range urlsWithoutTopic {
		t.Run(rawURL, func(t *testing.T) {
			rt := mustSend(t, customConfig(rawURL, templatedTopic), notify.Message{Body: "m"})
			assertURL(t, rt, want)
			assertBody(t, rt, map[string]any{"topic": "t1", "message": "m"})
		})
	}
}

func TestClientSendRejectsBadTemplatedTopic(t *testing.T) {
	cfg := customConfig("https://ntfy.sh/", `{"message": "m", "topic": "a.b"}`)
	mustReject(t, cfg, notify.Message{}, "topic is invalid")

	cfg = customConfig("https://ntfy.sh/", `{"message": "m", "topic": 7}`)
	mustReject(t, cfg, notify.Message{}, "has no topic")
}

func TestClientSendValidatesURLTopic(t *testing.T) {
	for _, topic := range []string{"a.b", "a,b", "a%2Db", strings.Repeat("a", 65)} {
		t.Run(topic, func(t *testing.T) {
			mustReject(t, Config{URL: "https://ntfy.sh/" + topic}, notify.Message{Body: "x"}, "topic is invalid")
		})
	}

	longest := strings.Repeat("a", 64)
	rt := mustSend(t, Config{URL: "https://ntfy.sh/" + longest}, notify.Message{Body: "x"})
	if got := jsonBody(t, rt)["topic"]; got != longest {
		t.Errorf("topic = %v, want the 64-character topic", got)
	}
}

func TestClientSendRejectsInvalidURLWithoutQuotingIt(t *testing.T) {
	for _, rawURL := range []string{
		"ntfy.sh/secrettopic",
		"secrettopic",
		"https:secrettopic",
		"https://ntfy.sh/%zzsecrettopic",
	} {
		t.Run(rawURL, func(t *testing.T) {
			err := mustReject(t, Config{URL: rawURL}, notify.Message{Body: "x"}, "URL is invalid")
			if strings.Contains(err.Error(), "secrettopic") {
				t.Errorf("error quotes the URL: %v", err)
			}
		})
	}
}

func TestClientSendKeepsQueryOnRootURL(t *testing.T) {
	rt := mustSend(t, Config{URL: validURL + "?priority=5"}, notify.Message{Body: "x"})
	assertURL(t, rt, "https://ntfy.sh/?priority=5")
}

func TestClientSendLeavesURLRejectionsToWrapper(t *testing.T) {
	for _, rawURL := range []string{
		validURL + "?auth=x",
		"https://user:pass@ntfy.sh/my-topic",
		validURL + "#frag",
	} {
		t.Run(rawURL, func(t *testing.T) {
			mustReject(t, Config{URL: rawURL}, notify.Message{Body: "x"}, "failed to send webhook")
		})
	}
}

func TestClientSendDetailedDropsUnpublishedFields(t *testing.T) {
	msg := notify.Message{Title: "T", Body: "m", EventType: "down", Data: map[string]any{"host": "h1"}}
	rt := mustSend(t, Config{URL: validURL, Template: "detailed"}, msg)
	assertBody(t, rt, map[string]any{"topic": "my-topic", "title": "T", "message": "m"})
}

func allFields() map[string]any {
	return map[string]any{
		"title":    "T",
		"message":  "m",
		"priority": 4,
		"tags":     []string{"a", "b"},
		"click":    "https://example.com/x",
		"icon":     "https://example.com/i.png",
		"markdown": true,
	}
}

// allFieldsSent is allFields as decoded from the published body.
func allFieldsSent() map[string]any {
	return map[string]any{
		"topic":    "my-topic",
		"title":    "T",
		"message":  "m",
		"priority": float64(4),
		"tags":     []any{"a", "b"},
		"click":    "https://example.com/x",
		"icon":     "https://example.com/i.png",
		"markdown": true,
	}
}

func TestClientSendForwardsAllowedFields(t *testing.T) {
	rt := mustSend(t, customConfig(validURL, literalTemplate(t, allFields())), notify.Message{})
	assertBody(t, rt, allFieldsSent())
}

func TestClientSendDropsOverlongLinks(t *testing.T) {
	const prefix = "https://h/"
	link := func(n int) string { return prefix + strings.Repeat("a", n-len(prefix)) }

	for _, field := range []string{"click", "icon"} {
		for name, tc := range map[string]struct {
			size int
			kept bool
		}{
			"at limit":   {4096, true},
			"over limit": {4097, false},
		} {
			t.Run(field+" "+name, func(t *testing.T) {
				fields := allFields()
				fields[field] = link(tc.size)
				rt := mustSend(t, customConfig(validURL, literalTemplate(t, fields)), notify.Message{})

				want := allFieldsSent()
				if tc.kept {
					want[field] = link(tc.size)
				} else {
					delete(want, field)
				}
				assertBody(t, rt, want)
			})
		}
	}
}

// configuredQueries maps a configured query to the query that is sent. The
// message, template and filename parameters ntfy reads act on the request body,
// so they are always removed. With templating on, so is every parameter whose
// value holds a placeholder.
var configuredQueries = map[string]string{
	"message=cfg":                   "",
	"message":                       "",
	"m=cfg&delay=1h":                "delay=1h",
	"delay=1h&x-message=cfg":        "delay=1h",
	"%6D=cfg&mess%61ge=cfg&x=1":     "x=1",
	"x%2Dmessage=cfg":               "",
	"b=2&message=x&a=%2F+%20&m=y&c": "b=2&a=%2F+%20&c",
	"message=a&&delay=1h&":          "delay=1h",
	"template=yes&title={{.title}}&message={{.message}}": "",
	"x-template=1&delay=1h":                              "delay=1h",
	"tpl=github":                                         "",
	"template=no&%74pl=yes":                              "",
	"template":                                           "",
	"filename=f.txt":                                     "",
	"x-filename=a&file=b&f=c&delay=1h&fil%65=d":          "delay=1h",
	// Templating on: placeholders can no longer be filled in.
	"template=yes&priority={{if%20.title}}5{{end}}&delay=1h": "delay=1h",
	"priority=%7B%7B.p%7D%7D&delay=1h&tpl=1":                 "delay=1h",
	"x-template=github&title=a+{{.x}}&tags=w&icon={{.i}}":    "tags=w",
	"template=yes&title=%7Bx%7D&tags=%7B%20%7B":              "title=%7Bx%7D&tags=%7B%20%7B",
	// Templating off: braces stay as written.
	"title={{.title}}&priority={{.p}}": "title={{.title}}&priority={{.p}}",
	"template=&title={{.title}}":       "title={{.title}}",
	"template=+&title={{.title}}":      "title={{.title}}",
	"Template=yes&title={{.title}}":    "Template=yes&title={{.title}}",
	// ntfy does not read these, so they stay as written.
	"Template=1&TPL=2&X-Template=3&templates=4": "Template=1&TPL=2&X-Template=3&templates=4",
	"Filename=1&F=2&files=3":                    "Filename=1&F=2&files=3",
	"Message=1&M=2&X-Message=3&msg=4":           "Message=1&M=2&X-Message=3&msg=4",
	"title=message&&x=m&%zz=1":                  "title=message&&x=m&%zz=1",
}

func withQuery(rawURL, query string) string {
	if query == "" {
		return rawURL
	}
	return rawURL + "?" + query
}

func TestClientSendRemovesConfiguredParamsFromJSONPublish(t *testing.T) {
	for configured, want := range configuredQueries {
		t.Run(configured, func(t *testing.T) {
			rt := mustSend(t, Config{URL: validURL + "?" + configured}, notify.Message{Body: "m"})
			assertURL(t, rt, withQuery("https://ntfy.sh/", want))
		})
	}
}

func TestClientSendRemovesConfiguredParamsFromPlainPublish(t *testing.T) {
	message := strings.Repeat("a", 5000)
	for configured, want := range configuredQueries {
		t.Run(configured, func(t *testing.T) {
			rt := mustSend(t, Config{URL: validURL + "?" + configured}, notify.Message{Body: message})
			assertURL(t, rt, withQuery(validURL, want))
		})
	}

	// With generated parameters, nothing is left dangling after them.
	rt := mustSend(t, Config{URL: validURL + "?message=cfg"}, notify.Message{Title: "T", Body: message})
	assertURL(t, rt, validURL+"?x-title=T")
}

// An inline-template URL was a way to get a title and message out of the raw
// JSON that used to be published to the topic URL.
func TestClientSendTemplateWorkaroundURL(t *testing.T) {
	const workaround = validURL + "?template=yes&title={{.title}}&message={{.message}}" +
		"&priority={{if%20.title}}5{{end}}"

	for name, title := range map[string]string{"title": "T", "no title": ""} {
		t.Run(name, func(t *testing.T) {
			rt := mustSend(t, Config{URL: workaround}, notify.Message{Title: title, Body: "m"})
			assertURL(t, rt, "https://ntfy.sh/")
			want := map[string]any{"topic": "my-topic", "message": "m"}
			wantPlain := validURL
			if title != "" {
				want["title"] = title
				wantPlain += "?x-title=" + title
			}
			assertBody(t, rt, want)

			message := strings.Repeat("a", 5000)
			rt = mustSend(t, Config{URL: workaround}, notify.Message{Title: title, Body: message})
			assertURL(t, rt, wantPlain)
			if string(rt.lastBody) != message {
				t.Error("body is not the rendered message")
			}
		})
	}
}

func TestClientSendForwardsPriorityBounds(t *testing.T) {
	for name, priority := range map[string]int{"lowest": 1, "highest": 5} {
		t.Run(name, func(t *testing.T) {
			tmpl := literalTemplate(t, map[string]any{"message": "m", "priority": priority})
			rt := mustSend(t, customConfig(validURL, tmpl), notify.Message{})
			if got := jsonBody(t, rt)["priority"]; got != float64(priority) {
				t.Errorf("priority = %v, want %d", got, priority)
			}
		})
	}
}

func TestClientSendDropsOtherKeys(t *testing.T) {
	tmpl := `{"message": "m", "email": "a@b.c", "call": "+1", "delay": "1h",
		"attach": "https://h/f", "actions": [], "filename": "f", "nope": 1}`
	rt := mustSend(t, customConfig(validURL, tmpl), notify.Message{})
	assertBody(t, rt, map[string]any{"topic": "my-topic", "message": "m"})
}

func TestClientSendDropsBadOptionalValues(t *testing.T) {
	cases := []struct {
		name, field string
		value       string
		want        any // nil means the field is absent
	}{
		{"priority string", "priority", `"high"`, nil},
		{"priority too high", "priority", `9`, nil},
		{"priority negative", "priority", `-1`, nil},
		{"priority float", "priority", `4.0`, nil},
		{"tags string", "tags", `"a,b"`, nil},
		{"tags mixed", "tags", `[1,"a",""]`, []any{"a"}},
		{"title number", "title", `5`, nil},
		{"click number", "click", `5`, nil},
		{"icon object", "icon", `{}`, nil},
		{"markdown string", "markdown", `"yes"`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields := allFields()
			fields[tc.field] = json.RawMessage(tc.value)
			rt := mustSend(t, customConfig(validURL, literalTemplate(t, fields)), notify.Message{})

			want := allFieldsSent()
			if tc.want == nil {
				delete(want, tc.field)
			} else {
				want[tc.field] = tc.want
			}
			assertBody(t, rt, want)
		})
	}
}

func TestClientSendOmitsNullAndUnsetFields(t *testing.T) {
	for name, tmpl := range map[string]string{
		"null": `{"message": "m", "title": null, "priority": null, "tags": null,
			"click": null, "icon": null, "markdown": null}`,
		"priority zero": `{"message": "m", "priority": 0}`,
	} {
		t.Run(name, func(t *testing.T) {
			rt := mustSend(t, customConfig(validURL, tmpl), notify.Message{})
			assertBody(t, rt, map[string]any{"topic": "my-topic", "message": "m"})
		})
	}
}

func TestClientSendCutsLongTitle(t *testing.T) {
	cases := []struct{ name, title, want string }{
		{"at limit", strings.Repeat("a", 1024), strings.Repeat("a", 1024)},
		// 3-byte runes: 341 of them are 1023 bytes, one more would be 1026.
		{"multi-byte", strings.Repeat("\u20ac", 400), strings.Repeat("\u20ac", 341)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := mustSend(t, Config{URL: validURL}, notify.Message{Title: tc.title, Body: "m"})
			got, _ := jsonBody(t, rt)["title"].(string)
			if !utf8.ValidString(got) || got != tc.want {
				t.Errorf("title has %d bytes, want %d", len(got), len(tc.want))
			}
		})
	}
}

func TestClientSendChoosesPathByMessageSize(t *testing.T) {
	message := strings.Repeat("a", 4096)
	rt := mustSend(t, Config{URL: validURL}, notify.Message{Body: message})
	assertURL(t, rt, "https://ntfy.sh/")
	if got := jsonBody(t, rt)["message"]; got != message {
		t.Error("4096-byte message was not sent as JSON")
	}

	for name, long := range map[string]string{
		"4097 bytes": strings.Repeat("a", 4097),
		"multi-byte": strings.Repeat("\u00e9", 2049),
	} {
		t.Run(name, func(t *testing.T) {
			rt := mustSend(t, Config{URL: validURL}, notify.Message{Body: long})
			assertPlain(t, rt, "https://ntfy.sh/my-topic", long)
		})
	}
}

func TestClientSendPlainPublish(t *testing.T) {
	message := strings.Repeat("a", 5000)
	fields := allFields()
	fields["title"] = "Title & more = 100%"
	fields["message"] = message
	cfg := customConfig(validURL, literalTemplate(t, fields))
	cfg.Token = "secret-token"

	rt := mustSend(t, cfg, notify.Message{})

	query := assertPlain(t, rt, "https://ntfy.sh/my-topic", message)
	want := url.Values{
		"x-title":    {"Title & more = 100%"},
		"x-priority": {"4"},
		"x-tags":     {"a,b"},
		"x-click":    {"https://example.com/x"},
		"x-icon":     {"https://example.com/i.png"},
		"x-markdown": {"yes"},
	}
	if !reflect.DeepEqual(query, want) {
		t.Errorf("query = %#v, want %#v", query, want)
	}
	if got := rt.lastRequest.Header.Get("Authorization"); got != "Bearer secret-token" {
		t.Errorf("Authorization = %q", got)
	}
}

func TestClientSendUsesPlainPublishForOversizeJSON(t *testing.T) {
	message := strings.Repeat("\x01", 1500)
	rt := mustSend(t, Config{URL: validURL}, notify.Message{Body: message})
	assertPlain(t, rt, "https://ntfy.sh/my-topic", message)
}

func TestClientSendDoesNotEscapeHTML(t *testing.T) {
	message := strings.Repeat("<", 4000) + ">&"
	rt := mustSend(t, Config{URL: validURL}, notify.Message{Body: message})
	assertURL(t, rt, "https://ntfy.sh/")
	if !strings.Contains(string(rt.lastBody), message) {
		t.Error("expected <, > and & to be sent unescaped")
	}
}

func TestClientSendPlainPublishPutsTemplatedFieldsBeforeConfiguredQuery(t *testing.T) {
	message := strings.Repeat("a", 5000)
	rt := mustSend(t, Config{URL: validURL + "?x-title=cfg&delay=1h"}, notify.Message{Title: "tmpl", Body: message})

	query := assertPlain(t, rt, "https://ntfy.sh/my-topic", message)
	if got := query["x-title"]; !reflect.DeepEqual(got, []string{"tmpl", "cfg"}) {
		t.Errorf("x-title = %v, want the templated title first", got)
	}
	if raw := rt.lastRequest.URL.RawQuery; raw != "x-title=tmpl&x-title=cfg&delay=1h" {
		t.Errorf("query = %q", raw)
	}
}

func TestClientSendPlainPublishWithoutOptionalFields(t *testing.T) {
	message := strings.Repeat("a", 5000)
	for rawURL, want := range map[string]string{
		validURL:               validURL,
		validURL + "?delay=1h": validURL + "?delay=1h",
	} {
		t.Run(rawURL, func(t *testing.T) {
			rt := mustSend(t, customConfig(rawURL, `{"message": {{toJSON .Message}}}`), notify.Message{Body: message})
			assertURL(t, rt, want)
		})
	}

	rt := mustSend(t, Config{URL: validURL}, notify.Message{Title: "T", Body: message})
	assertURL(t, rt, validURL+"?x-title=T")
}

func TestClientSendPlainPublishTopicURL(t *testing.T) {
	message := strings.Repeat("a", 5000)
	for name, cfg := range map[string]Config{
		"sub-path topic URL": {URL: "https://h.example/push/my-topic"},
		"templated topic": customConfig("https://h.example/push/",
			`{"message": {{toJSON .Message}}, "topic": "my-topic"}`),
	} {
		t.Run(name, func(t *testing.T) {
			rt := mustSend(t, cfg, notify.Message{Body: message})
			assertPlain(t, rt, "https://h.example/push/my-topic", message)
		})
	}

	cfg := customConfig("https://ntfy.sh", `{"message": {{toJSON .Message}}, "topic": "my-topic"}`)
	assertPlain(t, mustSend(t, cfg, notify.Message{Body: message}), "https://ntfy.sh/my-topic", message)
}

// A sub-path server URL needs its trailing slash: without it the last segment
// is read as the topic, even when the template sets one.
func TestClientSendReadsLastSegmentAsTopic(t *testing.T) {
	rt := mustSend(t, customConfig("https://h.example/push", templatedTopic), notify.Message{Body: "m"})
	assertURL(t, rt, "https://h.example/")
	assertBody(t, rt, map[string]any{"topic": "push", "message": "m"})
}

func TestClientSendChecksIcon(t *testing.T) {
	for icon, want := range map[string]any{
		"logo.png":      nil,
		"ftp://h/i":     nil,
		"HTTPS://h/i":   nil,
		" https://h/i ": "https://h/i",
		"http://h/i":    "http://h/i",
	} {
		t.Run(icon, func(t *testing.T) {
			tmpl := literalTemplate(t, map[string]any{"message": "m", "icon": icon})
			rt := mustSend(t, customConfig(validURL, tmpl), notify.Message{})
			if got := jsonBody(t, rt)["icon"]; got != want {
				t.Errorf("icon = %v, want %v", got, want)
			}
		})
	}
}

func TestClientSendCutsLongTags(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }
	accent := func(n int) string { return strings.Repeat("\u00e9", n) } // 2 bytes each

	cases := []struct {
		name string
		tags []string
		want []any // nil means no tags field
	}{
		{"512 bytes", []string{a(256), a(256)}, []any{a(256), a(256)}},
		{"513 bytes", []string{a(256), a(256), "b"}, []any{a(256), a(256)}},
		{"drops the rest", []string{"x", a(512), "y"}, []any{"x"}},
		{"first too long", []string{a(513), "b"}, nil},
		{"counted in bytes", []string{accent(200), accent(57)}, []any{accent(200)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := literalTemplate(t, map[string]any{"message": "m", "tags": tc.tags})
			body := jsonBody(t, mustSend(t, customConfig(validURL, tmpl), notify.Message{}))
			got, present := body["tags"]
			if tc.want == nil {
				if present {
					t.Errorf("expected no tags, got %d", len(got.([]any)))
				}
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("tags = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClientSendPlainPublishErrorsHideDetails(t *testing.T) {
	cfg := Config{URL: "https://ntfy.sh/secret-topic", Token: "tk_secret"}
	msg := notify.Message{Title: "SecretTitle", Body: strings.Repeat("a", 5000)}
	transportErr := errors.New("boom https://ntfy.sh/secret-topic?x-title=SecretTitle tk_secret")

	for name, rt := range map[string]http.RoundTripper{
		"error status":    &capturingRoundTripper{statusCode: http.StatusBadRequest},
		"transport error": errorRoundTripper{err: transportErr},
	} {
		t.Run(name, func(t *testing.T) {
			w := transport.NewWrapper(
				transport.WithURLValidator(passthroughValidator),
				transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
				transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
			)
			err := New(cfg, w).Send(context.Background(), msg)
			if err == nil || !strings.Contains(err.Error(), "failed to send webhook") {
				t.Fatalf("expected send error, got: %v", err)
			}
			for _, secret := range []string{"SecretTitle", "tk_secret", "secret-topic", "ntfy.sh"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error contains %q: %v", secret, err)
				}
			}
		})
	}
}

func TestClientSendRequiresStringMessage(t *testing.T) {
	for name, value := range map[string]string{
		"number":  `8675309`,
		"object":  `{"secret": 8675309}`,
		"list":    `["8675309"]`,
		"boolean": `true`,
	} {
		t.Run(name, func(t *testing.T) {
			err := mustReject(t, customConfig(validURL, `{"message": `+value+`}`), notify.Message{}, `"message" must be a string`)
			if strings.Contains(err.Error(), "8675309") {
				t.Errorf("error contains the value: %v", err)
			}
		})
	}

	rt := mustSend(t, customConfig(validURL, `{"message": null}`), notify.Message{})
	assertBody(t, rt, map[string]any{"topic": "my-topic", "message": ""})
}
