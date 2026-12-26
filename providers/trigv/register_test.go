package trigv

import (
	"slices"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

func TestRegister_NewReturnsWorkingSender(t *testing.T) {
	w := transport.NewWrapper()

	sender, err := notify.New("trigv", map[string]any{
		"transport":        w,
		"channel":          "ops-alerts",
		"api_key":          testKey,
		"base_url":         "https://trigv.example.test",
		"level":            "error",
		"delivery_urgency": "time_sensitive",
		"template":         "custom",
		"custom_template":  `{"message": "x"}`,
	})
	if err != nil {
		t.Fatalf("notify.New(\"trigv\", ...) returned error: %v", err)
	}

	client, ok := sender.(*Client)
	if !ok {
		t.Fatalf("expected *trigv.Client, got %T", sender)
	}
	want := Config{
		APIKey:          testKey,
		Channel:         "ops-alerts",
		BaseURL:         "https://trigv.example.test",
		Level:           "error",
		DeliveryUrgency: "time_sensitive",
		Template:        "custom",
		CustomTemplate:  `{"message": "x"}`,
	}
	if client.cfg != want {
		t.Error("config was not threaded through")
	}
	if client.wrapper != w {
		t.Error("transport was not threaded through")
	}
}

func TestRegister_MissingOrNilTransportReturnsErrorNotPanic(t *testing.T) {
	for name, cfg := range map[string]map[string]any{
		"missing": {"channel": "general"},
		"nil":     {"transport": (*transport.Wrapper)(nil)},
	} {
		sender, err := notify.New("trigv", cfg)
		if err == nil {
			t.Fatalf("%s: expected an error", name)
		}
		if sender != nil {
			t.Fatalf("%s: expected a nil Sender on error", name)
		}
	}
}

func TestRegister_RegisteredUnderExpectedName(t *testing.T) {
	if !slices.Contains(notify.RegisteredTypes(), "trigv") {
		t.Errorf("expected %q registered, got %v", "trigv", notify.RegisteredTypes())
	}
}
