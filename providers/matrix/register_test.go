package matrix

import (
	"slices"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

func TestRegister_NewReturnsWorkingSender(t *testing.T) {
	w := transport.NewWrapper()

	sender, err := notify.New("matrix", map[string]any{
		"transport":       w,
		"homeserver_url":  testHomeserver,
		"room_id":         testRoomID,
		"access_token":    testToken,
		"msg_type":        "m.notice",
		"template":        "custom",
		"custom_template": `{"message": "x"}`,
	})
	if err != nil {
		t.Fatalf("notify.New(\"matrix\", ...) returned error: %v", err)
	}

	client, ok := sender.(*Client)
	if !ok {
		t.Fatalf("expected *matrix.Client, got %T", sender)
	}
	want := Config{
		HomeserverURL:  testHomeserver,
		RoomID:         testRoomID,
		AccessToken:    testToken,
		MsgType:        "m.notice",
		Template:       "custom",
		CustomTemplate: `{"message": "x"}`,
	}
	if client.cfg != want {
		t.Error("config was not threaded through")
	}
	if client.wrapper != w {
		t.Error("transport was not threaded through")
	}
}

func TestRegister_BadTransportReturnsErrorNotPanic(t *testing.T) {
	const want = `matrix: config["transport"] must be a non-nil *transport.Wrapper`
	for name, cfg := range map[string]map[string]any{
		"missing":    {"room_id": testRoomID},
		"nil":        {"transport": (*transport.Wrapper)(nil)},
		"wrong type": {"transport": "not a wrapper"},
	} {
		sender, err := notify.New("matrix", cfg)
		if err == nil || err.Error() != want {
			t.Errorf("%s: want %q, got %v", name, want, err)
		}
		if sender != nil {
			t.Errorf("%s: expected a nil Sender", name)
		}
	}
}

func TestRegister_RegisteredUnderExpectedName(t *testing.T) {
	if !slices.Contains(notify.RegisteredTypes(), "matrix") {
		t.Errorf("expected %q registered, got %v", "matrix", notify.RegisteredTypes())
	}
}
