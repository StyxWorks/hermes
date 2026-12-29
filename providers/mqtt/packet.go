package mqtt

import (
	"errors"
	"io"
)

// MQTT 3.1.1 packets. Only what a publisher sends and reads is here.
const (
	typeConnect    = 0x10
	typeConnAck    = 0x20
	typePublish    = 0x30
	typePubAck     = 0x40
	typeDisconnect = 0xe0

	protocolLevel = 4
	keepAlive     = 60 // seconds; a connection lives far shorter

	flagCleanSession = 0x02
	flagPassword     = 0x40
	flagUsername     = 0x80

	// packetID identifies the one PUBLISH of a connection.
	packetID = 1
)

// errProtocol is a reply that is not the one expected.
var errProtocol = errors.New("protocol error")

var disconnectPacket = []byte{typeDisconnect, 0}

// newPacket puts the fixed header, header and the remaining length, before
// body. The settings and payload limits keep body far below the protocol's
// largest remaining length.
func newPacket(header byte, body []byte) []byte {
	p := []byte{header}
	n := len(body)
	for {
		b := byte(n % 128)
		n /= 128
		if n > 0 {
			b |= 0x80
		}
		p = append(p, b)
		if n == 0 {
			return append(p, body...)
		}
	}
}

// appendString appends s with its two-byte length. s is at most 65535 bytes.
func appendString(p []byte, s string) []byte {
	p = append(p, byte(len(s)>>8), byte(len(s)))
	return append(p, s...)
}

// connectPacket builds CONNECT. A password needs the user name flag, so an
// empty user name is sent with it.
func connectPacket(clientID, username, password string) []byte {
	flags := byte(flagCleanSession)
	if username != "" || password != "" {
		flags |= flagUsername
	}
	if password != "" {
		flags |= flagPassword
	}
	body := appendString(nil, "MQTT")
	body = append(body, protocolLevel, flags, 0, keepAlive)
	body = appendString(body, clientID)
	if flags&flagUsername != 0 {
		body = appendString(body, username)
	}
	if flags&flagPassword != 0 {
		body = appendString(body, password)
	}
	return newPacket(typeConnect, body)
}

// publishPacket builds PUBLISH, with DUP 0.
func publishPacket(topic string, qos byte, retain bool, payload []byte) []byte {
	header := typePublish | qos<<1
	if retain {
		header |= 1
	}
	body := appendString(nil, topic)
	if qos > 0 {
		body = append(body, 0, packetID)
	}
	return newPacket(header, append(body, payload...))
}

// readReply reads the four bytes of a CONNACK or PUBACK. No buffer is sized by
// anything the broker declares.
func readReply(r io.Reader) ([4]byte, error) {
	var reply [4]byte
	_, err := io.ReadFull(r, reply[:])
	return reply, err
}

// readConnAck returns the return code of a CONNACK. Session Present must be 0,
// as Clean Session is always 1.
func readConnAck(r io.Reader) (byte, error) {
	reply, err := readReply(r)
	if err != nil {
		return 0, err
	}
	if reply[0] != typeConnAck || reply[1] != 2 || reply[2] != 0 {
		return 0, errProtocol
	}
	return reply[3], nil
}

// readPubAck reads the PUBACK of the published packet.
func readPubAck(r io.Reader) error {
	reply, err := readReply(r)
	if err != nil {
		return err
	}
	if reply != [4]byte{typePubAck, 2, 0, packetID} {
		return errProtocol
	}
	return nil
}
