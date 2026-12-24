package notifiarr

import (
	"errors"
	"slices"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

func TestRegister_EveryConfigKeyReachesConfig(t *testing.T) {
	w := transport.NewWrapper()
	sender, err := notify.New("notifiarr", map[string]any{
		"transport":       w,
		"api_key":         testKey,
		"channel_id":      testChannel,
		"name":            "My App",
		"color":           "FF0000",
		"base_url":        "https://proxy.example.test",
		"template":        "custom",
		"custom_template": `{"discord":{"text":{"description":"x"}}}`,
	})
	if err != nil {
		t.Fatalf(`notify.New("notifiarr", ...) returned error: %v`, err)
	}
	client, ok := sender.(*Client)
	if !ok {
		t.Fatalf("expected *notifiarr.Client, got %T", sender)
	}
	want := Config{
		APIKey:         testKey,
		ChannelID:      testChannel,
		Name:           "My App",
		Color:          "FF0000",
		BaseURL:        "https://proxy.example.test",
		Template:       "custom",
		CustomTemplate: `{"discord":{"text":{"description":"x"}}}`,
	}
	if client.cfg != want {
		t.Errorf("got config %+v, want %+v", client.cfg, want)
	}
	if client.wrapper != w {
		t.Error("transport was not threaded through")
	}
}

// A Discord ID does not fit in a float64, so only a string is taken.
func TestRegister_NumericChannelIDIsRejected(t *testing.T) {
	sender, err := notify.New("notifiarr", map[string]any{
		"transport":  transport.NewWrapper(),
		"api_key":    testKey,
		"channel_id": float64(735481457153277994),
	})
	var settingErr *notify.SettingError
	if !errors.As(err, &settingErr) || settingErr.Key != "channel_id" || sender != nil {
		t.Errorf("got sender %v and error %v, want a *notify.SettingError for channel_id", sender, err)
	}
}

func TestRegister_BadTransportReturnsErrorNotPanic(t *testing.T) {
	const want = `notifiarr: config["transport"] must be a non-nil *transport.Wrapper`
	for name, cfg := range map[string]map[string]any{
		"nil config": nil,
		"missing":    {"api_key": testKey},
		"nil":        {"transport": (*transport.Wrapper)(nil)},
		"wrong type": {"transport": "wrapper"},
	} {
		sender, err := notify.New("notifiarr", cfg)
		if err == nil || err.Error() != want {
			t.Errorf("%s: got error %v, want %q", name, err, want)
		}
		if sender != nil {
			t.Errorf("%s: expected a nil Sender, got %#v", name, sender)
		}
	}
}

func TestRegister_RegisteredUnderExpectedName(t *testing.T) {
	if types := notify.RegisteredTypes(); !slices.Contains(types, "notifiarr") {
		t.Errorf(`expected "notifiarr" registered, got %v`, types)
	}
}
