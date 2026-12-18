package pinglet

import (
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

func TestRegister_NewReturnsWorkingSender(t *testing.T) {
	w := transport.NewWrapper()

	sender, err := notify.New("pinglet", map[string]any{
		"transport":       w,
		"namespace":       "acme",
		"topic":           "alerts",
		"api_key":         testKey,
		"base_url":        "https://pinglet.example.test",
		"priority":        "urgent",
		"level":           "error",
		"template":        "custom",
		"custom_template": `{"message": "x"}`,
	})
	if err != nil {
		t.Fatalf("notify.New(\"pinglet\", ...) returned error: %v", err)
	}

	client, ok := sender.(*Client)
	if !ok {
		t.Fatalf("expected *pinglet.Client, got %T", sender)
	}
	want := Config{
		Namespace:      "acme",
		Topic:          "alerts",
		APIKey:         testKey,
		BaseURL:        "https://pinglet.example.test",
		Priority:       "urgent",
		Level:          "error",
		Template:       "custom",
		CustomTemplate: `{"message": "x"}`,
	}
	if client.cfg != want {
		t.Errorf("expected config to be threaded through, got %#v", client.cfg)
	}
}

func TestRegister_MissingOrNilTransportReturnsErrorNotPanic(t *testing.T) {
	for name, cfg := range map[string]map[string]any{
		"missing": {"namespace": "acme"},
		"nil":     {"transport": (*transport.Wrapper)(nil)},
	} {
		sender, err := notify.New("pinglet", cfg)
		if err == nil {
			t.Fatalf("%s: expected an error", name)
		}
		if sender != nil {
			t.Fatalf("%s: expected a nil Sender on error, got %#v", name, sender)
		}
	}
}

func TestRegister_RegisteredUnderExpectedName(t *testing.T) {
	for _, name := range notify.RegisteredTypes() {
		if name == "pinglet" {
			return
		}
	}
	t.Errorf("expected %q registered, got %v", "pinglet", notify.RegisteredTypes())
}
