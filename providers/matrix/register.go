package matrix

import (
	"fmt"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

// init registers this package's Factory under the name "matrix" with the
// notify package's registry.
//
// Expected config keys:
//   - "transport" (required): *transport.Wrapper — the shared dispatch
//     primitive; see transport.NewWrapper.
//   - "homeserver_url" (string): the base URL of the homeserver's
//     Client-Server API.
//   - "room_id" (string): the ID of the room to send to.
//   - "access_token" (string): the sending user's access token.
//   - "msg_type" (string, optional): "m.text" (default) or "m.notice".
//   - "template" (string, optional): "minimal" (default), "detailed", or
//     "custom".
//   - "custom_template" (string, optional): used when template is "custom".
func init() {
	notify.Register("matrix", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, fmt.Errorf(`matrix: config["transport"] must be a non-nil *transport.Wrapper`)
		}
		cfg := Config{
			HomeserverURL:  regconfig.StringField(config, "homeserver_url"),
			RoomID:         regconfig.StringField(config, "room_id"),
			AccessToken:    regconfig.StringField(config, "access_token"),
			MsgType:        regconfig.StringField(config, "msg_type"),
			Template:       regconfig.StringField(config, "template"),
			CustomTemplate: regconfig.StringField(config, "custom_template"),
		}
		return New(cfg, w), nil
	})
}
