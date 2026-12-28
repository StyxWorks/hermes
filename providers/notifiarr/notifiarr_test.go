package notifiarr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

const (
	testKey       = "abcdefgh-ijkl-mnop-qrst-uvwxyz012345"
	testChannel   = "735481457153277994"
	testTargetURL = "https://notifiarr.com/api/v1/notification/passthrough/" + testKey
	rejectedText  = `notifiarr rejected the notification (result was not "success")`
)

// capturingRoundTripper, passthroughValidator and newTestWrapper mirror the
// scaffold in providers/apprise/apprise_test.go.
type capturingRoundTripper struct {
	lastRequest *http.Request
	lastBody    []byte
	statuses    []int // consumed in order; last one repeats
	respBody    string
	calls       int
}

func (c *capturingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	c.calls++
	c.lastRequest = req
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		c.lastBody = b
	}
	status := http.StatusOK
	if len(c.statuses) > 0 {
		status = c.statuses[min(c.calls, len(c.statuses))-1]
	}
	return response(status, c.respBody), nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func passthroughValidator(rawURL string, _ bool) (string, error) { return rawURL, nil }

func newTestWrapper(rt http.RoundTripper, attempts int) *transport.Wrapper {
	return transport.NewWrapper(
		transport.WithURLValidator(passthroughValidator),
		transport.WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Transport: rt}
		}),
		transport.WithRetryPolicy(transport.RetryPolicy{
			MaxAttempts: attempts,
			BaseDelay:   time.Millisecond,
			MaxDelay:    time.Millisecond,
		}),
	)
}

func testCfg() Config { return Config{APIKey: testKey, ChannelID: testChannel} }

func customCfg(tmpl string) Config {
	cfg := testCfg()
	cfg.Template = "custom"
	cfg.CustomTemplate = tmpl
	return cfg
}

func send(t *testing.T, cfg Config, msg notify.Message) (*capturingRoundTripper, error) {
	t.Helper()
	rt := &capturingRoundTripper{}
	err := New(cfg, newTestWrapper(rt, 1)).Send(context.Background(), msg)
	return rt, err
}

// decodeJSON decodes s keeping every number as its literal text.
func decodeJSON(t *testing.T, s []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(s))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return out
}

// sentBody sends msg, requires success and returns the decoded request body.
func sentBody(t *testing.T, cfg Config, msg notify.Message) map[string]any {
	t.Helper()
	rt, err := send(t, cfg, msg)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	return decodeJSON(t, rt.lastBody)
}

func object(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	o, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("%q is not an object in %v", key, m)
	}
	return o
}

// wantRejected requires an error with exactly the text want and no request.
func wantRejected(t *testing.T, cfg Config, msg notify.Message, want string) {
	t.Helper()
	rt, err := send(t, cfg, msg)
	if err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
	if rt.calls != 0 {
		t.Errorf("made %d requests, want none", rt.calls)
	}
}

