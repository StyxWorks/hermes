package notifiarr

import (
	"fmt"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "notifiarr" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "api_key" (string, required): the Notifiarr API key.
//   - "channel_id" (string, required): the Discord channel ID. A number reads
//     as unset.
//   - "name" (string, optional): the application name, default "Hermes".
//   - "color" (string, optional): six hex digits without "#".
//   - "base_url" (string, optional): overrides https://notifiarr.com. The API
//     key is sent to it.
//   - "template" (string, optional): "minimal" (default), "detailed", or
//     "custom".
//   - "custom_template" (string, optional): used when template is "custom".
func init() {
	notify.RegisterDescription(description)
	notify.Register("notifiarr", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, fmt.Errorf(`notifiarr: config["transport"] must be a non-nil *transport.Wrapper`)
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			APIKey:         regconfig.StringField(config, "api_key"),
			ChannelID:      regconfig.StringField(config, "channel_id"),
			Name:           regconfig.StringField(config, "name"),
			Color:          regconfig.StringField(config, "color"),
			BaseURL:        regconfig.StringField(config, "base_url"),
			Template:       regconfig.StringField(config, "template"),
			CustomTemplate: regconfig.StringField(config, "custom_template"),
		}
		return New(cfg, w), nil
	})
}
