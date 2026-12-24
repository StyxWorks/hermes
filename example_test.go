package notify_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	notify "github.com/styxworks/hermes"
	_ "github.com/styxworks/hermes/providers/all" // register every built-in provider
	"github.com/styxworks/hermes/transport"
)

// Build Senders by type name, as from a configuration file, and fan one
// Message out to all of them.
func Example() {
	// One Wrapper can be shared by every HTTP-based provider.
	w := transport.NewWrapper()

	configs := map[string]map[string]any{
		"slack": {
			"transport":   w,
			"webhook_url": "https://hooks.slack.com/services/T-EXAMPLE/B-EXAMPLE/not-a-real-secret",
		},
		"ntfy": {
			"transport": w,
			"url":       "https://ntfy.example.com/alerts",
		},
	}

	var senders []notify.Sender
	for name, config := range configs {
		sender, err := notify.New(name, config)
		if err != nil {
			log.Printf("configure %s: %v", name, err)
			return
		}
		senders = append(senders, sender)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Backup failed", Body: "nightly backup did not finish"}

	// Try every destination, even if an earlier one fails.
	var errs []error
	for _, sender := range senders {
		errs = append(errs, sender.Send(ctx, msg))
	}
	if err := errors.Join(errs...); err != nil {
		log.Printf("send notification: %v", err)
	}
}

// consoleSender is a notify.Sender that prints instead of delivering.
type consoleSender struct{ name string }

func (s consoleSender) Send(_ context.Context, msg notify.Message) error {
	_, err := fmt.Printf("%s: %s - %s\n", s.name, msg.Title, msg.Body)
	return err
}

// Anything with a Send method is a Sender, so your own destinations fan out
// alongside the built-in ones.
func ExampleSender() {
	senders := []notify.Sender{
		consoleSender{name: "ops"},
		consoleSender{name: "audit"},
	}
	msg := notify.Message{Title: "Disk almost full", Body: "/var is at 91%"}

	for _, sender := range senders {
		if err := sender.Send(context.Background(), msg); err != nil {
			log.Printf("send notification: %v", err)
		}
	}
	// Output:
	// ops: Disk almost full - /var is at 91%
	// audit: Disk almost full - /var is at 91%
}

// Check a configured type name against the providers compiled into the
// binary.
func ExampleRegisteredTypes() {
	types := notify.RegisteredTypes()

	for _, name := range []string{"discord", "email", "carrier-pigeon"} {
		fmt.Println(name, slices.Contains(types, name))
	}
	// Output:
	// discord true
	// email true
	// carrier-pigeon false
}

// New reports incomplete configuration as an error.
func ExampleNew_missingConfig() {
	_, err := notify.New("discord", map[string]any{
		"webhook_url": "https://discord.com/api/webhooks/000000000000000000/not-a-real-token",
	})
	fmt.Println(err)
	// Output: discord: config["transport"] must be a non-nil *transport.Wrapper
}

// List a provider's settings, to draw its settings form without code for that
// provider.
func ExampleDescribe() {
	d, ok := notify.Describe("gotify")
	if !ok {
		return // a provider without a description is still usable
	}

	fmt.Println(d.DisplayName, d.Categories)
	for _, s := range d.Settings {
		if s.HostProvided {
			continue // your code supplies it, not the user
		}
		fmt.Printf("%s (%s) required=%t secret=%t\n", s.Label, s.Type, s.Required, s.Secret)
	}
	// Output:
	// Gotify [push]
	// Server address (url) required=true secret=false
	// Application token (string) required=false secret=true
	// Template (select) required=false secret=false
	// Custom template (multiline) required=false secret=false
}
