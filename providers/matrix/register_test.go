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
		"base_url":        testHomeserver,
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
		BaseURL:        testHomeserver,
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

func TestRegister_OldHomeserverURLKeyReturnsError(t *testing.T) {
	const want = `matrix: config["homeserver_url"] was renamed to config["base_url"]`
	for name, config := range map[string]map[string]any{
		"alone":         {"homeserver_url": testHomeserver},
		"with base_url": {"homeserver_url": testHomeserver, "base_url": testHomeserver},
		"empty":         {"homeserver_url": "", "base_url": testHomeserver},
		"nil":           {"homeserver_url": nil},
		"not a string":  {"homeserver_url": 1},
	} {
		config["transport"] = transport.NewWrapper()
		sender, err := notify.New("matrix", config)
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", name, err, want)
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

func TestRegister_Encryption(t *testing.T) {
	enc := &fakeEncryptor{}
	for name, tt := range map[string]struct {
		config  map[string]any
		encrypt bool
		enc     Encryptor
	}{
		"absent":                {map[string]any{}, false, nil},
		"on":                    {map[string]any{"encrypt": true, "encryptor": enc}, true, enc},
		"configured but off":    {map[string]any{"encrypt": false, "encryptor": enc}, false, enc},
		"encryptor alone":       {map[string]any{"encryptor": enc}, false, enc},
		"off without encryptor": {map[string]any{"encrypt": false}, false, nil},
	} {
		tt.config["transport"] = transport.NewWrapper()
		tt.config["base_url"] = testHomeserver
		tt.config["room_id"] = testRoomID
		tt.config["access_token"] = testToken
		sender, err := notify.New("matrix", tt.config)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := sender.(*Client).cfg; got.Encrypt != tt.encrypt || got.Encryptor != tt.enc {
			t.Errorf("%s: config was not threaded through", name)
		}
	}
}

func TestRegister_BadEncryptionReturnsError(t *testing.T) {
	const (
		notBool      = `matrix: config["encrypt"] must be a bool`
		notEncryptor = `matrix: config["encryptor"] must be a non-nil matrix.Encryptor`
		missing      = `matrix: config["encryptor"] is required when config["encrypt"] is true`
	)
	for name, tt := range map[string]struct {
		config map[string]any
		want   string
	}{
		"encrypt nil":           {map[string]any{"encrypt": nil}, notBool},
		"encrypt string":        {map[string]any{"encrypt": "true"}, notBool},
		"encrypt number":        {map[string]any{"encrypt": 1}, notBool},
		"encryptor nil":         {map[string]any{"encryptor": nil}, notEncryptor},
		"encryptor typed nil":   {map[string]any{"encryptor": (*fakeEncryptor)(nil)}, notEncryptor},
		"encryptor wrong type":  {map[string]any{"encryptor": "zzsecret"}, notEncryptor},
		"encryptor bad but off": {map[string]any{"encrypt": false, "encryptor": 1}, notEncryptor},
		"on without encryptor":  {map[string]any{"encrypt": true}, missing},
		"encryptor nil func":    {map[string]any{"encryptor": funcEncryptor(nil)}, notEncryptor},
		"encryptor nil map":     {map[string]any{"encryptor": mapEncryptor(nil)}, notEncryptor},
	} {
		tt.config["transport"] = transport.NewWrapper()
		sender, err := notify.New("matrix", tt.config)
		if err == nil || err.Error() != tt.want {
			t.Errorf("%s: want %q, got %v", name, tt.want, err)
		}
		if sender != nil {
			t.Errorf("%s: expected a nil Sender", name)
		}
	}
}
