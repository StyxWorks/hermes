package e2ee

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

const (
	// maxEntryBytes is the largest entry of one device or cross-signing key
	// that is kept.
	maxEntryBytes = 16 << 10
	// maxNesting is how deep an answer may nest: deeper JSON makes the parser
	// refuse all of it. An entry that reaches this depth is over maxEntryBytes.
	maxNesting = 9000
)

// blunt overwrites, in body, each array or object nested deeper than maxNesting
// with a string of the same length, so that the answer can be parsed. A key
// entry that held one is then dropped for its size.
func blunt(body []byte) {
	depth, start, inString := 0, 0, false
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case inString:
			switch c {
			case '\\':
				i++
			case '"':
				inString = false
			}
		case c == '"':
			inString = true
		case c == '[' || c == '{':
			depth++
			if depth == maxNesting+1 {
				start = i
			}
		case c == ']' || c == '}':
			if depth == maxNesting+1 {
				for j := start + 1; j < i; j++ {
					body[j] = 'x'
				}
				body[start], body[i] = '"', '"'
			}
			depth--
		}
	}
}

// keyAnswer is what a filtered keys/query answer holds.
type keyAnswer struct {
	devices     map[id.UserID][]id.DeviceID
	master      map[id.UserID]id.Ed25519
	selfSigning map[id.UserID]id.Ed25519
}

// keyUsage is the one usage an entry of each cross-signing field may list.
var keyUsage = map[string]string{
	"master_keys":       "master",
	"self_signing_keys": "self_signing",
	"user_signing_keys": "user_signing",
}

// keyFilter removes from a keys/query answer what mautrix must not see: users
// that were not asked for, cross-signing entries that list another usage than
// that of their field, since mautrix stores a key by the usages listed, and
// master or self-signing key entries without exactly one key, of which mautrix
// would store each in random order. It also drops each device and cross-signing
// entry that mautrix could not decode, or that is over maxEntryBytes, either of
// which could lose the whole answer. A keys/claim answer loses such one-time
// keys for the same reason.
//
// While asked or claiming is set, every successful answer is filtered, whatever
// URL a redirect led to. Every other successful answer is blunted: one deeply
// nested field in the event of a member or an admin would else make the list of
// members or a room setting unreadable.
type keyFilter struct {
	next     http.RoundTripper
	asked    map[id.UserID]bool
	answer   keyAnswer
	claiming bool
}

// RoundTrip implements http.RoundTripper.
func (f *keyFilter) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := f.next.RoundTrip(req)
	if err != nil || resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return resp, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, errors.New("read the homeserver's answer failed")
	}
	filtered := body
	switch {
	case f.claiming:
		filtered, err = filterClaim(body)
	case f.asked != nil:
		filtered, f.answer, err = filterKeys(body, f.asked)
	default:
		blunt(body)
	}
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(filtered))
	resp.ContentLength = int64(len(filtered))
	resp.Header.Del("Content-Length")
	return resp, nil
}

// CloseIdleConnections forwards to the wrapped transport.
func (f *keyFilter) CloseIdleConnections() {
	if next, ok := f.next.(interface{ CloseIdleConnections() }); ok {
		next.CloseIdleConnections()
	}
}

// decodes returns entry as mautrix will read it, and whether it can.
func decodes[T any](entry json.RawMessage) (T, bool) {
	var value T
	return value, jsonv2.Unmarshal(entry, &value) == nil
}

// usableDevice reports whether a device entry decodes and is of a sane size.
func usableDevice(deviceID id.DeviceID, entry json.RawMessage) bool {
	if len(entry) > maxEntryBytes {
		return false
	}
	device, ok := decodes[mautrix.DeviceKeys](entry)
	return ok && len(deviceID) <= maxIDBytes &&
		len(device.Keys.GetCurve25519(deviceID)) <= maxKeyBytes && len(device.Keys.GetEd25519(deviceID)) <= maxKeyBytes
}

