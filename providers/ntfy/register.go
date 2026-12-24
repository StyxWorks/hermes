package ntfy

import (
	"fmt"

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
//   - "template" (string, optional): "minimal" (default), "detailed", or
//     "custom".
//   - "custom_template" (string, optional): used when template is "custom".
func init() {
	notify.RegisterDescription(description)
	notify.Register("ntfy", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, fmt.Errorf(`ntfy: config["transport"] must be a non-nil *transport.Wrapper`)
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			URL:            regconfig.StringField(config, "url"),
			Token:          regconfig.StringField(config, "token"),
			Template:       regconfig.StringField(config, "template"),
			CustomTemplate: regconfig.StringField(config, "custom_template"),
		}
		return New(cfg, w), nil
	})
}
