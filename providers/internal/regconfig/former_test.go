package regconfig

import (
	"errors"
	"testing"

	notify "github.com/styxworks/hermes"
)

func TestCheckFormerKeys(t *testing.T) {
	d := notify.Description{
		Name: "gotify",
		Settings: []notify.Setting{
			{Key: "token"},
			{Key: "base_url", FormerKeys: []notify.FormerKey{{Key: "address"}, {Key: "url"}}},
		},
	}

	for _, config := range []map[string]any{nil, {}, {"base_url": "x", "token": "y", "other": 1}} {
		if err := CheckFormerKeys(d, config); err != nil {
			t.Errorf("CheckFormerKeys(%v) = %v, want nil", config, err)
		}
	}

	for _, value := range []any{"https://gotify.example.com", "", 0, nil} {
		err := CheckFormerKeys(d, map[string]any{"url": value})
		var settingErr *notify.SettingError
		if !errors.As(err, &settingErr) {
			t.Fatalf("url=%v: got %v, want a *notify.SettingError", value, err)
		}
		if settingErr.Provider != "gotify" || settingErr.Key != "base_url" {
			t.Errorf("url=%v: got provider %q key %q", value, settingErr.Provider, settingErr.Key)
		}
		const want = `gotify: config["url"] was renamed to config["base_url"]`
		if err.Error() != want {
			t.Errorf("url=%v: got %q, want %q", value, err, want)
		}
	}
}
