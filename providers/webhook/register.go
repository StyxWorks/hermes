package webhook

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "webhook" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "url" (string): the arbitrary destination to send to.
//   - "headers" (string, optional): extra request headers, one "Name: value"
//     per line; the values are secrets.
//   - "method" (string, optional): "POST" (the default) or "PUT".
//   - "body_format" (string, optional): "json" (the default) or "form".
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
func init() {
	notify.RegisterDescription(description)
	notify.Register("webhook", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("webhook", "transport",
				errors.New(`webhook: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			URL:            regconfig.StringField(config, "url"),
			Template:       regconfig.StringField(config, "template"),
			CustomTemplate: regconfig.StringField(config, "custom_template"),
			Headers:        regconfig.StringField(config, "headers"),
			Method:         regconfig.StringField(config, "method"),
			BodyFormat:     regconfig.StringField(config, "body_format"),
		}
		if _, err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
