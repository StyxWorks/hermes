package e2ee

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"
)

// The state codec copies these mautrix structs field by field, so a field added
// by a new mautrix version would be dropped without a word. Every exported field
// is listed here with what the codec does with it. When this test fails, decide
// about the new field, change state.go if needed, then list it.
func TestMautrixStructFieldsAreAllHandled(t *testing.T) {
	for _, guarded := range []struct {
		typ    reflect.Type
		fields map[string]string
	}{
		{reflect.TypeFor[crypto.OlmAccount](), map[string]string{
			"Internal":         "stored, pickled, as state.Account",
			"Shared":           "stored as state.Uploaded",
			"KeyBackupVersion": "not stored: there is no key backup",
		}},
		{reflect.TypeFor[id.Device](), map[string]string{
			"UserID":      "stored: the key of state.Users",
			"DeviceID":    "stored: the key of userState.Devices",
			"IdentityKey": "stored",
			"SigningKey":  "stored",
			"Trust":       "never stored: the stored old keys keep a changed key detectable",
			"Deleted":     "not stored: nothing marks a device deleted here",
			"Name":        "not stored: text supplied by the server",
		}},
		{reflect.TypeFor[id.CrossSigningKey](), map[string]string{
			"First": "stored for the master key, as the pin",
			"Key":   "not stored: fetched again, and set to the pin until then",
		}},
		{reflect.TypeFor[crypto.MemoryStore](), map[string]string{
			"Account":               "stored",
			"Devices":               "keys stored",
			"CrossSigningKeys":      "master key pin stored",
			"Sessions":              "never stored: kept in memory",
			"OutGroupSessions":      "never stored: kept in memory",
			"SharedGroupSessions":   "never stored: kept in memory",
			"GroupSessions":         "not needed: nothing is received",
			"WithheldGroupSessions": "not needed: nothing is received",
			"MessageIndices":        "not needed: nothing is received",
			"OlmHashes":             "not needed: nothing is received",
			"OutdatedUsers":         "not needed: keys are queried on every send",
			"KeySignatures":         "not stored: fetched again on every send",
			"Secrets":               "never stored: would hold cross-signing private keys",
		}},
	} {
		var exported []string
		for field := range guarded.typ.Fields() {
			if field.IsExported() {
				exported = append(exported, field.Name)
			}
		}
		slices.Sort(exported)
		if listed := slices.Sorted(maps.Keys(guarded.fields)); !slices.Equal(exported, listed) {
			t.Errorf("%s: exported fields are %v, but %v are listed", guarded.typ, exported, listed)
		}
	}
}
