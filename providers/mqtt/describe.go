package mqtt

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        providerName,
	DisplayName: "MQTT",
	Categories:  []notify.Category{notify.CategoryAutomation},
	Connection:  notify.ConnectionDirect,
	SelfHosted:  true,
	HostCode: "A Dialer that opens the connection and decides which addresses are allowed, " +
		"for example transport.NewDialer.",
	Settings: append([]notify.Setting{
		{
			Key:          "dialer",
			Label:        "Dialer",
			Type:         notify.InputObject,
			Required:     true,
			HostProvided: true,
			Help:         "Opens the connection to the broker. The application supplies it.",
		},
		{
			Key:         "broker_url",
			Label:       "Broker URL",
			Type:        notify.InputURL,
			Required:    true,
			Destination: true,
			Help: "Address of the broker: mqtts or wss for TLS, mqtt or ws for plaintext. " +
				"A WebSocket address may need a path such as /mqtt.",
			Example: "mqtts://broker.example.com",
		},
		{
			Key:         "topic",
			Label:       "Topic",
			Type:        notify.InputString,
			Required:    true,
			Destination: true,
			Help:        "Topic to publish to, without the wildcards + and #.",
			Example:     "alerts/hermes",
		},
		{
			Key:     "username",
			Label:   "User name",
			Type:    notify.InputString,
			Help:    "User name for the broker, if it needs one.",
			Example: "not-a-real-user",
		},
		{
			Key:     "password",
			Label:   "Password",
			Type:    notify.InputString,
			Secret:  true,
			Help:    "Password for the broker, if it needs one.",
			Example: "not-a-real-password",
		},
		{
			Key:      "qos",
			Label:    "Quality of service",
			Type:     notify.InputSelect,
			Advanced: true,
			Default:  "1",
			Help:     "1 waits for the broker to acknowledge the message. 0 does not.",
			Choices: []notify.Choice{
				{Value: "0", Label: "0 (at most once)"},
				{Value: "1", Label: "1 (at least once)"},
			},
		},
		{
			Key:      "retain",
			Label:    "Retain",
			Type:     notify.InputBool,
			Advanced: true,
			Default:  "false",
			Help:     "Ask the broker to keep the message for later subscribers.",
		},
		{
			Key:      "client_id",
			Label:    "Client ID",
			Type:     notify.InputString,
			Advanced: true,
			Help: "MQTT client identifier. Unset uses a random one for each message; " +
				"messages sent at once with the same one can fail.",
			Example: "hermesalerts",
		},
		{
			Key:         "ca_cert",
			Label:       "CA certificate",
			Type:        notify.InputMultiline,
			Advanced:    true,
			Destination: true,
			Help:        "PEM certificates to trust instead of the system's, for mqtts and wss.",
		},
		{
			Key:          "allow_plaintext",
			Label:        "Allow plaintext",
			Type:         notify.InputBool,
			Advanced:     true,
			HostProvided: true,
			Default:      "false",
			Help:         "Allows mqtt and ws URLs, which send the password in clear text.",
		},
	}, regconfig.TemplateSettings(false)...),
}
