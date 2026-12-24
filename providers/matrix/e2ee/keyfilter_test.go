package e2ee

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"maunium.net/go/mautrix/id"
)

func TestFilterKeys(t *testing.T) {
	// The signature of a surviving entry covers bytes that a struct would drop.
	body := `{
		"device_keys": {"@alice:example.org": {"A": {"unknown": [1.50, "x"]}}, "@evil:example.org": {"E": {}}},
		"master_keys": {
			"@alice:example.org": {"usage": ["master"], "keys": {"ed25519:m": "m"}, "unknown": true},
			"@bob:example.org": {"usage": ["master"], "keys": {"ed25519:m": "m", "ed25519:n": "n"}},
			"@carol:example.org": {"usage": ["master"], "Keys": {"ed25519:m": "m"}, "keys": {"ed25519:m": "m", "ed25519:n": "n"}},
			"@dave:example.org": {"usage": ["self_signing"], "keys": {"ed25519:m": "m"}},
			"@erin:example.org": {"usage": ["master", "self_signing"], "keys": {"ed25519:m": "m"}},
			"@frank:example.org": {"keys": {"ed25519:m": "m"}},
			"@grace:example.org": {"Usage": ["master"], "keys": {"ed25519:m": "m"}},
			"@heidi:example.org": {"usage": "master", "keys": {"ed25519:m": "m"}},
			"@evil:example.org": {"usage": ["master"], "keys": {"ed25519:m": "m"}}
		},
		"self_signing_keys": {
			"@alice:example.org": {"usage": ["self_signing"], "keys": {"ed25519:s": "s"}},
			"@bob:example.org": {"usage": ["self_signing"], "keys": {"ed25519:s": 5}},
			"@carol:example.org": "junk",
			"@dave:example.org": {"usage": ["self_signing"], "keys": {}},
			"@erin:example.org": {"usage": ["master"], "keys": {"ed25519:s": "s"}}
		},
		"user_signing_keys": {
			"@alice:example.org": {"usage": ["user_signing"], "keys": {"ed25519:u": "u"}},
			"@bob:example.org": {"usage": ["master"], "keys": {"ed25519:u": "u"}},
			"@carol:example.org": {"usage": [], "keys": {"ed25519:u": "u"}}
		},
		"Master_Keys": {"@evil:example.org": {}},
		"failures": {"evil.example.org": {}}
	}`
	asked := map[id.UserID]bool{}
	for _, name := range []string{"alice", "bob", "carol", "dave", "erin", "frank", "grace", "heidi"} {
		asked[id.UserID("@"+name+":example.org")] = true
	}

	filtered, answer, err := filterKeys([]byte(body), asked)
	if err != nil {
		t.Fatal(err)
	}

	want := `{"device_keys":{"@alice:example.org":{"A":{"unknown":[1.50,"x"]}}},` +
		`"master_keys":{"@alice:example.org":{"usage":["master"],"keys":{"ed25519:m":"m"},"unknown":true}},` +
		`"self_signing_keys":{"@alice:example.org":{"usage":["self_signing"],"keys":{"ed25519:s":"s"}}},` +
		`"user_signing_keys":{"@alice:example.org":{"usage":["user_signing"],"keys":{"ed25519:u":"u"}}}}`
	if string(filtered) != want {
		t.Errorf("filtered = %s\nwant %s", filtered, want)
	}
	if !slices.Equal(answer.devices[alice], []id.DeviceID{"A"}) ||
		answer.master[alice] != "m" || len(answer.master) != 1 ||
		answer.selfSigning[alice] != "s" || len(answer.selfSigning) != 1 {
		t.Errorf("answer = %+v", answer)
	}
}

