package regconfig

import notify "github.com/styxworks/hermes"

// TransportSetting describes the "transport" key, which every provider whose
// connection is notify.ConnectionHTTP requires.
func TransportSetting() notify.Setting {
	return notify.Setting{
		Key:          "transport",
		Label:        "Transport",
		Type:         notify.InputObject,
		Required:     true,
		HostProvided: true,
		Help:         "The *transport.Wrapper that sends the request. The application supplies it.",
	}
}

// TemplateSettings describes the "template" and "custom_template" keys, in form
// order. destination marks both as notify.Setting.Destination, for a service
// that documents a routing key which a custom template can set.
//
// The "minimal" and "detailed" templates use the built-in payload. "custom",
// unset or any other value uses custom_template if it is not empty, and
// otherwise the minimal payload. So "template" has no Default, and carries
// Destination wherever custom_template does.
func TemplateSettings(destination bool) []notify.Setting {
	return []notify.Setting{
		{
			Key:         "template",
			Label:       "Template",
			Type:        notify.InputSelect,
			Advanced:    true,
			Destination: destination,
			Help: "The payload to send. Minimal and Detailed use the built-in payload. " +
				"Custom or unset uses the custom template if there is one, and otherwise the minimal payload.",
			Choices: []notify.Choice{
				{Value: "minimal", Label: "Minimal"},
				{Value: "detailed", Label: "Detailed"},
				{Value: "custom", Label: "Custom"},
			},
		},
		{
			Key:         "custom_template",
			Label:       "Custom template",
			Type:        notify.InputMultiline,
			Advanced:    true,
			Destination: destination,
			Help: "A Go text/template that renders the JSON payload. " +
				"It is not used when the template is Minimal or Detailed.",
		},
	}
}
