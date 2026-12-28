package trigv

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "trigv" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "channel" (string, required): the slug of the Trigv channel.
//   - "api_key" (string, required): a Trigv API key, sent as a Bearer token.
//   - "base_url" (string, optional): overrides https://api.trigv.com.
//   - "level" (string, optional): "info", "success", "warning" or "error".
//   - "delivery_urgency" (string, optional): "standard" or "time_sensitive".
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
func init() {
	notify.RegisterDescription(description)
	notify.Register("trigv", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("trigv", "transport",
				errors.New(`trigv: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			Channel:         regconfig.StringField(config, "channel"),
			APIKey:          regconfig.StringField(config, "api_key"),
			BaseURL:         regconfig.StringField(config, "base_url"),
			Level:           regconfig.StringField(config, "level"),
			DeliveryUrgency: regconfig.StringField(config, "delivery_urgency"),
			Template:        regconfig.StringField(config, "template"),
			CustomTemplate:  regconfig.StringField(config, "custom_template"),
		}
		if err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
