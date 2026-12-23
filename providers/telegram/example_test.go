package telegram_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/telegram"
	"github.com/styxworks/hermes/transport"
)

// Send a message to a Telegram chat through a bot.
func Example() {
	client := telegram.New(telegram.Config{
		BotToken: "000000:not-a-real-token",
		ChatID:   "-1000000000000",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Telegram: %v", err)
	}
}
