package email

import notify "github.com/styxworks/hermes"

// description tells a host what this provider is and which settings it takes.
var description = notify.Description{
	Name:        "email",
	DisplayName: "Email",
	Categories:  []notify.Category{notify.CategoryEmail},
	Connection:  notify.ConnectionHost,
	HostCode:    "A Mailer that delivers the message. The application owns SMTP and its credentials.",
	Settings: []notify.Setting{
		{
			Key:          "mailer",
			Label:        "Mailer",
			Type:         notify.InputObject,
			Required:     true,
			HostProvided: true,
			Help:         "Delivers the composed email. The application supplies it.",
		},
		{
			Key:         "recipients",
			Label:       "Recipients",
			Type:        notify.InputList,
			Required:    true,
			Destination: true,
			Help:        "Email addresses to send to.",
			Example:     "ops@example.com",
		},
		{
			Key:      "subject_prefix",
			Label:    "Subject prefix",
			Type:     notify.InputString,
			Advanced: true,
			Help:     "Text placed directly before the message title in the subject.",
			Example:  "[Alerts] ",
		},
		{
			Key:          "renderer",
			Label:        "Body renderer",
			Type:         notify.InputObject,
			Advanced:     true,
			HostProvided: true,
			Help: "A TemplateRenderer that renders the HTML body. " +
				"Without one a built-in neutral layout is used.",
		},
		{
			Key:          "template_name",
			Label:        "Template name selector",
			Type:         notify.InputObject,
			Advanced:     true,
			HostProvided: true,
			Help: "A func(notify.Message) string that names the template for the renderer. " +
				`Without one the name is "default".`,
		},
	},
}
