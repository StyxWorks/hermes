package e2ee

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	// maxFakeRequests is where the fake homeserver starts to answer 500, so
	// that a client that loops comes to an end.
	maxFakeRequests = 500
	maxFakeBody     = 1 << 20
)

type object = map[string]any

type deviceID struct {
	user   id.UserID
	device id.DeviceID
}

type toDeviceEvent struct {
	Type    string
	Sender  id.UserID
	Content json.RawMessage
}

// fakeHomeserver serves the calls of spec section 2.1, and what a mautrix
// OlmMachine needs to be a recipient. It knows one room.
type fakeHomeserver struct {
	t      *testing.T
	server *httptest.Server

	mu       sync.Mutex
	requests []string // "METHOD path"
	tokens   map[string]deviceID

	encryption object // content of m.room.encryption, nil if unset
	visibility string // history visibility, "" if unset
	members    map[id.UserID]string

	devices     map[id.UserID]map[id.DeviceID]object
	master      map[id.UserID]object
	selfSigning map[id.UserID]object
	userSigning map[id.UserID]object
	oneTimeKeys map[deviceID]map[string]any
	inbox       map[deviceID][]toDeviceEvent
	accountData map[id.UserID]map[string]json.RawMessage

	mux *http.ServeMux

	// override answers a request itself if it returns true.
	override func(w http.ResponseWriter, r *http.Request) bool
	// editQuery changes a keys/query answer: field, then user.
	editQuery func(answer map[string]object)
	// editClaim changes a keys/claim answer: user, then device.
	editClaim func(answer map[id.UserID]map[id.DeviceID]any)
}

func newFakeHomeserver(t *testing.T) *fakeHomeserver {
	t.Helper()
	hs := &fakeHomeserver{
		t:           t,
		tokens:      map[string]deviceID{},
		encryption:  object{"algorithm": "m.megolm.v1.aes-sha2"},
		members:     map[id.UserID]string{},
		devices:     map[id.UserID]map[id.DeviceID]object{},
		master:      map[id.UserID]object{},
		selfSigning: map[id.UserID]object{},
		userSigning: map[id.UserID]object{},
		oneTimeKeys: map[deviceID]map[string]any{},
		inbox:       map[deviceID][]toDeviceEvent{},
		accountData: map[id.UserID]map[string]json.RawMessage{},
	}
	mux := http.NewServeMux()
	hs.mux = mux
	const prefix = "/_matrix/client/v3"
	mux.HandleFunc("GET "+prefix+"/account/whoami", hs.whoami)
	mux.HandleFunc("GET "+prefix+"/rooms/{room}/state/{type}/{$}", hs.roomState)
	mux.HandleFunc("GET "+prefix+"/rooms/{room}/members", hs.roomMembers)
	mux.HandleFunc("POST "+prefix+"/keys/query", hs.keysQuery)
	mux.HandleFunc("POST "+prefix+"/keys/upload", hs.keysUpload)
	mux.HandleFunc("POST "+prefix+"/keys/claim", hs.keysClaim)
	mux.HandleFunc("POST "+prefix+"/keys/device_signing/upload", hs.signingUpload)
	mux.HandleFunc("POST "+prefix+"/keys/signatures/upload", hs.signaturesUpload)
	mux.HandleFunc("PUT "+prefix+"/sendToDevice/{type}/{txn}", hs.sendToDevice)
	mux.HandleFunc("GET "+prefix+"/user/{user}/account_data/{type}", hs.getAccountData)
	mux.HandleFunc("PUT "+prefix+"/user/{user}/account_data/{type}", hs.putAccountData)
	hs.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxFakeBody)
		hs.mu.Lock()
		hs.requests = append(hs.requests, r.Method+" "+r.URL.Path)
		count, override := len(hs.requests), hs.override
		hs.mu.Unlock()
		if count > maxFakeRequests {
			reply(w, http.StatusInternalServerError, object{"errcode": "M_UNKNOWN", "error": "too many requests"})
			return
		}
		if override != nil && override(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(hs.server.Close)
	return hs
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// count returns how many requests had a path containing part.
func (hs *fakeHomeserver) count(part string) int {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	n := 0
	for _, request := range hs.requests {
		if strings.Contains(request, part) {
			n++
		}
	}
	return n
}

func (hs *fakeHomeserver) caller(r *http.Request) deviceID {
	return hs.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
}

// decode reads the request body into v.
func (hs *fakeHomeserver) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, v)
	}
	if err != nil {
		reply(w, http.StatusBadRequest, object{"errcode": "M_NOT_JSON", "error": err.Error()})
	}
	return err == nil
}

