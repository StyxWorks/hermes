package notify

import (
	"errors"
	"fmt"
	"testing"
)

func TestSettingError(t *testing.T) {
	fixed := errors.New(`gotify: config["base_url"] is required`)
	var err error = &SettingError{Provider: "gotify", Key: "base_url", Err: fixed}

	if got := err.Error(); got != fixed.Error() {
		t.Errorf("Error() = %q, want the text of Err unchanged", got)
	}
	if !errors.Is(err, fixed) {
		t.Error("expected errors.Is to find Err")
	}

	var settingErr *SettingError
	if !errors.As(fmt.Errorf("build sender: %w", err), &settingErr) {
		t.Fatal("expected errors.As to find the SettingError through a wrap")
	}
	if settingErr.Provider != "gotify" || settingErr.Key != "base_url" {
		t.Errorf("got provider %q key %q", settingErr.Provider, settingErr.Key)
	}
}

func TestSettingError_NilErr(t *testing.T) {
	err := &SettingError{Provider: "gotify", Key: "base_url"}

	if got, want := err.Error(), "notify: invalid setting"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if err.Unwrap() != nil {
		t.Errorf("Unwrap() = %v, want nil", err.Unwrap())
	}
}
