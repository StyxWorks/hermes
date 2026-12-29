package webhook

import (
	"bytes"
	"encoding/json"
	"errors"
	neturl "net/url"
)

const formContentType = "application/x-www-form-urlencoded"

var errNotObject = errors.New("form payload must be a JSON object")

// encodeForm turns the fields of the JSON object rendered, which must be valid
// JSON, into a form body with the fields sorted by name. See Config.BodyFormat
// for how each value is written.
func encodeForm(rendered []byte) ([]byte, error) {
	// Decoding null into a map succeeds, so the first byte is checked.
	if !bytes.HasPrefix(bytes.TrimLeft(rendered, " \t\r\n"), []byte("{")) {
		return nil, errNotObject
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rendered, &fields); err != nil {
		return nil, errNotObject
	}
	form := neturl.Values{}
	for name, raw := range fields {
		switch raw[0] {
		case 'n': // null
		case '"':
			var text string
			if err := json.Unmarshal(raw, &text); err != nil {
				return nil, errNotObject
			}
			form.Set(name, text)
		case '{', '[':
			var compacted bytes.Buffer
			if err := json.Compact(&compacted, raw); err != nil {
				return nil, errNotObject
			}
			form.Set(name, compacted.String())
		default: // a number or a boolean, as written
			form.Set(name, string(raw))
		}
	}
	return []byte(form.Encode()), nil
}
