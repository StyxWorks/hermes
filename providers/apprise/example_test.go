package apprise_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/apprise"
	"github.com/styxworks/hermes/transport"
)

// Forward a notification to your own Apprise API server, using a
// configuration saved on that server.
func Example() {
	client := apprise.New(apprise.Config{
		BaseURL:   "https://apprise.example.com",
		ConfigKey: "my-config",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Apprise: %v", err)
	}
}
