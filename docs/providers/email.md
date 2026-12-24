# Email

`providers/email` is the one provider not built on `transport.Wrapper`: it never dials SMTP and
never renders HTML by default. Both are host-supplied interfaces — `Mailer` transports the composed
email, and the optional `TemplateRenderer` renders its HTML body — since this module has no opinion
on your mail transport or branding.

## Config

| Field | Required | Description |
|---|---|---|
| `Recipients` | Yes (non-empty after trimming) | Destination email addresses. Empty/whitespace-only entries are ignored; `Send` errors if none remain. |
| `Mailer` | Yes | Transports the composed email. Implement `email.Mailer` with your own SMTP (or other transport) wrapper — see below. |
| `SubjectPrefix` | No | Prepended to `msg.Title` to build the subject. Empty by default — no branding baked in. |
| `TemplateName` | No | `func(msg notify.Message) string` mapping a message to a host-defined template name, passed to `Renderer.Render`. `nil` selects the constant `"default"`. |
| `Renderer` | No | Implements `email.TemplateRenderer` to render the HTML body. `nil` uses the package's built-in neutral, unbranded template. |

## The `Mailer` and `TemplateRenderer` seams

```go
type Mailer interface {
	Send(ctx context.Context, recipients []string, subject, htmlBody string) error
}

type TemplateRenderer interface {
	Render(templateName string, msg notify.Message) (htmlBody string, err error)
}
```

A minimal `Mailer` implementation wrapping `net/smtp` (illustrative — add your own auth/TLS as your
environment requires):

```go
type smtpMailer struct{ addr, from string }

func (m smtpMailer) Send(ctx context.Context, recipients []string, subject, htmlBody string) error {
	msg := fmt.Sprintf("Subject: %s\r\nContent-Type: text/html\r\n\r\n%s", subject, htmlBody)
	return smtp.SendMail(m.addr, nil, m.from, recipients, []byte(msg))
}
```

`Send` passes `Render` a `msg.Body` that can hold line breaks (`\n`) and tabs. HTML does not show
line breaks by itself, so a custom renderer must preserve them. Message fields are untrusted: escape
them (or use `html/template`) first, then write each break as `<br>`:

```go
type textRenderer struct{}

func (textRenderer) Render(templateName string, msg notify.Message) (string, error) {
	body := strings.ReplaceAll(html.EscapeString(msg.Body), "\n", "<br>")
	return fmt.Sprintf("<p class=%q>%s</p>", templateName, body), nil
}
```

**Upgrading:** earlier releases removed line breaks and tabs from the body before rendering. In a
renderer that writes the body as it is, HTML now shows each of them as a space.

## Usage

```go
sender := email.New(email.Config{
	Recipients:    []string{"ops@example.com"},
	SubjectPrefix: "[MyApp] ", // "" by default — no branding baked in
	Mailer:        smtpMailer{addr: "smtp.example.com:587", from: "alerts@example.com"},
	// Renderer and TemplateName are optional — omit them to use the
	// built-in neutral, unbranded HTML template.
})

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form — `Mailer` is a constructed Go value, not plain data, so it goes directly into the
config map rather than a string key:

```go
sender, err := notify.New("email", map[string]any{
	"mailer":         smtpMailer{addr: "smtp.example.com:587", from: "alerts@example.com"}, // implements email.Mailer
	"recipients":     []string{"ops@example.com"},
	"subject_prefix": "[MyApp] ",
})
```

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `mailer`: missing, or not an `email.Mailer`.
- `recipients`: no non-blank address.
- `renderer`: not an `email.TemplateRenderer`.
- `template_name`: not a `func(notify.Message) string`. A named func type is an error: convert it.

## Notes / caveats

- `Send` removes ASCII control characters from `Title` and `Body` and trims both (defense-in-depth
  alongside whatever CRLF/header-injection protection your own `Mailer` applies at the SMTP layer).
  The title, which makes the subject, stays one line. The body keeps its line breaks and tabs, with
  `\r\n` and a lone `\r` turned into `\n`. This package does not otherwise sanitize or escape
  content for your renderer.
- Errors from your `Mailer` and `TemplateRenderer` are wrapped unchanged: keep secrets such as SMTP
  credentials out of them.
- There is no `"transport"` key in the registry form: email never dials HTTP directly, so it has no
  `*transport.Wrapper` and doesn't go through the shared SSRF/retry machinery the other provider
  packages do. Retry/backoff for SMTP delivery, if you want it, is your `Mailer`'s responsibility.
- If you don't supply a `Renderer`, `Send` renders one neutral, inline-styled HTML template (no
  logo, no product name), which escapes each field and writes the body's line breaks as `<br>`.
  Supply your own `Renderer`/`TemplateName` to plug in branded,
  event-differentiated templates.
