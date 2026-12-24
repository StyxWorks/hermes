package ntfy

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "ntfy",
	DisplayName: "ntfy",
	Categories:  []notify.Category{notify.CategoryPush},
	Connection:  notify.ConnectionHTTP,
	SelfHosted:  true,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "url",
			Label:       "Topic URL",
			Type:        notify.InputURL,
			Required:    true,
			Secret:      true,
			Destination: true,
			Help: "The last path segment is the topic, which works as a password on a public server. " +
				`If the custom template sets the topic, give the server address, ending a sub-path with "/".`,
			Example: "https://ntfy.example.com/not-a-real-topic",
		},
		{
			Key:     "token",
			Label:   "Access token",
			Type:    notify.InputString,
			Secret:  true,
			Help:    "Access token, if the server needs one.",
			Example: "tk_not-a-real-token",
		},
	}, regconfig.TemplateSettings(true)...),
}
