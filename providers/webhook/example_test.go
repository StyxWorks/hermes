package webhook_test

import (
	"context"
	"fmt"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webhook"
	"github.com/styxworks/hermes/transport"
)

// POST a JSON payload to any endpoint.
func Example() {
	client := webhook.New(webhook.Config{
		URL:      "https://hooks.example.com/notify",
		Template: "detailed", // includes Message.Data
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{
		Title: "Deploy finished",
		Body:  "api v1.4.2 is live",
		Data:  map[string]any{"service": "api"},
	}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send webhook: %v", err)
	}
}

// Check a custom template against a sample message without sending anything.
func ExampleRenderPreview() {
	tmpl := `{"text": {{toJSON .Title}}, "service": {{toJSON .Data.service}}, "at": {{toJSON .Time}}}`

	rendered, _, err := webhook.RenderPreview(tmpl, notify.Message{
		Title:     "Deploy finished",
		Timestamp: time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC),
		Data:      map[string]any{"service": "api"},
	})
	if err != nil {
		fmt.Println("invalid template:", err)
		return
	}
	fmt.Println(rendered)
	// Output: {"text": "Deploy finished", "service": "api", "at": "2026-01-02T15:04:05Z"}
}
