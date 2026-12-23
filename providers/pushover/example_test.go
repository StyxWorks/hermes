package pushover_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/pushover"
	"github.com/styxworks/hermes/transport"
)

// Send a Pushover notification.
func Example() {
	client := pushover.New(pushover.Config{
		UserKey:  "not-a-real-user-key",
		APIToken: "not-a-real-api-token",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Pushover: %v", err)
	}
}
