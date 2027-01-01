package all

import (
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webpush"
	"github.com/styxworks/hermes/transport"
)

// constructionCase is one rule a provider checks when it is built and again
// when it sends.
type constructionCase struct {
	set  map[string]any // applied to the usable configuration; nil unsets
	key  string         // the setting the error names
	want string         // the error of notify.New
	send string         // the error of Send, if it is another one
}

// usableConfigs holds, per provider, a configuration that works. Every Config
// field but the objects of email and matrix can be changed from it.
func usableConfigs(t *testing.T) map[string]map[string]any {
	t.Helper()
	webpushValues := webpushKeys(t)
	webpushValues["vapid_subject"] = "mailto:ops@example.com"
	return map[string]map[string]any{
		"apprise": {"base_url": "https://apprise.example.test", "config_key": "FAKE"},
		"discord": {"webhook_url": "https://discord.com/api/webhooks/000000/FAKE"},
		"email":   {"mailer": &captureMailer{}, "recipients": []string{"ops@example.com"}},
		"gotify":  {"base_url": "https://gotify.example.test"},
		"matrix": {
			"base_url": "https://matrix.example.test", "room_id": "!fixture:example.test",
			"access_token": "not-a-real-token",
		},
		"notifiarr": {"api_key": "FAKE-notifiarr-key-0000", "channel_id": "123"},
		"ntfy":      {"url": "https://ntfy.example.test/FAKE"},
		"pinglet":   {"namespace": "acme", "topic": "alerts", "api_key": "FAKE"},
		"pushover":  {"user_key": "FAKE", "api_token": "FAKE"},
		"slack":     {"webhook_url": "https://hooks.slack.com/services/T00/B00/FAKE"},
		"telegram":  {"bot_token": "0000:FAKE", "chat_id": "42"},
		"trigv":     {"channel": "general", "api_key": "FAKE"},
		"twilio": {
			"account_sid": "AC00000000000000000000000000000001", "auth_token": "FAKE",
			"from": "+15550100100", "to": "+15550100199",
		},
		"webhook": {"url": "https://hook.example.test/in", "headers": "X-Api-Key: FAKE"},
		"webpush": webpushValues,
		"zulip": {
			"base_url": "https://zulip.example.test", "bot_email": "alerts-bot@zulip.example.test",
			"api_key": "FAKE", "channel": "alerts",
		},
	}
}

func set(key string, value any) map[string]any { return map[string]any{key: value} }

// apiBaseCases are the rules of the telegram and pushover base_url.
func apiBaseCases(provider string) []constructionCase {
	const (
		scheme = " base URL must use http or https"
		parts  = " base URL must not contain userinfo, a query or a fragment"
	)
	cases := []constructionCase{{
		set: set("base_url", "https://example.test/%zzMk1"), key: "base_url",
		want: provider + " dispatch URL validation failed: invalid hostname",
	}}
	for url, want := range map[string]string{
		"ftp://Mk1.example.test":           scheme,
		"Mk1.example.test":                 scheme,
		"https:///Mk1":                     scheme,
		"https://:443/Mk1":                 scheme,
		"https://Mk1@api.example.test":     parts,
		"https://api.example.test?k=Mk1":   parts,
		"https://api.example.test/Mk1?":    parts,
		"https://api.example.test/#Mk1":    parts,
		"https://api.example.test/Mk1/x#":  parts,
		"https://api.example.test/%23#Mk1": parts,
	} {
		cases = append(cases, constructionCase{set: set("base_url", url), key: "base_url", want: provider + want})
	}
	return cases
}

