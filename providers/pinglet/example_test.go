package pinglet_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/pinglet"
	"github.com/styxworks/hermes/transport"
)

// Publish to a Pinglet topic.
func Example() {
	client := pinglet.New(pinglet.Config{
		Namespace: "acme",
		Topic:     "alerts",
		APIKey:    "pinglet_not-a-real-key",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("publish to Pinglet: %v", err)
	}
}
