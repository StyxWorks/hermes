package all

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unsafe"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix"
	"github.com/styxworks/hermes/providers/webpush"
	"github.com/styxworks/hermes/transport"
)

var knownCategories = []notify.Category{
	notify.CategoryPush, notify.CategoryChat, notify.CategoryEmail, notify.CategorySMS,
	notify.CategoryDevOps, notify.CategorySocial, notify.CategoryMedia, notify.CategoryAutomation,
}

var knownConnections = []notify.Connection{
	notify.ConnectionHTTP, notify.ConnectionHost, notify.ConnectionDirect,
}

var knownInputTypes = []notify.InputType{
	notify.InputString, notify.InputMultiline, notify.InputURL, notify.InputSelect,
	notify.InputList, notify.InputNumber, notify.InputBool, notify.InputObject,
}

func describe(t *testing.T, name string) notify.Description {
	t.Helper()
	d, ok := notify.Describe(name)
	if !ok {
		t.Fatalf("%s: no description", name)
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

func settingNamed(d notify.Description, key string) (notify.Setting, bool) {
	i := slices.IndexFunc(d.Settings, func(s notify.Setting) bool { return s.Key == key })
	if i < 0 {
		return notify.Setting{}, false
	}
	return d.Settings[i], true
}

// Every built-in provider describes itself, completely and consistently.
func TestDescriptions_Present(t *testing.T) {
	for _, name := range notify.RegisteredTypes() {
		t.Run(name, func(t *testing.T) {
			d := describe(t, name)
			if d.Name != name {
				t.Errorf("Name = %q", d.Name)
			}
			if d.DisplayName == "" {
				t.Error("no DisplayName")
			}
			if len(d.Categories) == 0 {
				t.Error("no category")
			}
			for i, c := range d.Categories {
				if !slices.Contains(knownCategories, c) || slices.Contains(d.Categories[:i], c) {
					t.Errorf("unknown or repeated category %q", c)
				}
			}
			if !slices.Contains(knownConnections, d.Connection) {
				t.Errorf("Connection = %q", d.Connection)
			}
			w, hasTransport := settingNamed(d, "transport")
			if hasTransport != (d.Connection == notify.ConnectionHTTP) {
				t.Errorf("transport setting present: %t, connection %q", hasTransport, d.Connection)
			}
			if hasTransport && (!w.Required || !w.HostProvided || w.Type != notify.InputObject) {
				t.Error("transport must be a required, host-provided object")
			}

			keys := keysOf(d.Settings)
			if len(slices.Compact(slices.Clone(keys))) != len(keys) {
				t.Errorf("repeated key in %v", keys)
			}
			for _, s := range d.Settings {
				checkSetting(t, d, s)
			}
			for _, group := range d.ExactlyOne {
				if len(group) < 2 {
					t.Errorf("ExactlyOne group %v is too small", group)
				}
				for _, key := range group {
					if s, ok := settingNamed(d, key); !ok || s.Required {
						t.Errorf("ExactlyOne key %q must be described and not Required", key)
					}
				}
			}
		})
	}
}

func checkSetting(t *testing.T, d notify.Description, s notify.Setting) {
	t.Helper()
	if s.Key == "" || s.Label == "" || s.Help == "" {
		t.Errorf("%q: key, label and help are needed", s.Key)
	}
	if !slices.Contains(knownInputTypes, s.Type) {
		t.Errorf("%s: unknown type %q", s.Key, s.Type)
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

	typed := !s.HostProvided && slices.Contains([]notify.InputType{
		notify.InputString, notify.InputURL, notify.InputList, notify.InputNumber,
	}, s.Type)
	if typed != (s.Example != "") {
		t.Errorf("%s: Example = %q for type %q, host-provided %t", s.Key, s.Example, s.Type, s.HostProvided)
	}
	if s.Type == notify.InputObject && (!s.HostProvided || s.Secret || s.Destination || s.Default != "") {
		t.Errorf("%s: an object setting is host code, without flags or a default", s.Key)
	}

	if s.Needs != "" {
		needed, ok := settingNamed(d, s.Needs)
		if !ok || !needed.HostProvided || needed.Type != notify.InputObject {
			t.Errorf("%s: Needs %q must name a host-provided object", s.Key, s.Needs)
		}
	}
}

func TestDescriptions_FormerKeys(t *testing.T) {
	for _, name := range notify.RegisteredTypes() {
		d := describe(t, name)
		seen := map[string]bool{}
		for _, s := range d.Settings {
			for _, former := range s.FormerKeys {
				if _, current := settingNamed(d, former.Key); current || former.Key == "" || seen[former.Key] {
					t.Errorf("%s: former key %q is current, empty or repeated", name, former.Key)
				}
				seen[former.Key] = true

				want := fmt.Sprintf("%s: config[%q] was renamed to config[%q]", name, former.Key, s.Key)
				for _, value := range []any{nil, "", 1, rejectedMarker} {
					config := maps.Clone(wiringFixtures(t)[name])
					config[former.Key] = value
					if err := assertRejected(t, name, config, s.Key); err != nil && err.Error() != want {
						t.Errorf("%s: config[%q]: got %q, want %q", name, former.Key, err, want)
					}
				}
			}
		}
	}
}

// rejectedMarker is part of every unusable value, so that no error can quote
// one unnoticed.
const rejectedMarker = "Mk1"

// assertRejected builds the provider from config, checks that it fails with a
// *notify.SettingError for key that does not quote the value, and returns the
// error.
func assertRejected(t *testing.T, name string, config map[string]any, key string) error {
	t.Helper()
	sender, err := notify.New(name, config)
	var settingErr *notify.SettingError
	if !errors.As(err, &settingErr) {
		t.Errorf("%s %s: got %v, want a *notify.SettingError", name, key, err)
		return nil
	}
	if sender != nil {
		t.Errorf("%s %s: got a sender with the error", name, key)
	}
	if settingErr.Provider != name || settingErr.Key != key {
		t.Errorf("%s: got provider %q key %q, want key %q (%v)", name, settingErr.Provider, settingErr.Key, key, err)
	}
	if strings.Contains(err.Error(), rejectedMarker) {
		t.Errorf("%s %s: the error quotes the value: %v", name, key, err)
	}
	return err
}

type fixtureEncryptor struct{}

func (*fixtureEncryptor) Encrypt(context.Context, matrix.EncryptRequest) (json.RawMessage, error) {
	return nil, errors.New("not used")
}

type fixtureRenderer struct{}

func (*fixtureRenderer) Render(string, notify.Message) (string, error) { return "<p></p>", nil }

// webpushKeys returns host-provided webpush values that are valid together.
func webpushKeys(t *testing.T) map[string]any {
	t.Helper()
	vapidPublic, vapidPrivate, err := webpush.GenerateVAPIDKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	subscriber, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"vapid_public_key":  vapidPublic,
		"vapid_private_key": vapidPrivate,
		"endpoint":          "https://push.example.test/wpush/v2/fixture",
		"p256dh":            base64.RawURLEncoding.EncodeToString(subscriber.PublicKey().Bytes()),
		"auth":              base64.RawURLEncoding.EncodeToString(auth),
	}
}

// wiringFixtures holds, per provider, a distinct valid value for every key.
// It is written by hand.
func wiringFixtures(t *testing.T) map[string]map[string]any {
	t.Helper()
	w := transport.NewWrapper()
	with := func(values map[string]any) map[string]any {
		if _, ok := values["mailer"]; !ok {
			values["transport"] = w
			values["template"] = "detailed"
			values["custom_template"] = `{"message": "custom"}`
		}
		return values
	}
	webpushValues := with(webpushKeys(t))
	maps.Copy(webpushValues, map[string]any{
		"vapid_subject": "mailto:fixture@example.com", "ttl": 3600, "urgency": "high", "topic": "fixture",
	})
	return map[string]map[string]any{
		"apprise": with(map[string]any{
			"base_url": "https://apprise.example.test", "config_key": "fixture-key",
			"urls": []string{"json://target.example.test"}, "tag": "ops", "notify_type": "warning",
			"format": "markdown", "basic_auth_user": "user", "basic_auth_password": "password",
		}),
		"discord": with(map[string]any{"webhook_url": "https://discord.com/api/webhooks/000000/fixture"}),
		"email": with(map[string]any{
			"mailer": &captureMailer{}, "recipients": []string{"ops@example.com"}, "subject_prefix": "[fixture] ",
			"renderer": &fixtureRenderer{}, "template_name": func(notify.Message) string { return "fixture" },
		}),
		"gotify": with(map[string]any{"base_url": "https://gotify.example.test", "token": "fixture-token"}),
		"matrix": with(map[string]any{
			"base_url": "https://matrix.example.test", "room_id": "!fixture:example.test",
			"access_token": "fixture-token", "msg_type": "m.notice", "encrypt": true,
			"encryptor": &fixtureEncryptor{},
		}),
		"notifiarr": with(map[string]any{
			"api_key": "FAKE-notifiarr-key-0000", "channel_id": "123", "name": "Fixture",
			"color": "00ff00", "base_url": "https://notifiarr.example.test",
		}),
		"ntfy": with(map[string]any{"url": "https://ntfy.example.test/fixture", "token": "fixture-token"}),
		"pinglet": with(map[string]any{
			"namespace": "acme", "topic": "alerts", "api_key": "fixture-key",
			"base_url": "https://pinglet.example.test", "priority": "urgent", "level": "error",
		}),
		"pushover": with(map[string]any{
			"user_key": "fixture-user", "api_token": "fixture-token",
			"base_url": "https://pushover.example.test",
		}),
		"slack": with(map[string]any{"webhook_url": "https://hooks.slack.com/services/T00/B00/fixture"}),
		"telegram": with(map[string]any{
			"bot_token": "1234:fixture", "chat_id": "42", "base_url": "https://telegram.example.test",
		}),
		"trigv": with(map[string]any{
			"channel": "fixture-channel", "api_key": "fixture-key",
			"base_url": "https://trigv.example.test", "level": "error", "delivery_urgency": "time_sensitive",
		}),
		"twilio": with(map[string]any{
			"account_sid": "AC00000000000000000000000000000001", "auth_token": "fixture-auth-token",
			"api_key_sid": "SK00000000000000000000000000000002", "from": "+15550100100",
			"messaging_service_sid": "MG00000000000000000000000000000003", "to": "+15550100199",
			"base_url": "https://twilio.example.test",
		}),
		"webhook": with(map[string]any{
			"url": "https://hook.example.test/fixture", "headers": "X-Api-Key: fixture-key", "method": "PUT",
			"body_format": "form",
		}),
		"webpush": webpushValues,
		"zulip": with(map[string]any{
			"base_url": "https://zulip.example.test", "bot_email": "alerts-bot@zulip.example.test",
			"api_key": "fixture-key", "channel": "fixture-channel",
			"recipients": []string{"ops@example.com"}, "topic": "Fixture",
		}),
	}
}

// variants returns values once per member of each ExactlyOne group, with the
// other members left out.
func variants(d notify.Description, values map[string]any) []map[string]any {
	out := []map[string]any{maps.Clone(values)}
	for _, group := range d.ExactlyOne {
		var next []map[string]any
		for _, config := range out {
			for _, keep := range group {
				c := maps.Clone(config)
				for _, key := range group {
					if key != keep {
						delete(c, key)
					}
				}
				next = append(next, c)
			}
		}
		out = next
	}
	return out
}

// snakeCase returns the config key of a Config field name.
func snakeCase(field string) string {
	if field == "URLs" {
		return "urls"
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

// senderField returns the field of the sender's struct, readable although it
// is unexported.
func senderField(t *testing.T, sender notify.Sender, name string) reflect.Value {
	t.Helper()
	f := reflect.ValueOf(sender).Elem().FieldByName(name)
	if !f.IsValid() {
		t.Fatalf("%T has no field %q", sender, name)
	}
	return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
}

// configFields returns the exported fields of the sender's cfg by config key.
func configFields(t *testing.T, sender notify.Sender) map[string]reflect.Value {
	t.Helper()
	cfg := senderField(t, sender, "cfg")
	fields := map[string]reflect.Value{}
	for i := range cfg.NumField() {
		if f := cfg.Type().Field(i); f.IsExported() {
			fields[snakeCase(f.Name)] = cfg.Field(i)
		}
	}
	return fields
}

func sameValue(got, want any) bool {
	switch v := reflect.ValueOf(want); {
	case v.Kind() == reflect.Func:
		g := reflect.ValueOf(got)
		return g.Kind() == reflect.Func && g.Pointer() == v.Pointer()
	case v.Comparable():
		return got == want
	default:
		return reflect.DeepEqual(got, want)
	}
}

// The exported fields of each provider's Config are the described keys.
func TestDescriptions_MatchConfigFields(t *testing.T) {
	for name, fixture := range wiringFixtures(t) {
		d := describe(t, name)
		sender, err := notify.New(name, variants(d, fixture)[0])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := slices.DeleteFunc(keysOf(d.Settings), func(k string) bool { return k == "transport" })
		if got := slices.Sorted(maps.Keys(configFields(t, sender))); !slices.Equal(got, want) {
			t.Errorf("%s: Config fields %v\ndescribed keys %v", name, got, want)
		}
	}
}

// Each described key ends up in its own Config field.
func TestDescriptions_SettingsReachTheSender(t *testing.T) {
	fixtures := wiringFixtures(t)
	if got := slices.Sorted(maps.Keys(fixtures)); !slices.Equal(got, notify.RegisteredTypes()) {
		t.Fatalf("fixtures for %v, providers %v", got, notify.RegisteredTypes())
	}
	for name, fixture := range fixtures {
		d := describe(t, name)
		if got := slices.Sorted(maps.Keys(fixture)); !slices.Equal(got, keysOf(d.Settings)) {
			t.Fatalf("%s: fixture keys %v\ndescribed keys %v", name, got, keysOf(d.Settings))
		}
		var seen []any
		for key, value := range fixture {
			if reflect.ValueOf(value).Kind() == reflect.String {
				if slices.Contains(seen, value) && key != "token" {
					t.Errorf("%s: %q repeats the value %v", name, key, value)
				}
				seen = append(seen, value)
			}
		}

		for _, config := range variants(d, fixture) {
			sender, err := notify.New(name, config)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			fields := configFields(t, sender)
			for key, want := range config {
				var got reflect.Value
				if key == "transport" {
					got = senderField(t, sender, "wrapper")
				} else if got = fields[key]; !got.IsValid() {
					t.Errorf("%s: no Config field for %q", name, key)
					continue
				}
				if !sameValue(got.Interface(), want) {
					t.Errorf("%s: %q did not reach the sender", name, key)
				}
			}
		}
	}
}

// The flags a host relies on to seal values and to ask for credentials again.
// The table is written by hand.
func TestDescriptions_Flags(t *testing.T) {
	tests := map[string]struct{ secret, destination []string }{
		"apprise": {
			secret:      []string{"basic_auth_password", "config_key", "urls"},
			destination: []string{"base_url", "config_key", "custom_template", "tag", "template", "urls"},
		},
		"discord": {
			secret:      []string{"webhook_url"},
			destination: []string{"custom_template", "template", "webhook_url"},
		},
		"email":  {destination: []string{"recipients"}},
		"gotify": {secret: []string{"token"}, destination: []string{"base_url", "token"}},
		"matrix": {secret: []string{"access_token"}, destination: []string{"base_url", "room_id"}},
		"notifiarr": {
			secret:      []string{"api_key"},
			destination: []string{"base_url", "channel_id"},
		},
		"ntfy": {
			secret:      []string{"token", "url"},
			destination: []string{"custom_template", "template", "url"},
		},
		"pinglet": {secret: []string{"api_key"}, destination: []string{"base_url", "namespace", "topic"}},
		"pushover": {
			secret:      []string{"api_token", "user_key"},
			destination: []string{"base_url", "custom_template", "template", "user_key"},
		},
		"slack": {
			secret:      []string{"webhook_url"},
			destination: []string{"custom_template", "template", "webhook_url"},
		},
		"telegram": {
			secret:      []string{"bot_token"},
			destination: []string{"base_url", "chat_id", "custom_template", "template"},
		},
		"trigv": {secret: []string{"api_key"}, destination: []string{"api_key", "base_url", "channel"}},
		"twilio": {
			secret:      []string{"auth_token"},
			destination: []string{"account_sid", "base_url", "from", "messaging_service_sid", "to"},
		},
		"webhook": {secret: []string{"headers", "url"}, destination: []string{"headers", "url"}},
		"webpush": {
			secret:      []string{"auth", "endpoint", "vapid_private_key"},
			destination: []string{"endpoint"},
		},
		"zulip": {
			secret:      []string{"api_key"},
			destination: []string{"base_url", "channel", "custom_template", "recipients", "template", "topic"},
		},
	}
	if got := slices.Sorted(maps.Keys(tests)); !slices.Equal(got, notify.RegisteredTypes()) {
		t.Fatalf("table for %v, providers %v", got, notify.RegisteredTypes())
	}
	for name, want := range tests {
		var secret, destination []string
		for _, s := range describe(t, name).Settings {
			if s.Secret {
				secret = append(secret, s.Key)
			}
			if s.Destination {
				destination = append(destination, s.Key)
			}
		}
		slices.Sort(secret)
		slices.Sort(destination)
		if !slices.Equal(secret, want.secret) {
			t.Errorf("%s: secret %v, want %v", name, secret, want.secret)
		}
		if !slices.Equal(destination, want.destination) {
			t.Errorf("%s: destination %v, want %v", name, destination, want.destination)
		}
	}
}

// typed converts the string form of a value to the Go type of the setting.
func typed(t *testing.T, s notify.Setting, value string) any {
	t.Helper()
	var (
		v   any = value
		err error
	)
	switch s.Type {
	case notify.InputList:
		v = []string{value}
	case notify.InputNumber:
		v, err = strconv.Atoi(value)
	case notify.InputBool:
		v, err = strconv.ParseBool(value)
	}
	if err != nil {
		t.Fatalf("%s: %q: %v", s.Key, value, err)
	}
	return v
}

// minimalConfig holds only what the description calls necessary: the Required
// settings and one member of each ExactlyOne group, with their Examples.
func minimalConfigs(t *testing.T, d notify.Description, host map[string]any) []map[string]any {
	t.Helper()
	values := map[string]any{}
	grouped := slices.Concat(d.ExactlyOne...)
	for _, s := range d.Settings {
		if !s.Required && !slices.Contains(grouped, s.Key) {
			continue
		}
		switch {
		case s.Key == "transport": // set by capture
		case !s.HostProvided:
			values[s.Key] = typed(t, s, s.Example)
		default:
			v, ok := host[s.Key]
			if !ok {
				t.Fatalf("%s: no host value for %q", d.Name, s.Key)
			}
			values[s.Key] = v
		}
	}
	return variants(d, values)
}

// What a description offers is accepted: the necessary settings alone, and each
// Example, Default and Choice added to them.
func TestDescriptions_ValuesAreAccepted(t *testing.T) {
	msg := notify.Message{Title: "Backup failed", Body: "nightly backup did not finish"}
	host := webpushKeys(t)
	host["mailer"] = &captureMailer{}

	for _, name := range notify.RegisteredTypes() {
		t.Run(name, func(t *testing.T) {
			d := describe(t, name)
			send := func(what string, config map[string]any) {
				t.Helper()
				if _, err := capture(t, name, config, msg); err != nil {
					t.Errorf("%s: %v", what, err)
				}
			}
			for i, base := range minimalConfigs(t, d, host) {
				send(fmt.Sprintf("necessary settings %d", i), maps.Clone(base))
				grouped := slices.Concat(d.ExactlyOne...)
				for _, s := range d.Settings {
					// Another member of a group would make two.
					if _, set := base[s.Key]; !set && slices.Contains(grouped, s.Key) {
						continue
					}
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
						send(s.Key+"="+value, config)
					}
				}
			}
		})
	}
}

// hostValues returns a usable value for every host-provided setting but the
// transport.
func hostValues(t *testing.T) map[string]any {
	t.Helper()
	host := webpushKeys(t)
	host["mailer"] = &captureMailer{}
	host["encryptor"] = &fixtureEncryptor{}
	host["renderer"] = &fixtureRenderer{}
	host["template_name"] = func(notify.Message) string { return "fixture" }
	return host
}

// What a description rules out is rejected: a missing Required setting, none or
// two of an ExactlyOne group, an unknown choice, a wrong Go type and a setting
// without the one it Needs.
func TestDescriptions_ValuesAreRejected(t *testing.T) {
	type wrong struct{ value string }
	host := hostValues(t)

	for _, name := range notify.RegisteredTypes() {
		t.Run(name, func(t *testing.T) {
			d := describe(t, name)
			bases := minimalConfigs(t, d, host)
			for _, base := range bases {
				if _, ok := settingNamed(d, "transport"); ok {
					base["transport"] = transport.NewWrapper()
				}
			}
			base := bases[0]
			with := func(key string, value any) map[string]any {
				config := maps.Clone(base)
				config[key] = value
				return config
			}

			for _, s := range d.Settings {
				if s.Required {
					config := maps.Clone(base)
					delete(config, s.Key)
					assertRejected(t, name, config, s.Key)
				}
				assertRejected(t, name, with(s.Key, wrong{rejectedMarker}), s.Key)
				// Any value is accepted for template: see TemplateSettings.
				if s.Type == notify.InputSelect && s.Key != "template" {
					assertRejected(t, name, with(s.Key, rejectedMarker), s.Key)
				}
				if s.Needs != "" {
					config := with(s.Key, true)
					delete(config, s.Needs)
					assertRejected(t, name, config, s.Needs)
				}
			}

			for _, group := range d.ExactlyOne {
				none, both := maps.Clone(base), maps.Clone(base)
				for _, key := range group {
					delete(none, key)
					s, _ := settingNamed(d, key)
					both[key] = typed(t, s, s.Example)
				}
				assertRejected(t, name, none, group[0])
				assertRejected(t, name, both, group[0])
			}
		})
	}
}
