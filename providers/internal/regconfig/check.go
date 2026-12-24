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
// settings, a value of a Go type that the setting's Type does not take, or a
// number outside the range of int. An absent or nil value is unset. Each factory checks its own objects, and keys d
// does not describe are not read.
func CheckTypes(d notify.Description, config map[string]any) error {
	for _, s := range d.Settings {
		value := config[s.Key]
		if value == nil {
			continue
		}
		if problem := typeProblem(s.Type, value); problem != "" {
			return Invalid(d.Name, s.Key, fmt.Errorf("%s: config[%q] %s", d.Name, s.Key, problem))
		}
	}
	return nil
}

// typeProblem returns what is wrong with value for a setting of type t, or ""
// if nothing is.
func typeProblem(t notify.InputType, value any) string {
	switch t {
	case notify.InputString, notify.InputMultiline, notify.InputURL, notify.InputSelect:
		if _, ok := value.(string); !ok {
			return "must be a string"
		}
	case notify.InputList:
		if !isStringList(value) {
			return "must be a list of strings"
		}
	case notify.InputNumber:
		return numberProblem(value)
	case notify.InputBool:
		if _, ok := value.(bool); !ok {
			return "must be a bool"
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

// numberProblem is typeProblem for a number: IntField must read value without
// losing a part of it.
func numberProblem(value any) string {
	const outOfRange = "is out of range"
	switch n := value.(type) {
	case int:
		return ""
	case int64:
		if int64(int(n)) != n {
			return outOfRange
		}
		return ""
	case float64:
		// An infinity is its own Trunc, and NaN is not equal to itself.
		if n == math.Trunc(n) && !math.IsInf(n, 0) {
			// -MinInt is one more than MaxInt, and exact as a float64.
			if n < float64(math.MinInt) || n >= -float64(math.MinInt) {
				return outOfRange
			}
			return ""
		}
	}
	return "must be a whole number"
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
