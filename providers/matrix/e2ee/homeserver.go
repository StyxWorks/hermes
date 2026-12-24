package e2ee

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/styxworks/hermes/transport"
)

// maxBodyBytes caps the request and response bodies: keys for hundreds of
// devices are well above the limits of transport.Wrapper.Send.
const maxBodyBytes = 16 << 20

// quiet discards what mautrix logs, which names users, devices and requests.
// zerolog.Nop would not do: it is not attached to a context without a logger,
// which leaves zerolog.DefaultContextLogger, the host's, to receive the output.
var quiet = zerolog.New(io.Discard)

// homeserver returns a mautrix client that reaches the homeserver only through
// the Wrapper's guarded client, and the filter on its keys/query answers.
func (e *Encryptor) homeserver(baseURL, accessToken string) (*mautrix.Client, *keyFilter, error) {
	httpClient, err := e.wrapper.HTTPClient(baseURL, transport.HTTPClientLimits{
		MaxRequestBytes:  maxBodyBytes,
		MaxResponseBytes: maxBodyBytes,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("e2ee: homeserver client: %w", err)
	}
	// Wrapped, never replaced: the checks of the Wrapper are in the transport.
	filter := &keyFilter{next: httpClient.Transport}
	httpClient.Transport = filter

	client, err := mautrix.NewClient(baseURL, "", accessToken)
	if err != nil {
		return nil, nil, errors.New("e2ee: the homeserver URL is invalid")
	}
	client.Client = httpClient
	client.Log = quiet
	client.UserAgent = "hermes-matrix-e2ee"
	client.DefaultHTTPRetries = 2
	client.DefaultHTTPBackoff = 200 * time.Millisecond
	client.MaxHTTPBackoff = 2 * time.Second
	return client, filter, nil
}

var matrixCode = regexp.MustCompile(`^M_[A-Z0-9_]{1,64}$`)

// requestError describes a failed request. A mautrix error is never wrapped or
// formatted: it holds the request, with the access token, and text supplied by
// the server.
func requestError(ctx context.Context, step string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("e2ee: %s: %w", step, ctxErr)
	}
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.RespError != nil && matrixCode.MatchString(httpErr.RespError.ErrCode) {
			return fmt.Errorf("e2ee: %s failed: %s", step, httpErr.RespError.ErrCode)
		}
		if res := httpErr.Response; res != nil && (res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices) {
			return fmt.Errorf("e2ee: %s failed: status %d", step, res.StatusCode)
		}
	}
	return fmt.Errorf("e2ee: %s failed: no usable answer", step)
}

// newMachine returns an OlmMachine for one call. It gives a room key only to
// devices cross-signed by the identity first seen, keeps no copy of it, and
// leaves it to this package to decide when a session ends.
func newMachine(client *mautrix.Client, memory *crypto.MemoryStore, rooms *roomState) *crypto.OlmMachine {
	mach := crypto.NewOlmMachine(client, &quiet, memory, rooms)
	mach.SendKeysMinTrust = id.TrustStateCrossSignedTOFU
	mach.DontStoreOutboundKeys = true
	mach.DisableDeviceChangeKeyRotation = true
	return mach
}

// roomState is the state of the one room of a call. It is the crypto.StateStore
// of its OlmMachine.
type roomState struct {
	encryption event.EncryptionEventContent
	history    event.HistoryVisibilityEventContent
}

func (r *roomState) IsEncrypted(context.Context, id.RoomID) (bool, error) { return true, nil }

func (r *roomState) GetEncryptionEvent(context.Context, id.RoomID) (*event.EncryptionEventContent, error) {
	return &r.encryption, nil
}

func (r *roomState) GetHistoryVisibility(context.Context, id.RoomID) (*event.HistoryVisibilityEventContent, error) {
	return &r.history, nil
}

func (r *roomState) FindSharedRooms(context.Context, id.UserID) ([]id.RoomID, error) { return nil, nil }

// room reads the settings of an encrypted room.
func room(ctx context.Context, client *mautrix.Client, roomID id.RoomID) (*roomState, error) {
	state := &roomState{}
	err := client.StateEvent(ctx, roomID, event.StateEncryption, "", &state.encryption)
	switch {
	case errors.Is(err, mautrix.MNotFound):
		return nil, ErrRoomNotEncrypted
	case err != nil:
		return nil, requestError(ctx, "read the room's encryption", err)
	case state.encryption.Algorithm != id.AlgorithmMegolmV1:
		return nil, errors.New("e2ee: the room uses an unsupported encryption algorithm")
	}
	err = client.StateEvent(ctx, roomID, event.StateHistoryVisibility, "", &state.history)
	switch {
	case errors.Is(err, mautrix.MNotFound):
		state.history.HistoryVisibility = event.HistoryVisibilityShared
	case err != nil:
		return nil, requestError(ctx, "read the room's history visibility", err)
	}
	return state, nil
}

// members returns the users of the room who are to read a new message: those
// who joined and, unless the history visibility is "joined", those invited.
func members(ctx context.Context, client *mautrix.Client, roomID id.RoomID, visibility event.HistoryVisibility) (map[id.UserID]bool, error) {
	resp, err := client.Members(ctx, roomID, mautrix.ReqMembers{NotMembership: event.MembershipLeave})
	if err != nil {
		return nil, requestError(ctx, "list the room's members", err)
	}
	if resp == nil {
		return nil, errors.New("e2ee: list the room's members failed: no usable answer")
	}
	users := map[id.UserID]bool{}
	for _, evt := range resp.Chunk {
		membership, ok := evt.Content.Raw["membership"].(string)
		if !ok {
			// Leaving this member out would be silent.
			return nil, errors.New("e2ee: list the room's members failed: no usable answer")
		}
		if membership != string(event.MembershipJoin) &&
			(membership != string(event.MembershipInvite) || visibility == event.HistoryVisibilityJoined) {
			continue
		}
		if userID := evt.GetStateKey(); userID != "" {
			users[id.UserID(userID)] = true
		}
	}
	return users, nil
}
