package mqtt

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// init registers this package's Factory under the name "mqtt" with the notify
// package's registry. Only a host that imports the package gets it.
//
// Expected config keys:
//   - "dialer" (required): a Dialer, which opens the connection and is the
//     whole network policy; see transport.NewDialer.
//   - "broker_url" (string, required): an mqtts, mqtt, wss or ws URL.
//   - "topic" (string, required): the topic to publish to.
//   - "username", "password" (string, optional).
//   - "qos" (string, optional): "1" (the default) or "0".
//   - "retain" (bool, optional).
//   - "client_id" (string, optional): a random one for each Send if unset.
//   - "ca_cert" (string, optional): PEM certificates that replace the system
//     roots.
//   - "allow_plaintext" (bool, optional): the host's choice to allow mqtt and
//     ws.
//   - "template" (string, optional): "minimal", "detailed" or "custom".
//   - "custom_template" (string, optional): used, if not empty, when template
//     is not "minimal" or "detailed"; without it the minimal payload is sent.
//
// The "transport" key is not used.
func init() {
	notify.RegisterDescription(description)
	notify.Register(providerName, func(config map[string]any) (notify.Sender, error) {
		dialer, isDialer := config["dialer"].(Dialer)
		if !isDialer && config["dialer"] != nil {
			return nil, regconfig.Invalid(providerName, "dialer", errors.New(`mqtt: config["dialer"] must be a Dialer`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		// CheckTypes leaves only a bool or nothing.
		retain, _ := config["retain"].(bool)
		allowPlaintext, _ := config["allow_plaintext"].(bool)
		cfg := Config{
			Dialer:         dialer,
			BrokerURL:      regconfig.StringField(config, "broker_url"),
			Topic:          regconfig.StringField(config, "topic"),
			Username:       regconfig.StringField(config, "username"),
			Password:       regconfig.StringField(config, "password"),
			QoS:            regconfig.StringField(config, "qos"),
			Retain:         retain,
			ClientID:       regconfig.StringField(config, "client_id"),
			CACert:         regconfig.StringField(config, "ca_cert"),
			AllowPlaintext: allowPlaintext,
			Template:       regconfig.StringField(config, "template"),
			CustomTemplate: regconfig.StringField(config, "custom_template"),
		}
		if _, err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg), nil
	})
}
