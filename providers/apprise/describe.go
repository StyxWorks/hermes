package apprise

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "apprise",
	DisplayName: "Apprise API",
	Categories:  []notify.Category{notify.CategoryPush, notify.CategoryAutomation},
	Connection:  notify.ConnectionHTTP,
	SelfHosted:  true,
	ExactlyOne:  [][]string{{"config_key", "urls"}},
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "base_url",
			Label:       "Server address",
			Type:        notify.InputURL,
			Required:    true,
			Destination: true,
			Help:        "Root address of your Apprise API server, without a user name, query or fragment.",
			Example:     "https://apprise.example.com",
		},
		{
			Key:         "config_key",
			Label:       "Configuration key",
			Type:        notify.InputString,
			Secret:      true,
			Destination: true,
			Help: "Key of a configuration saved on the Apprise server: 1 to 128 letters, digits, '_' or '-'. " +
				"Set this or the destination URLs, not both.",
			Example: "example-config-key",
		},
		{
			Key:         "urls",
			Label:       "Destination URLs",
			Type:        notify.InputList,
			Secret:      true,
			Destination: true,
			Help: "Apprise URLs of the destinations, which the Apprise server sends to. " +
				"Set these or the configuration key, not both.",
			Example: "discord://000000000000000000/not-a-real-token",
		},
		{
			Key:         "tag",
			Label:       "Tag",
			Type:        notify.InputString,
			Destination: true,
			Advanced:    true,
			Help: "Apprise tag expression that selects destinations. A space means and, a comma means or. " +
				"It overrides a tag set by the custom template.",
			Example: "devops",
		},
		{
			Key:      "notify_type",
			Label:    "Notification type",
			Type:     notify.InputSelect,
			Advanced: true,
			Help:     "Unset uses the server's default, info. A type set by the custom template wins.",
			Choices: []notify.Choice{
				{Value: "info", Label: "Info"},
				{Value: "success", Label: "Success"},
				{Value: "warning", Label: "Warning"},
				{Value: "failure", Label: "Failure"},
			},
		},
		{
			Key:      "format",
			Label:    "Content format",
			Type:     notify.InputSelect,
			Advanced: true,
			Help:     "Unset leaves the format to the server. A format set by the custom template wins.",
			Choices: []notify.Choice{
				{Value: "text", Label: "Plain text"},
				{Value: "markdown", Label: "Markdown"},
				{Value: "html", Label: "HTML"},
			},
		},
		{
			Key:      "basic_auth_user",
			Label:    "User name",
			Type:     notify.InputString,
			Advanced: true,
			Help:     "User name, if the Apprise server requires HTTP Basic authentication.",
			Example:  "hermes",
		},
		{
			Key:      "basic_auth_password",
			Label:    "Password",
			Type:     notify.InputString,
			Secret:   true,
			Advanced: true,
			Help:     "Password for HTTP Basic authentication.",
			Example:  "not-a-real-password",
		},
	}, regconfig.TemplateSettings(true)...),
}
