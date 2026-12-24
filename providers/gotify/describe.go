package gotify

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "gotify",
	DisplayName: "Gotify",
	Categories:  []notify.Category{notify.CategoryPush},
	Connection:  notify.ConnectionHTTP,
	SelfHosted:  true,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "base_url",
			Label:       "Server address",
			Type:        notify.InputURL,
			Required:    true,
			Destination: true,
			FormerKeys: []notify.FormerKey{{
				Key: "url",
				Note: "The old value was the full message address, posted to as given. base_url gets /message " +
					"appended unless its path already ends in it, so check a stored link that does not end in /message.",
			}},
			Help: "Address of your Gotify server, a sub-path allowed. " +
				"/message is added unless the path already ends in it.",
			Example: "https://gotify.example.com",
		},
		{
			Key:         "token",
			Label:       "Application token",
			Type:        notify.InputString,
			Secret:      true,
			Destination: true,
			Help:        "Application token from the Gotify server, sent in the X-Gotify-Key header.",
			Example:     "not-a-real-token",
		},
	}, regconfig.TemplateSettings(false)...),
}
