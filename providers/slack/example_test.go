package slack_test

import (
	"context"
	"fmt"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/slack"
	"github.com/styxworks/hermes/transport"
)

// Send a message to a Slack Incoming Webhook.
func Example() {
	client := slack.New(slack.Config{
		WebhookURL: "https://hooks.slack.com/services/T-EXAMPLE/B-EXAMPLE/not-a-real-secret",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Slack: %v", err)
	}
}

// Check a webhook URL before saving it.
func ExampleValidateWebhookURL() {
	err := slack.ValidateWebhookURL("https://hooks.slack.com/services/T-EXAMPLE/B-EXAMPLE/not-a-real-secret")
	fmt.Println(err)

	err = slack.ValidateWebhookURL("https://example.com/services/T/B/x")
	fmt.Println(err != nil)
	// Output:
	// <nil>
	// true
}