func constructionCases(t *testing.T) map[string][]constructionCase {
	t.Helper()
	otherPublic, _, err := webpush.GenerateVAPIDKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	const (
		appriseNoURLs    = "apprise: URLs must be non-empty when ConfigKey is not set (stateless mode)"
		discordScheme    = "invalid Discord webhook URL: URL must use HTTPS and the hostname URL provided by Discord"
		slackShape       = "invalid Slack webhook URL: must match https://hooks.slack.com/services/T.../B.../xxx"
		matrixRoom       = `matrix room ID must start with "!" and be at most 255 bytes; room aliases are not supported`
		tokenCharacter   = "telegram bot token may contain only letters, digits, '_', '-' and ':'"
		zulipMissingDest = "zulip: either channel or recipients must be configured"
		zulipInvalidRec  = "zulip recipients must be positive integer user IDs or email addresses"
		subject          = `webpush: VAPID subject must start with "mailto:" or "https://"`
	)
	one := func(key string, value any, want string) constructionCase {
		return constructionCase{set: set(key, value), key: key, want: want}
	}

	return map[string][]constructionCase{
		"apprise": {
			one("base_url", "https://:443/Mk1", "apprise base URL is invalid"),
			one("base_url", "", "apprise base URL is not configured"),
			one("base_url", "Mk1", "apprise base URL is invalid"),
			one("base_url", "ftp://Mk1.example.test", "apprise base URL must use http or https"),
			one("base_url", "https://Mk1@apprise.example.test",
				"apprise base URL must not contain userinfo, a query or a fragment"),
			one("config_key", "Mk1/x", "apprise config key must be 1-128 characters of letters, digits, '_' or '-'"),
			{set: set("urls", []string{"json://Mk1"}), key: "config_key",
				want: "apprise: URLs must not be set when ConfigKey is set (stateful mode)"},
			{set: set("config_key", nil), key: "config_key", want: appriseNoURLs},
			{set: map[string]any{"config_key": nil, "urls": []string{}}, key: "config_key", want: appriseNoURLs},
			{set: map[string]any{"config_key": nil, "urls": []string{"json://Mk1", " "}}, key: "urls",
				want: "apprise: URLs must not contain an empty value"},
			one("notify_type", "Mk1", "apprise type is not supported"),
			one("format", "Mk1", "apprise format is not supported"),
		},
		"discord": {
			one("webhook_url", "", discordScheme),
			one("webhook_url", "http://discord.com/api/webhooks/0/Mk1", discordScheme),
			one("webhook_url", "https://Mk1.example.test/x", "invalid Discord webhook URL: host must be "+
				"discord.com or canary.discord.com; use the hostname URL provided by Discord"),
			one("webhook_url", "discord://Mk1@123", "invalid webhook url"),
		},
		"email": {
			{set: set("mailer", nil), key: "mailer", want: `email: config["mailer"] must be a non-nil Mailer`,
				send: "email: no Mailer configured"},
			one("recipients", []string{" ", ""}, "email: no recipients configured"),
		},
		"gotify": {
			one("base_url", "https://:443/Mk1", "gotify base URL is invalid"),
			one("base_url", "", "gotify base URL is not configured"),
			one("base_url", "//Mk1.example.test", "gotify base URL is invalid"),
			one("base_url", "ftp://Mk1.example.test", "gotify base URL must use http or https"),
			one("base_url", "https://gotify.example.test/#Mk1",
				"gotify base URL must not contain userinfo or a fragment"),
		},
		"matrix": {
			one("base_url", "https://:443/Mk1", "matrix base URL is invalid"),
			one("base_url", " ", "matrix base URL is not configured"),
			one("base_url", "Mk1", "matrix base URL is invalid"),
			one("base_url", "ftp://Mk1.example.test", "matrix base URL must use http or https"),
			one("base_url", "//Mk1.example.test", "matrix base URL must use http or https"),
			one("base_url", "https://matrix.example.test?k=Mk1",
				"matrix base URL must not contain userinfo, a query or a fragment"),
			one("room_id", "", "matrix room ID is not configured"),
			one("room_id", "#Mk1:example.test", matrixRoom),
			one("room_id", "!", matrixRoom),
			one("access_token", " ", "matrix access token is not configured"),
			one("msg_type", "M.TEXT", `matrix message type must be "m.text" or "m.notice"`),
			{set: set("encrypt", true), key: "encryptor",
				want: `matrix: config["encryptor"] is required when config["encrypt"] is true`,
				send: "matrix encryption is on but no encryptor is configured"},
		},
		"notifiarr": {
			one("base_url", "https://:443/Mk1", "notifiarr base URL is invalid"),
			one("api_key", "", "notifiarr API key is not configured"),
			one("api_key", "Mk1", "notifiarr API key must be 16-128 characters of letters, digits, '_' or '-'"),
			one("channel_id", " ", "notifiarr channel ID is not configured"),
			one("channel_id", "Mk1", "notifiarr channel ID must be a numeric Discord channel ID"),
			one("color", "Mk1", "notifiarr color must be six hex digits without '#'"),
			one("base_url", "Mk1", "notifiarr base URL is invalid"),
			one("base_url", "ftp://Mk1.example.test", "notifiarr base URL must use http or https"),
			one("base_url", "https://Mk1@proxy.example.test",
				"notifiarr base URL must not contain userinfo, a query or a fragment"),
		},
		"ntfy": {
			one("url", " ", "ntfy topic URL is not configured"),
			one("url", "Mk1", "ntfy topic URL is invalid"),
			one("url", "https://:443/Mk1", "ntfy topic URL is invalid"),
			one("url", "ftp://ntfy.example.test/Mk1", "ntfy topic URL must use http or https"),
			one("url", "https://ntfy.example.test/Mk1.x", "ntfy topic is invalid"),
			one("url", "https://ntfy.example.test/", "ntfy topic URL has no topic"),
			{set: map[string]any{"url": "https://ntfy.example.test", "template": "detailed",
				"custom_template": `{"topic": "x", "message": "m"}`}, key: "url", want: "ntfy topic URL has no topic"},
			{set: map[string]any{"url": "https://ntfy.example.test", "template": "custom"}, key: "url",
				want: "ntfy topic URL has no topic"},
		},
		"pinglet": {
			one("base_url", "https://:443/Mk1", "pinglet base URL is invalid"),
			one("namespace", "", "pinglet namespace is not configured"),
			one("namespace", "Mk1/x", "pinglet namespace is invalid"),
			one("topic", "", "pinglet topic is not configured"),
			one("topic", "Mk1", "pinglet topic must be 1-32 characters of a-z, 0-9, '-' or '_', "+
				"starting and ending with a letter or digit"),
			one("api_key", " ", "pinglet API key is not configured"),
			one("priority", "Mk1", "pinglet priority is not supported"),
			one("level", "Mk1", "pinglet level is not supported"),
			one("base_url", "Mk1", "pinglet base URL is invalid"),
			one("base_url", "ftp://Mk1.example.test", "pinglet base URL must use http or https"),
			one("base_url", "https://pinglet.example.test#Mk1",
				"pinglet base URL must not contain userinfo, a query or a fragment"),
		},
		"pushover": append([]constructionCase{
			one("api_token", " ", "pushover API token is not configured"),
			one("user_key", "", "pushover user key is not configured"),
		}, apiBaseCases("pushover")...),
		"slack": {
			one("webhook_url", " ", "slack webhook URL is not configured"),
			one("webhook_url", "https://hooks.example.test/Mk1", slackShape),
		},
		"telegram": append([]constructionCase{
			one("bot_token", " ", "telegram bot token is not configured"),
			one("bot_token", "0000:Mk1/../x", tokenCharacter),
			one("bot_token", "0000:Mk1 x", tokenCharacter),
			one("bot_token", "0000:Mk1?x=1", tokenCharacter),
			one("bot_token", "0000:Mk1é", tokenCharacter),
			one("chat_id", " ", "telegram chat ID is not configured"),
		}, apiBaseCases("telegram")...),
		"trigv": append([]constructionCase{
			one("channel", " ", "trigv channel is not configured"),
			one("api_key", "", "trigv API key is not configured"),
			one("channel", strings.Repeat("Mk1x", 30)+"x", "trigv channel must be at most 120 characters"),
			one("level", "Mk1", "trigv level is not supported"),
			one("delivery_urgency", "Mk1", "trigv delivery_urgency is not supported"),
		}, apiBaseCases("trigv")...),
		"twilio": append([]constructionCase{
			one("account_sid", "", "twilio account SID is not configured"),
			one("account_sid", "AC0000Mk1", `twilio account SID must be "AC" followed by 32 hex characters`),
			one("auth_token", " ", "twilio auth token is not configured"),
			one("auth_token", "Mk1\ntoken", "twilio auth token must not contain control characters"),
			one("api_key_sid", "SK0000Mk1", `twilio API key SID must be "SK" followed by 32 hex characters`),
			{set: set("from", nil), key: "from", want: "twilio: either from or messaging_service_sid must be configured"},
			{set: set("messaging_service_sid", "MG00000000000000000000000000000003"), key: "from",
				want: "twilio: messaging_service_sid must not be set when from is set"},
			one("from", "Mk1\nOps", "twilio from must not contain control characters"),
			one("from", "Mk1!", "twilio from must be an E.164 number, whatsapp: E.164 number, short code, or alphanumeric sender ID"),
			{set: map[string]any{"from": nil, "messaging_service_sid": "MG0000Mk1"}, key: "messaging_service_sid",
				want: `twilio messaging service SID must be "MG" followed by 32 hex characters`},
			one("to", " ", "twilio to is not configured"),
			one("to", "+15550100199\nMk1", "twilio to must not contain control characters"),
			one("to", "Mk1Ops", "twilio to must be an E.164 number or whatsapp: E.164 number"),
			one("to", "whatsapp:+15550100199", `twilio to and from must both use or both omit the "whatsapp:" prefix`),
		}, apiBaseCases("twilio")...),
		"webhook": {
			one("url", " ", "webhook URL is not configured"),
			one("url", "://Mk1", "webhook URL is invalid"),
			one("url", "ftp://Mk1.example.test", "webhook URL must use http or https"),
			one("url", "Mk1", "webhook URL must use http or https"),
			one("url", "https:///Mk1", "webhook URL must use http or https"),
			one("url", "https://:443/Mk1", "webhook URL must use http or https"),
			one("url", "https://Mk1@hook.example.test", "webhook URL must not contain userinfo or a fragment"),
			one("url", "https://hook.example.test/#Mk1", "webhook URL must not contain userinfo or a fragment"),
			one("headers", "Mk1", `webhook header line 1 must be "Name: value"`),
			one("headers", "Host: Mk1", "webhook header line 1: header is not allowed"),
			one("method", "Mk1", `webhook method must be "POST" or "PUT"`),
			one("body_format", "Mk1", `webhook body format must be "json" or "form"`),
			{set: map[string]any{"body_format": "form", "headers": "Content-Type: text/Mk1"}, key: "headers",
				want: "webhook Content-Type header does not match the form body format"},
		},
		"webpush": {
			one("vapid_public_key", "", "webpush: VAPID public key is not configured"),
			{set: set("vapid_public_key", "Mk1!"), key: "vapid_public_key",
				want: "webpush: VAPID public key: invalid base64url encoding: illegal base64 data at input byte 3"},
			{set: set("vapid_public_key", otherPublic), key: "vapid_private_key",
				want: "webpush: VAPID public/private key pair does not match"},
			one("vapid_private_key", " ", "webpush: VAPID private key is not configured"),
			one("vapid_private_key", "Mk1!",
				"webpush: VAPID private key: invalid base64url encoding: illegal base64 data at input byte 3"),
			one("vapid_subject", "", "webpush: VAPID subject is not configured"),
			one("vapid_subject", "Mk1", subject),
			one("endpoint", "", "webpush: endpoint is not configured"),
			one("endpoint", "https://push.example.test/%zzMk1",
				"webpush: build VAPID header: webpush: endpoint is not a valid URL"),
			one("endpoint", "ftp://push.example.test/Mk1", "webpush: endpoint must use http or https"),
			one("endpoint", "https:///Mk1", "webpush: endpoint must use http or https"),
			one("endpoint", "https://:443/Mk1", "webpush: endpoint must use http or https"),
			one("p256dh", "", "webpush: p256dh is not configured"),
			one("p256dh", "Mk1!", "webpush: encrypt payload: webpush: p256dh: invalid base64url encoding: "+
				"illegal base64 data at input byte 3"),
			one("p256dh", base64.RawURLEncoding.EncodeToString(make([]byte, 64)),
				"webpush: encrypt payload: webpush: p256dh: expected 65-byte uncompressed P-256 point, got 64 bytes"),
			one("auth", "", "webpush: auth is not configured"),
			one("auth", "Mk1!", "webpush: encrypt payload: webpush: auth: invalid base64url encoding: "+
				"illegal base64 data at input byte 3"),
			one("auth", base64.RawURLEncoding.EncodeToString(make([]byte, 15)),
				"webpush: encrypt payload: webpush: auth: expected 16-byte secret, got 15 bytes"),
			one("ttl", -1, "webpush: ttl must not be negative"),
			one("urgency", "High", "webpush: invalid urgency"),
			one("topic", "Mk1 x", "webpush: invalid topic: must be 1-32 URL-safe base64 characters"),
		},
		"zulip": {
			one("base_url", "", "zulip base URL is not configured"),
			one("base_url", "https://:443/Mk1", "zulip base URL is invalid"),
			one("base_url", "Mk1", "zulip base URL is invalid"),
			one("base_url", "ftp://Mk1.example.test", "zulip base URL must use http or https"),
			one("base_url", "https://Mk1@zulip.example.test",
				"zulip base URL must not contain userinfo, a query or a fragment"),
			one("base_url", "https://zulip.example.test?k=Mk1",
				"zulip base URL must not contain userinfo, a query or a fragment"),
			one("base_url", "https://zulip.example.test/#Mk1",
				"zulip base URL must not contain userinfo, a query or a fragment"),
			one("bot_email", " ", "zulip bot email is not configured"),
			one("bot_email", "Mk1:bot@example.test", "zulip bot email must not contain ':' or control characters"),
			one("api_key", " ", "zulip API key is not configured"),
			one("api_key", "Mk1\nkey", "zulip API key must not contain control characters"),
			{set: set("channel", nil), key: "channel", want: zulipMissingDest},
			{set: map[string]any{"channel": nil, "recipients": []string{}}, key: "channel", want: zulipMissingDest},
			{set: set("recipients", []string{"ops@example.com"}), key: "channel",
				want: "zulip: recipients must not be set when channel is set"},
			one("channel", "Mk1\nchan", "zulip channel must not contain control characters"),
			{set: map[string]any{"channel": nil, "recipients": []string{"ops@example.com", " "}},
				key: "recipients", want: "zulip: recipients must not contain an empty value"},
			{set: map[string]any{"channel": nil, "recipients": []string{"Mk1\n@example.com"}},
				key: "recipients", want: "zulip recipients must not contain control characters"},
			{set: map[string]any{"channel": nil, "recipients": []string{"0"}},
				key: "recipients", want: zulipInvalidRec},
			{set: map[string]any{"channel": nil, "recipients": []string{"-1"}},
				key: "recipients", want: zulipInvalidRec},
			{set: map[string]any{"channel": nil, "recipients": []string{"007"}},
				key: "recipients", want: zulipInvalidRec},
			{set: map[string]any{"channel": nil, "recipients": []string{"alice"}},
				key: "recipients", want: zulipInvalidRec},
			{set: map[string]any{"channel": nil, "recipients": []string{"Mk1"}},
				key: "recipients", want: zulipInvalidRec},
			{set: map[string]any{"channel": nil, "recipients": []string{"9", "Mk1@example.com"}},
				key: "recipients", want: "zulip recipients must be either all user IDs or all email addresses"},
			one("topic", "Mk1\nAlerts", "zulip topic must not contain control characters"),
		},
	}
}

