package mqtt

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRemainingLength(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want []byte
	}{
		{0, []byte{0x00}},
		{127, []byte{0x7f}},
		{128, []byte{0x80, 0x01}},
		{16383, []byte{0xff, 0x7f}},
		{16384, []byte{0x80, 0x80, 0x01}},
		{2097152, []byte{0x80, 0x80, 0x80, 0x01}},
	} {
		got := newPacket(0x30, make([]byte, tc.n))
		want := append([]byte{0x30}, tc.want...)
		if !bytes.HasPrefix(got, want) || len(got) != len(want)+tc.n {
			t.Errorf("newPacket(%d): header %x, length %d", tc.n, got[:min(len(got), 6)], len(got))
		}
	}
}

func TestConnectPacket(t *testing.T) {
	head := func(length, flags byte) []byte {
		return []byte{0x10, length, 0, 4, 'M', 'Q', 'T', 'T', 4, flags, 0, 60, 0, 2, 'i', 'd'}
	}
	for _, tc := range []struct {
		name, user, password string
		want                 []byte
	}{
		{"anonymous", "", "", head(14, 0x02)},
		{"user", "u", "", append(head(17, 0x82), 0, 1, 'u')},
		{"both", "u", "pw", append(head(21, 0xc2), 0, 1, 'u', 0, 2, 'p', 'w')},
		{"password only", "", "pw", append(head(20, 0xc2), 0, 0, 0, 2, 'p', 'w')},
	} {
		if got := connectPacket("id", tc.user, tc.password); !bytes.Equal(got, tc.want) {
			t.Errorf("%s: %x, want %x", tc.name, got, tc.want)
		}
	}
}

func TestPublishPacket(t *testing.T) {
	for _, tc := range []struct {
		name   string
		qos    byte
		retain bool
		want   []byte
	}{
		{"qos0", 0, false, []byte{0x30, 5, 0, 1, 't', '{', '}'}},
		{"qos0 retained", 0, true, []byte{0x31, 5, 0, 1, 't', '{', '}'}},
		{"qos1", 1, false, []byte{0x32, 7, 0, 1, 't', 0, 1, '{', '}'}},
		{"qos1 retained", 1, true, []byte{0x33, 7, 0, 1, 't', 0, 1, '{', '}'}},
	} {
		if got := publishPacket("t", tc.qos, tc.retain, []byte("{}")); !bytes.Equal(got, tc.want) {
			t.Errorf("%s: %x, want %x", tc.name, got, tc.want)
		}
	}
}

func TestReadReply(t *testing.T) {
	code, err := readConnAck(bytes.NewReader([]byte{0x20, 2, 0, 5}))
	if code != 5 || err != nil {
		t.Errorf("readConnAck = %d, %v", code, err)
	}
	for name, reply := range map[string][]byte{
		"session present": {0x20, 2, 1, 0},
		"wrong type":      {0x40, 2, 0, 0},
		"oversized":       {0x20, 0xff, 0xff, 0x7f},
		"wrong flags":     {0x21, 2, 0, 0},
	} {
		if _, err := readConnAck(bytes.NewReader(reply)); !errors.Is(err, errProtocol) {
			t.Errorf("readConnAck %s: %v", name, err)
		}
	}
	if _, err := readConnAck(strings.NewReader("\x20\x02")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short reply: %v", err)
	}
	if err := readPubAck(bytes.NewReader(pubAck)); err != nil {
		t.Errorf("readPubAck: %v", err)
	}
	for _, reply := range [][]byte{{0x40, 2, 0, 2}, {0x40, 3, 0, 1}, {0x20, 2, 0, 1}, {0x50, 2, 0, 1}} {
		if err := readPubAck(bytes.NewReader(reply)); !errors.Is(err, errProtocol) {
			t.Errorf("readPubAck %x: %v", reply, err)
		}
	}
	if err := readPubAck(strings.NewReader("")); !errors.Is(err, io.EOF) {
		t.Errorf("no reply: %v", err)
	}
}
