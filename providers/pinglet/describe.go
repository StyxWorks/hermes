package pinglet

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "pinglet",
	DisplayName: "Pinglet",
	Categories:  []notify.Category{notify.CategoryPush},
	Connection:  notify.ConnectionHTTP,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "namespace",
			Label:       "Namespace",
			Type:        notify.InputString,
			Required:    true,
			Destination: true,
			Help:        "Namespace that owns the topic: letters, digits, '.', '_', '~' or '-'.",
			Example:     "acme",
		},
		{
			Key:         "topic",
			Label:       "Topic",
			Type:        notify.InputString,
			Required:    true,
			Destination: true,
			Help: "1 to 32 of a-z, 0-9, '-' or '_', starting and ending with a letter or digit. " +
				"It is created on first publish.",
			Example: "alerts",
		},
		{
			Key:      "api_key",
			Label:    "Publish key",
			Type:     notify.InputString,
			Required: true,
			Secret:   true,
			Help:     "Pinglet publish key for the namespace.",
			Example:  "pinglet_not-a-real-key",
		},
		{
			Key:         "base_url",
			Label:       "API address",
			Type:        notify.InputURL,
			Destination: true,
			Advanced:    true,
			Help:        "Overrides the Pinglet address, for a compatible or test server. The publish key is sent to it.",
			Example:     "https://pinglet.example.com",
			Default:     defaultBaseURL,
		},
		{
			Key:   "priority",
			Label: "Priority",
			Type:  notify.InputSelect,
			Help:  "Unset uses Pinglet's default, normal. A priority set by the custom template wins.",
			Choices: []notify.Choice{
				{Value: "silent", Label: "Silent"},
				{Value: "normal", Label: "Normal"},
				{Value: "urgent", Label: "Urgent"},
			},
		},
		{
			Key:   "level",
			Label: "Level",
			Type:  notify.InputSelect,
			Help:  "Unset uses Pinglet's default, info. A level set by the custom template wins.",
			Choices: []notify.Choice{
				{Value: "info", Label: "Info"},
				{Value: "success", Label: "Success"},
				{Value: "warning", Label: "Warning"},
				{Value: "error", Label: "Error"},
			},
		},
	}, regconfig.TemplateSettings(false)...),
}