// noRequests is a transport for a sender that must not send anything.
func noRequests(t *testing.T) *transport.Wrapper {
	t.Helper()
	rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("a request was sent")
		return nil, errors.New("no requests expected")
	})
	return transport.NewWrapper(
		transport.WithURLValidator(func(raw string, _ bool) (string, error) { return raw, nil }),
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
	)
}

// Every rule is checked by the factory, and by Send for a sender made with the
// typed constructor.
func TestConstructionRules(t *testing.T) {
	cases := constructionCases(t)
	usable := usableConfigs(t)
	if got := slices.Sorted(maps.Keys(cases)); !slices.Equal(got, notify.RegisteredTypes()) {
		t.Fatalf("cases for %v, providers %v", got, notify.RegisteredTypes())
	}
	for name, rules := range cases {
		t.Run(name, func(t *testing.T) {
			config := func() map[string]any {
				c := maps.Clone(usable[name])
				if name != "email" {
					c["transport"] = noRequests(t)
				}
				return c
			}
			for _, tt := range rules {
				bad := config()
				for key, value := range tt.set {
					if value == nil {
						delete(bad, key)
						continue
					}
					bad[key] = value
				}
				if err := assertRejected(t, name, bad, tt.key); err != nil && err.Error() != tt.want {
					t.Errorf("New %v: got %q, want %q", tt.set, err, tt.want)
				}

				// A typed constructor checks nothing, so change the Config of
				// a usable sender as a host would have filled it.
				sender, err := notify.New(name, config())
				if err != nil {
					t.Fatal(err)
				}
				fields := configFields(t, sender)
				for key, value := range tt.set {
					if value == nil {
						fields[key].SetZero()
						continue
					}
					fields[key].Set(reflect.ValueOf(value))
				}
				want := tt.send
				if want == "" {
					want = tt.want
				}
				err = sender.Send(context.Background(), notify.Message{Title: "t", Body: "b"})
				var settingErr *notify.SettingError
				if !errors.As(err, &settingErr) {
					t.Errorf("Send %v: got %v, want a *notify.SettingError", tt.set, err)
					continue
				}
				if settingErr.Provider != name || settingErr.Key != tt.key || err.Error() != want {
					t.Errorf("Send %v: got key %q and %q, want key %q and %q",
						tt.set, settingErr.Key, err, tt.key, want)
				}
				if strings.Contains(err.Error(), rejectedMarker) {
					t.Errorf("Send %v: the error quotes the value: %v", tt.set, err)
				}
			}
		})
	}
}

