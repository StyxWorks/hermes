package matrix

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "matrix" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "base_url" (string): the base URL of the homeserver's Client-Server
//     API.
//   - "room_id" (string): the ID of the room to send to.
//   - "access_token" (string): the sending user's access token.
//   - "msg_type" (string, optional): "m.text" (default) or "m.notice".
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
//   - "encrypt" (bool, optional): turns on end-to-end encryption.
//   - "encryptor" (Encryptor, optional): required when "encrypt" is true.
//
// Unlike the other keys, "encrypt" and "encryptor" are strict: a value of the
// wrong type, nil included, is an error, so that a mistake cannot turn
// encryption off.
//
// The former "homeserver_url" key is an error, whatever its value: it is now
// "base_url".
func init() {
	notify.RegisterDescription(description)
	notify.Register("matrix", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("matrix", "transport",
				errors.New(`matrix: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			BaseURL:        regconfig.StringField(config, "base_url"),
			RoomID:         regconfig.StringField(config, "room_id"),
			AccessToken:    regconfig.StringField(config, "access_token"),
			MsgType:        regconfig.StringField(config, "msg_type"),
			Template:       regconfig.StringField(config, "template"),
			CustomTemplate: regconfig.StringField(config, "custom_template"),
		}
		if v, present := config["encrypt"]; present {
			if cfg.Encrypt, ok = v.(bool); !ok {
				return nil, regconfig.Invalid("matrix", "encrypt",
					errors.New(`matrix: config["encrypt"] must be a bool`))
			}
		}
		if v, present := config["encryptor"]; present {
			if cfg.Encryptor, ok = v.(Encryptor); !ok || isNil(cfg.Encryptor) {
				return nil, regconfig.Invalid("matrix", "encryptor",
					errors.New(`matrix: config["encryptor"] must be a non-nil matrix.Encryptor`))
			}
		}
		if cfg.Encrypt && cfg.Encryptor == nil {
			return nil, regconfig.Invalid("matrix", "encryptor",
				errors.New(`matrix: config["encryptor"] is required when config["encrypt"] is true`))
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		if err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
