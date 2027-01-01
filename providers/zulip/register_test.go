package zulip

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

func TestRegister_NewReturnsWorkingSender(t *testing.T) {
	w := transport.NewWrapper()

	for mode, want := range map[string]Config{
		"channel": {Channel: testChannel},
		"direct":  {Recipients: []string{"ops@example.com", "oncall@example.com"}},
	} {
		want.BaseURL = testBaseURL
		want.BotEmail = testBotEmail
		want.APIKey = testAPIKey
		want.Topic = "Alerts"
		want.Template = "custom"
		want.CustomTemplate = `{"content": "x"}`

		config := map[string]any{
			"transport":       w,
			"base_url":        want.BaseURL,
			"bot_email":       want.BotEmail,
			"api_key":         want.APIKey,
			"topic":           want.Topic,
			"template":        want.Template,
			"custom_template": want.CustomTemplate,
		}
		if want.Channel != "" {
			config["channel"] = want.Channel
		}
		if want.Recipients != nil {
			config["recipients"] = want.Recipients
		}

		sender, err := notify.New("zulip", config)
		if err != nil {
			t.Fatalf("%s: notify.New(\"zulip\", ...) returned error: %v", mode, err)
		}
		client, ok := sender.(*Client)
		if !ok {
			t.Fatalf("%s: expected *zulip.Client, got %T", mode, sender)
		}
		if !reflect.DeepEqual(client.cfg, want) {
			t.Errorf("%s: config not threaded through: got %#v, want %#v", mode, client.cfg, want)
		}
		if client.wrapper != w {
			t.Errorf("%s: transport not threaded through", mode)
		}
	}
}

func TestRegister_MissingOrNilTransportReturnsErrorNotPanic(t *testing.T) {
	for name, cfg := range map[string]map[string]any{
		"missing": {
			"base_url":  testBaseURL,
			"bot_email": testBotEmail,
			"api_key":   testAPIKey,
			"channel":   testChannel,
		},
		"nil": {
			"transport": (*transport.Wrapper)(nil),
		},
		"wrong_type": {
			"transport": "Mk1-not-a-wrapper",
		},
	} {
		sender, err := notify.New("zulip", cfg)
		if err == nil {
			t.Fatalf("%s: expected an error", name)
		}
		if sender != nil {
			t.Fatalf("%s: expected a nil Sender on error, got %#v", name, sender)
		}
		var settingErr *notify.SettingError
		if !errors.As(err, &settingErr) || settingErr.Provider != "zulip" || settingErr.Key != "transport" {
			t.Errorf("%s: got %v, want *notify.SettingError for zulip.transport", name, err)
		}
		if strings.Contains(err.Error(), "Mk1") {
			t.Errorf("%s: error quotes rejected value: %v", name, err)
		}
	}
}

func TestRegister_WrongTypesAndUnknownKeys(t *testing.T) {
	w := transport.NewWrapper()
	base := func() map[string]any {
		return map[string]any{
			"transport": w,
			"base_url":  testBaseURL,
			"bot_email": testBotEmail,
			"api_key":   testAPIKey,
			"channel":   testChannel,
		}
	}

	// Unknown keys are ignored (matching sibling providers).
	withUnknown := base()
	withUnknown["unknown_future_key"] = "ignored"
	if _, err := notify.New("zulip", withUnknown); err != nil {
		t.Fatalf("unknown key should be ignored, got: %v", err)
	}

	for key, badValue := range map[string]any{
		"base_url":        123,
		"bot_email":       []string{"Mk1@example.test"},
		"api_key":         true,
		"channel":         42,
		"recipients":      "Mk1@example.test",
		"topic":           99,
		"template":        1,
		"custom_template": []string{"Mk1"},
	} {
		cfg := base()
		cfg[key] = badValue
		sender, err := notify.New("zulip", cfg)
		var settingErr *notify.SettingError
		if !errors.As(err, &settingErr) || settingErr.Provider != "zulip" || settingErr.Key != key {
			t.Errorf("%s: got %v, want *notify.SettingError for zulip.%s", key, err, key)
		}
		if sender != nil {
			t.Errorf("%s: expected nil sender on error", key)
		}
		if err != nil && strings.Contains(err.Error(), "Mk1") {
			t.Errorf("%s: error quotes rejected value: %v", key, err)
		}
	}
}

