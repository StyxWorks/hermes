package webpush

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "webpush" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper.
//   - "vapid_public_key", "vapid_private_key", "vapid_subject" (string, required).
//   - "endpoint", "p256dh", "auth" (string, required).
//   - "ttl" (int, optional; 0 uses DefaultTTL).
//   - "urgency", "topic" (string, optional).
//   - "template", "custom_template" (string, optional).
func init() {
	notify.RegisterDescription(description)
	notify.Register("webpush", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("webpush", "transport",
				errors.New(`webpush: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			VAPIDPublicKey:  regconfig.StringField(config, "vapid_public_key"),
			VAPIDPrivateKey: regconfig.StringField(config, "vapid_private_key"),
			VAPIDSubject:    regconfig.StringField(config, "vapid_subject"),
			Endpoint:        regconfig.StringField(config, "endpoint"),
			P256dh:          regconfig.StringField(config, "p256dh"),
			Auth:            regconfig.StringField(config, "auth"),
			TTL:             regconfig.IntField(config, "ttl"),
			Urgency:         regconfig.StringField(config, "urgency"),
			Topic:           regconfig.StringField(config, "topic"),
			Template:        regconfig.StringField(config, "template"),
			CustomTemplate:  regconfig.StringField(config, "custom_template"),
		}
		if err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