func TestMissingAndInvalidConfig(t *testing.T) {
	const (
		noKey      = "notifiarr API key is not configured"
		noChannel  = "notifiarr channel ID is not configured"
		badKey     = "notifiarr API key must be 16-128 characters of letters, digits, '_' or '-'"
		badChannel = "notifiarr channel ID must be a numeric Discord channel ID"
		badColor   = "notifiarr color must be six hex digits without '#'"
		badURL     = "notifiarr base URL is invalid"
		dirtyURL   = "notifiarr base URL must not contain userinfo, a query or a fragment"
	)
	key := func(v string) func(*Config) { return func(c *Config) { c.APIKey = v } }
	channel := func(v string) func(*Config) { return func(c *Config) { c.ChannelID = v } }
	color := func(v string) func(*Config) { return func(c *Config) { c.Color = v } }
	baseURL := func(v string) func(*Config) { return func(c *Config) { c.BaseURL = v } }
	pad := strings.Repeat("a", 16)

	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"empty key", key("  "), noKey},
		{"empty key and channel", func(c *Config) { c.APIKey, c.ChannelID = "", "" }, noKey},
		{"empty channel", channel(" "), noChannel},
		{"empty channel before bad key", func(c *Config) { c.APIKey, c.ChannelID = "short", "" }, noChannel},
		{"key too short", key(strings.Repeat("a", 15)), badKey},
		{"key too long", key(strings.Repeat("a", 129)), badKey},
		{"key slash", key(pad + "/b"), badKey},
		{"key dot dot", key(pad + ".."), badKey},
		{"key question mark", key(pad + "?"), badKey},
		{"key hash", key(pad + "#"), badKey},
		{"key percent", key(pad + "%2F"), badKey},
		{"key space", key(pad + " b"), badKey},
		{"channel zero", channel("0"), badChannel},
		{"channel leading zero", channel("0123"), badChannel},
		{"channel negative", channel("-1"), badChannel},
		{"channel decimal", channel("1.5"), badChannel},
		{"channel exponent", channel("1e3"), badChannel},
		{"channel 21 digits", channel(strings.Repeat("1", 21)), badChannel},
		{"color with hash", color("#FF0000"), badColor},
		{"color short", color("FFF"), badColor},
		{"color word", color("red"), badColor},
		{"url unparseable", baseURL("://bad"), badURL},
		{"url without host", baseURL("notifiarr.example.test"), badURL},
		{"url userinfo", baseURL("https://zed:hunter2@proxy.example.test"), dirtyURL},
		{"url query", baseURL("https://proxy.example.test?x=1"), dirtyURL},
		{"url bare question mark", baseURL("https://proxy.example.test?"), dirtyURL},
		{"url fragment", baseURL("https://proxy.example.test/#frag"), dirtyURL},
		{"url bare hash", baseURL("https://proxy.example.test#"), dirtyURL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testCfg()
			tt.mutate(&cfg)
			wantRejected(t, cfg, notify.Message{Body: "x"}, tt.want)
		})
	}
}

func TestConfigBoundsAccepted(t *testing.T) {
	for _, cfg := range []Config{
		{APIKey: strings.Repeat("a", 16), ChannelID: "1"},
		{APIKey: strings.Repeat("Z", 128), ChannelID: strings.Repeat("9", 20)},
		{APIKey: "  " + testKey + " ", ChannelID: " " + testChannel + " ", Color: " a1B2c3 "},
	} {
		if _, err := send(t, cfg, notify.Message{Body: "x"}); err != nil {
			t.Errorf("%+v: %v", cfg, err)
		}
	}
}

func TestSecretsNotInValidationErrors(t *testing.T) {
	for _, cfg := range []Config{
		{APIKey: "zq9-distinct-secret/key", ChannelID: testChannel},
		{APIKey: testKey, ChannelID: "zq9-distinct-channel"},
		{APIKey: testKey, ChannelID: testChannel, BaseURL: "https://u:zq9-distinct-pass@proxy.example.test"},
	} {
		_, err := send(t, cfg, notify.Message{Body: "x"})
		if err == nil {
			t.Fatalf("%+v: expected an error", cfg)
		}
		if strings.Contains(err.Error(), "zq9") {
			t.Errorf("error leaks a configured value: %v", err)
		}
	}
}

func TestDefaultAndOverrideURL(t *testing.T) {
	const path = "/api/v1/notification/passthrough/" + testKey
	for base, want := range map[string]string{
		"":                                   testTargetURL,
		"https://proxy.example.test":         "https://proxy.example.test" + path,
		"https://proxy.example.test/":        "https://proxy.example.test" + path,
		" https://proxy.example.test/sub/x/": "https://proxy.example.test/sub/x" + path,
	} {
		cfg := testCfg()
		cfg.BaseURL = base
		rt, err := send(t, cfg, notify.Message{Body: "x"})
		if err != nil {
			t.Fatalf("%q: %v", base, err)
		}
		req := rt.lastRequest
		if got := req.URL.String(); got != want {
			t.Errorf("%q -> %s, want %s", base, got, want)
		}
		if req.Method != http.MethodPost {
			t.Errorf("method = %s", req.Method)
		}
		if got := req.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		if got := req.Header.Get("User-Agent"); got != "notify-transport/1.0" {
			t.Errorf("User-Agent = %q", got)
		}
		if req.Header.Get("Authorization") != "" || req.Header.Get("X-API-Key") != "" {
			t.Errorf("unexpected credential header: %v", req.Header)
		}
	}
}

