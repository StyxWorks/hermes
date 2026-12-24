package e2ee_test

import (
	"context"
	"log"
	"slices"
	"sync"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"github.com/styxworks/hermes/transport"
)

// memoryStore is only for this example: a host must store the state durably,
// for example in a file or a database row.
type memoryStore struct {
	mu       sync.Mutex
	state    []byte
	revision uint64
}

func (s *memoryStore) Load(context.Context) ([]byte, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.state), s.revision, nil
}

func (s *memoryStore) Save(_ context.Context, state []byte, revision uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.revision {
		return e2ee.ErrConflict
	}
	s.state, s.revision = slices.Clone(state), revision+1
	return nil
}

// Set up a new device of a bot account, then send to an encrypted room. The
// account already has cross-signing and a recovery key.
func Example() {
	wrapper := transport.NewWrapper()
	encryptor, err := e2ee.New(e2ee.Config{
		Wrapper: wrapper,
		Store:   &memoryStore{},
		// At least 32 random bytes, kept as a secret.
		PickleKey: []byte("not-a-real-pickle-key-0000000000"),
		OnSkipped: func(_ context.Context, s e2ee.Skipped) {
			log.Printf("no Matrix room key for %s %s: %s", s.UserID, s.DeviceID, s.Reason)
		},
	})
	if err != nil {
		log.Print(err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	if err := encryptor.Setup(ctx, e2ee.SetupRequest{
		HomeserverURL: "https://matrix.example.org",
		AccessToken:   "not-a-real-token",
		RecoveryKey:   "not a real recovery key",
	}); err != nil {
		log.Printf("set up Matrix encryption: %v", err)
		return
	}

	// One Encryptor serves every Client of the same device.
	client := matrix.New(matrix.Config{
		HomeserverURL: "https://matrix.example.org",
		RoomID:        "!not-a-real-room:example.org",
		AccessToken:   "not-a-real-token",
		Encrypt:       true,
		Encryptor:     encryptor,
	}, wrapper)

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := client.Send(ctx, msg); err != nil {
		log.Printf("send to Matrix: %v", err)
	}
}
