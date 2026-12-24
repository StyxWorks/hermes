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
			Help:        "Address that receives the JSON payload by POST.",
			Example:     "https://hooks.example.com/not-a-real-path",
		},
	}, regconfig.TemplateSettings(false)...),
}
