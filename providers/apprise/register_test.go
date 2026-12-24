package apprise

import (
	"reflect"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

// Stateful and stateless settings exclude each other, so each mode is built on
// its own.
func TestRegister_NewReturnsWorkingSender(t *testing.T) {
	w := transport.NewWrapper()

	for mode, want := range map[string]Config{
		"stateful":  {ConfigKey: "mykey"},
		"stateless": {URLs: []string{"discord://token@id"}},
	} {
		want.BaseURL = "https://apprise.example.test"
		want.Tag = "devops"
		want.NotifyType = "success"
		want.Format = "markdown"
		want.BasicAuthUser = testUser
		want.BasicAuthPassword = testPass
		want.Template = "custom"
		want.CustomTemplate = `{"body": "x"}`
		config := map[string]any{
			"transport":           w,
			"base_url":            want.BaseURL,
			"tag":                 want.Tag,
			"notify_type":         want.NotifyType,
			"format":              want.Format,
			"basic_auth_user":     want.BasicAuthUser,
			"basic_auth_password": want.BasicAuthPassword,
			"template":            want.Template,
			"custom_template":     want.CustomTemplate,
		}
		if want.ConfigKey != "" {
			config["config_key"] = want.ConfigKey
		}
		if want.URLs != nil {
			config["urls"] = want.URLs
		}

		sender, err := notify.New("apprise", config)
		if err != nil {
			t.Fatalf("%s: notify.New(\"apprise\", ...) returned error: %v", mode, err)
		}
		client, ok := sender.(*Client)
		if !ok {
			t.Fatalf("%s: expected *apprise.Client, got %T", mode, sender)
		}
		if !reflect.DeepEqual(client.cfg, want) {
			t.Errorf("%s: expected config to be threaded through, got %#v, want %#v", mode, client.cfg, want)
		}
	}
}

func TestRegister_MissingOrNilTransportReturnsErrorNotPanic(t *testing.T) {
	for name, cfg := range map[string]map[string]any{
		"missing": {"base_url": "https://apprise.example.test"},
		"nil":     {"transport": (*transport.Wrapper)(nil)},
	} {
		sender, err := notify.New("apprise", cfg)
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
		if name == "apprise" {
			return
		}
	}
	t.Errorf("expected %q registered, got %v", "apprise", notify.RegisteredTypes())
}
