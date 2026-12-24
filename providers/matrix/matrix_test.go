package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

const (
	testHomeserver = "https://matrix.example.org"
	testRoomID     = "!not-a-real-room:example.org"
	testToken      = "not-a-real-token"

	// maxFakeCalls is when the fake server starts answering 200, so that a
	// test ends even if the retry bound is missing.
	maxFakeCalls = 10
)

type sentRequest struct {
	method string
	url    string
	path   string // escaped, as sent
	header http.Header
	body   []byte
}

type capturingRoundTripper struct {
	sent     []sentRequest
	statuses []int // consumed in order; last one repeats
	errs     []error
	respBody string
}

func (c *capturingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	got := sentRequest{method: req.Method, url: req.URL.String(), path: req.URL.EscapedPath(), header: req.Header.Clone()}
	if req.Body != nil {
		b, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		got.body = b
	}
	c.sent = append(c.sent, got)
	i := len(c.sent) - 1
	if i < len(c.errs) && c.errs[i] != nil {
		return nil, c.errs[i]
	}
	status := http.StatusOK
	if len(c.statuses) > 0 && len(c.sent) <= maxFakeCalls {
		status = c.statuses[min(i, len(c.statuses)-1)]
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(c.respBody)),
		Header:     make(http.Header),
	}, nil
}

func passthroughValidator(rawURL string, _ bool) (string, error) { return rawURL, nil }

func newTestWrapper(rt http.RoundTripper) *transport.Wrapper {
	return transport.NewWrapper(
		transport.WithURLValidator(passthroughValidator),
		transport.WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Transport: rt}
		}),
		transport.WithRetryPolicy(transport.RetryPolicy{
			MaxAttempts: 3,
			BaseDelay:   time.Millisecond,
			MaxDelay:    time.Millisecond,
		}),
	)
}

func validCfg() Config {
	return Config{HomeserverURL: testHomeserver, RoomID: testRoomID, AccessToken: testToken}
}

func customCfg(tmpl string) Config {
	cfg := validCfg()
	cfg.Template = "custom"
	cfg.CustomTemplate = tmpl
	return cfg
}

func send(t *testing.T, cfg Config, msg notify.Message) (*capturingRoundTripper, error) {
	t.Helper()
	rt := &capturingRoundTripper{}
	err := New(cfg, newTestWrapper(rt)).Send(context.Background(), msg)
	return rt, err
}

// sentEvent sends msg, which must succeed with one request, and returns the
// decoded event content.
func sentEvent(t *testing.T, cfg Config, msg notify.Message) map[string]any {
	t.Helper()
	rt, err := send(t, cfg, msg)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(rt.sent) != 1 {
		t.Fatalf("want 1 request, got %d", len(rt.sent))
	}
	var event map[string]any
	if err := json.Unmarshal(rt.sent[0].body, &event); err != nil {
		t.Fatalf("decode body %q: %v", rt.sent[0].body, err)
	}
	return event
}

// plainEvent is the expected content of an event without formatted_body.
func plainEvent(body string) map[string]any {
	return map[string]any{"msgtype": "m.text", "body": body, "m.mentions": map[string]any{}}
}

// htmlEvent is the expected content of an event with formatted_body.
func htmlEvent(body, formatted string) map[string]any {
	event := plainEvent(body)
	event["format"] = "org.matrix.custom.html"
	event["formatted_body"] = formatted
	return event
}