// Every error of a factory is a *notify.SettingError, whatever is wrong.
func TestObjectErrorsAreSettingErrors(t *testing.T) {
	usable := usableConfigs(t)
	for name, keys := range map[string][]string{
		"discord": {"transport"},
		"email":   {"mailer", "renderer", "template_name"},
		"matrix":  {"transport", "encrypt", "encryptor"},
	} {
		for _, key := range keys {
			config := maps.Clone(usable[name])
			if name != "email" {
				config["transport"] = noRequests(t)
			}
			config[key] = rejectedMarker
			assertRejected(t, name, config, key)
		}
	}
}

// Configurations that work must keep building and sending.
func TestUsableSettingsStillSend(t *testing.T) {
	usable := usableConfigs(t)
	offCurve := make([]byte, 65)
	offCurve[0] = 4
	for _, tt := range []struct {
		name, provider string
		set            map[string]any
	}{
		{"nil and unknown values", "apprise", map[string]any{
			"urls": nil, "tag": nil, "notify_type": nil, "format": nil, "unknown": 1,
		}},
		{"empty list beside a key", "apprise", set("urls", []any{})},
		{"enums in any case", "apprise", map[string]any{"notify_type": " Warning ", "format": "HTML"}},
		{"unknown template", "gotify", set("template", "Mk1")},
		{"upper case scheme", "gotify", set("base_url", "HTTP://gotify.example.test")},
		{"nil renderer", "email", map[string]any{"renderer": nil, "template_name": nil}},
		{"empty fragment", "webhook", set("url", "https://hook.example.test/in#")},
		{"plain http", "webhook", set("url", " http://hook.example.test ")},
		{"sub-path base", "pushover", set("base_url", "https://proxy.example.test/pushover/")},
		{"padded token", "telegram", set("bot_token", " 0000:FAKE_-x\n")},
		{"token without id", "telegram", set("bot_token", "bot-FAKE_1")},
		{"channel name", "telegram", set("chat_id", "@example")},
		{"topic from the template", "ntfy", map[string]any{
			"url": "https://ntfy.example.test", "template": "custom",
			"custom_template": `{"topic": "x", "message": "m"}`,
		}},
		{"topic from an unset template", "ntfy", map[string]any{
			"url": "https://ntfy.example.test/sub/", "custom_template": `{"topic": "x", "message": "m"}`,
		}},
		{"zero ttl", "webpush", set("ttl", 0)},
		{"decoded ttl", "webpush", set("ttl", float64(60))},
		{"int64 ttl", "webpush", set("ttl", int64(60))},
		{"whatsapp pair", "twilio", map[string]any{"from": "whatsapp:+15550100100", "to": "whatsapp:+15550100199"}},
		{"alphanumeric sender", "twilio", set("from", "HermesOps")},
		{"messaging service with whatsapp", "twilio", map[string]any{
			"from": nil, "messaging_service_sid": "MG00000000000000000000000000000003", "to": "whatsapp:+15550100199",
		}},
		{"api key auth", "twilio", set("api_key_sid", "SK00000000000000000000000000000002")},
		{"empty recipients beside channel", "zulip", set("recipients", []string{})},
	} {
		config := maps.Clone(usable[tt.provider])
		maps.Copy(config, tt.set)
		if _, err := capture(t, tt.provider, config, notify.Message{Title: "t", Body: "b"}); err != nil {
			t.Errorf("%s %s: %v", tt.provider, tt.name, err)
		}
	}

	// Key formats are not guessed at: a p256dh of the right length builds.
	config := maps.Clone(usable["webpush"])
	config["p256dh"] = base64.RawURLEncoding.EncodeToString(offCurve)
	config["transport"] = noRequests(t)
	if _, err := notify.New("webpush", config); err != nil {
		t.Errorf("webpush off-curve p256dh: %v", err)
	}
}