// filterClaim drops from a keys/claim answer the one-time keys that mautrix
// could not decode or that are over maxEntryBytes, device by device. A device that loses its key gets no Olm
// session and is reported as given no room key. An answer without one-time keys
// is returned as it is.
func filterClaim(body []byte) ([]byte, error) {
	invalid := errors.New("invalid keys/claim answer")
	blunt(body)
	var received map[string]json.RawMessage
	if json.Unmarshal(body, &received) != nil {
		return nil, invalid
	}
	raw, ok := received["one_time_keys"]
	if !ok {
		return body, nil
	}
	var users map[id.UserID]json.RawMessage
	if json.Unmarshal(raw, &users) != nil {
		return nil, invalid
	}
	for userID, entry := range users {
		var devices map[id.DeviceID]json.RawMessage
		if json.Unmarshal(entry, &devices) != nil {
			delete(users, userID)
			continue
		}
		for deviceID, keys := range devices {
			if _, ok := decodes[map[id.KeyID]mautrix.OneTimeKey](keys); !ok || len(keys) > maxEntryBytes {
				delete(devices, deviceID)
			}
		}
		kept, err := json.Marshal(devices)
		if err != nil {
			return nil, invalid
		}
		users[userID] = kept
	}
	kept, err := json.Marshal(users)
	if err != nil {
		return nil, invalid
	}
	received["one_time_keys"] = kept
	out, err := json.Marshal(received)
	if err != nil {
		return nil, invalid
	}
	return out, nil
}

// filterKeys filters a keys/query answer. Surviving entries are kept as the raw
// JSON received, never encoded from structs, so that their signatures still
// verify. Names are matched exactly, as mautrix matches them.
func filterKeys(body []byte, asked map[id.UserID]bool) ([]byte, keyAnswer, error) {
	invalid := errors.New("invalid keys/query answer")
	blunt(body)
	answer := keyAnswer{
		devices:     map[id.UserID][]id.DeviceID{},
		master:      map[id.UserID]id.Ed25519{},
		selfSigning: map[id.UserID]id.Ed25519{},
	}
	var received map[string]json.RawMessage
	if json.Unmarshal(body, &received) != nil {
		return nil, answer, invalid
	}
	filtered := map[string]map[id.UserID]json.RawMessage{}
	for _, field := range []string{"device_keys", "master_keys", "self_signing_keys", "user_signing_keys"} {
		users := map[id.UserID]json.RawMessage{}
		if raw, ok := received[field]; ok && json.Unmarshal(raw, &users) != nil {
			return nil, answer, invalid
		}
		if users == nil { // the field was null
			users = map[id.UserID]json.RawMessage{}
		}
		for userID, entry := range users {
			if !asked[userID] {
				delete(users, userID)
				continue
			}
			if usage, ok := keyUsage[field]; ok {
				if _, ok := decodes[mautrix.CrossSigningKeys](entry); !ok || len(entry) > maxEntryBytes || !onlyUsage(entry, usage) {
					delete(users, userID)
					continue
				}
			}
			switch field {
			case "device_keys":
				var byID map[id.DeviceID]json.RawMessage
				if json.Unmarshal(entry, &byID) != nil {
					delete(users, userID)
					continue
				}
				// A dropped device stays listed, so that it is reported.
				for deviceID, device := range byID {
					answer.devices[userID] = append(answer.devices[userID], deviceID)
					if !usableDevice(deviceID, device) {
						delete(byID, deviceID)
					}
				}
				kept, err := json.Marshal(byID)
				if err != nil {
					return nil, answer, invalid
				}
				users[userID] = kept
			case "master_keys", "self_signing_keys":
				key, ok := onlyKey(entry)
				if !ok {
					delete(users, userID)
				} else if field == "master_keys" {
					answer.master[userID] = key
				} else {
					answer.selfSigning[userID] = key
				}
			}
		}
		filtered[field] = users
	}
	out, err := json.Marshal(filtered)
	if err != nil {
		return nil, answer, invalid
	}
	return out, answer, nil
}

// onlyUsage reports whether a cross-signing key entry lists usage and no other.
func onlyUsage(entry json.RawMessage, usage string) bool {
	var fields map[string]json.RawMessage
	var listed []string
	return json.Unmarshal(entry, &fields) == nil && json.Unmarshal(fields["usage"], &listed) == nil &&
		len(listed) == 1 && listed[0] == usage
}

// onlyKey returns the key of a cross-signing key entry that holds exactly one.
func onlyKey(entry json.RawMessage) (id.Ed25519, bool) {
	// Maps, not structs, which would also match "Keys".
	var fields, keys map[string]json.RawMessage
	if json.Unmarshal(entry, &fields) != nil || json.Unmarshal(fields["keys"], &keys) != nil || len(keys) != 1 {
		return "", false
	}
	for _, raw := range keys {
		var key id.Ed25519
		if json.Unmarshal(raw, &key) == nil && key != "" && len(key) <= maxKeyBytes {
			return key, true
		}
	}
	return "", false
}