func TestRegister_InvalidConfigRejectedWithoutQuotingValue(t *testing.T) {
	w := transport.NewWrapper()
	base := func() map[string]any {
		return map[string]any{
			"transport": w,
			"base_url":  testBaseURL,
			"bot_email": testBotEmail,
			"api_key":   testAPIKey,
			"channel":   testChannel,
		}
	}

	tests := []struct {
		name    string
		mutate  func(map[string]any)
		wantKey string
	}{
		{"missing base_url", func(c map[string]any) { delete(c, "base_url") }, "base_url"},
		{"invalid base_url", func(c map[string]any) { c["base_url"] = "ftp://Mk1.example.test" }, "base_url"},
		{"missing bot_email", func(c map[string]any) { delete(c, "bot_email") }, "bot_email"},
		{"colon bot_email", func(c map[string]any) { c["bot_email"] = "Mk1:bot@example.test" }, "bot_email"},
		{"missing api_key", func(c map[string]any) { delete(c, "api_key") }, "api_key"},
		{"control api_key", func(c map[string]any) { c["api_key"] = "Mk1\nsecret" }, "api_key"},
		{"neither channel nor recipients", func(c map[string]any) { delete(c, "channel") }, "channel"},
		{"both channel and recipients", func(c map[string]any) { c["recipients"] = []string{"ops@example.com"} }, "channel"},
		{"zero recipient id", func(c map[string]any) {
			delete(c, "channel")
			c["recipients"] = []string{"0"}
		}, "recipients"},
		{"bare recipient", func(c map[string]any) {
			delete(c, "channel")
			c["recipients"] = []string{"Mk1"}
		}, "recipients"},
		{"mixed recipients", func(c map[string]any) {
			delete(c, "channel")
			c["recipients"] = []string{"9", "Mk1@example.com"}
		}, "recipients"},
		{"control topic", func(c map[string]any) { c["topic"] = "Mk1\nAlerts" }, "topic"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(cfg)
			sender, err := notify.New("zulip", cfg)
			var settingErr *notify.SettingError
			if !errors.As(err, &settingErr) || settingErr.Provider != "zulip" || settingErr.Key != tt.wantKey {
				t.Fatalf("got %v, want *notify.SettingError for zulip.%s", err, tt.wantKey)
			}
			if sender != nil {
				t.Fatalf("expected nil sender on error, got %#v", sender)
			}
			if strings.Contains(err.Error(), "Mk1") {
				t.Fatalf("error quotes rejected value: %v", err)
			}
		})
	}
}

func TestRegister_RegisteredUnderExpectedName(t *testing.T) {
	if !slices.Contains(notify.RegisteredTypes(), "zulip") {
		t.Errorf("expected %q registered, got %v", "zulip", notify.RegisteredTypes())
	}
}

func TestRegister_DescriptionMatchesSpec(t *testing.T) {
	d, ok := notify.Describe("zulip")
	if !ok {
		t.Fatal("notify.Describe(\"zulip\") returned ok=false")
	}
	if d.Name != "zulip" || d.DisplayName != "Zulip" {
		t.Errorf("Name=%q DisplayName=%q, want zulip / Zulip", d.Name, d.DisplayName)
	}
	if !slices.Equal(d.Categories, []notify.Category{notify.CategoryChat}) {
		t.Errorf("Categories=%v, want [chat]", d.Categories)
	}
	if d.Connection != notify.ConnectionHTTP {
		t.Errorf("Connection=%q, want %q", d.Connection, notify.ConnectionHTTP)
	}
	if !d.SelfHosted {
		t.Error("SelfHosted=false, want true")
	}
	if !reflect.DeepEqual(d.ExactlyOne, [][]string{{"channel", "recipients"}}) {
		t.Errorf("ExactlyOne=%v, want [[channel recipients]]", d.ExactlyOne)
	}

	wantOrder := []string{
		"transport", "base_url", "bot_email", "api_key",
		"channel", "recipients", "topic", "template", "custom_template",
	}
	gotOrder := make([]string, len(d.Settings))
	byKey := make(map[string]notify.Setting, len(d.Settings))
	for i, s := range d.Settings {
		gotOrder[i] = s.Key
		byKey[s.Key] = s
	}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("settings order = %v, want %v", gotOrder, wantOrder)
	}

	if !byKey["api_key"].Secret || !byKey["api_key"].Required {
		t.Errorf("api_key flags: %+v", byKey["api_key"])
	}
	if !byKey["template"].Advanced || !byKey["template"].Destination {
		t.Errorf("template flags: %+v", byKey["template"])
	}
	if !byKey["custom_template"].Advanced || !byKey["custom_template"].Destination {
		t.Errorf("custom_template flags: %+v", byKey["custom_template"])
	}
}
