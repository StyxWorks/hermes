package zulip_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/zulip"
	"github.com/styxworks/hermes/transport"
)

// Send a notification to a Zulip channel.
func Example() {
	client := zulip.New(zulip.Config{
		BaseURL:  "https://zulip.example.com",
		BotEmail: "alerts-bot@zulip.example.com",
		APIKey:   "not-a-real-api-key",
		Channel:  "alerts",
		Topic:    "Deployments",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Zulip: %v", err)
	}
}

// Send a direct message to Zulip users by email address (Zulip Server 7.0+).
func Example_directMessage() {
	client := zulip.New(zulip.Config{
		BaseURL:    "https://zulip.example.com",
		BotEmail:   "alerts-bot@zulip.example.com",
		APIKey:     "not-a-real-api-key",
		Recipients: []string{"ops@zulip.example.com"},
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Disk warning", Body: "/var is 92% full"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send direct message via Zulip: %v", err)
	}
}
