package mqtt

// providers/all cannot import this module, so these repeat, for mqtt, what its
// tests check for every built-in provider.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"net"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	notify "github.com/styxworks/hermes"
)

var update = flag.Bool("update", false, "rewrite testdata/settings.golden")

const settingsGolden = "testdata/settings.golden"

func described(t *testing.T) notify.Description {
	t.Helper()
	d, ok := notify.Describe("mqtt")
	if !ok {
		t.Fatal("no description")
	}
	return d
}

func keysOf(settings []notify.Setting) []string {
	keys := make([]string, len(settings))
	for i, s := range settings {
		keys[i] = s.Key
	}
	slices.Sort(keys)
	return keys
}

func TestDescription(t *testing.T) {
	d := described(t)
	if d.Name != "mqtt" || d.DisplayName != "MQTT" || !d.SelfHosted || d.Connection != notify.ConnectionDirect ||
		!slices.Equal(d.Categories, []notify.Category{notify.CategoryAutomation}) || len(d.ExactlyOne) != 0 {
		t.Errorf("description %+v", d)
	}
	const hostCode = "A Dialer that opens the connection and decides which addresses are allowed, " +
		"for example transport.NewDialer."
	if d.HostCode != hostCode {
		t.Errorf("HostCode = %q", d.HostCode)
	}
	keys := keysOf(d.Settings)
	if len(slices.Compact(slices.Clone(keys))) != len(keys) || slices.Contains(keys, "transport") {
		t.Errorf("keys %v", keys)
	}
	for _, s := range d.Settings {
		checkSetting(t, s)
	}
}

func checkSetting(t *testing.T, s notify.Setting) {
	t.Helper()
	if s.Key == "" || s.Label == "" || s.Help == "" {
		t.Errorf("%q: key, label and help are needed", s.Key)
	}
	if !slices.Contains([]notify.InputType{
		notify.InputString, notify.InputMultiline, notify.InputURL, notify.InputSelect, notify.InputBool, notify.InputObject,
	}, s.Type) {
		t.Errorf("%s: type %q", s.Key, s.Type)
	}
	if (s.Type == notify.InputSelect) != (len(s.Choices) > 0) {
		t.Errorf("%s: Choices exist exactly for selects", s.Key)
	}
	values := map[string]bool{}
	for _, c := range s.Choices {
		if c.Value == "" || c.Label == "" || values[c.Value] {
			t.Errorf("%s: bad or repeated choice %q", s.Key, c.Value)
		}
		values[c.Value] = true
	}
	if s.Type == notify.InputSelect && s.Default != "" && !values[s.Default] {
		t.Errorf("%s: Default %q is not a choice", s.Key, s.Default)
	}
	typed := !s.HostProvided && (s.Type == notify.InputString || s.Type == notify.InputURL)
	if typed != (s.Example != "") {
		t.Errorf("%s: Example = %q", s.Key, s.Example)
	}
	if s.Type == notify.InputObject && (!s.HostProvided || s.Secret || s.Destination || s.Default != "") {
		t.Errorf("%s: an object setting is host code, without flags or a default", s.Key)
	}
	// Nothing was renamed or depends on host code yet.
	if len(s.FormerKeys) != 0 || s.Needs != "" {
		t.Errorf("%s: former keys or Needs, which no test here covers", s.Key)
	}
}

// The flags a host relies on to seal values and to ask for credentials again.
// The table is written by hand.
func TestDescriptionFlags(t *testing.T) {
	want := map[string][]string{
		"required":      {"broker_url", "dialer", "topic"},
		"secret":        {"password"},
		"destination":   {"broker_url", "ca_cert", "topic"},
		"advanced":      {"allow_plaintext", "ca_cert", "client_id", "custom_template", "qos", "retain", "template"},
		"host_provided": {"allow_plaintext", "dialer"},
	}
	got := map[string][]string{}
	for _, s := range described(t).Settings {
		for flag, set := range map[string]bool{
			"required": s.Required, "secret": s.Secret, "destination": s.Destination,
			"advanced": s.Advanced, "host_provided": s.HostProvided,
		} {
			if set {
				got[flag] = append(got[flag], s.Key)
			}
		}
	}
	for flag := range got {
		slices.Sort(got[flag])
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("flags %v\nwant  %v", got, want)
	}
}

// stableSettings lists what hosts store or depend on, in an order that does not
// change with the form order.
func stableSettings(t *testing.T) string {
	t.Helper()
	d := described(t)
	var b strings.Builder
	fmt.Fprintf(&b, "%s categories=%v connection=%s self_hosted=%t host_code=%t exactly_one=%v\n",
		d.Name, d.Categories, d.Connection, d.SelfHosted, d.HostCode != "", d.ExactlyOne)
	settings := slices.SortedFunc(slices.Values(d.Settings), func(x, y notify.Setting) int {
		return strings.Compare(x.Key, y.Key)
	})
	for _, s := range settings {
		fmt.Fprintf(&b, "  %s %s", s.Key, s.Type)
		for _, f := range []struct {
			name string
			set  bool
		}{
			{"required", s.Required}, {"secret", s.Secret}, {"destination", s.Destination},
			{"advanced", s.Advanced}, {"host_provided", s.HostProvided},
		} {
			if f.set {
				b.WriteString(" " + f.name)
			}
		}
		b.WriteString("\n")
		values := make([]string, len(s.Choices))
		for i, c := range s.Choices {
			values[i] = c.Value
		}
		slices.Sort(values)
		for _, v := range values {
			fmt.Fprintf(&b, "    choice %s\n", v)
		}
	}
	return b.String()
}

