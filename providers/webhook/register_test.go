package webhook

import (
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

func TestRegister_NewReturnsWorkingSender(t *testing.T) {
	w := transport.NewWrapper()

	sender, err := notify.New("webhook", map[string]any{
		"transport": w,
		"url":       "https://example.com/hook",
		"headers":   "X-Api-Key: not-a-real-key",
		"method":    "PUT",
	})
	if err != nil {
		t.Fatalf("notify.New(\"webhook\", ...) returned error: %v", err)
	}

	client, ok := sender.(*Client)
	if !ok {
		t.Fatalf("expected *webhook.Client, got %T", sender)
	}
	if client.cfg.URL != "https://example.com/hook" {
		t.Errorf("expected config to be threaded through, got %#v", client.cfg)
	}
	if client.cfg.Headers != "X-Api-Key: not-a-real-key" || client.cfg.Method != "PUT" {
		t.Error("headers or method were not threaded through")
	}
}

func TestRegister_MissingTransportReturnsErrorNotPanic(t *testing.T) {
	sender, err := notify.New("webhook", map[string]any{
		"url": "https://example.com/hook",
	})
	if err == nil {
		t.Fatal("expected an error when config[\"transport\"] is missing")
	}
	if sender != nil {
		t.Fatalf("expected a nil Sender on error, got %#v", sender)
	}
}

func TestRegister_RegisteredUnderExpectedName(t *testing.T) {
	found := false
	for _, name := range notify.RegisteredTypes() {
		if name == "webhook" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected %q registered in notify.RegisteredTypes(), got %v", "webhook", notify.RegisteredTypes())
	}
}
