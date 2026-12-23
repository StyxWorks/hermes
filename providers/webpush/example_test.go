package webpush_test

import (
	"context"
	"fmt"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webpush"
	"github.com/styxworks/hermes/transport"
)

// Send a Web Push message to one browser subscription. The upper-case values
// are placeholders: load your VAPID keys and the subscription from storage.
func Example() {
	client := webpush.New(webpush.Config{
		VAPIDPublicKey:  "YOUR-VAPID-PUBLIC-KEY",
		VAPIDPrivateKey: "YOUR-VAPID-PRIVATE-KEY",
		VAPIDSubject:    "mailto:ops@example.com",

		Endpoint: "https://push.example.com/SUBSCRIPTION-ID",
		P256dh:   "SUBSCRIPTION-P256DH-KEY",
		Auth:     "SUBSCRIPTION-AUTH-SECRET",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send web push: %v", err)
	}
}

// Generate the VAPID key pair once, at setup time, and store it. Never log the
// private key.
func ExampleGenerateVAPIDKeyPair() {
	publicKey, privateKey, err := webpush.GenerateVAPIDKeyPair()
	if err != nil {
		log.Printf("generate VAPID keys: %v", err)
		return
	}
	fmt.Println(len(publicKey), len(privateKey))
	// Output: 87 43
}
