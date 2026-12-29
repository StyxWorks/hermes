package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	neturl "net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

const formType = "application/x-www-form-urlencoded"

func formClient(rt *capturingRoundTripper, tmpl string) *Client {
	return New(Config{URL: validURL, BodyFormat: "form", CustomTemplate: tmpl}, newTestWrapper(rt))
}

func TestFormMapsEachJSONValue(t *testing.T) {
	for name, tt := range map[string]struct{ template, want string }{
		"string":         {`{"a": "x y"}`, "a=x+y"},
		"empty string":   {`{"a": ""}`, "a="},
		"large integer":  {`{"a": 12345678901234567890}`, "a=12345678901234567890"},
		"exponent":       {`{"a": 1.50E+400}`, "a=1.50E%2B400"},
		"booleans":       {`{"a": true, "b": false}`, "a=true&b=false"},
		"null omitted":   {`{"a": null, "b": 1}`, "b=1"},
		"object":         {`{"a": { "b" : [ 1 , "c d" ] }}`, "a=" + neturl.QueryEscape(`{"b":[1,"c d"]}`)},
		"array":          {`{"a": [ 1, null ]}`, "a=" + neturl.QueryEscape(`[1,null]`)},
		"non-ASCII":      {`{"é": "ü"}`, "%C3%A9=%C3%BC"},
		"reserved":       {`{"a&=": "&=+\n"}`, "a%26%3D=%26%3D%2B%0A"},
		"escapes":        {`{"a": "\u0041\n"}`, "a=A%0A"},
		"sorted":         {`{"c": 3, "a": 1, "b": 2}`, "a=1&b=2&c=3"},
		"repeated key":   {`{"a": 1, "a": 2}`, "a=2"},
		"empty object":   {`{}`, ""},
		"all null":       {`{"a": null}`, ""},
		"leading spaces": {" \r\n\t{\"a\": 1}", "a=1"},
	} {
		t.Run(name, func(t *testing.T) {
			rt := &capturingRoundTripper{}
			if err := formClient(rt, tt.template).Send(context.Background(), notify.Message{}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if rt.lastRequest == nil {
				t.Fatal("nothing was sent")
			}
			if got := string(rt.lastBody); got != tt.want {
				t.Errorf("body = %q, want %q", got, tt.want)
			}
			if got := rt.lastRequest.Header.Get("Content-Type"); got != formType {
				t.Errorf("Content-Type = %q", got)
			}
		})
	}
}

func TestFormBuiltInTemplates(t *testing.T) {
	msg := notify.Message{
		Title: "t & u", Body: "a=b", EventType: "test",
		Timestamp: time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC),
	}
	withData := msg
	withData.Data = map[string]any{"service": "api"}
	fields := neturl.Values{
		"event": {"test"}, "message": {"a=b"}, "time": {"2026-01-02T15:04:05Z"}, "title": {"t & u"},
	}
	detailed := neturl.Values{"data": {`{"service":"api"}`}}
	for k, v := range fields {
		detailed[k] = v
	}
	for name, tt := range map[string]struct {
		template string
		msg      notify.Message
		want     neturl.Values
	}{
		"minimal":               {"minimal", withData, fields},
		"detailed with data":    {"detailed", withData, detailed},
		"detailed without data": {"detailed", msg, fields},
	} {
		t.Run(name, func(t *testing.T) {
			rt := &capturingRoundTripper{}
			client := New(Config{URL: validURL, BodyFormat: "form", Template: tt.template}, newTestWrapper(rt))
			if err := client.Send(context.Background(), tt.msg); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got, err := neturl.ParseQuery(string(rt.lastBody))
			if err != nil {
				t.Fatalf("body %q: %v", rt.lastBody, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("fields = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFormRejectsWhatIsNotAnObject(t *testing.T) {
	const notObject = "form payload must be a JSON object"
	for template, want := range map[string]string{
		`["Mk1"]`: notObject, `"Mk1"`: notObject, `12`: notObject, ` null `: notObject, `true`: notObject,
		`Mk1`: "invalid JSON payload", `{"a": "Mk1"`: "invalid JSON payload",
	} {
		rt := &capturingRoundTripper{}
		err := formClient(rt, template).Send(context.Background(), notify.Message{})
		if err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %q", template, err, want)
		}
		if rt.lastRequest != nil {
			t.Errorf("%q: a request was sent", template)
		}
	}
}

func TestFormContentTypeHeader(t *testing.T) {
	for _, value := range []string{formType, formType + "; charset=utf-8", "Application/X-WWW-Form-URLEncoded"} {
		rt := &capturingRoundTripper{}
		client := New(Config{URL: validURL, BodyFormat: "form", Headers: "content-type: " + value}, newTestWrapper(rt))
		if err := client.Send(context.Background(), notify.Message{Body: "x"}); err != nil {
			t.Fatalf("%q: unexpected error: %v", value, err)
		}
		if got := rt.lastRequest.Header.Get("Content-Type"); got != value {
			t.Errorf("Content-Type = %q, want %q", got, value)
		}
	}
}

func TestJSONBodyFormatIsTheDefault(t *testing.T) {
	const body = `{ "b": 1, "a": null }`
	for _, format := range []string{"", "json"} {
		for _, contentType := range []string{"", "text/plain", formType} {
			rt := &capturingRoundTripper{}
			headers, want := "", "application/json"
			if contentType != "" {
				headers, want = "Content-Type: "+contentType, contentType
			}
			client := New(Config{
				URL: validURL, BodyFormat: format, CustomTemplate: body, Headers: headers,
			}, newTestWrapper(rt))
			if err := client.Send(context.Background(), notify.Message{}); err != nil {
				t.Fatalf("%q %q: unexpected error: %v", format, contentType, err)
			}
			if got := string(rt.lastBody); got != body {
				t.Errorf("%q: body = %q", format, got)
			}
			if got := rt.lastRequest.Header.Get("Content-Type"); got != want {
				t.Errorf("%q: Content-Type = %q, want %q", format, got, want)
			}
		}
	}
}

func TestUnusableBodyFormatFailsFromBothConstructors(t *testing.T) {
	const (
		badFormat = `webhook body format must be "json" or "form"`
		conflict  = "webhook Content-Type header does not match the form body format"
	)
	for name, tt := range map[string]struct{ format, headers, key, want string }{
		"other format":      {"Mk1", "", "body_format", badFormat},
		"upper case":        {"Form", "", "body_format", badFormat},
		"padded":            {" form", "", "body_format", badFormat},
		"json type":         {"form", "Content-Type: application/json", "headers", conflict},
		"other type":        {"form", "content-type: text/Mk1", "headers", conflict},
		"unparsable type":   {"form", "Content-Type: " + formType + "; charset", "headers", conflict},
		"format goes first": {"Mk1", "Content-Type: text/plain", "body_format", badFormat},
	} {
		t.Run(name, func(t *testing.T) {
			rt := &capturingRoundTripper{}
			w := newTestWrapper(rt)
			sender, newErr := notify.New("webhook", map[string]any{
				"transport": w, "url": validURL, "body_format": tt.format, "headers": tt.headers,
			})
			if sender != nil {
				t.Error("got a sender with the error")
			}
			sendErr := New(Config{URL: validURL, BodyFormat: tt.format, Headers: tt.headers}, w).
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
			}
			if rt.lastRequest != nil {
				t.Error("a request was sent")
			}
		})
	}
}

func TestRegisterReadsBodyFormat(t *testing.T) {
	sender, err := notify.New("webhook", map[string]any{
		"transport": transport.NewWrapper(), "url": validURL, "body_format": "form",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if client, ok := sender.(*Client); !ok || client.cfg.BodyFormat != "form" {
		t.Error("body_format was not threaded through")
	}
}

func TestFormPUTResendsTheSameBody(t *testing.T) {
	var seen []string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		seen = append(seen, r.Method+" "+string(body))
		// Only the first request fails, so retries end on their own.
		status := http.StatusOK
		if len(seen) == 1 {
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
	client := New(Config{URL: validURL, Method: "PUT", BodyFormat: "form", CustomTemplate: `{"a": "b c"}`}, w)
	if err := client.Send(context.Background(), notify.Message{}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := []string{"PUT a=b+c", "PUT a=b+c"}; !reflect.DeepEqual(seen, want) {
		t.Errorf("requests %q, want %q", seen, want)
	}
}

func TestFormSizeLimitAppliesToTheEncodedBody(t *testing.T) {
	// Fits as JSON, about three times too large as a form.
	msg := notify.Message{Body: strings.Repeat("é", 100*1024)}
	rt := &capturingRoundTripper{}
	if err := New(Config{URL: validURL}, newTestWrapper(rt)).Send(context.Background(), msg); err != nil {
		t.Fatalf("JSON: unexpected error: %v", err)
	}
	rt = &capturingRoundTripper{}
	err := formClient(rt, "").Send(context.Background(), msg)
	if err == nil || !strings.Contains(err.Error(), "request payload exceeds maximum size") {
		t.Fatalf("got %v", err)
	}
	if rt.lastRequest != nil {
		t.Error("a request was sent")
	}
}

func TestFormEchoedBodyTokenIsNotShown(t *testing.T) {
	const token = "tok+en/1=&x9"
	rt := &capturingRoundTripper{statusCode: http.StatusBadRequest}
	client := formClient(rt, `{"token": "`+token+`"}`)
	echo, err := json.Marshal(map[string]string{"message": "bad token=" + neturl.QueryEscape(token)})
	if err != nil {
		t.Fatal(err)
	}
	for _, response := range []string{string(echo), `{"message": "bad ` + token + `"}`} {
		rt.respBody = response
		err := client.Send(context.Background(), notify.Message{})
		if err == nil {
			t.Fatal("expected an error")
		}
		if string(rt.lastBody) != "token="+neturl.QueryEscape(token) {
			t.Fatalf("body = %q", rt.lastBody)
		}
		for _, secret := range []string{token, neturl.QueryEscape(token)} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error shows %q: %v", secret, err)
			}
		}
	}
}
