package discord

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "discord",
	DisplayName: "Discord",
	Categories:  []notify.Category{notify.CategoryChat},
	Connection:  notify.ConnectionHTTP,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "webhook_url",
			Label:       "Webhook URL",
			Type:        notify.InputURL,
			Required:    true,
			Secret:      true,
			Destination: true,
			Help: "Webhook URL from the channel's integration settings. " +
				"Anyone who has it can post to the channel.",
			Example: "https://discord.com/api/webhooks/000000000000000000/not-a-real-token",
		},
	}, regconfig.TemplateSettings(true)...),
}