func (hs *fakeHomeserver) whoami(w http.ResponseWriter, r *http.Request) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	caller := hs.caller(r)
	if caller.user == "" {
		reply(w, http.StatusUnauthorized, object{"errcode": "M_UNKNOWN_TOKEN", "error": "unknown token"})
		return
	}
	reply(w, http.StatusOK, object{"user_id": caller.user, "device_id": caller.device})
}

func (hs *fakeHomeserver) roomState(w http.ResponseWriter, r *http.Request) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	switch {
	case r.PathValue("type") == "m.room.encryption" && hs.encryption != nil:
		reply(w, http.StatusOK, hs.encryption)
	case r.PathValue("type") == "m.room.history_visibility" && hs.visibility != "":
		reply(w, http.StatusOK, object{"history_visibility": hs.visibility})
	default:
		reply(w, http.StatusNotFound, object{"errcode": "M_NOT_FOUND", "error": "no such state"})
	}
}

func (hs *fakeHomeserver) roomMembers(w http.ResponseWriter, r *http.Request) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	chunk := []object{}
	for _, userID := range slices.Sorted(maps.Keys(hs.members)) {
		if hs.members[userID] == r.URL.Query().Get("not_membership") {
			continue
		}
		chunk = append(chunk, object{
			"type": "m.room.member", "state_key": userID, "sender": userID,
			"room_id": r.PathValue("room"), "event_id": "$" + string(userID), "origin_server_ts": 1,
			"content": object{"membership": hs.members[userID]},
		})
	}
	reply(w, http.StatusOK, object{"chunk": chunk})
}

func (hs *fakeHomeserver) keysQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceKeys map[id.UserID][]id.DeviceID `json:"device_keys"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	answer := map[string]object{"device_keys": {}, "master_keys": {}, "self_signing_keys": {}, "user_signing_keys": {}}
	for userID := range req.DeviceKeys {
		user := string(userID)
		devices := map[id.DeviceID]object{}
		maps.Copy(devices, hs.devices[userID])
		answer["device_keys"][user] = devices
		for field, keys := range map[string]map[id.UserID]object{"master_keys": hs.master, "self_signing_keys": hs.selfSigning, "user_signing_keys": hs.userSigning} {
			if key, ok := keys[userID]; ok {
				answer[field][user] = key
			}
		}
	}
	if hs.editQuery != nil {
		hs.editQuery(answer)
	}
	reply(w, http.StatusOK, answer)
}

func (hs *fakeHomeserver) keysUpload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceKeys  object         `json:"device_keys"`
		OneTimeKeys map[string]any `json:"one_time_keys"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	caller := hs.caller(r)
	if req.DeviceKeys != nil {
		if hs.devices[caller.user] == nil {
			hs.devices[caller.user] = map[id.DeviceID]object{}
		}
		hs.devices[caller.user][caller.device] = req.DeviceKeys
	}
	if hs.oneTimeKeys[caller] == nil {
		hs.oneTimeKeys[caller] = map[string]any{}
	}
	maps.Copy(hs.oneTimeKeys[caller], req.OneTimeKeys)
	reply(w, http.StatusOK, object{"one_time_key_counts": object{"signed_curve25519": len(hs.oneTimeKeys[caller])}})
}

