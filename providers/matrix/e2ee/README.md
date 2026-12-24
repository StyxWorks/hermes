# Matrix end-to-end encryption

`github.com/styxworks/hermes/providers/matrix/e2ee` is the `matrix.Encryptor` for
[Hermes](https://github.com/styxworks/hermes)'s [Matrix provider](../../../docs/providers/matrix.md).
It is a Go module of its own, with its own version tags, so a host that does not use it gets none of
its dependencies. It sends only: there is no `/sync` loop and nothing is received or decrypted.

**Experimental.** No homeserver other than a local Synapse has been tried. There, an Element Web
device that was offline while 60 messages were sent, each by a new process, could read all of them
afterwards.

## Install

```sh
go get github.com/styxworks/hermes/providers/matrix/e2ee
```

It builds without cgo. It uses [mautrix](https://github.com/mautrix/go)'s pure Go Olm
implementation; building with the `libolm` tag is untested.

## What you supply

| `e2ee.Config` field | Required | What it is |
|---|---|---|
| `Wrapper` | Yes | The `*transport.Wrapper`. Every request to the homeserver goes through its `URLValidator` and `ClientFactory`. |
| `Store` | Yes | Persists the encryption state of one Matrix device; see [Store](#store). |
| `PickleKey` | Yes | At least 32 random bytes that seal the state, for example from `openssl rand -base64 32`, decoded. A secret. With another key the state does not open. |
| `OnSkipped` | Yes | Told about each recipient that was not given the key; see [Who gets a key](#who-gets-a-key). |
| `AllowedUsers` | No, but set it | The user IDs that may be given keys, besides the bot's own devices; see [AllowedUsers](#allowedusers). |

## Set up the account and device

Do this once, before the first send.

1. Create a dedicated account for the bot, invite it to the encrypted room and join.
2. Log in to Element as the bot and use **"Create recovery key"**. This creates the account's
   cross-signing keys and secret storage, which the module needs and does not create. Keep the key.
3. Get a fresh access token for Hermes, which makes a new device. Give the token to nothing else. A
   token copied from Element does not work: that device already has keys.

   ```json
   {
     "type": "m.login.password",
     "identifier": {"type": "m.id.user", "user": "alerts-bot"},
     "password": "the bot account's password",
     "initial_device_display_name": "Hermes"
   }
   ```

   ```sh
   curl -sS https://matrix.example.org/_matrix/client/v3/login \
     -H 'Content-Type: application/json' -d @login.json
   ```

   Keep `access_token` from the answer, then delete `login.json`.
4. In Element, use **"Remove this device"** for the Element session. Otherwise that session keeps
   being given room keys. The cross-signing keys and secret storage stay with the account.
5. Run `Setup` with the recovery key, as below. It is not stored, so you need not keep it in your
   application afterwards.

## Usage

```go
package main

import (
	"context"
	"encoding/base64"
	"log"
	"os"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"github.com/styxworks/hermes/transport"
)

func main() {
	pickleKey, err := base64.StdEncoding.DecodeString(os.Getenv("MATRIX_PICKLE_KEY"))
	if err != nil {
		log.Fatal("MATRIX_PICKLE_KEY is not base64")
	}

	wrapper := transport.NewWrapper()
	encryptor, err := e2ee.New(e2ee.Config{
		Wrapper:   wrapper,
		Store:     &fileStore{path: "matrix-e2ee.state"}, // see "Store"
		PickleKey: pickleKey,
		OnSkipped: func(_ context.Context, s e2ee.Skipped) {
			log.Printf("no Matrix room key for %s %s: %s", s.UserID, s.DeviceID, s.Reason)
		},
		AllowedUsers: []string{"@alice:example.org"},
	})
	if err != nil {
		log.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	token := os.Getenv("MATRIX_ACCESS_TOKEN")
	if err := encryptor.Setup(ctx, e2ee.SetupRequest{
		HomeserverURL: "https://matrix.example.org",
		AccessToken:   token,
		RecoveryKey:   os.Getenv("MATRIX_RECOVERY_KEY"), // needed the first time
	}); err != nil {
		log.Fatalf("set up Matrix encryption: %v", err)
	}

	// One Encryptor serves every Sender of the same device.
	sender := matrix.New(matrix.Config{
		HomeserverURL: "https://matrix.example.org",
		RoomID:        "!abc123:example.org",
		AccessToken:   token,
		Encrypt:       true,
		Encryptor:     encryptor,
	}, wrapper)

	msg := notify.Message{Title: "Deploy finished", Body: "api v1.4.2 is live"}
	if err := sender.Send(ctx, msg); err != nil {
		log.Printf("send to Matrix: %v", err)
	}
}
```

Registry form, with the same `wrapper` and `encryptor`:

```go
sender, err := notify.New("matrix", map[string]any{
	"transport":      wrapper,
	"homeserver_url": "https://matrix.example.org",
	"room_id":        "!abc123:example.org",
	"access_token":   os.Getenv("MATRIX_ACCESS_TOKEN"),
	"encrypt":        true,
	"encryptor":      encryptor,
})
```

A homeserver on a private network needs your own `URLValidator`; see the
[Matrix page](../../../docs/providers/matrix.md#notes--caveats).

Create one `Encryptor` per device per process and keep it. Its calls run one at a time, and it is
safe for concurrent use. Sessions live only in memory, so each new `Encryptor` claims a one-time key
from every recipient device, makes a new room session and sends it to each of them. A host that
builds one per message, or runs once per message, pays that on every send, may be rate limited, and
uses up one-time keys that other senders need too.

## Store

```go
type Store interface {
	Load(ctx context.Context) (state []byte, revision uint64, err error)
	Save(ctx context.Context, state []byte, revision uint64) error
}
```

- Use one `Store` for one device.
- `Load` returns `nil, 0, nil` if nothing is saved. A revision without a state is an error.
- `Save` stores the state durably as `revision+1`, only if the stored revision still equals
  `revision`; otherwise it returns `e2ee.ErrConflict`. The check and the write must be atomic. The
  call then starts again, at most 3 times.
- The state is sealed with the `PickleKey`, so whoever can write to your storage cannot read it or
  insert their own pins. They can restore an older copy, which rolls pins back.

A file store for a single process on a Unix-like system. With more than one process, use something
with a real compare-and-swap, such as a database row.

```go
import (
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/styxworks/hermes/providers/matrix/e2ee"
)

type fileStore struct {
	mu   sync.Mutex
	path string
}

var _ e2ee.Store = (*fileStore)(nil)

func (s *fileStore) Load(context.Context) ([]byte, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// load reads the file: 8 bytes of revision, then the state.
func (s *fileStore) load() ([]byte, uint64, error) {
	data, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, 0, nil
	case err != nil:
		return nil, 0, err
	case len(data) <= 8:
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
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".state-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // fails after the rename
	_, err = tmp.Write(append(binary.BigEndian.AppendUint64(nil, revision+1), state...))
	if err == nil {
		err = tmp.Sync()
	}
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(s.path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
```

## Setup

`Setup` uploads the device's keys and cross-signs the device with the account's existing
self-signing key. It writes nothing else to the account, and writes nothing if nothing is missing, so
it is safe to call at every start.

- `RecoveryKey` is required the first time, and after the account's cross-signing was reset.
- Without it, `Setup` only checks that an earlier `Setup` still holds, and returns
  `ErrRecoveryKeyRequired` if it does not.
- A wrong key, or secret storage that holds other keys than those published, is
  `ErrRecoveryKeyMismatch`. An account without published cross-signing keys held in secret storage is
  `ErrCrossSigningMissing`.

After a cross-signing reset, sends return `ErrNotSetUp` until you run `Setup` with the new recovery
key.

### Changing the device

The state belongs to one user and device. A new access token for the **same** device needs nothing.
A token of another device or user returns `ErrDeviceMismatch`, and so does `Setup` when the state was
lost but the homeserver already has keys for the device. To recover:

1. Log in a new device (step 3 above).
2. Empty the `Store`, so that `Load` returns `nil, 0, nil` (with the file store, delete the file).
3. Run `Setup` with the recovery key and give your `matrix.Config` the new token.

**Emptying the `Store` also drops every pin:** the identity each user shows next is trusted.

## Who gets a key

The key of a message goes to the devices of the joined room members, and of invited ones unless the
room's history visibility is `joined`, and to the bot's other devices. A device must be cross-signed
by its user's identity, and the identity first seen for a user is the one trusted from then on. At
least one device of **another** user must receive the key, or `Send` fails with `ErrNoRecipients`.

Every other recipient is reported to `OnSkipped`:

| `SkipReason` | Meaning |
|---|---|
| `SkipUnverified` | The device is not cross-signed, or its entry is invalid. |
| `SkipIdentityChanged` | The user's identity differs from the first one seen. `ResetUser` accepts the new one. |
| `SkipDeviceKeyChanged` | A known device ID now has other keys. |
| `SkipNoRoomKey` | No Olm session could be made: no one-time or fallback key. |
| `SkipKeysUnavailable` | The homeserver returned no device for the user. `DeviceID` is empty. |
| `SkipNotAllowed` | The member is not in `AllowedUsers`. `DeviceID` is empty. |
| `SkipDuplicateKey` | Devices that could otherwise get the key claim the same identity key; none of them does. |
| `SkipTooManyDevices` | A new device beyond the [limits](#limits). |

`OnSkipped`:

- is called on every send for each skipped recipient, when encryption succeeds or ends in
  `ErrNoRecipients`, and not after other errors;
- runs before the message is posted, so it does not mean that the message was;
- runs after the `Encryptor`'s lock is released, so it may call `ResetUser`;
- must not block;
- runs concurrently when `Encrypt` is called concurrently, so it must be safe for concurrent use.

## ResetUser

```go
err := encryptor.ResetUser(ctx, "@alice:example.org")
```

It forgets what is stored about a user (pinned identity, device keys, Olm sessions), so that their
current identity is trusted on next use. Call it only when you know that the user's change is
genuine. For the bot's own user ID, run `Setup` with the recovery key afterwards.

## AllowedUsers

Room membership is controlled by the homeserver, and a bot has nobody to notice an extra member.
Without `AllowedUsers`, every member that the homeserver lists can be given the key, including one
that it added itself. With it, other members are reported as `SkipNotAllowed` and their keys are not
even asked for, which also keeps them from exhausting the limits below. List every user who must
read the messages.

## Limits

These fail closed: nothing is sent in plain text. Room members, without any control over the
homeserver, can reach them.

- Each request and response body is capped at 16 MiB. A key query answer above it, which one
  member's devices alone can produce, fails the send.
- More than 1000 devices that may be given the key fails the send.
- The state holds at most 500 devices per user, and 10000 devices and 5000 users in all. About 20
  accounts with 500 devices each fill it. New devices then get no key (`SkipTooManyDevices`). A
  removed device keeps its place: only `ResetUser` frees a user's places.
- A member who cross-signs a copy of another device's identity key leaves that device without a key
  while the copy is listed (`SkipDuplicateKey`).

`AllowedUsers` keeps members who are not listed from doing any of this.

## What it does not protect against

- A false identity presented before any was seen is trusted (trust on first use). Losing or
  emptying the state makes the next identity a first one again.
- A homeserver can list again a device that was removed but is still cross-signed. It gets the key.
- A homeserver can withhold members or devices.
- The sender, room, time and size of a message stay visible to the homeserver.

## Other limitations

- Without `/sync`, the module never answers key requests and cannot repair a broken Olm session. A
  restart or `ResetUser` makes new sessions. To-device messages sent to the bot stay queued on the
  server.
- It does not create or reset cross-signing keys, log in, or refresh access tokens.

## Errors

Test with `errors.Is`, also on the error that `Send` returns: `ErrNotSetUp`,
`ErrCrossSigningMissing`, `ErrRecoveryKeyRequired`, `ErrRecoveryKeyMismatch`, `ErrRoomNotEncrypted`,
`ErrNoRecipients`, `ErrDeviceMismatch` and `ErrConflict`. The module's own error text holds no token
or key, and nothing from the homeserver but a Matrix error code or HTTP status; errors from your
`Store` are wrapped as returned. It logs nothing.

## Dependencies and licences

Hermes is MIT. This module's main dependency, `maunium.net/go/mautrix`, and `go.mau.fi/util` are
licensed under the **MPL-2.0**. If you distribute a binary that includes them, MPL-2.0 section 3.2
requires you to tell recipients how to get their source (<https://github.com/mautrix/go> and
<https://github.com/mautrix/go-util>, at the versions in your build). The other dependencies are
under MIT, BSD-3-Clause or Apache-2.0.

mautrix is `v0.x` and does the encryption. A build that selects a newer version than this module
requires is an **untested** combination.

## Integration test

`TestIntegration` runs against a homeserver on the same machine and is skipped unless its variables
are set. A throwaway Synapse:

```sh
docker run --rm -v hermes-synapse:/data \
  -e SYNAPSE_SERVER_NAME=localhost -e SYNAPSE_REPORT_STATS=no \
  ghcr.io/element-hq/synapse:v1.167.1 generate
docker run -d --name hermes-synapse -v hermes-synapse:/data \
  -p 127.0.0.1:8008:8008 ghcr.io/element-hq/synapse:v1.167.1
docker exec -it hermes-synapse \
  register_new_matrix_user -c /data/homeserver.yaml http://localhost:8008

# when done
docker rm -f hermes-synapse && docker volume rm hermes-synapse
```

The bot account needs a recovery key and must have joined an encrypted room, in which another member
has a verified device. Each run logs in new devices of the bot and sends one message.

```sh
export HERMES_MATRIX_TEST_URL=http://localhost:8008
export HERMES_MATRIX_TEST_USER=alerts-bot
export HERMES_MATRIX_TEST_PASSWORD=...
export HERMES_MATRIX_TEST_RECOVERY_KEY=...
export HERMES_MATRIX_TEST_ROOM='!...'
go test -tags=integration -run TestIntegration -timeout 5m -v .
```
