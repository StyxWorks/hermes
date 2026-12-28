package trigv_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/trigv"
	"github.com/styxworks/hermes/transport"
)

// Publish to a Trigv channel.
func Example() {
	client := trigv.New(trigv.Config{
		APIKey:  "trgv_not-a-real-key",
		Channel: "general",
		Level:   "success",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("publish to Trigv: %v", err)
	}
}
