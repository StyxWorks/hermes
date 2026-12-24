package email_test

import (
	"context"
	"fmt"
	"html"
	"log"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/email"
)

// printMailer stands in for your SMTP or email API client.
type printMailer struct{}

func (printMailer) Send(_ context.Context, recipients []string, subject, htmlBody string) error {
	_, err := fmt.Printf("to: %v\nsubject: %s\nhas body: %t\n", recipients, subject, htmlBody != "")
	return err
}

// Send email through your own Mailer, using the built-in HTML template.
func Example() {
	client := email.New(email.Config{
		Recipients:    []string{"ops@example.com"},
		SubjectPrefix: "[myapp] ",
		Mailer:        printMailer{},
	})

	msg := notify.Message{Title: "Backup failed", Body: "nightly backup did not finish"}
	if err := client.Send(context.Background(), msg); err != nil {
		log.Printf("send email: %v", err)
	}
	// Output:
	// to: [ops@example.com]
	// subject: [myapp] Backup failed
	// has body: true
}

// textRenderer is a minimal email.TemplateRenderer. Message fields are
// untrusted, so escape them (or use html/template). HTML does not show the
// body's line breaks by itself.
type textRenderer struct{}

func (textRenderer) Render(templateName string, msg notify.Message) (string, error) {
	body := strings.ReplaceAll(html.EscapeString(msg.Body), "\n", "<br>")
	return fmt.Sprintf("<p class=%q>%s</p>", templateName, body), nil
}

// bodyMailer prints only the rendered body.
type bodyMailer struct{}

func (bodyMailer) Send(_ context.Context, _ []string, _, htmlBody string) error {
	_, err := fmt.Println(htmlBody)
	return err
}

// Render the body with your own templates, chosen per message.
func Example_customRenderer() {
	client := email.New(email.Config{
		Recipients:   []string{"ops@example.com"},
		Mailer:       bodyMailer{},
		Renderer:     textRenderer{},
		TemplateName: func(msg notify.Message) string { return msg.EventType },
	})

	msg := notify.Message{Title: "Quota", Body: "usage > 90%", EventType: "warning"}
	if err := client.Send(context.Background(), msg); err != nil {
		log.Printf("send email: %v", err)
	}
	// Output: <p class="warning">usage &gt; 90%</p>
}
