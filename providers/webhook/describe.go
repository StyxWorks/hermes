package webhook

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "webhook",
	DisplayName: "Webhook",
	Categories:  []notify.Category{notify.CategoryAutomation},
	Connection:  notify.ConnectionHTTP,
	SelfHosted:  true,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "url",
			Label:       "URL",
			Type:        notify.InputURL,
			Required:    true,
			Secret:      true,
			Destination: true,
			Help:        "Address that receives the payload.",
			Example:     "https://hooks.example.com/not-a-real-path",
		},
		{
			Key:         "headers",
			Label:       "Request headers",
			Type:        notify.InputMultiline,
			Secret:      true,
			Destination: true,
			Help: "Extra request headers, one \"Name: value\" per line, " +
				"for example \"Authorization: Bearer ...\".",
		},
		{
			Key:      "method",
			Label:    "Method",
			Type:     notify.InputSelect,
			Advanced: true,
			Default:  "POST",
			Help:     "HTTP method of the request.",
			Choices: []notify.Choice{
				{Value: "POST", Label: "POST"},
				{Value: "PUT", Label: "PUT"},
			},
		},
		{
			Key:      "body_format",
			Label:    "Body format",
			Type:     notify.InputSelect,
			Advanced: true,
			Default:  "json",
			Help:     "How the rendered template is sent.",
			Choices: []notify.Choice{
				{Value: "json", Label: "JSON"},
				{Value: "form", Label: "Form"},
			},
		},
	}, regconfig.TemplateSettings(false)...),
}
