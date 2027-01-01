package twilio_test

import (
	"context"
	"log"
	"strings"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/twilio"
	"github.com/styxworks/hermes/transport"
)

// Send an SMS notification via Twilio using a sender phone number.
func Example() {
	client := twilio.New(twilio.Config{
		AccountSID: "AC00000000000000000000000000000000",
		AuthToken:  "not-a-real-auth-token",
		From:       "+15550100100",
		To:         "+15550100199",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send via Twilio: %v", err)
	}
}

// Send an SMS notification via Twilio using a Messaging Service and API Key.
func Example_messagingServiceAndAPIKey() {
	client := twilio.New(twilio.Config{
		AccountSID:          "AC00000000000000000000000000000000",
		APIKeySID:           "SK" + strings.Repeat("0", 32),
		AuthToken:           "not-a-real-auth-token",
		MessagingServiceSID: "MG00000000000000000000000000000000",
		To:                  "+15550100199",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Disk warning", Body: "/var is 92% full"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send via Twilio: %v", err)
	}
}
