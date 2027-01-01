package zulip

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "zulip" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "base_url" (string, required): root URL of the Zulip server.
//   - "bot_email" (string, required): Zulip bot email (HTTP Basic Auth user).
//   - "api_key" (string, required): Zulip bot API key (HTTP Basic Auth password).
//   - "channel" (string, optional): Zulip channel (stream) name or numeric ID.
//     Mutually exclusive with "recipients".
//   - "recipients" (string slice, optional): direct message user emails or
//     positive integer user IDs (not mixed). Mutually exclusive with "channel".
//   - "topic" (string, optional): fixed topic for channel messages; ignored
//     for direct messages.
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
func init() {
	notify.RegisterDescription(description)
	notify.Register("zulip", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("zulip", "transport",
				errors.New(`zulip: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			BaseURL:        regconfig.StringField(config, "base_url"),
			BotEmail:       regconfig.StringField(config, "bot_email"),
			APIKey:         regconfig.StringField(config, "api_key"),
			Channel:        regconfig.StringField(config, "channel"),
			Recipients:     regconfig.StringSliceField(config, "recipients"),
			Topic:          regconfig.StringField(config, "topic"),
			Template:       regconfig.StringField(config, "template"),
			CustomTemplate: regconfig.StringField(config, "custom_template"),
		}
		if err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
