package pushover

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "pushover",
	DisplayName: "Pushover",
	Categories:  []notify.Category{notify.CategoryPush},
	Connection:  notify.ConnectionHTTP,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "user_key",
			Label:       "User or group key",
			Type:        notify.InputString,
			Required:    true,
			Secret:      true,
			Destination: true,
			Help:        "Key of the user or group that receives the notification.",
			Example:     "not-a-real-user-key",
		},
		{
			Key:      "api_token",
			Label:    "Application API token",
			Type:     notify.InputString,
			Required: true,
			Secret:   true,
			Help:     "API token of your Pushover application.",
			Example:  "not-a-real-api-token",
		},
		{
			Key:         "base_url",
			Label:       "API address",
			Type:        notify.InputURL,
			Destination: true,
			Advanced:    true,
			Help:        "Overrides the Pushover address, for testing. Both keys are sent to it.",
			Example:     "https://pushover.example.com",
			Default:     defaultBaseURL,
		},
	}, regconfig.TemplateSettings(true)...),
}
