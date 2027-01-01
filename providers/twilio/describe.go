package twilio

import (
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
)

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "twilio",
	DisplayName: "Twilio",
	Categories:  []notify.Category{notify.CategorySMS},
	Connection:  notify.ConnectionHTTP,
	SelfHosted:  false,
	ExactlyOne:  [][]string{{"from", "messaging_service_sid"}},
	Settings: append([]notify.Setting{
		regconfig.TransportSetting(),
		{
			Key:         "account_sid",
			Label:       "Account SID",
			Type:        notify.InputString,
			Required:    true,
			Destination: true,
			Help:        `Twilio Account SID ("AC" followed by 32 hex characters). Placed in the request URL path, and used as the HTTP Basic Auth user name when API key SID is unset.`,
			Example:     "AC00000000000000000000000000000000",
		},
		{
			Key:      "auth_token",
			Label:    "Auth token",
			Type:     notify.InputString,
			Required: true,
			Secret:   true,
			Help:     "Twilio Account Auth Token, or the matching API Key Secret when API key SID is set. Sent only in the Authorization header. Must not contain control characters.",
			Example:  "not-a-real-auth-token",
		},
		{
			Key:      "api_key_sid",
			Label:    "API key SID",
			Type:     notify.InputString,
			Advanced: true,
			Help:     `Optional Twilio API Key SID ("SK" followed by 32 hex characters) for least-privilege authentication. When set, auth token must hold the matching API Key Secret.`,
			Example:  "SK" + strings.Repeat("0", 32),
		},
		{
			Key:         "from",
			Label:       "From",
			Type:        notify.InputString,
			Destination: true,
			Help:        "Sender identity: E.164 phone number, whatsapp: E.164 number, 3-7 digit short code, or 1-11 character alphanumeric sender ID. Set this or messaging service SID, not both.",
			Example:     "+15550100100",
		},
		{
			Key:         "messaging_service_sid",
			Label:       "Messaging Service SID",
			Type:        notify.InputString,
			Destination: true,
			Help:        `Twilio Messaging Service SID ("MG" followed by 32 hex characters). Set this or from, not both.`,
			Example:     "MG00000000000000000000000000000000",
		},
		{
			Key:         "to",
			Label:       "To",
			Type:        notify.InputString,
			Required:    true,
			Destination: true,
			Help:        `Single recipient: an E.164 phone number or a "whatsapp:" E.164 number. Must match the "whatsapp:" prefix of from when from is set.`,
			Example:     "+15550100199",
		},
		{
			Key:         "base_url",
			Label:       "API address",
			Type:        notify.InputURL,
			Destination: true,
			Advanced:    true,
			Default:     defaultBaseURL,
			Help:        "Overrides Twilio's API base (for example a regional data-residency endpoint or test server), without userinfo, a query, or a fragment. Credentials are sent to it.",
			Example:     "https://twilio.example.com",
		},
	}, regconfig.TemplateSettings(false)...),
}
