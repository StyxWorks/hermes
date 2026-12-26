package trigv

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "trigv",
	DisplayName: "Trigv",
	Categories:  []notify.Category{notify.CategoryPush},
	Connection:  notify.ConnectionHTTP,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "channel",
			Label:       "Channel",
			Type:        notify.InputString,
			Required:    true,
			Destination: true,
			Help:        "Slug of the channel to publish to: case-sensitive, at most 120 characters.",
			Example:     "general",
		},
		{
			Key:         "api_key",
			Label:       "API key",
			Type:        notify.InputString,
			Required:    true,
			Secret:      true,
			Destination: true,
			Help:        "Trigv API key with the events:write scope. It selects the workspace.",
			Example:     "trgv_not-a-real-key",
		},
		{
			Key:         "base_url",
			Label:       "API address",
			Type:        notify.InputURL,
			Destination: true,
			Advanced:    true,
			Help:        "Overrides the Trigv address, for a compatible or test server. The API key is sent to it.",
			Example:     "https://trigv.example.com",
			Default:     defaultBaseURL,
		},
		{
			Key:   "level",
			Label: "Level",
			Type:  notify.InputSelect,
			Help:  "Unset uses Trigv's default, info. A level set by the custom template wins.",
			Choices: []notify.Choice{
				{Value: "info", Label: "Info"},
				{Value: "success", Label: "Success"},
				{Value: "warning", Label: "Warning"},
				{Value: "error", Label: "Error"},
			},
		},
		{
			Key:   "delivery_urgency",
			Label: "Delivery urgency",
			Type:  notify.InputSelect,
			Help:  "Unset uses Trigv's default, standard. A delivery urgency set by the custom template wins.",
			Choices: []notify.Choice{
				{Value: "standard", Label: "Standard"},
				{Value: "time_sensitive", Label: "Time sensitive"},
			},
		},
	}, regconfig.TemplateSettings(false)...),
}