// A removed or renamed key or choice breaks hosts that stored it. Regenerate
// the file with -update after a deliberate change.
func TestSettingNamesAreStable(t *testing.T) {
	got := stableSettings(t)
	if *update {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settingsGolden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(settingsGolden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("settings differ from %s:\n%s", settingsGolden, got)
	}
}

// configKey returns the config key of a Config field name.
func configKey(field string) string {
	if field == "QoS" {
		return "qos"
	}
	var b strings.Builder
	runes := []rune(field)
	for i, r := range runes {
		if i > 0 && unicode.IsUpper(r) &&
			(!unicode.IsUpper(runes[i-1]) || i+1 < len(runes) && unicode.IsLower(runes[i+1])) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// The exported fields of Config are the described keys, and each key reaches
// its own field.
func TestSettingsReachTheSender(t *testing.T) {
	ca := newCA(t)
	fixture := map[string]any{
		"dialer": loopbackDialer(), "broker_url": "mqtts://broker.example.test", "topic": "fixture/topic",
		"username": "fixture-user", "password": "fixture-password", "qos": "0", "retain": true,
		"client_id": "fixtureid", "ca_cert": ca.pem, "allow_plaintext": true,
		"template": "detailed", "custom_template": `{"message": "custom"}`,
	}
	if got := slices.Sorted(maps.Keys(fixture)); !slices.Equal(got, keysOf(described(t).Settings)) {
		t.Fatalf("fixture keys %v", got)
	}
	sender, err := notify.New("mqtt", fixture)
	if err != nil {
		t.Fatal(err)
	}
	cfg := reflect.ValueOf(sender.(*Client).cfg)
	got := map[string]any{}
	for i := range cfg.NumField() {
		got[configKey(cfg.Type().Field(i).Name)] = cfg.Field(i).Interface()
	}
	if !reflect.DeepEqual(got, fixture) {
		t.Errorf("Config %v\nfrom   %v", got, fixture)
	}
}

// typed converts the string form of a value to the Go type of the setting.
func typed(t *testing.T, s notify.Setting, value string) any {
	t.Helper()
	if s.Type != notify.InputBool {
		return value
	}
	v, err := strconv.ParseBool(value)
	if err != nil {
		t.Fatalf("%s: %q: %v", s.Key, value, err)
	}
	return v
}

// necessaryConfig holds only the Required settings, with their Examples.
func necessaryConfig(t *testing.T, dialer Dialer) map[string]any {
	t.Helper()
	config := map[string]any{}
	for _, s := range described(t).Settings {
		switch {
		case !s.Required:
		case s.Key == "dialer":
			config[s.Key] = dialer
		case s.HostProvided:
			t.Fatalf("no host value for %q", s.Key)
		default:
			config[s.Key] = typed(t, s, s.Example)
		}
	}
	return config
}

// publish sends a plain message with config to a fake broker, whatever address
// the config names, and returns the payload. The test CA is added for TLS.
func publish(t *testing.T, config map[string]any) ([]byte, error) {
	t.Helper()
	ca := newCA(t)
	done := make(chan struct{})
	b := newBroker(t, ca.server(t, "broker.example.com"), func(s *session) { defer close(done); serve(s) })
	config = maps.Clone(config)
	config["dialer"] = dialFunc(func(ctx context.Context, network, _ string) (net.Conn, error) {
		return loopbackDialer().DialContext(ctx, network, b.addr)
	})
	config["ca_cert"] = ca.pem
	sender, err := notify.New("mqtt", config)
	if err != nil {
		return nil, err
	}
	if err := sender.Send(context.Background(), notify.Message{Title: "Backup failed", Body: "nightly backup did not finish"}); err != nil {
		return nil, err
	}
	<-done
	return publishBody(t, b.received(0)[1]), nil
}

// What a description offers is accepted: the necessary settings alone, and each
// Example, Default and Choice added to them.
func TestDescribedValuesAreAccepted(t *testing.T) {
	base := necessaryConfig(t, noDial(t))
	if _, err := publish(t, base); err != nil {
		t.Errorf("necessary settings: %v", err)
	}
	for _, s := range described(t).Settings {
		values := []string{s.Example, s.Default}
		for _, c := range s.Choices {
			values = append(values, c.Value)
		}
		for _, value := range values {
			if value == "" {
				continue
			}
			config := maps.Clone(base)
			config[s.Key] = typed(t, s, value)
			if _, err := publish(t, config); err != nil {
				t.Errorf("%s=%s: %v", s.Key, value, err)
			}
		}
	}
}

// What a description rules out is rejected: a missing Required setting, an
// unknown choice and a wrong Go type.
func TestDescribedValuesAreRejected(t *testing.T) {
	type wrong struct{ value string }
	base := necessaryConfig(t, noDial(t))
	for _, s := range described(t).Settings {
		config := maps.Clone(base)
		if s.Required {
			delete(config, s.Key)
			assertRejected(t, config, s.Key)
		}
		config[s.Key] = wrong{rejectedMarker}
		assertRejected(t, config, s.Key)
		// Any value is accepted for template: see regconfig.TemplateSettings.
		if s.Type == notify.InputSelect && s.Key != "template" {
			config[s.Key] = rejectedMarker
			assertRejected(t, config, s.Key)
		}
	}
}

func TestPlainTitleAndBodyArePublished(t *testing.T) {
	body, err := publish(t, necessaryConfig(t, noDial(t)))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct{ Title, Message string }
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Title != "Backup failed" || payload.Message != "nightly backup did not finish" {
		t.Errorf("payload %+v", payload)
	}
}
