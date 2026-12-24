package ntfy

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "ntfy" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "url" (string): the ntfy topic URL; or, when the template sets
//     "topic", the server root or a sub-path ending in "/". See Config.URL.
//   - "token" (string, optional): an ntfy access token.
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
func init() {
	notify.RegisterDescription(description)
	notify.Register("ntfy", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("ntfy", "transport",
				errors.New(`ntfy: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		// Every "url" error starts "ntfy topic URL" or "ntfy topic".
		if v := config["url"]; v != nil {
			if _, ok := v.(string); !ok {
				return nil, regconfig.Invalid("ntfy", "url", errors.New("ntfy topic URL must be a string"))
			}
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			URL:            regconfig.StringField(config, "url"),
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
