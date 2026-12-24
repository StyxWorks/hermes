package matrix

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "matrix",
	DisplayName: "Matrix",
	Categories:  []notify.Category{notify.CategoryChat},
	Connection:  notify.ConnectionHTTP,
	SelfHosted:  true,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "base_url",
			Label:       "Homeserver address",
			Type:        notify.InputURL,
			Required:    true,
			Destination: true,
			FormerKeys:  []notify.FormerKey{{Key: "homeserver_url"}},
			Help: "Address of the homeserver's Client-Server API. " +
				"This is not the server name: no discovery is done.",
			Example: "https://matrix.example.org",
		},
		{
			Key:         "room_id",
			Label:       "Room ID",
			Type:        notify.InputString,
			Required:    true,
			Destination: true,
			Help: `ID of the room, which starts with "!". Room aliases are not supported. ` +
				"The sending user must have joined the room.",
			Example: "!not-a-real-room:example.org",
		},
		{
			Key:      "access_token",
			Label:    "Access token",
			Type:     notify.InputString,
			Required: true,
			Secret:   true,
			Help:     "Access token of the sending user. It is not refreshed.",
			Example:  "not-a-real-access-token",
		},
		{
			Key:      "msg_type",
			Label:    "Message type",
			Type:     notify.InputSelect,
			Advanced: true,
			Help:     "Matrix's default push rules do not notify for a notice.",
			Default:  msgTypeText,
			Choices: []notify.Choice{
				{Value: msgTypeText, Label: "Message"},
				{Value: msgTypeNotice, Label: "Notice"},
			},
		},
		{
			Key:      "encrypt",
			Label:    "End-to-end encryption",
			Type:     notify.InputBool,
			Advanced: true,
			Needs:    "encryptor",
			Help:     "Encrypts messages. A message that cannot be encrypted is not sent.",
			Default:  "false",
		},
		{
			Key:          "encryptor",
			Label:        "Encryptor",
			Type:         notify.InputObject,
			Advanced:     true,
			HostProvided: true,
			Help:         "A matrix.Encryptor that does the encryption. The application supplies it.",
		},
	}, regconfig.TemplateSettings(false)...),
}
