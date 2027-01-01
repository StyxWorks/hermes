package zulip

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "zulip",
	DisplayName: "Zulip",
	Categories:  []notify.Category{notify.CategoryChat},
	Connection:  notify.ConnectionHTTP,
	SelfHosted:  true,
	ExactlyOne:  [][]string{{"channel", "recipients"}},
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "base_url",
			Label:       "Server address",
			Type:        notify.InputURL,
			Required:    true,
			Destination: true,
			Help:        "Root address of your Zulip server, without a user name, query or fragment. /api/v1/messages is appended.",
			Example:     "https://zulip.example.com",
		},
		{
			Key:      "bot_email",
			Label:    "Bot email",
			Type:     notify.InputString,
			Required: true,
			Help:     "Email address of the Zulip bot used for HTTP Basic authentication. Must not contain ':' or control characters.",
			Example:  "alerts-bot@zulip.example.com",
		},
		{
			Key:      "api_key",
			Label:    "API key",
			Type:     notify.InputString,
			Required: true,
			Secret:   true,
			Help:     "Zulip bot API key used for HTTP Basic authentication. Must not contain control characters.",
			Example:  "not-a-real-api-key",
		},
		{
			Key:         "channel",
			Label:       "Channel",
			Type:        notify.InputString,
			Destination: true,
			Help: "Zulip channel (formerly stream) name or numeric channel ID. " +
				"Set this or recipients, not both.",
			Example: "alerts",
		},
		{
			Key:         "recipients",
			Label:       "Recipients",
			Type:        notify.InputList,
			Destination: true,
			Help: "User email addresses or positive integer user IDs for a direct message (Zulip 7.0+). " +
				"Do not mix IDs and emails. Set these or channel, not both.",
			Example: "ops@example.com",
		},
		{
			Key:         "topic",
			Label:       "Topic",
			Type:        notify.InputString,
			Destination: true,
			Help: "Fixed topic name for channel messages. Overrides a template topic when set; " +
				"otherwise the topic comes from the template or message title. Ignored for direct messages.",
			Example: "Alerts",
		},
	}, regconfig.TemplateSettings(true)...),
}
