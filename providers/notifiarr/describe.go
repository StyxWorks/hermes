package notifiarr

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "notifiarr",
	DisplayName: "Notifiarr",
	Categories:  []notify.Category{notify.CategoryMedia, notify.CategoryChat},
	Connection:  notify.ConnectionHTTP,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:      "api_key",
			Label:    "API key",
			Type:     notify.InputString,
			Required: true,
			Secret:   true,
			Help:     "Notifiarr API key: 16 to 128 letters, digits, '_' or '-'.",
			Example:  "not-a-real-api-key",
		},
		{
			Key:         "channel_id",
			Label:       "Discord channel ID",
			Type:        notify.InputString,
			Required:    true,
			Destination: true,
			Help:        "Numeric ID of the Discord channel to post to.",
			Example:     "123456789012345678",
		},
		{
			Key:      "name",
			Label:    "Application name",
			Type:     notify.InputString,
			Advanced: true,
			Help:     "Application name that Notifiarr records for the notification.",
			Example:  "Backup server",
			Default:  defaultName,
		},
		{
			Key:      "color",
			Label:    "Embed color",
			Type:     notify.InputString,
			Advanced: true,
			Help:     `Six hex digits without "#". Unset leaves the color out.`,
			Example:  "3498db",
		},
		{
			Key:         "base_url",
			Label:       "API address",
			Type:        notify.InputURL,
			Destination: true,
			Advanced:    true,
			Help:        "Overrides the Notifiarr address, for a proxy or a test server. The API key is sent to it.",
			Example:     "https://notifiarr.example.com",
			Default:     defaultBaseURL,
		},
	}, regconfig.TemplateSettings(false)...),
}
