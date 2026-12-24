package all

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProvidersReportStatusOnly(t *testing.T) {
	server := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := json.Marshal(map[string]string{"description": "no route for " + r.URL.Path})
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Body:       io.NopCloser(strings.NewReader(string(body))),
			Header:     make(http.Header),
		}, nil
	})
	wrapper := transport.NewWrapper(
		transport.WithURLValidator(func(raw string, _ bool) (string, error) { return raw, nil }),
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: server} }),
	)

	for name, config := range map[string]map[string]any{
		"telegram": {"bot_token": "0000:FAKE-NotARealBotToken", "chat_id": "42"},
		"discord":  {"webhook_url": "https://discord.com/api/webhooks/000000/FAKE-NOT-A-REAL-SECRET"},
		"slack":    {"webhook_url": "https://hooks.slack.com/services/T-FAKE-TEST/B-FAKE-TEST/FAKE-NOT-A-REAL-SECRET"},
		"matrix": {
			"homeserver_url": "https://matrix.example.org",
			"room_id":        "!not-a-real-room:example.org",
			"access_token":   "not-a-real-token",
		},
	} {
		config["transport"] = wrapper
		sender, err := notify.New(name, config)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		err = sender.Send(context.Background(), notify.Message{Title: "t", Body: "b"})
		const want = "failed to send webhook: provider returned status 404"
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", name, err, want)
		}
	}
}
