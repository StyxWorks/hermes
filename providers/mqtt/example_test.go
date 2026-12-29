package mqtt_test

import (
	"context"
	"log"
	"net/netip"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/mqtt"
	"github.com/styxworks/hermes/transport"
)

// Publish to a broker on the public internet over TLS.
func ExampleNew() {
	sender := mqtt.New(mqtt.Config{
		Dialer:    transport.NewDialer(), // public addresses only
		BrokerURL: "mqtts://broker.example.com",
		Topic:     "alerts/hermes",
		Username:  "not-a-real-user",
		Password:  "not-a-real-password",
	})

	err := sender.Send(context.Background(), notify.Message{Title: "Backup", Body: "The backup finished."})
	if err != nil {
		log.Print(err)
	}
}

// Publish over WebSocket to a broker on a private network. Every port of every address in the
// allowed prefix can then be reached, so keep it as narrow as you can.
func ExampleNew_privateNetwork() {
	sender := mqtt.New(mqtt.Config{
		Dialer:    transport.NewDialer(netip.MustParsePrefix("192.168.1.0/24")),
		BrokerURL: "wss://broker.home.example:8884/mqtt",
		Topic:     "alerts/hermes",
		Username:  "not-a-real-user",
		Password:  "not-a-real-password",
		// CACert: the PEM text of the private certificate authority.
	})

	if err := sender.Send(context.Background(), notify.Message{Body: "The door is open."}); err != nil {
		log.Print(err)
	}
}