func TestMinimalPayload(t *testing.T) {
	for name, tt := range map[string]struct {
		msg  notify.Message
		want string
	}{
		"with title": {
			notify.Message{Title: "t", Body: "b"},
			`{"discord":{"ids":{"channel":735481457153277994},"text":{"description":"b","title":"t"}},"notification":{"name":"Hermes"}}`,
		},
		"without title": {
			notify.Message{Body: "say \"hi\"\n@everyone <b>"},
			`{"discord":{"ids":{"channel":735481457153277994},"text":{"description":"say \"hi\"\n@everyone <b>"}},"notification":{"name":"Hermes"}}`,
		},
	} {
		got := sentBody(t, testCfg(), tt.msg)
		if want := decodeJSON(t, []byte(tt.want)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

func TestDetailedEqualsMinimal(t *testing.T) {
	msg := notify.Message{Title: "t", Body: "b", EventType: "e", Data: map[string]any{"host": "h"}}
	bodies := map[string]string{}
	for _, tmpl := range []string{"minimal", "detailed"} {
		cfg := testCfg()
		cfg.Template = tmpl
		rt, err := send(t, cfg, msg)
		if err != nil {
			t.Fatalf("%s: %v", tmpl, err)
		}
		bodies[tmpl] = string(rt.lastBody)
	}
	if bodies["minimal"] != bodies["detailed"] {
		t.Errorf("minimal %s != detailed %s", bodies["minimal"], bodies["detailed"])
	}
}

func TestExactIntegers(t *testing.T) {
	const text = `"text":{"description":"d"}`
	tests := []struct {
		name string
		cfg  Config
		data map[string]any
		want []string
	}{
		{"channel", testCfg(), nil, []string{`"channel":735481457153277994`}},
		{
			"literal",
			customCfg(`{"discord":{"ping":{"pingUser":543077981707436033,"pingRole":18446744073709551615},` + text + `}}`),
			nil,
			[]string{`"pingUser":543077981707436033`, `"pingRole":18446744073709551615`},
		},
		{
			"int64 and uint64 from Data",
			customCfg(`{"discord":{"ping":{"pingUser":{{toJSON .Data.user}},"pingRole":{{toJSON .Data.role}}},` + text + `}}`),
			map[string]any{"user": int64(543077981707436033), "role": uint64(18446744073709551615)},
			[]string{`"pingUser":543077981707436033`, `"pingRole":18446744073709551615`},
		},
	}
	for _, tt := range tests {
		rt, err := send(t, tt.cfg, notify.Message{Body: "b", Data: tt.data})
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		for _, want := range tt.want {
			if !strings.Contains(string(rt.lastBody), want) {
				t.Errorf("%s: body %s lacks %s", tt.name, rt.lastBody, want)
			}
		}
	}
}

func TestChannelIDWins(t *testing.T) {
	for name, ids := range map[string]string{
		"ids":            `"ids":{"channel":1,"extra":true}`,
		"IDs":            `"IDs":{"channel":1}`,
		"Ids":            `"Ids":{"channel":1}`,
		"beside ids":     `"ids":{"channel":1},"IDs":{"channel":2},"Ids":{"channel":3},"iDS":4`,
		"ids not object": `"ids":"1"`,
	} {
		got := sentBody(t, customCfg(`{"discord":{`+ids+`,"text":{"description":"d"}}}`), notify.Message{})
		want := decodeJSON(t, []byte(`{"ids":{"channel":735481457153277994},"text":{"description":"d"}}`))
		if discord := object(t, got, "discord"); !reflect.DeepEqual(discord, want) {
			t.Errorf("%s: discord = %v, want %v", name, discord, want)
		}
	}
}

func TestNamePrecedence(t *testing.T) {
	const text = `"discord":{"text":{"description":"d"}}`
	tests := []struct {
		name, cfgName, notification, want string
	}{
		{"default", "", "", "Hermes"},
		{"blank config", "  ", "", "Hermes"},
		{"config", "My App", "", "My App"},
		{"template over config", "My App", `"notification":{"name":"Tmpl"},`, "Tmpl"},
		{"empty falls back", "My App", `"notification":{"name":""},`, "My App"},
		{"null falls back", "", `"notification":{"name":null},`, "Hermes"},
		{"absent falls back", "My App", `"notification":{},`, "My App"},
	}
	for _, tt := range tests {
		cfg := customCfg(`{` + tt.notification + text + `}`)
		cfg.Name = tt.cfgName
		got := sentBody(t, cfg, notify.Message{})
		if name := object(t, got, "notification")["name"]; name != tt.want {
			t.Errorf("%s: name = %v, want %q", tt.name, name, tt.want)
		}
	}

	for _, v := range []string{`5`, `{}`, `[]`, `true`} {
		cfg := customCfg(`{"notification":{"name":` + v + `},` + text + `}`)
		wantRejected(t, cfg, notify.Message{}, "notifiarr payload 'notification.name' must be a string")
	}
}

func TestColorPrecedence(t *testing.T) {
	tests := []struct {
		name, cfgColor, color string
		want                  any
	}{
		{"omitted", "", "", nil},
		{"config", "FF0000", "", "FF0000"},
		{"template over config", "FF0000", `"color":"00FF00",`, "00FF00"},
		{"template without config", "", `"color":"00FF00",`, "00FF00"},
		{"empty falls back", "FF0000", `"color":"",`, "FF0000"},
		{"null falls back", "FF0000", `"color":null,`, "FF0000"},
	}
	for _, tt := range tests {
		cfg := customCfg(`{"discord":{` + tt.color + `"text":{"description":"d"}}}`)
		cfg.Color = tt.cfgColor
		discord := object(t, sentBody(t, cfg, notify.Message{}), "discord")
		got, present := discord["color"]
		if got != tt.want || present != (tt.want != nil) {
			t.Errorf("%s: color = %v (present %t), want %v", tt.name, got, present, tt.want)
		}
	}
}

func TestCustomPassThrough(t *testing.T) {
	tmpl := `{
		"notification":{"update":true,"event":"abc-1","name":"App","extra":{"n":1.50}},
		"discord":{
			"color":"ABCDEF",
			"ping":{"pingUser":1,"pingRole":2},
			"images":{"thumbnail":"https://example.test/a.png","image":"https://example.test/b.png"},
			"text":{"title":"T","icon":"i","content":"c <&>","description":"d","footer":"f",
				"fields":[{"title":"ft","text":"fv","inline":true}]},
			"future":{"nested":[null,false]}
		}
	}`
	want := decodeJSON(t, []byte(tmpl))
	object(t, want, "discord")["ids"] = map[string]any{"channel": json.Number(testChannel)}
	if got := sentBody(t, customCfg(tmpl), notify.Message{}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestTopLevelAllowlist(t *testing.T) {
	const text = `"discord":{"text":{"description":"d"}}`
	for tmpl, key := range map[string]string{
		`{"extra":"zq9-value",` + text + `}`:                 "extra",
		`{"Discord":{},` + text + `}`:                        "Discord",
		`{"Notification":{},` + text + `}`:                   "Notification",
		`{"zzz":"zq9-value","notification":"not an object"}`: "zzz",
	} {
		wantRejected(t, customCfg(tmpl), notify.Message{},
			`notifiarr payload key "`+key+`" is not allowed (allowed: notification, discord)`)
	}

	// Map iteration order varies, so repeat: checking the keys unsorted must
	// not pass by luck.
	for range 20 {
		wantRejected(t, customCfg(`{"zzz":1,"aaa":2,"mmm":3,`+text+`}`), notify.Message{},
			`notifiarr payload key "aaa" is not allowed (allowed: notification, discord)`)
	}
}

func TestShapeErrors(t *testing.T) {
	for _, tmpl := range []string{`[]`, `"s"`, `7`, `true`, `{"discord":{}} {}`, `{`, ``} {
		rt, err := send(t, customCfg(" "+tmpl), notify.Message{})
		if err == nil || !strings.HasPrefix(err.Error(), "invalid JSON payload: ") || rt.calls != 0 {
			t.Errorf("%q: err = %v, calls = %d", tmpl, err, rt.calls)
			continue
		}
		if errors.Unwrap(err) == nil {
			t.Errorf("%q: the decode error is not wrapped", tmpl)
		}
	}

	for tmpl, path := range map[string]string{
		`{"notification":"x"}`:    "notification",
		`{"notification":[]}`:     "notification",
		`{"discord":1}`:           "discord",
		`{"discord":{"text":""}}`: "discord.text",
		`{"discord":{"text":[]}}`: "discord.text",
	} {
		wantRejected(t, customCfg(tmpl), notify.Message{}, `notifiarr payload "`+path+`" must be an object`)
	}
}

func TestRequiredText(t *testing.T) {
	const want = "notifiarr payload must include 'discord.text.description' or 'discord.text.fields'"
	for _, tmpl := range []string{
		`{}`,
		`{"discord":{}}`,
		`{"discord":{"text":null}}`,
		`{"discord":{"text":{"title":"t"}}}`,
		`{"discord":{"text":{"description":""}}}`,
		`{"discord":{"text":{"description":5}}}`,
		`{"discord":{"text":{"Description":"d"}}}`,
		`{"discord":{"text":{"fields":[]}}}`,
		`{"discord":{"text":{"fields":null}}}`,
		`{"discord":{"text":{"fields":{}}}}`,
	} {
		wantRejected(t, customCfg(tmpl), notify.Message{}, want)
	}

	for _, tmpl := range []string{
		`{"discord":{"text":{"fields":[{"title":"a","text":"b"}]}}}`,
		`{"discord":{"text":{"description":"d"}}}`,
	} {
		if _, err := send(t, customCfg(tmpl), notify.Message{}); err != nil {
			t.Errorf("%s: %v", tmpl, err)
		}
	}

	wantRejected(t, testCfg(), notify.Message{Title: "t"}, want)
}

func TestNullInputs(t *testing.T) {
	const want = "notifiarr payload must include 'discord.text.description' or 'discord.text.fields'"
	wantRejected(t, customCfg(`null`), notify.Message{}, want)
	wantRejected(t, customCfg(`{"discord":null}`), notify.Message{}, want)

	got := sentBody(t, customCfg(`{"notification":null,"discord":{"text":{"description":"d"}}}`), notify.Message{})
	if name := object(t, got, "notification")["name"]; name != "Hermes" {
		t.Errorf("name = %v", name)
	}
}

func TestTemplateErrors(t *testing.T) {
	for tmpl, want := range map[string]string{
		`{{`:                                "failed to parse template",
		`{{template "missing"}}`:            "failed to execute template",
		`{}` + strings.Repeat(" ", 10*1024): "template size exceeds maximum limit",
	} {
		rt, err := send(t, customCfg(tmpl), notify.Message{})
		if err == nil || !strings.HasPrefix(err.Error(), want) || rt.calls != 0 {
			t.Errorf("err = %v, calls = %d, want %q", err, rt.calls, want)
		}
	}
}

func TestRetries(t *testing.T) {
	for name, tt := range map[string]struct {
		statuses []int
		calls    int
		ok       bool
	}{
		"429 then 200": {[]int{429, 200}, 2, true},
		"500":          {[]int{500, 200}, 1, false},
		"502":          {[]int{502, 200}, 1, false},
	} {
		rt := &capturingRoundTripper{statuses: tt.statuses}
		err := New(testCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"})
		if (err == nil) != tt.ok || rt.calls != tt.calls {
			t.Errorf("%s: err = %v, calls = %d", name, err, rt.calls)
		}
	}

	calls := 0
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
		}
		return response(http.StatusOK, ""), nil
	})
	if err := New(testCfg(), newTestWrapper(rt, 3)).Send(context.Background(), notify.Message{Body: "x"}); err != nil {
		t.Fatalf("dial failure should be retried: %v", err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}

func sendWithResponse(t *testing.T, status int, body string) error {
	t.Helper()
	rt := &capturingRoundTripper{statuses: []int{status}, respBody: body}
	return New(testCfg(), newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"})
}

func TestSuccessBodies(t *testing.T) {
	for _, body := range []string{
		``,
		`<html>ok</html>`,
		`[]`,
		`null`,
		`{}`,
		`{"result":"success"}`,
		`{"result":"success","details":{"response":"Pass through payload processed."}}`,
		`{"result":"SUCCESS"}`,
		`{"result":""}`,
		`{"result":null}`,
		`{"result":1}`,
		`{"result":{"a":"error"}}`,
		`{"details":{"response":"something else"}}`,
	} {
		if err := sendWithResponse(t, http.StatusOK, body); err != nil {
			t.Errorf("%q: %v", body, err)
		}
	}
}

func TestFailingResult(t *testing.T) {
	for _, result := range []string{"error", "Error", "failure", "ok"} {
		body := `{"result":"` + result + `","reason":"zq9-reason","details":{"response":"zq9-details"}}`
		err := sendWithResponse(t, http.StatusOK, body)
		if err == nil || err.Error() != rejectedText {
			t.Errorf("%q: got %v, want %q", result, err, rejectedText)
		}
	}
}

// A rejection that arrives in an incomplete body is not noticed: an error would
// invite a duplicate post.
func TestIncompleteBodyCountsAsSent(t *testing.T) {
	const rejection = `{"result":"error"}`
	tests := map[string]struct {
		timeout time.Duration
		// after is what follows the rejection. It can end ctx first.
		after func(ctx context.Context, cancel func()) io.Reader
	}{
		"read fails": {time.Minute, func(context.Context, func()) io.Reader {
			return iotest.ErrReader(errors.New("connection reset"))
		}},
		"read fails after cancel": {time.Minute, func(ctx context.Context, cancel func()) io.Reader {
			cancel()
			return iotest.ErrReader(ctx.Err())
		}},
		"read fails after deadline": {200 * time.Millisecond, func(ctx context.Context, _ func()) io.Reader {
			<-ctx.Done()
			return iotest.ErrReader(ctx.Err())
		}},
		"over the size limit": {time.Minute, func(context.Context, func()) io.Reader {
			return strings.NewReader(strings.Repeat(" ", transport.MaxResponseBodyBytes))
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), tt.timeout)
			defer cancel()
			calls := 0
			rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				resp := response(http.StatusOK, "")
				resp.Body = io.NopCloser(io.MultiReader(strings.NewReader(rejection), tt.after(ctx, cancel)))
				return resp, nil
			})
			if err := New(testCfg(), newTestWrapper(rt, 3)).Send(ctx, notify.Message{Body: "x"}); err != nil {
				t.Errorf("got %v, want nil", err)
			}
			if calls != 1 {
				t.Errorf("requests = %d, want 1", calls)
			}
		})
	}
}

func TestNon2xx(t *testing.T) {
	err := sendWithResponse(t, http.StatusUnauthorized, `{"result":"error"}`)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("got %v", err)
	}
	if !strings.HasPrefix(err.Error(), "failed to send notifiarr notification: ") || errors.Unwrap(err) == nil {
		t.Errorf("error should wrap the Wrapper's: %v", err)
	}
}

// The Wrapper keeps the key out of the errors it returns.
func TestErrorsNeverContainKey(t *testing.T) {
	echo := "The route api/v1/notification/passthrough/" + testKey + " could not be found."
	body, err := json.Marshal(map[string]string{"message": echo})
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		body io.ReadCloser
		want string
	}{
		"echoing 404": {
			io.NopCloser(bytes.NewReader(body)),
			"failed to send notifiarr notification: provider returned status 404",
		},
		"echoing body-read error": {
			io.NopCloser(iotest.ErrReader(errors.New(echo))),
			"failed to send notifiarr notification: provider returned status 404",
		},
	} {
		rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
			resp := response(http.StatusNotFound, "")
			resp.Body = tt.body
			return resp, nil
		})
		err := New(testCfg(), newTestWrapper(rt, 1)).Send(context.Background(), notify.Message{Body: "x"})
		if err == nil || err.Error() != tt.want {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
			continue
		}
		if strings.Contains(strings.ToLower(err.Error()), testKey[:8]) {
			t.Errorf("%s: error leaks the key: %v", name, err)
		}
		if errors.Unwrap(err) == nil {
			t.Errorf("%s: the Wrapper's error should be wrapped", name)
		}
	}
}

func TestContext(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return response(http.StatusOK, ""), nil
	})
	for _, tt := range []struct {
		ctx  context.Context
		want error
	}{
		{cancelled, context.Canceled},
		{expired, context.DeadlineExceeded},
	} {
		err := New(testCfg(), newTestWrapper(rt, 3)).Send(tt.ctx, notify.Message{Body: "x"})
		if !errors.Is(err, tt.want) {
			t.Errorf("got %v, want %v", err, tt.want)
		}
	}
}
