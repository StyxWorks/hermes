package apprise

import (
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

func TestRegister_NewReturnsWorkingSender(t *testing.T) {
	w := transport.NewWrapper()

	sender, err := notify.New("apprise", map[string]any{
		"transport":           w,
		"base_url":            "https://apprise.example.test",
		"config_key":          "mykey",
		"urls":                []string{"discord://token@id"},
		"tag":                 "devops",
		"notify_type":         "success",
		"format":              "markdown",
		"basic_auth_user":     testUser,
		"basic_auth_password": testPass,
		"template":            "custom",
		"custom_template":     `{"body": "x"}`,
	})
	if err != nil {
		t.Fatalf("notify.New(\"apprise\", ...) returned error: %v", err)
	}

	client, ok := sender.(*Client)
	if !ok {
		t.Fatalf("expected *apprise.Client, got %T", sender)
	}
	want := Config{
		BaseURL:           "https://apprise.example.test",
		ConfigKey:         "mykey",
		URLs:              []string{"discord://token@id"},
		Tag:               "devops",
		NotifyType:        "success",
		Format:            "markdown",
		BasicAuthUser:     testUser,
		BasicAuthPassword: testPass,
		Template:          "custom",
		CustomTemplate:    `{"body": "x"}`,
	}
	if client.cfg.BaseURL != want.BaseURL ||
		client.cfg.ConfigKey != want.ConfigKey ||
		len(client.cfg.URLs) != len(want.URLs) ||
		(len(want.URLs) > 0 && client.cfg.URLs[0] != want.URLs[0]) ||
		client.cfg.Tag != want.Tag ||
		client.cfg.NotifyType != want.NotifyType ||
		client.cfg.Format != want.Format ||
		client.cfg.BasicAuthUser != want.BasicAuthUser ||
		client.cfg.BasicAuthPassword != want.BasicAuthPassword ||
		client.cfg.Template != want.Template ||
		client.cfg.CustomTemplate != want.CustomTemplate {
		t.Errorf("expected config to be threaded through, got %#v, want %#v", client.cfg, want)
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