func (hs *fakeHomeserver) keysClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OneTimeKeys map[id.UserID]map[id.DeviceID]string `json:"one_time_keys"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	answer := map[id.UserID]map[id.DeviceID]any{}
	for userID, devices := range req.OneTimeKeys {
		for device := range devices {
			keys := hs.oneTimeKeys[deviceID{userID, device}]
			if len(keys) == 0 {
				continue
			}
			keyID := slices.Min(slices.Collect(maps.Keys(keys)))
			if answer[userID] == nil {
				answer[userID] = map[id.DeviceID]any{}
			}
			answer[userID][device] = object{keyID: keys[keyID]}
			delete(keys, keyID)
		}
	}
	if hs.editClaim != nil {
		hs.editClaim(answer)
	}
	reply(w, http.StatusOK, object{"one_time_keys": answer})
}

func (hs *fakeHomeserver) signingUpload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Master      object `json:"master_key"`
		SelfSigning object `json:"self_signing_key"`
		UserSigning object `json:"user_signing_key"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	user := hs.caller(r).user
	hs.master[user], hs.selfSigning[user], hs.userSigning[user] = req.Master, req.SelfSigning, req.UserSigning
	reply(w, http.StatusOK, object{})
}

// signaturesUpload adds signatures to uploaded device keys.
func (hs *fakeHomeserver) signaturesUpload(w http.ResponseWriter, r *http.Request) {
	var req map[id.UserID]map[id.DeviceID]object
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	for userID, signed := range req {
		for device, upload := range signed {
			if keys, ok := hs.devices[userID][device]; ok {
				mergeSignatures(keys, upload)
			}
		}
	}
	reply(w, http.StatusOK, object{})
}

// mergeSignatures adds the signatures of from to those of into.
func mergeSignatures(into, from object) {
	all, _ := into["signatures"].(object)
	added, _ := from["signatures"].(object)
	for signer, signatures := range added {
		existing, _ := all[signer].(object)
		if existing == nil {
			existing = object{}
			all[signer] = existing
		}
		maps.Copy(existing, signatures.(object))
	}
}

func (hs *fakeHomeserver) sendToDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Messages map[id.UserID]map[id.DeviceID]json.RawMessage `json:"messages"`
	}
	if !hs.decode(w, r, &req) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	for userID, devices := range req.Messages {
		for device, content := range devices {
			to := deviceID{userID, device}
			hs.inbox[to] = append(hs.inbox[to], toDeviceEvent{r.PathValue("type"), hs.caller(r).user, content})
		}
	}
	reply(w, http.StatusOK, object{})
}

func (hs *fakeHomeserver) getAccountData(w http.ResponseWriter, r *http.Request) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	content, ok := hs.accountData[id.UserID(r.PathValue("user"))][r.PathValue("type")]
	switch {
	case hs.caller(r).user != id.UserID(r.PathValue("user")):
		reply(w, http.StatusForbidden, object{"errcode": "M_FORBIDDEN", "error": "not yours"})
	case !ok:
		reply(w, http.StatusNotFound, object{"errcode": "M_NOT_FOUND", "error": "no such account data"})
	default:
		reply(w, http.StatusOK, content)
	}
}

func (hs *fakeHomeserver) putAccountData(w http.ResponseWriter, r *http.Request) {
	var content json.RawMessage
	if !hs.decode(w, r, &content) {
		return
	}
	hs.mu.Lock()
	defer hs.mu.Unlock()
	user := hs.caller(r).user
	if hs.accountData[user] == nil {
		hs.accountData[user] = map[string]json.RawMessage{}
	}
	hs.accountData[user][r.PathValue("type")] = content
	reply(w, http.StatusOK, object{})
}

// take empties the to-device queue of a device.
func (hs *fakeHomeserver) take(userID id.UserID, device id.DeviceID) []toDeviceEvent {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	to := deviceID{userID, device}
	events := hs.inbox[to]
	delete(hs.inbox, to)
	return events
}