func TestSendRejectsInvalidConfig(t *testing.T) {
	const (
		noHomeserver = "matrix homeserver URL is not configured"
		noRoom       = "matrix room ID is not configured"
		noToken      = "matrix access token is not configured"
		badRoom      = `matrix room ID must start with "!" and be at most 255 bytes; room aliases are not supported`
		badMsgType   = `matrix message type must be "m.text" or "m.notice"`
		badURL       = "matrix homeserver URL is invalid"
		extraURL     = "matrix homeserver URL must not contain userinfo, a query or a fragment"
	)
	homeserver := func(v string) func(*Config) { return func(c *Config) { c.HomeserverURL = v } }
	room := func(v string) func(*Config) { return func(c *Config) { c.RoomID = v } }
	msgType := func(v string) func(*Config) { return func(c *Config) { c.MsgType = v } }

	tests := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"empty config", func(c *Config) { *c = Config{} }, noHomeserver},
		{"blank homeserver", homeserver(" \t"), noHomeserver},
		{"empty room", room(""), noRoom},
		{"blank room", room("  "), noRoom},
		{"empty token", func(c *Config) { c.AccessToken = "" }, noToken},
		{"blank token", func(c *Config) { c.AccessToken = " \n" }, noToken},
		{"alias", room("#zzsecret:example.org"), badRoom},
		{"no bang", room("zzsecret:example.org"), badRoom},
		{"lone bang", room("!"), badRoom},
		{"256 byte room", room("!" + strings.Repeat("a", 255)), badRoom},
		{"emote", msgType("m.emote"), badMsgType},
		{"upper case type", msgType("M.TEXT"), badMsgType},
		{"other type", msgType("zzsecret"), badMsgType},
		{"unparseable URL", homeserver("https://zzsecret example.org"), badURL},
		{"missing scheme separator", homeserver("://zzsecret"), badURL},
		{"no scheme", homeserver("zzsecret.example.org"), badURL},
		{"path only", homeserver("/zzsecret"), badURL},
		{"userinfo", homeserver("https://zzsecret:pw@matrix.example.org"), extraURL},
		{"user only", homeserver("https://zzsecret@matrix.example.org"), extraURL},
		{"query", homeserver(testHomeserver + "?a=zzsecret"), extraURL},
		{"bare question mark", homeserver(testHomeserver + "?"), extraURL},
		{"fragment", homeserver(testHomeserver + "#zzsecret"), extraURL},
		{"bare hash", homeserver(testHomeserver + "#"), extraURL},
		{"room before type and URL", func(c *Config) { c.RoomID, c.MsgType, c.HomeserverURL = "x", "x", "x" }, badRoom},
		{"type before URL", func(c *Config) { c.MsgType, c.HomeserverURL = "x", "x" }, badMsgType},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCfg()
			tt.mut(&cfg)
			rt, err := send(t, cfg, notify.Message{Body: "x"})
			// An exact match also shows that no configured value is quoted.
			if err == nil || err.Error() != tt.want {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
			if len(rt.sent) != 0 {
				t.Fatalf("no request should be made, got %d", len(rt.sent))
			}
		})
	}
}

