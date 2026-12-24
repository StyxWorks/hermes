package regconfig

import (
	"errors"
	"math"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
)

func TestCheckTypes(t *testing.T) {
	d := notify.Description{Name: "demo", Settings: []notify.Setting{
		{Key: "string", Type: notify.InputString},
		{Key: "multiline", Type: notify.InputMultiline},
		{Key: "url", Type: notify.InputURL},
		{Key: "select", Type: notify.InputSelect},
		{Key: "list", Type: notify.InputList},
		{Key: "number", Type: notify.InputNumber},
		{Key: "bool", Type: notify.InputBool},
		{Key: "object", Type: notify.InputObject},
		{Key: "future", Type: notify.InputType("future")},
	}}

	accepted := []map[string]any{
		nil,
		{},
		{"string": "a", "multiline": "a\nb", "url": "u", "select": "s", "bool": false},
		{"list": []string{"a"}}, {"list": []string(nil)}, {"list": []any{"a", "b"}}, {"list": []any{}},
		{"number": 1}, {"number": int64(-1)}, {"number": float64(60)},
		{"number": float64(math.MinInt)}, {"number": float64(math.MaxInt32)},
		{"number": int64(math.MaxInt32)},
		// Objects are checked by each factory, and other keys are not read.
		{"object": 1, "future": 1, "unknown": 1},
		// A nil value is unset.
		{"string": nil, "list": nil, "number": nil, "bool": nil},
	}
	for _, config := range accepted {
		if err := CheckTypes(d, config); err != nil {
			t.Errorf("CheckTypes(%v) = %v, want nil", config, err)
		}
	}

	type named string
	for _, tt := range []struct {
		key   string
		value any
		want  string
	}{
		{"string", 1, "must be a string"},
		{"string", []byte("Mk1"), "must be a string"},
		{"string", named("Mk1"), "must be a string"},
		{"multiline", []string{"Mk1"}, "must be a string"},
		{"url", true, "must be a string"},
		{"select", 1, "must be a string"},
		{"list", "Mk1", "must be a list of strings"},
		{"list", []any{"Mk1", 1}, "must be a list of strings"},
		{"list", []any{nil}, "must be a list of strings"},
		{"number", "60", "must be a whole number"},
		{"number", 1.5, "must be a whole number"},
		{"number", math.Inf(1), "must be a whole number"},
		{"number", math.NaN(), "must be a whole number"},
		{"number", int32(60), "must be a whole number"},
		{"bool", "true", "must be a bool"},
		// The first whole numbers an int does not hold, and far beyond.
		{"number", -float64(math.MinInt), "is out of range"},
		{"number", float64(1e19), "is out of range"},
		{"number", float64(-1e19), "is out of range"},
	} {
		err := CheckTypes(d, map[string]any{tt.key: tt.value})
		var settingErr *notify.SettingError
		if !errors.As(err, &settingErr) {
			t.Errorf("%s=%#v: got %v, want a *notify.SettingError", tt.key, tt.value, err)
			continue
		}
		if settingErr.Provider != "demo" || settingErr.Key != tt.key {
			t.Errorf("%s: got provider %q key %q", tt.key, settingErr.Provider, settingErr.Key)
		}
		want := `demo: config["` + tt.key + `"] ` + tt.want
		if err.Error() != want || strings.Contains(err.Error(), "Mk1") {
			t.Errorf("%s=%#v: got %q, want %q", tt.key, tt.value, err, want)
		}
	}
}

// Where int has 32 bits, an int64 can be out of its range too.
func TestCheckTypesInt64Range(t *testing.T) {
	d := notify.Description{Name: "demo", Settings: []notify.Setting{{Key: "number", Type: notify.InputNumber}}}
	for _, n := range []int64{math.MaxInt64, math.MinInt64} {
		err := CheckTypes(d, map[string]any{"number": n})
		if fits := int64(int(n)) == n; fits != (err == nil) {
			t.Errorf("%d: fits an int: %t, got %v", n, fits, err)
		}
	}
}
