package gotify

import (
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

func TestRegister_NewReturnsWorkingSender(t *testing.T) {
	w := transport.NewWrapper()

	sender, err := notify.New("gotify", map[string]any{
		"transport": w,
		"base_url":  "https://gotify.example.com",
		"token":     "abc123",
	})
	if err != nil {
		t.Fatalf("notify.New(\"gotify\", ...) returned error: %v", err)
	}

	client, ok := sender.(*Client)
	if !ok {
		t.Fatalf("expected *gotify.Client, got %T", sender)
	}
	if client.cfg.BaseURL != "https://gotify.example.com" || client.cfg.Token != "abc123" {
		t.Errorf("expected config to be threaded through, got %#v", client.cfg)
	}
}

func TestRegister_MissingTransportReturnsErrorNotPanic(t *testing.T) {
	sender, err := notify.New("gotify", map[string]any{
		"base_url": "https://gotify.example.com",
	})
	if err == nil {
		t.Fatal("expected an error when config[\"transport\"] is missing")
	}
	if sender != nil {
		t.Fatalf("expected a nil Sender on error, got %#v", sender)
	}
}

func TestRegister_OldURLKeyReturnsError(t *testing.T) {
	const want = `gotify: config["url"] was renamed to config["base_url"]`
	for name, config := range map[string]map[string]any{
		"alone":         {"url": "https://gotify.example.com/message"},
		"with base_url": {"url": "https://gotify.example.com/message", "base_url": "https://gotify.example.com"},
		"empty":         {"url": "", "base_url": "https://gotify.example.com"},
		"nil":           {"url": nil},
		"not a string":  {"url": 1},
	} {
		config["transport"] = transport.NewWrapper()
		sender, err := notify.New("gotify", config)
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", name, err, want)
		}
		if sender != nil {
			t.Errorf("%s: expected a nil Sender", name)
		}
	}
}

func TestRegister_RegisteredUnderExpectedName(t *testing.T) {
	found := false
	for _, name := range notify.RegisteredTypes() {
		if name == "gotify" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected %q registered in notify.RegisteredTypes(), got %v", "gotify", notify.RegisteredTypes())
	}
}
