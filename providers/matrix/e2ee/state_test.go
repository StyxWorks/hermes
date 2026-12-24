package e2ee

import (
	"bytes"
	"reflect"
	"testing"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"
)

const (
	bot   = id.UserID("@bot:example.org")
	alice = id.UserID("@alice:example.org")
	bob   = id.UserID("@bob:example.org")
)

var testPickleKey = []byte("fake pickle key, 32 bytes long!!")

func testCodec(t *testing.T) *codec {
	t.Helper()
	c, err := newCodec(testPickleKey)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func device(userID id.UserID, deviceID id.DeviceID, key string) *id.Device {
	return &id.Device{
		UserID:      userID,
		DeviceID:    deviceID,
		IdentityKey: id.Curve25519("identity " + key),
		SigningKey:  id.Ed25519("signing " + key),
	}
}

func TestPickleKeyLength(t *testing.T) {
	for _, length := range []int{0, 31} {
		if _, err := newCodec(make([]byte, length)); err == nil {
			t.Errorf("a PickleKey of %d bytes was accepted", length)
		}
	}
	if _, err := newCodec(make([]byte, 32)); err != nil {
		t.Errorf("a PickleKey of 32 bytes: %v", err)
	}
}

func TestSealHidesTheStateAndUsesANewNonce(t *testing.T) {
	c := testCodec(t)
	plain := []byte(`{"version":1,"user_id":"@bot:example.org"}`)

	first, second := c.seal(plain), c.seal(plain)

	if bytes.Contains(first, []byte("example.org")) {
		t.Error("the sealed state holds plain text")
	}
	if bytes.Equal(first, second) {
		t.Error("two seals of one document are equal")
	}
}

func TestAccountSurvivesTheStore(t *testing.T) {
	c, store := testCodec(t), &fakeStore{}
	account := crypto.NewOlmAccount()
	account.Shared = true
	doc, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.setAccount(&doc.state, account); err != nil {
		t.Fatal(err)
	}
	if err := c.save(t.Context(), store, doc); err != nil {
		t.Fatal(err)
	}

	for range 2 { // building the store must not damage the state
		reloaded, err := c.load(t.Context(), store)
		if err != nil {
			t.Fatal(err)
		}
		memory, err := c.memoryStore(&reloaded.state)
		if err != nil {
			t.Fatal(err)
		}
		got := memory.Account
		if got == nil || got.SigningKey() != account.SigningKey() || got.IdentityKey() != account.IdentityKey() || !got.Shared {
			t.Fatalf("account = %+v, want the one that was set", got)
		}
	}
}

func TestMemoryStoreOfAnEmptyState(t *testing.T) {
	memory, err := testCodec(t).memoryStore(&state{Version: stateVersion})
	if err != nil {
		t.Fatal(err)
	}
	if memory.Account != nil || len(memory.Devices) != 0 || len(memory.CrossSigningKeys) != 0 {
		t.Errorf("an empty state gave %+v", memory)
	}
}

func TestAccountThatDoesNotOpen(t *testing.T) {
	s := &state{Version: stateVersion, Account: []byte("not a pickle")}
	if _, err := testCodec(t).memoryStore(s); err == nil {
		t.Error("no error for a damaged account")
	}
}

func TestMemoryStoreHoldsDevicesAndPins(t *testing.T) {
	s := &state{
		Version:      stateVersion,
		UserID:       bot,
		OwnMasterKey: "own master",
		Users: map[id.UserID]*userState{
			bot:   {Devices: map[id.DeviceID]deviceState{"BOTPHONE": {IdentityKey: "identity b", SigningKey: "signing b"}}},
			alice: {MasterKey: "alice master", Devices: map[id.DeviceID]deviceState{"ALICE": {IdentityKey: "identity a", SigningKey: "signing a"}}},
			bob:   {MasterKey: "bob master"},
		},
	}

	memory, err := testCodec(t).memoryStore(s)
	if err != nil {
		t.Fatal(err)
	}

	wantDevices := map[id.UserID]map[id.DeviceID]*id.Device{
		bot:   {"BOTPHONE": device(bot, "BOTPHONE", "b")},
		alice: {"ALICE": device(alice, "ALICE", "a")},
	}
	if !reflect.DeepEqual(memory.Devices, wantDevices) {
		t.Errorf("devices = %v, want %v", memory.Devices, wantDevices)
	}
	for userID, pin := range map[id.UserID]id.Ed25519{bot: "own master", alice: "alice master", bob: "bob master"} {
		want := map[id.CrossSigningUsage]id.CrossSigningKey{id.XSUsageMaster: {Key: pin, First: pin}}
		if got := memory.CrossSigningKeys[userID]; !reflect.DeepEqual(got, want) {
			t.Errorf("cross-signing keys of %s = %v, want %v", userID, got, want)
		}
	}
	if len(memory.Sessions) != 0 || len(memory.OutGroupSessions) != 0 || len(memory.KeySignatures) != 0 || len(memory.Secrets) != 0 {
		t.Errorf("the state put sessions, signatures or secrets into the store: %+v", memory)
	}
}

// capture is given what mautrix holds after a keys/query answer.
func TestCapture(t *testing.T) {
	ctx := t.Context()
	memory := crypto.NewMemoryStore(nil)
	put := func(userID id.UserID, masterKey id.Ed25519, devices ...*id.Device) {
		t.Helper()
		byID := map[id.DeviceID]*id.Device{}
		for _, d := range devices {
			byID[d.DeviceID] = d
		}
		if err := memory.PutDevices(ctx, userID, byID); err != nil {
			t.Fatal(err)
		}
		if err := memory.PutCrossSigningKey(ctx, userID, id.XSUsageMaster, masterKey); err != nil {
			t.Fatal(err)
		}
		if err := memory.PutCrossSigningKey(ctx, userID, id.XSUsageSelfSigning, "self-signing"); err != nil {
			t.Fatal(err)
		}
	}
	named := device(alice, "ALICE", "a")
	named.Name, named.Trust = "server-supplied name", id.TrustStateDeviceKeyMismatch
	put(alice, "alice master", named)
	put(bot, "published own master", device(bot, "BOT", "b"))
	put(bob, "bob master", device(bob, "BOB", "bob"))
	s := &state{Version: stateVersion, UserID: bot}

	s.capture(memory, []id.UserID{alice, bot, "@omitted:example.org"}) // bob was not asked for

	want := map[id.UserID]*userState{
		alice: {MasterKey: "alice master", Devices: map[id.DeviceID]deviceState{"ALICE": {IdentityKey: "identity a", SigningKey: "signing a"}}},
		bot:   {Devices: map[id.DeviceID]deviceState{"BOT": {IdentityKey: "identity b", SigningKey: "signing b"}}},
	}
	if !reflect.DeepEqual(s.Users, want) {
		t.Errorf("users = %+v, want %+v", s.Users, want)
	}
	if s.OwnMasterKey != "" {
		t.Errorf("the published master key %q was pinned as our own", s.OwnMasterKey)
	}

	// A later answer changes the identity and the keys of a known device, drops
	// that device and adds another one.
	memory = crypto.NewMemoryStore(nil)
	for _, devices := range [][]*id.Device{
		{device(alice, "ALICE", "changed"), device(alice, "ALICE2", "a2")},
		{},
	} {
		put(alice, "new alice master", devices...)
		s.capture(memory, []id.UserID{alice})
	}

	wantAlice := &userState{MasterKey: "alice master", Devices: map[id.DeviceID]deviceState{
		"ALICE":  {IdentityKey: "identity a", SigningKey: "signing a"},
		"ALICE2": {IdentityKey: "identity a2", SigningKey: "signing a2"},
	}}
	if !reflect.DeepEqual(s.Users[alice], wantAlice) {
		t.Errorf("alice = %+v, want %+v", s.Users[alice], wantAlice)
	}
}

// Every field of the state must come back from the Store.
func TestStateSurvivesTheStore(t *testing.T) {
	c, store := testCodec(t), &fakeStore{}
	doc, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	doc.state = state{
		Version:      stateVersion,
		UserID:       bot,
		DeviceID:     "HERMES",
		Account:      []byte("pickled account"),
		Uploaded:     true,
		OwnMasterKey: "own master",
		Users: map[id.UserID]*userState{
			alice: {MasterKey: "alice master", Devices: map[id.DeviceID]deviceState{"ALICE": {IdentityKey: "identity a", SigningKey: "signing a"}}},
		},
	}
	if err := c.save(t.Context(), store, doc); err != nil {
		t.Fatal(err)
	}

	reloaded, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reloaded.state, doc.state) {
		t.Errorf("state = %+v, want %+v", reloaded.state, doc.state)
	}
}

// The pin of a loaded state relies on mautrix keeping the first seen key when a
// keys/query answer holds another one.
func TestMautrixKeepsTheLoadedPin(t *testing.T) {
	memory, err := testCodec(t).memoryStore(&state{
		Version: stateVersion,
		Users:   map[id.UserID]*userState{alice: {MasterKey: "alice master"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := memory.PutCrossSigningKey(t.Context(), alice, id.XSUsageMaster, "another master"); err != nil {
		t.Fatal(err)
	}

	got := memory.CrossSigningKeys[alice][id.XSUsageMaster]
	if want := (id.CrossSigningKey{Key: "another master", First: "alice master"}); got != want {
		t.Errorf("master key = %+v, want %+v", got, want)
	}
}
