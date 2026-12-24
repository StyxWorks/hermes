package webpush

import (
	"strconv"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "webpush",
	DisplayName: "Web Push",
	Categories:  []notify.Category{notify.CategoryPush},
	Connection:  notify.ConnectionHTTP,
	HostCode: "VAPID keys (GenerateVAPIDKeyPair), a service worker that reads title and message, " +
		"and one sender per browser subscription.",
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:          "vapid_public_key",
			Label:        "VAPID public key",
			Type:         notify.InputString,
			Required:     true,
			HostProvided: true,
			Help:         "Public key of the application, in base64url. Browsers subscribe with the same key.",
		},
		{
			Key:          "vapid_private_key",
			Label:        "VAPID private key",
			Type:         notify.InputString,
			Required:     true,
			Secret:       true,
			HostProvided: true,
			Help:         "Private key of the same pair, in base64url. It is never sent.",
		},
		{
			Key:      "vapid_subject",
			Label:    "Contact",
			Type:     notify.InputString,
			Required: true,
			Help:     "A mailto: or https:// address at which the push service can reach you.",
			Example:  "mailto:ops@example.com",
		},
		{
			Key:          "endpoint",
			Label:        "Endpoint",
			Type:         notify.InputURL,
			Required:     true,
			Secret:       true,
			Destination:  true,
			HostProvided: true,
			Help:         "Push service URL of the browser's subscription.",
		},
		{
			Key:          "p256dh",
			Label:        "Subscriber public key",
			Type:         notify.InputString,
			Required:     true,
			HostProvided: true,
			Help:         "The subscription's p256dh key, in base64url without padding.",
		},
		{
			Key:          "auth",
			Label:        "Subscriber auth secret",
			Type:         notify.InputString,
			Required:     true,
			Secret:       true,
			HostProvided: true,
			Help:         "The subscription's auth secret, in base64url without padding.",
		},
		{
			Key:      "ttl",
			Label:    "Time to live (seconds)",
			Type:     notify.InputNumber,
			Advanced: true,
			Help: "How long the push service keeps the message while the browser is offline. " +
				"0 means the default, four weeks.",
			Example: "86400",
			Default: strconv.Itoa(DefaultTTL),
		},
		{
			Key:      "urgency",
			Label:    "Urgency",
			Type:     notify.InputSelect,
			Advanced: true,
			Help:     "Unset leaves the urgency to the push service.",
			Choices: []notify.Choice{
				{Value: "very-low", Label: "Very low"},
				{Value: "low", Label: "Low"},
				{Value: "normal", Label: "Normal"},
				{Value: "high", Label: "High"},
			},
		},
		{
			Key:      "topic",
			Label:    "Replacement topic",
			Type:     notify.InputString,
			Advanced: true,
			Help: "An undelivered message with the same topic is replaced. " +
				"Up to 32 letters, digits, '_' or '-'.",
			Example: "backup-status",
		},
	}, regconfig.TemplateSettings(false)...),
}