// GetEncryptionEvent and the next three methods give the recipients their
// crypto.StateStore.
func (hs *fakeHomeserver) GetEncryptionEvent(context.Context, id.RoomID) (*event.EncryptionEventContent, error) {
	return &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}, nil
}

func (hs *fakeHomeserver) IsEncrypted(context.Context, id.RoomID) (bool, error) { return true, nil }

func (hs *fakeHomeserver) GetHistoryVisibility(context.Context, id.RoomID) (*event.HistoryVisibilityEventContent, error) {
	return nil, nil
}

func (hs *fakeHomeserver) FindSharedRooms(context.Context, id.UserID) ([]id.RoomID, error) {
	return nil, nil
}

// peer is another Matrix client with encryption: a recipient, or the client
// that set up the bot.
type peer struct {
	hs     *fakeHomeserver
	token  string
	client *mautrix.Client
	mach   *crypto.OlmMachine
	keys   *crypto.CrossSigningKeysCache
}

// addDevice logs a new device in and uploads its keys. It is not cross-signed.
func (hs *fakeHomeserver) addDevice(t *testing.T, userID id.UserID, device id.DeviceID) *peer {
	t.Helper()
	token := "fake-token-" + string(userID) + "-" + string(device)
	hs.mu.Lock()
	hs.tokens[token] = deviceID{userID, device}
	hs.mu.Unlock()

	client, err := mautrix.NewClient(hs.server.URL, userID, token)
	if err != nil {
		t.Fatal(err)
	}
	client.DeviceID = device
	client.Client = hs.server.Client()
	discard := zerolog.New(io.Discard)
	mach := crypto.NewOlmMachine(client, &discard, crypto.NewMemoryStore(nil), hs)
	t.Cleanup(mach.Destroy)
	if err := mach.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := mach.ShareKeys(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	return &peer{hs: hs, token: token, client: client, mach: mach}
}

// newIdentity creates and publishes cross-signing keys, and signs this device.
func (p *peer) newIdentity(t *testing.T) *peer {
	t.Helper()
	keys, err := p.mach.GenerateCrossSigningKeys()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.mach.PublishCrossSigningKeys(t.Context(), keys, nil); err != nil {
		t.Fatal(err)
	}
	return p.signedBy(t, keys)
}

// signedBy signs this device with the self-signing key of keys.
func (p *peer) signedBy(t *testing.T, keys *crypto.CrossSigningKeysCache) *peer {
	t.Helper()
	p.keys, p.mach.CrossSigningKeys = keys, keys
	if err := p.mach.SignOwnDevice(t.Context(), p.mach.OwnIdentity()); err != nil {
		t.Fatal(err)
	}
	return p
}

// decrypt handles what was sent to the device and returns the body of the room
// event with the given content.
func (p *peer) decrypt(t *testing.T, sender id.UserID, content json.RawMessage) (string, error) {
	t.Helper()
	for _, sent := range p.hs.take(p.client.UserID, p.client.DeviceID) {
		evt := &event.Event{Sender: sent.Sender, Type: event.NewEventType(sent.Type), Content: event.Content{VeryRaw: []byte(sent.Content)}}
		evt.Type.Class = event.ToDeviceEventType
		if err := evt.Content.ParseRaw(evt.Type); err != nil {
			t.Fatal(err)
		}
		p.mach.HandleToDeviceEvent(t.Context(), evt)
	}
	evt := &event.Event{
		Sender: sender, Type: event.EventEncrypted, RoomID: testRoom,
		ID: id.EventID(fmt.Sprintf("$%x", sha256.Sum256(content))), Timestamp: 1,
		Content: event.Content{VeryRaw: []byte(content)},
	}
	if err := evt.Content.ParseRaw(evt.Type); err != nil {
		t.Fatal(err)
	}
	plain, err := p.mach.DecryptMegolmEvent(t.Context(), evt)
	if err != nil {
		return "", err
	}
	body, _ := plain.Content.Raw["body"].(string)
	return body, nil
}
