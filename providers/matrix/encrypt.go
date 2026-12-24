package matrix

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// megolmAlgorithm is the only algorithm of encrypted room events that is sent.
const megolmAlgorithm = "m.megolm.v1.aes-sha2"

// Encryptor turns the content of an m.room.message event into the content of
// an m.room.encrypted event. Hermes does not ship an implementation yet: one is
// planned as a separate module, github.com/styxworks/hermes/providers/matrix/e2ee
// (issue 199). Implementations must be safe for concurrent use and must not put
// secrets in errors.
type Encryptor interface {
	// Encrypt returns the m.room.encrypted content for req. It holds only the
	// fields "algorithm" (which is "m.megolm.v1.aes-sha2"), "ciphertext" (not
	// empty, in unpadded standard base64), "sender_key", "session_id" and
	// "device_id", each a string. Send refuses anything else.
	Encrypt(ctx context.Context, req EncryptRequest) (json.RawMessage, error)
}

// EncryptRequest is one message to encrypt.
type EncryptRequest struct {
	// HomeserverURL is the base URL, without a trailing slash. Only its form
	// has been checked: it has NOT been through the URLValidator. An
	// implementation must reach it only through
	// (*transport.Wrapper).HTTPClient or an equivalent guard.
	HomeserverURL string
	// AccessToken is the sending user's access token. Secret.
	AccessToken string
	// RoomID is the validated room ID.
	RoomID string
	// Content is the plain m.room.message event content.
	Content json.RawMessage
}

// isNil reports whether enc is nil, or holds a nil value of a kind that has one.
func isNil(enc Encryptor) bool {
	switch v := reflect.ValueOf(enc); v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice, reflect.UnsafePointer:
		return v.IsNil()
	}
	return false
}

// isCiphertext reports whether s is not empty and in unpadded standard base64,
// as Megolm ciphertext is. Plain text echoed back is not.
func isCiphertext(s string) bool {
	// The decoder skips line breaks, so look for them first.
	if s == "" || strings.ContainsAny(s, "\r\n") {
		return false
	}
	_, err := base64.RawStdEncoding.Strict().DecodeString(s)
	return err == nil
}

// encrypt returns the m.room.encrypted content to send for req. The result
// holds nothing but the allowed fields, so that no plain text can be sent.
func encrypt(ctx context.Context, enc Encryptor, req EncryptRequest) ([]byte, error) {
	out, err := enc.Encrypt(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt matrix message: %w", err)
	}

	// The errors below do not quote out, which may hold the plain text.
	invalid := errors.New("matrix encryptor returned invalid encrypted content")
	var event map[string]any
	if json.Unmarshal(out, &event) != nil {
		return nil, invalid
	}
	for key, value := range event {
		switch key {
		case "algorithm", "ciphertext", "sender_key", "session_id", "device_id":
		default:
			return nil, invalid
		}
		if _, ok := value.(string); !ok {
			return nil, invalid
		}
	}
	ciphertext, _ := event["ciphertext"].(string)
	if event["algorithm"] != megolmAlgorithm || !isCiphertext(ciphertext) {
		return nil, invalid
	}
	// Send what was checked, not the encryptor's bytes, which can differ from
	// it, for example by a repeated key.
	body, err := json.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("marshal matrix payload: %w", err)
	}
	return body, nil
}
