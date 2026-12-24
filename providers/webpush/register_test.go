package webpush

import (
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

func TestRegister_NewReturnsWorkingSender(t *testing.T) {
	w := transport.NewWrapper()
	want := validConfig(t)
	want.TTL, want.Urgency, want.Topic = 3600, "high", "my-topic"

	sender, err := notify.New("webpush", map[string]any{
		"transport":         w,
		"vapid_public_key":  want.VAPIDPublicKey,
		"vapid_private_key": want.VAPIDPrivateKey,
		"vapid_subject":     want.VAPIDSubject,
		"endpoint":          want.Endpoint,
		"p256dh":            want.P256dh,
		"auth":              want.Auth,
		"ttl":               want.TTL,
		"urgency":           want.Urgency,
		"topic":             want.Topic,
	})
	if err != nil {
		t.Fatalf("notify.New(\"webpush\", ...) returned error: %v", err)
	}

	client, ok := sender.(*Client)
	if !ok {
		t.Fatalf("expected *webpush.Client, got %T", sender)
	}
	if client.cfg != want {
		t.Errorf("expected config to be threaded through, got %#v, want %#v", client.cfg, want)
	}
}

func TestRegister_TTLAcceptsFloat64FromJSONStyleDecode(t *testing.T) {
	w := transport.NewWrapper()

	cfg := validConfig(t)

	sender, err := notify.New("webpush", map[string]any{
		"transport":         w,
		"vapid_public_key":  cfg.VAPIDPublicKey,
		"vapid_private_key": cfg.VAPIDPrivateKey,
		"vapid_subject":     cfg.VAPIDSubject,
		"endpoint":          cfg.Endpoint,
		"p256dh":            cfg.P256dh,
		"auth":              cfg.Auth,
		"ttl":               float64(7200),
	})
	if err != nil {
		t.Fatalf("notify.New(\"webpush\", ...) returned error: %v", err)
	}
	client, ok := sender.(*Client)
	if !ok {
		t.Fatalf("expected *webpush.Client, got %T", sender)
	}
	if client.cfg.TTL != 7200 {
		t.Errorf("expected TTL 7200 threaded through from a float64 config value, got %d", client.cfg.TTL)
	}
}

func TestRegister_MissingTransportReturnsErrorNotPanic(t *testing.T) {
	sender, err := notify.New("webpush", map[string]any{
		"vapid_public_key": "pub-key",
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
		if name == "webpush" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected %q registered in notify.RegisteredTypes(), got %v", "webpush", notify.RegisteredTypes())
	}
}
