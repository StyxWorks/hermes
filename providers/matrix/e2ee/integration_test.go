//go:build integration

package e2ee_test

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"github.com/styxworks/hermes/transport"
)

// TestIntegration runs against a homeserver on this machine. It is skipped
// unless all of these are set:
//
//	HERMES_MATRIX_TEST_URL           e.g. http://localhost:8008
//	HERMES_MATRIX_TEST_USER          the bot account
//	HERMES_MATRIX_TEST_PASSWORD
//	HERMES_MATRIX_TEST_RECOVERY_KEY
//	HERMES_MATRIX_TEST_ROOM          an encrypted room that the bot has joined
//
// The bot account must already have cross-signing and a recovery key, and
// another member of the room must have a verified device. Every run logs in two
// new devices of the bot, one to send and one to check that the message can be
// read, and sends one message.
//
// With HERMES_MATRIX_TEST_STATE_DIR, the sending device's state is kept there
// and the device stays logged in. Without it, both devices are logged out.
func TestIntegration(t *testing.T) {
	env := map[string]string{}
	for _, name := range []string{"URL", "USER", "PASSWORD", "RECOVERY_KEY", "ROOM"} {
		if env[name] = strings.TrimSpace(os.Getenv("HERMES_MATRIX_TEST_" + name)); env[name] == "" {
			t.Skip("HERMES_MATRIX_TEST_" + name + " is not set")
		}
	}
	homeserver, err := url.Parse(env["URL"])
	if err != nil || !slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, homeserver.Hostname()) {
		t.Fatal("HERMES_MATRIX_TEST_URL must be a homeserver on this machine")
	}
	roomID := id.RoomID(env["ROOM"])
	discard := zerolog.New(io.Discard)
	ctx, cancel := context.WithTimeout(discard.WithContext(t.Context()), 3*time.Minute)
	defer cancel()

	// The witness is a second device of the bot, so it is given the key.
	witness := login(t, ctx, env, "hermes e2ee integration test (witness)", true)
	machine := witnessMachine(t, ctx, witness, env["RECOVERY_KEY"])

	stateDir := os.Getenv("HERMES_MATRIX_TEST_STATE_DIR")
	keep := stateDir != ""
	if !keep {
		stateDir = t.TempDir()
	}
	store := &fileStore{path: filepath.Join(stateDir, "state.bin")}
	if _, err := os.Stat(store.path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the state directory must not hold a state yet: every run is a new device")
	}
	bot := login(t, ctx, env, "hermes e2ee integration test", !keep)
	t.Logf("sending device %s, witness device %s", bot.DeviceID, witness.DeviceID)

	pickleKey := make([]byte, 32)
	_, _ = rand.Read(pickleKey)
	if keep {
		if err := os.WriteFile(filepath.Join(stateDir, "pickle.key"), pickleKey, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wrapper := transport.NewWrapper(transport.WithAllowHTTP(true))
	newClient := func() (*e2ee.Encryptor, *matrix.Client) {
		encryptor, err := e2ee.New(e2ee.Config{
			Wrapper:   wrapper,
			Store:     store,
			PickleKey: pickleKey,
			OnSkipped: func(_ context.Context, s e2ee.Skipped) {
				t.Logf("skipped %s %s: %s", s.UserID, s.DeviceID, s.Reason)
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return encryptor, matrix.New(matrix.Config{
			HomeserverURL: env["URL"],
			RoomID:        env["ROOM"],
			AccessToken:   bot.AccessToken,
			Encrypt:       true,
			Encryptor:     encryptor,
		}, wrapper)
	}
	request := e2ee.SetupRequest{HomeserverURL: env["URL"], AccessToken: bot.AccessToken}

	encryptor, client := newClient()
	if err := client.Send(ctx, notify.Message{Body: "must not be sent"}); !errors.Is(err, e2ee.ErrNotSetUp) {
		t.Fatalf("Send before Setup: %v, want ErrNotSetUp", err)
	}
	if err := encryptor.Setup(ctx, request); !errors.Is(err, e2ee.ErrRecoveryKeyRequired) {
		t.Fatalf("Setup without the recovery key: %v, want ErrRecoveryKeyRequired", err)
	}
	request.RecoveryKey = env["RECOVERY_KEY"]
	if err := encryptor.Setup(ctx, request); err != nil {
		t.Fatalf("Setup: %v", err)
	}

	// As after a restart of the host.
	encryptor, client = newClient()
	request.RecoveryKey = ""
	if err := encryptor.Setup(ctx, request); err != nil {
		t.Fatalf("Setup again, without the recovery key: %v", err)
	}
	marker := "sent by the real providers/matrix/e2ee module at " + time.Now().Format(time.RFC3339)
	if err := client.Send(ctx, notify.Message{Title: "Hermes e2ee integration test", Body: marker}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	body, trust := read(t, ctx, witness, machine, roomID, bot.DeviceID)
	if !strings.Contains(body, marker) {
		t.Fatalf("the witness read %q", body)
	}
	if trust < id.TrustStateCrossSignedTOFU {
		t.Errorf("the witness sees the sending device as %s", trust)
	}
	t.Logf("the witness decrypted the message from a device that it sees as %s", trust)
}

// describe gives what may be logged of a mautrix error, which holds the request.
func describe(err error) string {
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.RespError != nil {
		return httpErr.RespError.ErrCode
	}
	return "no usable answer"
}

// login makes a new device of the bot.
func login(t *testing.T, ctx context.Context, env map[string]string, name string, logout bool) *mautrix.Client {
	t.Helper()
	client, err := mautrix.NewClient(env["URL"], "", "")
	if err != nil {
		t.Fatal("HERMES_MATRIX_TEST_URL is invalid")
	}
	client.Log = zerolog.New(io.Discard)
	client.Client = &http.Client{Timeout: 30 * time.Second}
	if _, err := client.Login(ctx, &mautrix.ReqLogin{
		Type:                     mautrix.AuthTypePassword,
		Identifier:               mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: env["USER"]},
		Password:                 env["PASSWORD"],
		InitialDeviceDisplayName: name,
		StoreCredentials:         true,
	}); err != nil {
		t.Fatalf("log in: %s", describe(err))
	}
	if logout {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if _, err := client.Logout(ctx); err != nil {
				t.Errorf("log out: %s", describe(err))
			}
		})
	}
	return client
}

// witnessMachine uploads the witness's keys and cross-signs it, with mautrix
// alone.
func witnessMachine(t *testing.T, ctx context.Context, client *mautrix.Client, recoveryKey string) *crypto.OlmMachine {
	t.Helper()
	discard := zerolog.New(io.Discard)
	mach := crypto.NewOlmMachine(client, &discard, crypto.NewMemoryStore(nil), encryptedRoom{})
	t.Cleanup(mach.Destroy)
	if err := mach.Load(ctx); err != nil {
		t.Fatal("witness: load")
	}
	if err := mach.ShareKeys(ctx, 0); err != nil {
		t.Fatalf("witness: upload keys: %s", describe(err))
	}
	keyID, metadata, err := mach.SSSS.GetDefaultKeyData(ctx)
	if err != nil {
		t.Fatalf("witness: secret storage: %s", describe(err))
	}
	key, err := metadata.VerifyRecoveryKey(keyID, recoveryKey)
	if err != nil {
		t.Fatal("witness: the recovery key is wrong")
	}
	if err := mach.FetchCrossSigningKeysFromSSSS(ctx, key); err != nil {
		t.Fatalf("witness: cross-signing keys: %s", describe(err))
	}
	if err := mach.SignOwnDevice(ctx, mach.OwnIdentity()); err != nil {
		t.Fatalf("witness: sign the device: %s", describe(err))
	}
	return mach
}

// read receives the room key and decrypts the newest message of the sender.
func read(t *testing.T, ctx context.Context, client *mautrix.Client, mach *crypto.OlmMachine, roomID id.RoomID, sender id.DeviceID) (string, id.TrustState) {
	t.Helper()
	sync, err := client.SyncRequest(ctx, 0, "", "", false, event.PresenceOffline)
	if err != nil {
		t.Fatalf("witness: sync: %s", describe(err))
	}
	for _, evt := range sync.ToDevice.Events {
		evt.Type.Class = event.ToDeviceEventType
		if err := evt.Content.ParseRaw(evt.Type); err == nil {
			mach.HandleToDeviceEvent(ctx, evt)
		}
	}
	history, err := client.Messages(ctx, roomID, "", "", mautrix.DirectionBackward, nil, 20)
	if err != nil {
		t.Fatalf("witness: read the room: %s", describe(err))
	}
	for _, evt := range history.Chunk {
		if evt.Type.Type != event.EventEncrypted.Type || evt.Content.Raw["device_id"] != string(sender) {
			continue
		}
		evt.Type.Class, evt.RoomID = event.MessageEventType, roomID
		if err := evt.Content.ParseRaw(evt.Type); err != nil {
			t.Fatal("witness: the event does not parse")
		}
		plain, err := mach.DecryptMegolmEvent(ctx, evt)
		if err != nil {
			t.Fatalf("witness: decrypt: %v", err)
		}
		body, _ := plain.Content.Raw["body"].(string)
		return body, plain.Mautrix.TrustState
	}
	t.Fatal("witness: the room holds no encrypted message from the sending device")
	return "", id.TrustStateUnset
}

// encryptedRoom is the little that the witness's OlmMachine asks about a room.
type encryptedRoom struct{}

func (encryptedRoom) IsEncrypted(context.Context, id.RoomID) (bool, error) { return true, nil }

func (encryptedRoom) GetEncryptionEvent(context.Context, id.RoomID) (*event.EncryptionEventContent, error) {
	return &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}, nil
}

func (encryptedRoom) GetHistoryVisibility(context.Context, id.RoomID) (*event.HistoryVisibilityEventContent, error) {
	return nil, nil
}

func (encryptedRoom) FindSharedRooms(context.Context, id.UserID) ([]id.RoomID, error) {
	return nil, nil
}

// fileStore is a Store in one file, for one process.
type fileStore struct {
	mu   sync.Mutex
	path string
}

func (s *fileStore) Load(context.Context) ([]byte, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *fileStore) load() ([]byte, uint64, error) {
	data, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, 0, nil
	case err != nil:
		return nil, 0, err
	case len(data) < 8:
		return nil, 0, errors.New("the state file is too short")
	}
	return data[8:], binary.BigEndian.Uint64(data), nil
}

func (s *fileStore) Save(_ context.Context, state []byte, revision uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, current, err := s.load()
	if err != nil {
		return err
	}
	if current != revision {
		return e2ee.ErrConflict
	}
	data := append(binary.BigEndian.AppendUint64(nil, revision+1), state...)
	if err := os.WriteFile(s.path+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(s.path+".tmp", s.path)
}
