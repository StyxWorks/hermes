package discord_test

import (
	"context"
	"fmt"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/discord"
	"github.com/styxworks/hermes/transport"
)

// Send a Discord embed built from a custom template.
func Example() {
	client := discord.New(discord.Config{
		WebhookURL:     "https://discord.com/api/webhooks/000000000000000000/not-a-real-token",
		Template:       "custom",
		CustomTemplate: `{"embeds": [{"title": {{toJSON .Title}}, "description": {{toJSON .Message}}}]}`,
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Discord: %v", err)
	}
}

// Check a webhook URL before saving it.
func ExampleValidateWebhookURL() {
	err := discord.ValidateWebhookURL("https://discord.com/api/webhooks/000000000000000000/not-a-real-token")
	fmt.Println(err)

	err = discord.ValidateWebhookURL("https://example.com/api/webhooks/1/x")
	fmt.Println(err != nil)
	// Output:
	// <nil>
	// true
}

// Convert a webhook URL to its short display form. The result contains the
// webhook token, so treat it as a secret.
func ExampleNormalizeURL() {
	fmt.Println(discord.NormalizeURL("https://discord.com/api/webhooks/000000000000000000/not-a-real-token"))
	// Output: discord://not-a-real-token@000000000000000000
}