// A field that is null or absent holds no users.
func TestFilterKeysEmptyFields(t *testing.T) {
	filtered, _, err := filterKeys([]byte(`{"user_signing_keys":null}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"device_keys":{},"master_keys":{},"self_signing_keys":{},"user_signing_keys":{}}`; string(filtered) != want {
		t.Errorf("filtered = %s, want %s", filtered, want)
	}
}

func TestFilterKeysRefusesOtherShapes(t *testing.T) {
	for _, body := range []string{``, `[]`, `"x"`, `{"device_keys":[]}`, `{"master_keys":1}`} {
		if _, _, err := filterKeys([]byte(body), map[id.UserID]bool{alice: true}); err == nil {
			t.Errorf("%q: no error", body)
		}
	}
}

// One bad entry is dropped, not the whole answer. A dropped device stays in the
// list of devices, so that it is reported.
func TestFilterKeysDropsBadEntries(t *testing.T) {
	long := strings.Repeat("x", 300)
	body := `{
		"device_keys": {
			"@alice:example.org": {
				"GOOD": {"keys": {"curve25519:GOOD": "c", "ed25519:GOOD": "e"}},
				"MISTYPED": {"algorithms": 5},
				"TWICE": {"user_id": "a", "user_id": "b"},
				"LONGKEY": {"keys": {"curve25519:LONGKEY": "` + long + `"}},
				"` + long + `": {}
			},
			"@bob:example.org": [],
			"@carol:example.org": "junk"
		},
		"master_keys": {"@alice:example.org": {"usage": ["master"], "keys": {"ed25519:m": "` + long + `"}}},
		"self_signing_keys": {"@alice:example.org": {"usage": ["self_signing"], "keys": {"ed25519:s": "s"}, "signatures": 5}},
		"user_signing_keys": {"@alice:example.org": {"usage": ["user_signing"], "user_id": 5}}
	}`
	filtered, answer, err := filterKeys([]byte(body), map[id.UserID]bool{alice: true, bob: true, "@carol:example.org": true})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"device_keys":{"@alice:example.org":{"GOOD":{"keys":{"curve25519:GOOD":"c","ed25519:GOOD":"e"}}}},` +
		`"master_keys":{},"self_signing_keys":{},"user_signing_keys":{}}`
	if string(filtered) != want {
		t.Errorf("filtered = %s\nwant %s", filtered, want)
	}
	if len(answer.devices[alice]) != 5 || len(answer.devices) != 1 {
		t.Errorf("devices = %d of alice, %d users", len(answer.devices[alice]), len(answer.devices))
	}
}

func TestFilterClaim(t *testing.T) {
	body := `{
		"failures": {"example.org": {}},
		"one_time_keys": {
			"@alice:example.org": {
				"GOOD": {"signed_curve25519:A": {"key": "k", "signatures": {}}},
				"PLAIN": {"curve25519:A": "k"},
				"KEY": {"signed_curve25519:A": {"key": 5}},
				"SIGNATURES": {"signed_curve25519:A": {"signatures": 5}},
				"NUMBER": {"signed_curve25519:A": 5},
				"ENTRY": 5,
				"TWICE": {"signed_curve25519:A": {"key": "a", "key": "b"}}
			},
			"@bob:example.org": [],
			"@carol:example.org": "junk"
		}
	}`
	filtered, err := filterClaim([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"failures":{"example.org":{}},"one_time_keys":{"@alice:example.org":{` +
		`"GOOD":{"signed_curve25519:A":{"key":"k","signatures":{}}},"PLAIN":{"curve25519:A":"k"}}}}`
	if string(filtered) != want {
		t.Errorf("filtered = %s\nwant %s", filtered, want)
	}

	// Another answer that arrives while keys are claimed is not touched.
	for _, other := range []string{`{}`, `{"b": 1, "a": 2}`} {
		if filtered, err := filterClaim([]byte(other)); err != nil || string(filtered) != other {
			t.Errorf("%s became %s, %v", other, filtered, err)
		}
	}
	for _, invalid := range []string{`[]`, `{"one_time_keys":[]}`, `not JSON`} {
		if _, err := filterClaim([]byte(invalid)); err == nil {
			t.Errorf("%s was accepted", invalid)
		}
	}
}

// padded returns a device or cross-signing entry of exactly n bytes.
func padded(fields string, n int) string {
	entry := `{` + fields + `"unsigned":{"x":""}}`
	return strings.Replace(entry, `""}}`, `"`+strings.Repeat("a", n-len(entry))+`"}}`, 1)
}

// nested returns an entry that nests arrays levels deep.
func nested(fields string, levels int) string {
	return `{` + fields + `"unsigned":{"x":` + strings.Repeat("[", levels) + strings.Repeat("]", levels) + `}}`
}

// An entry can be small enough for each parser alone and still make the answer
// that holds it too deep or too big, so it is dropped before that.
func TestOversizedEntries(t *testing.T) {
	const master = `"usage":["master"],"keys":{"ed25519:m":"m"},`
	// Brackets and quotes in a string nest nothing.
	quoted := `{"unsigned":{"x":"\"` + strings.Repeat("[{", 5000) + `\\"}}`
	for name, entry := range map[string]func(fields string) (string, bool){
		"largest allowed":         func(f string) (string, bool) { return padded(f, maxEntryBytes), true },
		"one byte too many":       func(f string) (string, bool) { return padded(f, maxEntryBytes+1), false },
		"too deep for the answer": func(f string) (string, bool) { return nested(f, 9996), false },
		"too deep on its own":     func(f string) (string, bool) { return nested(f, 30000), false },
	} {
		t.Run(name, func(t *testing.T) {
			device, kept := entry("")
			masterKey, _ := entry(master)
			body := `{"device_keys":{"@alice:example.org":{"D":` + device + `,"Q":` + quoted + `}},` +
				`"master_keys":{"@alice:example.org":` + masterKey + `}}`
			filtered, answer, err := filterKeys([]byte(body), map[id.UserID]bool{alice: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(answer.devices[alice]) != 2 || strings.Contains(string(filtered), `"D":`) != kept ||
				strings.Contains(string(filtered), `"ed25519:m"`) != kept {
				t.Errorf("devices = %v, D or the master key kept = %v: %.200s", answer.devices[alice], !kept, filtered)
			}
			if !strings.Contains(string(filtered), `[{[{`) {
				t.Error("a string was changed")
			}

			claim := `{"one_time_keys":{"@alice:example.org":{"D":{"signed_curve25519:A":` + device + `},"E":{}}}}`
			filtered, err = filterClaim([]byte(claim))
			if err != nil {
				t.Fatal(err)
			}
			// The claimed entry is the key map around the key.
			keptClaim := len(`{"signed_curve25519:A":}`)+len(device) <= maxEntryBytes
			if strings.Contains(string(filtered), `"D":`) != keptClaim || !strings.Contains(string(filtered), `"E":{}`) {
				t.Errorf("claim: D kept = %v: %.200s", !keptClaim, filtered)
			}
		})
	}
}

// A redirect must not get an answer past the filter.
func TestRedirectedQueryIsFiltered(t *testing.T) {
	e := newEnv(t)
	alicePhone := e.member(t, alice, "ALICE")
	e.hs.editQuery = func(answer map[string]object) {
		answer["master_keys"][string(alice)] = secondKey(roundTrip(t, answer["master_keys"][string(alice)]))
	}
	e.hs.override = func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/_matrix/client/v3/keys/query":
			http.Redirect(w, r, "/moved", http.StatusTemporaryRedirect)
		case r.URL.Path == "/moved":
			r.URL.Path = "/_matrix/client/v3/keys/query"
			e.hs.keysQuery(w, r)
		default:
			return false
		}
		return true
	}

	if err := e.trySend(t); err == nil {
		t.Fatal("a user with two master keys was trusted")
	}
	if e.received(alicePhone) != 0 {
		t.Error("the key was sent")
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type closeCounter struct {
	roundTripperFunc
	closed int
}

func (c *closeCounter) CloseIdleConnections() { c.closed++ }

func TestKeyFilterTransport(t *testing.T) {
	answer := `{"device_keys":{"@evil:example.org":{}}}`
	next := &closeCounter{roundTripperFunc: func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer))}, nil
	}}
	filter := &keyFilter{next: next}
	client := &http.Client{Transport: filter}
	get := func() string {
		t.Helper()
		resp, err := client.Get("http://example.org/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	if got := get(); got != answer {
		t.Errorf("without a query in flight the answer was changed to %s", got)
	}
	filter.asked = map[id.UserID]bool{alice: true}
	if got := get(); strings.Contains(got, "evil") {
		t.Errorf("answer = %s", got)
	}
	client.CloseIdleConnections()
	if next.closed != 1 {
		t.Error("CloseIdleConnections was not forwarded")
	}

	filter.next = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(failingReader{})}, nil
	})
	if _, err := client.Get("http://example.org/"); err == nil {
		t.Error("no error for a body that cannot be read")
	}
	client.CloseIdleConnections() // a transport without it
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
