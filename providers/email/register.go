package email

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// init registers this package's Factory under the name "email" with the
// notify package's registry.
//
// Unlike the seven HTTP-based providers, email's Config carries
// non-JSON-serializable Go values (Mailer/TemplateRenderer are behavioral
// interfaces; TemplateName is a closure) — a host application constructs
// these at startup and puts the actual values directly into config under
// the well-known keys below, rather than plain data. There is no
// "transport" key: email never dials HTTP directly (see email.go's
// New(cfg Config) *Client, which takes no *transport.Wrapper).
//
// Expected config keys:
//   - "mailer" (required): Mailer — transports the composed email.
//   - "recipients" (optional): []string — destination addresses.
//   - "subject_prefix" (string, optional): prepended to the message title.
//   - "renderer" (optional): TemplateRenderer — renders the HTML body; nil
//     uses the package's built-in neutral template.
//   - "template_name" (optional): func(notify.Message) string — maps a
//     Message to a host-defined template name.
//
// A missing setting that is required, or a value of the wrong type (a
// "renderer" or "template_name" included), is a *notify.SettingError.
func init() {
	notify.RegisterDescription(description)
	notify.Register("email", func(config map[string]any) (notify.Sender, error) {
		mailer, ok := config["mailer"].(Mailer)
		if !ok || mailer == nil {
			return nil, regconfig.Invalid("email", "mailer",
				errors.New(`email: config["mailer"] must be a non-nil Mailer`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			Mailer:        mailer,
			SubjectPrefix: regconfig.StringField(config, "subject_prefix"),
			Recipients:    regconfig.StringSliceField(config, "recipients"),
		}
		if v := config["renderer"]; v != nil {
			if cfg.Renderer, ok = v.(TemplateRenderer); !ok {
				return nil, regconfig.Invalid("email", "renderer",
					errors.New(`email: config["renderer"] must be a TemplateRenderer`))
			}
		}
		if v := config["template_name"]; v != nil {
			if cfg.TemplateName, ok = v.(func(notify.Message) string); !ok {
				return nil, regconfig.Invalid("email", "template_name",
					errors.New(`email: config["template_name"] must be a func(notify.Message) string`))
			}
		}
		if err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg), nil
	})
}
