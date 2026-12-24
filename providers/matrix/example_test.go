package matrix_test

import (
	"context"
	"log"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix"
	"github.com/styxworks/hermes/transport"
)

// Send to a Matrix room. The token's user must already have joined it, and the
// message is not end-to-end encrypted.
func Example() {
	client := matrix.New(matrix.Config{
		HomeserverURL: "https://matrix.example.org",
		RoomID:        "!not-a-real-room:example.org",
		AccessToken:   "not-a-real-token",
	}, transport.NewWrapper())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Matrix: %v", err)
	}
}
