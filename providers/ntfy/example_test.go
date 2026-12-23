package ntfy_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/ntfy"
	"github.com/styxworks/hermes/transport"
)

// Publish to an ntfy topic with a priority and tags.
func Example() {
	client := ntfy.New(ntfy.Config{
		URL:      "https://ntfy.example.com/alerts",
		Token:    "tk_not-a-real-token", // optional
		Template: "custom",
		CustomTemplate: `{"title": {{toJSON .Title}}, "message": {{toJSON .Message}},
			"priority": 4, "tags": ["warning"]}`,
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Disk almost full", Body: "/var is at 91%"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("publish to ntfy: %v", err)
	}
}
