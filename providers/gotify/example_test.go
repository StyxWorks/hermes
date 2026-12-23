package gotify_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/gotify"
	"github.com/styxworks/hermes/transport"
)

// Push a message to a Gotify server.
func Example() {
	client := gotify.New(gotify.Config{
		URL:   "https://gotify.example.com/message",
		Token: "not-a-real-token",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Gotify: %v", err)
	}
}
