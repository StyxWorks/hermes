package gotify

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "gotify" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "base_url" (string): the Gotify server address, sub-path allowed; see
//     Config.BaseURL.
//   - "token" (string, optional): the Gotify application token.
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
//
// The former "url" key is an error, whatever its value: it is now "base_url".
func init() {
	notify.RegisterDescription(description)
	notify.Register("gotify", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("gotify", "transport",
				errors.New(`gotify: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			BaseURL:        regconfig.StringField(config, "base_url"),
			Token:          regconfig.StringField(config, "token"),
			Template:       regconfig.StringField(config, "template"),
			CustomTemplate: regconfig.StringField(config, "custom_template"),
		}
		if err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
