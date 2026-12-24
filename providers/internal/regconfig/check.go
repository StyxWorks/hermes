package regconfig

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"

	notify "github.com/styxworks/hermes"
)

// Invalid returns a *notify.SettingError for the setting key of provider. err
// must not quote the value.
func Invalid(provider, key string, err error) error {
	return &notify.SettingError{Provider: provider, Key: key, Err: err}
}

// CheckTypes returns a *notify.SettingError if config holds, for one of d's
// settings, a value of a Go type that the setting's Type does not take. An
// absent or nil value is unset. Each factory checks its own objects, and keys d
// does not describe are not read.
func CheckTypes(d notify.Description, config map[string]any) error {
	for _, s := range d.Settings {
		value := config[s.Key]
		if value == nil {
			continue
		}
		if want := mismatch(s.Type, value); want != "" {
			return Invalid(d.Name, s.Key, fmt.Errorf("%s: config[%q] must be %s", d.Name, s.Key, want))
		}
	}
	return nil
}

// mismatch returns what value must be for a setting of type t, or "" if it is
// that already.
func mismatch(t notify.InputType, value any) string {
	switch t {
	case notify.InputString, notify.InputMultiline, notify.InputURL, notify.InputSelect:
		if _, ok := value.(string); !ok {
			return "a string"
		}
	case notify.InputList:
		if !isStringList(value) {
			return "a list of strings"
		}
	case notify.InputNumber:
		if !isWholeNumber(value) {
			return "a whole number"
		}
	case notify.InputBool:
		if _, ok := value.(bool); !ok {
			return "a bool"
		}
	}
	return ""
}

// isStringList reports whether StringSliceField reads value.
func isStringList(value any) bool {
	switch list := value.(type) {
	case []string:
		return true
	case []any:
		for _, item := range list {
			if _, ok := item.(string); !ok {
				return false
			}
		}
		return true
	}
	return false
}

// isWholeNumber reports whether IntField reads value without losing a part.
func isWholeNumber(value any) bool {
	switch n := value.(type) {
	case int, int64:
		return true
	case float64:
		return n == math.Trunc(n) && !math.IsInf(n, 0)
	}
	return false
}

// IsHTTP reports whether u is an http or https URL.
func IsHTTP(u *url.URL) bool {
	return u.Scheme == "http" || u.Scheme == "https"
}

// CheckAPIBaseURL checks a base URL that an API path is appended to. It must be
// empty, for the provider's default, or an http or https URL with a host and
// without userinfo, a query or a fragment: the last two would swallow the path.
// The error names provider and does not quote raw.
func CheckAPIBaseURL(provider, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return errors.New(provider + " dispatch URL validation failed: invalid hostname")
	case !IsHTTP(u) || u.Hostname() == "":
		return errors.New(provider + " base URL must use http or https")
	case u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#"):
		return errors.New(provider + " base URL must not contain userinfo, a query or a fragment")
	}
	return nil
}
