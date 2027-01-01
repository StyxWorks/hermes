package twilio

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
		"from": {
			From: testFrom,
		},
		"messaging_service": {
			MessagingServiceSID: testMessagingServiceSID,
		},
		"api_key": {
			APIKeySID: testAPIKeySID,
			From:      testFrom,
		},
	} {
		want.AccountSID = testAccountSID
		want.AuthToken = testAuthToken
		want.To = testTo
		want.BaseURL = "https://twilio.example.test"
		want.Template = "custom"
		want.CustomTemplate = `{"body": "x"}`

		config := map[string]any{
			"transport":       w,
			"account_sid":     want.AccountSID,
			"auth_token":      want.AuthToken,
			"to":              want.To,
			"base_url":        want.BaseURL,
			"template":        want.Template,
			"custom_template": want.CustomTemplate,
		}
		if want.APIKeySID != "" {
			config["api_key_sid"] = want.APIKeySID
		}
		if want.From != "" {
			config["from"] = want.From
		}
		if want.MessagingServiceSID != "" {
			config["messaging_service_sid"] = want.MessagingServiceSID
		}

		sender, err := notify.New("twilio", config)
		if err != nil {
			t.Fatalf("%s: notify.New(\"twilio\", ...) returned error: %v", mode, err)
		}
		client, ok := sender.(*Client)
		if !ok {
			t.Fatalf("%s: expected *twilio.Client, got %T", mode, sender)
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
			"account_sid": testAccountSID,
			"auth_token":  testAuthToken,
			"from":        testFrom,
			"to":          testTo,
		},
		"nil": {
			"transport": (*transport.Wrapper)(nil),
		},
		"wrong_type": {
			"transport": "Mk1-not-a-wrapper",
		},
	} {
		sender, err := notify.New("twilio", cfg)
		if err == nil {
			t.Fatalf("%s: expected an error", name)
		}
		if sender != nil {
			t.Fatalf("%s: expected a nil Sender on error, got %#v", name, sender)
		}
		var settingErr *notify.SettingError
		if !errors.As(err, &settingErr) || settingErr.Provider != "twilio" || settingErr.Key != "transport" {
			t.Errorf("%s: got %v, want *notify.SettingError for twilio.transport", name, err)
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
			"transport":   w,
			"account_sid": testAccountSID,
			"auth_token":  testAuthToken,
			"from":        testFrom,
			"to":          testTo,
		}
	}

	// Unknown keys are ignored (matching sibling providers).
	withUnknown := base()
	withUnknown["unknown_future_key"] = "ignored"
	if _, err := notify.New("twilio", withUnknown); err != nil {
		t.Fatalf("unknown key should be ignored, got: %v", err)
	}

	for key, badValue := range map[string]any{
		"account_sid":           123,
		"auth_token":            true,
		"api_key_sid":           []string{"Mk1"},
		"from":                  42,
		"messaging_service_sid": 99,
		"to":                    []string{"Mk1"},
		"base_url":              123,
		"template":              1,
		"custom_template":       []string{"Mk1"},
	} {
		cfg := base()
		cfg[key] = badValue
		sender, err := notify.New("twilio", cfg)
		var settingErr *notify.SettingError
		if !errors.As(err, &settingErr) || settingErr.Provider != "twilio" || settingErr.Key != key {
			t.Errorf("%s: got %v, want *notify.SettingError for twilio.%s", key, err, key)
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
			"transport":   w,
			"account_sid": testAccountSID,
			"auth_token":  testAuthToken,
			"from":        testFrom,
			"to":          testTo,
		}
	}

	tests := []struct {
		name    string
		mutate  func(map[string]any)
		wantKey string
	}{
		{"invalid base_url", func(c map[string]any) { c["base_url"] = "ftp://Mk1.example.test" }, "base_url"},
		{"missing account_sid", func(c map[string]any) { delete(c, "account_sid") }, "account_sid"},
		{"invalid account_sid", func(c map[string]any) { c["account_sid"] = "AC0000Mk1" }, "account_sid"},
		{"missing auth_token", func(c map[string]any) { delete(c, "auth_token") }, "auth_token"},
		{"control auth_token", func(c map[string]any) { c["auth_token"] = "Mk1\nsecret" }, "auth_token"},
		{"invalid api_key_sid", func(c map[string]any) { c["api_key_sid"] = "SK0000Mk1" }, "api_key_sid"},
		{"neither from nor messaging_service_sid", func(c map[string]any) { delete(c, "from") }, "from"},
		{"both from and messaging_service_sid", func(c map[string]any) { c["messaging_service_sid"] = testMessagingServiceSID }, "from"},
		{"invalid from", func(c map[string]any) { c["from"] = "Mk1!" }, "from"},
		{"invalid messaging_service_sid", func(c map[string]any) {
			delete(c, "from")
			c["messaging_service_sid"] = "MG0000Mk1"
		}, "messaging_service_sid"},
		{"missing to", func(c map[string]any) { delete(c, "to") }, "to"},
		{"invalid to", func(c map[string]any) { c["to"] = "Mk1Ops" }, "to"},
		{"mismatched whatsapp prefix", func(c map[string]any) { c["to"] = testWATo }, "to"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(cfg)
			sender, err := notify.New("twilio", cfg)
			var settingErr *notify.SettingError
			if !errors.As(err, &settingErr) || settingErr.Provider != "twilio" || settingErr.Key != tt.wantKey {
				t.Fatalf("got %v, want *notify.SettingError for twilio.%s", err, tt.wantKey)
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
	if !slices.Contains(notify.RegisteredTypes(), "twilio") {
		t.Errorf("expected %q registered, got %v", "twilio", notify.RegisteredTypes())
	}
}

func TestRegister_DescriptionMatchesSpec(t *testing.T) {
	d, ok := notify.Describe("twilio")
	if !ok {
		t.Fatal("notify.Describe(\"twilio\") returned ok=false")
	}
	if d.Name != "twilio" || d.DisplayName != "Twilio" {
		t.Errorf("Name=%q DisplayName=%q, want twilio / Twilio", d.Name, d.DisplayName)
	}
	if !slices.Equal(d.Categories, []notify.Category{notify.CategorySMS}) {
		t.Errorf("Categories=%v, want [sms]", d.Categories)
	}
	if d.Connection != notify.ConnectionHTTP {
		t.Errorf("Connection=%q, want %q", d.Connection, notify.ConnectionHTTP)
	}
	if d.SelfHosted {
		t.Error("SelfHosted=true, want false")
	}
	if !reflect.DeepEqual(d.ExactlyOne, [][]string{{"from", "messaging_service_sid"}}) {
		t.Errorf("ExactlyOne=%v, want [[from messaging_service_sid]]", d.ExactlyOne)
	}

	wantOrder := []string{
		"transport", "account_sid", "auth_token", "api_key_sid",
		"from", "messaging_service_sid", "to", "base_url",
		"template", "custom_template",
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

	if !byKey["account_sid"].Required || !byKey["account_sid"].Destination || byKey["account_sid"].Secret {
		t.Errorf("account_sid flags: %+v", byKey["account_sid"])
	}
	if !byKey["auth_token"].Required || !byKey["auth_token"].Secret || byKey["auth_token"].Destination {
		t.Errorf("auth_token flags: %+v", byKey["auth_token"])
	}
	if !byKey["api_key_sid"].Advanced || byKey["api_key_sid"].Required || byKey["api_key_sid"].Secret || byKey["api_key_sid"].Destination {
		t.Errorf("api_key_sid flags: %+v", byKey["api_key_sid"])
	}
	if byKey["from"].Required || !byKey["from"].Destination || byKey["from"].Secret {
		t.Errorf("from flags: %+v", byKey["from"])
	}
	if byKey["messaging_service_sid"].Required || !byKey["messaging_service_sid"].Destination || byKey["messaging_service_sid"].Secret {
		t.Errorf("messaging_service_sid flags: %+v", byKey["messaging_service_sid"])
	}
	if !byKey["to"].Required || !byKey["to"].Destination || byKey["to"].Secret {
		t.Errorf("to flags: %+v", byKey["to"])
	}
	if byKey["base_url"].Type != notify.InputURL || !byKey["base_url"].Destination || !byKey["base_url"].Advanced || byKey["base_url"].Default != defaultBaseURL {
		t.Errorf("base_url flags: %+v", byKey["base_url"])
	}
	if !byKey["template"].Advanced || byKey["template"].Destination {
		t.Errorf("template flags: %+v", byKey["template"])
	}
	if !byKey["custom_template"].Advanced || byKey["custom_template"].Destination {
		t.Errorf("custom_template flags: %+v", byKey["custom_template"])
	}
}
