package pinglet

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "pinglet" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "namespace" (string, required): the Pinglet namespace.
//   - "topic" (string, required): the topic name within the namespace.
//   - "api_key" (string, required): a Pinglet publish key, sent as a Bearer
//     token.
//   - "base_url" (string, optional): overrides https://pinglet.dev.
//   - "priority" (string, optional): "silent", "normal" or "urgent".
//   - "level" (string, optional): "info", "success", "warning" or "error".
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
func init() {
	notify.RegisterDescription(description)
	notify.Register("pinglet", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("pinglet", "transport",
				errors.New(`pinglet: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			Namespace:      regconfig.StringField(config, "namespace"),
			Topic:          regconfig.StringField(config, "topic"),
			APIKey:         regconfig.StringField(config, "api_key"),
			BaseURL:        regconfig.StringField(config, "base_url"),
			Priority:       regconfig.StringField(config, "priority"),
			Level:          regconfig.StringField(config, "level"),
			Template:       regconfig.StringField(config, "template"),
			CustomTemplate: regconfig.StringField(config, "custom_template"),
		}
		if err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
