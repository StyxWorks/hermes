package mqtt

import (
	"bytes"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

const maxFuzzInput = 4 << 10

func FuzzReadReply(f *testing.F) {
	f.Add(connAccepted)
	f.Add(pubAck)
	f.Add([]byte{0x20, 2, 1, 0})
	f.Add([]byte{0x20, 0xff, 0xff, 0x7f})
	f.Add([]byte{0x40})
	f.Fuzz(func(t *testing.T, in []byte) {
		if len(in) > maxFuzzInput {
			t.Skip()
		}
		code, err := readConnAck(bytes.NewReader(in))
		if err == nil && !bytes.HasPrefix(in, []byte{0x20, 2, 0, code}) {
			t.Fatalf("accepted CONNACK %x", in)
		}
		if readPubAck(bytes.NewReader(in)) == nil && !bytes.HasPrefix(in, pubAck) {
			t.Fatalf("accepted PUBACK %x", in)
		}
	})
}

func FuzzCheckTopic(f *testing.F) {
	for _, topic := range []string{"", " ", "a/b", "$SYS/x", "a//b", "a/+", "#", "a\x00", "\u0085", "\xff", strings.Repeat("a", 100)} {
		f.Add(topic)
	}
	f.Fuzz(func(t *testing.T, topic string) {
		if len(topic) > maxFuzzInput {
			t.Skip()
		}
		if checkTopic(topic) != nil {
			return
		}
		if strings.TrimSpace(topic) == "" || !utf8.ValidString(topic) || strings.ContainsAny(topic, "+#") ||
			strings.ContainsFunc(topic, unicode.IsControl) {
			t.Fatalf("accepted topic %q", topic)
		}
	})
}