func TestSendAcceptsRoomIDs(t *testing.T) {
	for name, roomID := range map[string]string{
		"with domain":    testRoomID,
		"without domain": "!abc123",
		"shortest":       "!a",
		"255 bytes":      "!" + strings.Repeat("a", 254),
	} {
		cfg := validCfg()
		cfg.RoomID = roomID
		if _, err := send(t, cfg, notify.Message{Body: "x"}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSendTrimsConfig(t *testing.T) {
	cfg := Config{
		HomeserverURL: " " + testHomeserver + "\n",
		RoomID:        "\t" + testRoomID + " ",
		AccessToken:   " " + testToken + "\n",
		MsgType:       " m.notice ",
	}
	rt, err := send(t, cfg, notify.Message{Body: "x"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	got := rt.sent[0]
	if want := testHomeserver + "/_matrix/client/v3/rooms/%21not-a-real-room:example.org/send/"; !strings.HasPrefix(got.url, want) {
		t.Errorf("URL %q does not start with %q", got.url, want)
	}
	if auth := got.header.Get("Authorization"); auth != "Bearer "+testToken {
		t.Errorf("Authorization = %q", auth)
	}
	if !strings.Contains(string(got.body), `"msgtype":"m.notice"`) {
		t.Errorf("body = %s", got.body)
	}
}

func TestSendRequestShape(t *testing.T) {
	rt, err := send(t, validCfg(), notify.Message{Title: "t", Body: "b"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	got := rt.sent[0]
	if got.method != http.MethodPut {
		t.Errorf("method = %q, want PUT", got.method)
	}
	wantURL := regexp.MustCompile(`^https://matrix\.example\.org/_matrix/client/v3/rooms/%21not-a-real-room:example\.org/send/m\.room\.message/[A-Z2-7]{26}$`)
	if !wantURL.MatchString(got.url) {
		t.Errorf("URL = %q", got.url)
	}
	for key, want := range map[string]string{
		"Content-Type":  "application/json",
		"User-Agent":    "notify-transport/1.0",
		"Authorization": "Bearer " + testToken,
	} {
		if v := got.header.Get(key); v != want {
			t.Errorf("header %s = %q, want %q", key, v, want)
		}
	}
	if strings.Contains(got.url, testToken) || strings.Contains(string(got.body), testToken) {
		t.Error("the access token must only be in the Authorization header")
	}
}

func TestSendBuildsEscapedPath(t *testing.T) {
	const (
		rooms  = "/_matrix/client/v3/rooms/"
		suffix = "/send/m.room.message/"
		room   = "%21not-a-real-room:example.org"
	)
	tests := []struct {
		name, homeserver, roomID, want string
	}{
		{"no path", testHomeserver, testRoomID, rooms + room},
		{"trailing slash", testHomeserver + "/", testRoomID, rooms + room},
		{"sub-path", testHomeserver + "/hs", testRoomID, "/hs" + rooms + room},
		{"sub-path with slashes", testHomeserver + "/hs//", testRoomID, "/hs" + rooms + room},
		{"path to escape", testHomeserver + "/my hs/é", testRoomID, "/my%20hs/%C3%A9" + rooms + room},
		{"escaped slash in path", testHomeserver + "/a%2Fb", testRoomID, "/a%2Fb" + rooms + room},
		{"room to escape", testHomeserver, "!a/../b?c#d%e f", rooms + "%21a%2F..%2Fb%3Fc%23d%25e%20f"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCfg()
			cfg.HomeserverURL, cfg.RoomID = tt.homeserver, tt.roomID
			rt, err := send(t, cfg, notify.Message{Body: "x"})
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			path := rt.sent[0].path
			id, ok := strings.CutPrefix(path, tt.want+suffix)
			if !ok || id == "" || strings.Contains(id, "/") {
				t.Errorf("path = %q, want %q plus a transaction ID", path, tt.want+suffix)
			}
		})
	}
}

func TestSendContent(t *testing.T) {
	notice := htmlEvent("t\nb", "<strong>t</strong><br>b")
	notice["msgtype"] = "m.notice"

	tests := []struct {
		name    string
		msgType string
		msg     notify.Message
		want    map[string]any
	}{
		{"title and body", "", notify.Message{Title: "t", Body: "a<b"}, htmlEvent("t\na<b", "<strong>t</strong><br>a&lt;b")},
		{"title only", "", notify.Message{Title: "a<b"}, htmlEvent("a<b", "<strong>a&lt;b</strong>")},
		{"body only is not HTML", "", notify.Message{Body: "<script>x</script>\nnext"}, plainEvent("<script>x</script>\nnext")},
		{"explicit m.text", "m.text", notify.Message{Body: "b"}, plainEvent("b")},
		{"m.notice", "m.notice", notify.Message{Title: "t", Body: "b"}, notice},
		{
			"HTML is escaped", "",
			notify.Message{Title: `<i>&"'`, Body: `<script>alert("x")</script> & 'y'`},
			htmlEvent(
				`<i>&"'`+"\n"+`<script>alert("x")</script> & 'y'`,
				`<strong>&lt;i&gt;&amp;&#34;&#39;</strong><br>&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; &amp; &#39;y&#39;`,
			),
		},
		{
			"line breaks", "",
			notify.Message{Title: "t\r\nu", Body: "a\nb\r\nc\\n"},
			htmlEvent("t\r\nu\na\nb\r\nc\\n", `<strong>t<br>u</strong><br>a<br>b<br>c\n`),
		},
		{"room mention", "", notify.Message{Body: "@room down"}, plainEvent("@room down")},
		{
			"other fields are not sent", "",
			notify.Message{Body: "b", EventType: "alert", Timestamp: time.Unix(0, 0), Data: map[string]any{"host": "h"}},
			plainEvent("b"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCfg()
			cfg.MsgType = tt.msgType
			if got := sentEvent(t, cfg, tt.msg); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("content = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestSendRejectsEmptyMessage(t *testing.T) {
	rt, err := send(t, validCfg(), notify.Message{})
	if err == nil || err.Error() != "matrix message is empty" {
		t.Fatalf("want empty-message error, got %v", err)
	}
	if len(rt.sent) != 0 {
		t.Fatal("no request should be made")
	}
}

func TestSendDetailedMatchesMinimal(t *testing.T) {
	msg := notify.Message{Title: "t", Body: "b", EventType: "alert", Data: map[string]any{"host": "h"}}
	cfg := validCfg()
	minimal := sentEvent(t, cfg, msg)
	cfg.Template = "detailed"
	if detailed := sentEvent(t, cfg, msg); !reflect.DeepEqual(detailed, minimal) {
		t.Errorf("detailed = %#v, minimal = %#v", detailed, minimal)
	}
}

func TestSendCustomTemplate(t *testing.T) {
	msg := notify.Message{Title: "t", Body: "b"}
	tests := []struct {
		name, tmpl string
		want       map[string]any
	}{
		{"body wins over message", `{"body": "from body", "message": "from message"}`, plainEvent("from body")},
		{"unknown keys are dropped", `{"message": "m", "msgtype": "m.emote", "m.mentions": {"room": true}, "format": "x", "extra": 1}`, plainEvent("m")},
		{"non-string title is ignored", `{"message": "m", "title": 7}`, plainEvent("m")},
		{"empty formatted_body", `{"message": "m", "formatted_body": ""}`, plainEvent("m")},
		{"null formatted_body", `{"message": "m", "formatted_body": null}`, plainEvent("m")},
		{"formatted_body as written, title ignored", `{"message": "m", "title": "T", "formatted_body": "<i>m</i>"}`, htmlEvent("m", "<i>m</i>")},
		{"title is composed", `{"message": "m", "title": "T"}`, htmlEvent("T\nm", "<strong>T</strong><br>m")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sentEvent(t, customCfg(tt.tmpl), msg); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("content = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// The template form given in the Config.CustomTemplate doc comment must stay
// safe for both HTML and JSON.
func TestSendCustomFormattedBodyEscaping(t *testing.T) {
	const tmpl = `{"message": {{toJSON .Message}}, "formatted_body": {{toJSON (printf "<i>%s</i>" (html .Message))}}}`
	tests := []struct {
		name, body, want string
	}{
		{"newline", "a\nb\r\nc", "<i>a\nb\r\nc</i>"},
		{"backslash", `C:\temp\new \`, `<i>C:\temp\new \</i>`},
		{"quote", `say "hi" & 'bye'`, `<i>say &#34;hi&#34; &amp; &#39;bye&#39;</i>`},
		{"script", `<script>alert(1)</script>`, `<i>&lt;script&gt;alert(1)&lt;/script&gt;</i>`},
		{"format verb", "100% %s", "<i>100% %s</i>"},
		{"JSON break-out", `", "body": "x`, `<i>&#34;, &#34;body&#34;: &#34;x</i>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sentEvent(t, customCfg(tmpl), notify.Message{Body: tt.body})
			if want := htmlEvent(tt.body, tt.want); !reflect.DeepEqual(got, want) {
				t.Errorf("content = %#v, want %#v", got, want)
			}
		})
	}
}

// html escapes for HTML only, so its result must not be placed inside a JSON
// string literal: the send fails, or the text is silently changed.
func TestSendHTMLInsideJSONStringIsNotEnough(t *testing.T) {
	const tmpl = `{"message": "m", "formatted_body": "<i>{{html .Message}}</i>"}`
	for _, body := range []string{"a\nb", `back\slash`} {
		rt, err := send(t, customCfg(tmpl), notify.Message{Body: body})
		if err == nil || !strings.HasPrefix(err.Error(), "invalid JSON payload: ") {
			t.Errorf("body %q: want invalid JSON payload, got %v", body, err)
		}
		if len(rt.sent) != 0 {
			t.Errorf("body %q: no request should be made", body)
		}
	}
	// "\t" is a valid JSON escape, so this path turns into a tab.
	got := sentEvent(t, customCfg(tmpl), notify.Message{Body: `C:\temp`})
	if want := htmlEvent("m", "<i>C:\temp</i>"); !reflect.DeepEqual(got, want) {
		t.Errorf("content = %#v, want %#v", got, want)
	}
}

func TestSendRejectsBadTemplateOutput(t *testing.T) {
	const (
		noText       = `matrix payload must include a string "message" or "body"`
		badFormatted = `matrix payload "formatted_body" must be a string`
		badJSON      = "invalid JSON payload: "
		empty        = "matrix message is empty"
	)
	tests := []struct {
		name, tmpl, want string
	}{
		{"missing message", `{"title": "t"}`, noText},
		{"numeric message", `{"message": 1}`, noText},
		{"null body hides message", `{"body": null, "message": "m"}`, noText},
		{"null payload", `null`, noText},
		{"numeric formatted_body", `{"message": "m", "formatted_body": 1}`, badFormatted},
		{"boolean formatted_body", `{"message": "m", "formatted_body": false}`, badFormatted},
		{"object formatted_body", `{"message": "m", "formatted_body": {}}`, badFormatted},
		{"array formatted_body", `{"message": "m", "formatted_body": []}`, badFormatted},
		{"empty strings", `{"message": "", "title": ""}`, empty},
		{"formatted_body without text", `{"message": "", "title": "t", "formatted_body": "<i>x</i>"}`, empty},
		{"not JSON", `not json`, badJSON},
		{"JSON array", `["m"]`, badJSON},
		{"JSON string", `"m"`, badJSON},
		{"parse error", `{{`, "failed to parse template: "},
		{"execution error", `{{template "missing"}}`, "failed to execute template: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt, err := send(t, customCfg(tt.tmpl), notify.Message{Body: "x"})
			if err == nil {
				t.Fatalf("want %q, got nil", tt.want)
			}
			// A want ending in ": " is followed by the underlying error.
			if got := err.Error(); got != tt.want && (!strings.HasSuffix(tt.want, ": ") || !strings.HasPrefix(got, tt.want)) {
				t.Errorf("want %q, got %q", tt.want, got)
			}
			if len(rt.sent) != 0 {
				t.Error("no request should be made")
			}
		})
	}
}

func TestSendWrapsJSONError(t *testing.T) {
	_, err := send(t, customCfg("not json"), notify.Message{Body: "x"})
	var syntaxErr *json.SyntaxError
	if !errors.As(err, &syntaxErr) {
		t.Fatalf("want a wrapped *json.SyntaxError, got %v", err)
	}
}

func TestSendRetriesReuseTransactionID(t *testing.T) {
	tests := []struct {
		name string
		rt   *capturingRoundTripper
	}{
		{"rate limited", &capturingRoundTripper{statuses: []int{429, 200}}},
		{"server error", &capturingRoundTripper{statuses: []int{503, 200}}},
		{"network error", &capturingRoundTripper{errs: []error{errors.New("connection reset")}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := New(validCfg(), newTestWrapper(tt.rt)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
				t.Fatalf("Send: %v", err)
			}
			if len(tt.rt.sent) != 2 {
				t.Fatalf("want 2 requests, got %d", len(tt.rt.sent))
			}
			first, second := tt.rt.sent[0], tt.rt.sent[1]
			if first.url != second.url || string(first.body) != string(second.body) {
				t.Errorf("retry differs: %q %s, then %q %s", first.url, first.body, second.url, second.body)
			}
		})
	}
}

func TestSendUsesNewTransactionIDPerCall(t *testing.T) {
	rt := &capturingRoundTripper{}
	client := New(validCfg(), newTestWrapper(rt))
	for range 2 {
		if err := client.Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
	}
	if rt.sent[0].url == rt.sent[1].url {
		t.Errorf("both calls used %q", rt.sent[0].url)
	}
}

func TestSendReportsProviderFailure(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		respBody string
		attempts int
		want     string
	}{
		{"unauthorized", 401, `{"errcode":"M_UNKNOWN_TOKEN","error":"Unknown token"}`, 1, "failed to send webhook: provider returned status 401: Unknown token"},
		{"forbidden", 403, "", 1, "failed to send webhook: provider returned status 403"},
		{"rate limit exhausted", 429, "", 3, "failed to send webhook: provider returned status 429"},
		{"token echoed", 401, `{"error":"bad token ` + testToken + `"}`, 1, "failed to send webhook: provider returned status 401"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := &capturingRoundTripper{statuses: []int{tt.status}, respBody: tt.respBody}
			err := New(validCfg(), newTestWrapper(rt)).Send(context.Background(), notify.Message{Body: "x"})
			if err == nil || err.Error() != tt.want {
				t.Errorf("want %q, got %v", tt.want, err)
			}
			if len(rt.sent) != tt.attempts {
				t.Errorf("want %d requests, got %d", tt.attempts, len(rt.sent))
			}
		})
	}
}

func TestSendCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rt := &capturingRoundTripper{errs: []error{context.Canceled}}
	err := New(validCfg(), newTestWrapper(rt)).Send(ctx, notify.Message{Body: "x"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

// The fake homeserver is on loopback and the built-in URL validator is used.
func TestSendEndToEnd(t *testing.T) {
	type received struct{ method, path, auth string }
	var calls atomic.Int32
	requests := make(chan received, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			requests <- received{r.Method, r.URL.Path, r.Header.Get("Authorization")}
		}
		_, _ = io.WriteString(w, `{"event_id":"$not-a-real-event"}`)
	}))
	defer server.Close()

	cfg := validCfg()
	cfg.HomeserverURL = server.URL

	err := New(cfg, transport.NewWrapper()).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || calls.Load() != 0 {
		t.Fatalf("plain HTTP must be refused by default: err=%v, calls=%d", err, calls.Load())
	}

	wrapper := transport.NewWrapper(transport.WithAllowHTTP(true))
	if err := New(cfg, wrapper).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("want 1 request, got %d", n)
	}
	got := <-requests
	if got.method != http.MethodPut || got.auth != "Bearer "+testToken {
		t.Errorf("method = %q, Authorization = %q", got.method, got.auth)
	}
	if want := "/_matrix/client/v3/rooms/" + testRoomID + "/send/m.room.message/"; !strings.HasPrefix(got.path, want) {
		t.Errorf("path = %q, want prefix %q", got.path, want)
	}
}
