package slack

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "slack",
	DisplayName: "Slack",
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
			Help:        "Incoming Webhook URL from your Slack app. Anyone who has it can post.",
			Example:     "https://hooks.slack.com/services/T-EXAMPLE/B-EXAMPLE/not-a-real-secret",
		},
	}, regconfig.TemplateSettings(true)...),
}
