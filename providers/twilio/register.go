package twilio

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "twilio" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "account_sid" (string, required): Twilio Account SID ("AC" + 32 hex).
//   - "auth_token" (string, required): Account Auth Token, or API Key Secret
//     when "api_key_sid" is set.
//   - "api_key_sid" (string, optional): Twilio API Key SID ("SK" + 32 hex).
//   - "from" (string, optional): E.164, whatsapp: E.164, short code, or
//     alphanumeric sender ID. Mutually exclusive with "messaging_service_sid".
//   - "messaging_service_sid" (string, optional): Messaging Service SID
//     ("MG" + 32 hex). Mutually exclusive with "from".
//   - "to" (string, required): single recipient E.164 or whatsapp: E.164.
//   - "base_url" (string, optional): overrides https://api.twilio.com.
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
func init() {
	notify.RegisterDescription(description)
	notify.Register("twilio", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("twilio", "transport",
				errors.New(`twilio: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			AccountSID:          regconfig.StringField(config, "account_sid"),
			AuthToken:           regconfig.StringField(config, "auth_token"),
			APIKeySID:           regconfig.StringField(config, "api_key_sid"),
			From:                regconfig.StringField(config, "from"),
			MessagingServiceSID: regconfig.StringField(config, "messaging_service_sid"),
			To:                  regconfig.StringField(config, "to"),
			BaseURL:             regconfig.StringField(config, "base_url"),
			Template:            regconfig.StringField(config, "template"),
			CustomTemplate:      regconfig.StringField(config, "custom_template"),
		}
		if _, err := resolveConfig(cfg); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