// A token stored with surrounding space is sent without it.
func TestTelegramSendsTheTrimmedToken(t *testing.T) {
	var path string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		path = r.URL.EscapedPath()
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Header: make(http.Header)}, nil
	})
	sender, err := notify.New("telegram", map[string]any{
		"transport": transport.NewWrapper(
			transport.WithURLValidator(func(raw string, _ bool) (string, error) { return raw, nil }),
			transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
			transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
		),
		"bot_token": " 0000:FAKE\n", "chat_id": "42",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(context.Background(), notify.Message{Title: "t", Body: "b"}); err != nil {
		t.Fatal(err)
	}
	if path != "/bot0000:FAKE/sendMessage" {
		t.Errorf("path = %q", path)
	}
}

// A ttl that no int holds is out of range on every architecture, whichever way
// a conversion would have turned it.
func TestTTLOutOfRange(t *testing.T) {
	for _, ttl := range []float64{1e19, -1e19, -float64(math.MinInt)} {
		config := usableConfigs(t)["webpush"]
		config["transport"] = noRequests(t)
		config["ttl"] = ttl
		const want = `webpush: config["ttl"] is out of range`
		if err := assertRejected(t, "webpush", config, "ttl"); err != nil && err.Error() != want {
			t.Errorf("ttl %g: got %q, want %q", ttl, err, want)
		}
	}
}
