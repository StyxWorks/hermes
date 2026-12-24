package matrix

import (
	"context"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
)

func TestClientSendRejectsEmptyHomeserverURL(t *testing.T) {
	// The nil wrapper is never used: Send returns before dispatching.
	err := New(Config{}, nil).Send(context.Background(), notify.Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "homeserver URL is not configured") {
		t.Fatalf("expected not-configured error, got: %v", err)
	}
}
