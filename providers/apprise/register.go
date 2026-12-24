package apprise

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "apprise" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "base_url" (string, required): the root of the Apprise API server.
//   - "config_key" (string, optional): selects stateful mode. Mutually
//     exclusive with "urls".
//   - "urls" (string slice, optional): destination Apprise URLs for
//     stateless mode. Mutually exclusive with "config_key".
//   - "tag" (string, optional): an Apprise tag-expression string.
//   - "notify_type" (string, optional): "info", "success", "warning" or
//     "failure".
//   - "format" (string, optional): "text", "markdown" or "html".
//   - "basic_auth_user" (string, optional): HTTP Basic Auth username.
//   - "basic_auth_password" (string, optional): HTTP Basic Auth password.
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
func init() {
	notify.RegisterDescription(description)
	notify.Register("apprise", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("apprise", "transport",
				errors.New(`apprise: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			BaseURL:           regconfig.StringField(config, "base_url"),
			ConfigKey:         regconfig.StringField(config, "config_key"),
			URLs:              regconfig.StringSliceField(config, "urls"),
			Tag:               regconfig.StringField(config, "tag"),
			NotifyType:        regconfig.StringField(config, "notify_type"),
			Format:            regconfig.StringField(config, "format"),
			BasicAuthUser:     regconfig.StringField(config, "basic_auth_user"),
			BasicAuthPassword: regconfig.StringField(config, "basic_auth_password"),
			Template:          regconfig.StringField(config, "template"),
			CustomTemplate:    regconfig.StringField(config, "custom_template"),
		}
		if err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
