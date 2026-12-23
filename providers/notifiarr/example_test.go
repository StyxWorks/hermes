package notifiarr_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/notifiarr"
	"github.com/styxworks/hermes/transport"
)

// Post to a Discord channel through Notifiarr.
func Example() {
	client := notifiarr.New(notifiarr.Config{
		APIKey:    "not-a-real-api-key",
		ChannelID: "100000000000000000",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Notifiarr: %v", err)
	}
}
