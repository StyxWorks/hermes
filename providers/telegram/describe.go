package telegram

import (
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "telegram",
	DisplayName: "Telegram",
	Categories:  []notify.Category{notify.CategoryChat},
	Connection:  notify.ConnectionHTTP,
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:      "bot_token",
			Label:    "Bot token",
			Type:     notify.InputString,
			Required: true,
			Secret:   true,
			Help:     "Token of your bot, as BotFather gives it.",
			Example:  "123456:not-a-real-token",
		},
		{
			Key:         "chat_id",
			Label:       "Chat ID",
			Type:        notify.InputString,
			Required:    true,
			Destination: true,
			Help:        "ID of the chat, or the @username of a public channel.",
			Example:     "-1000000000000",
		},
		{
			Key:         "base_url",
			Label:       "API address",
			Type:        notify.InputURL,
			Destination: true,
			Advanced:    true,
			Help:        "Overrides the Telegram Bot API address, for testing. The bot token is sent to it.",
			Example:     "https://telegram.example.com",
			Default:     defaultBaseURL,
		},
	}, regconfig.TemplateSettings(true)...),
}
