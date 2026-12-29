// Package webhook implements notify.Sender for generic/custom webhooks —
// arbitrary destinations with no provider-specific payload shape or host
// allowlist. The rendered JSON template is sent as it is or as a form. A Sender
// can add request headers, for endpoints that authenticate with one, and can
// use POST or PUT.
package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	neturl "net/url"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/internal/headerrule"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/providers/internal/secretparts"
	"github.com/styxworks/hermes/transport"
)

// MinimalTemplate and DetailedTemplate are the module's built-in JSON
// templates, usable directly or via Config.Template = "minimal"/"detailed"
// on any provider package (they all share the same rendering engine).
const (
	MinimalTemplate  = render.MinimalTemplate
	DetailedTemplate = render.DetailedTemplate
)

// Config configures a generic webhook Sender.
type Config struct {
	// URL is the arbitrary destination to send the rendered payload
	// to: an http or https URL with a host and without userinfo or a
	// fragment. Unlike Discord/Slack, there is no host allowlist — the
	// transport.Wrapper's URLValidator is the only SSRF gate. Required.
	URL string

	// Template selects the JSON payload shape: "minimal", "detailed" or
	// "custom". "custom", unset or any other value uses CustomTemplate if it
	// is not empty, and otherwise the minimal payload.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed".
	CustomTemplate string

	// Headers holds extra request headers, one "Name: value" per line. Blank lines
	// are ignored. Every value is treated as a secret, except those of Content-Type,
	// Accept and User-Agent, which replace the provider's own. Content-Type does
	// not change the body; when BodyFormat is "form" it must be
	// application/x-www-form-urlencoded, with or without parameters. Names that control
	// the connection or the framing of the request, change how the body is
	// encoded or the reply read, or unlock cloud metadata services are rejected.
	// Optional.
	Headers string

	// Method is the HTTP method: "POST" or "PUT", matched exactly. Empty means
	// "POST". A failed send is retried with the same method, so a PUT endpoint
	// sees the same request again.
	Method string

	// BodyFormat is how the rendered template is sent: "json" or "form", matched
	// exactly. Empty means "json", which sends the rendered text as it is. "form"
	// sends the fields of the rendered JSON object as
	// application/x-www-form-urlencoded: a string as its text, a number or boolean
	// as written, an object or array as JSON text, and null not at all. Fields are
	// sent sorted by name. Optional.
	BodyFormat string
}

// Client dispatches notify.Message values to a configured generic webhook.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a webhook Client. w performs the actual dispatch — see
// transport.NewWrapper.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

// validate checks the settings, offline, and returns the parsed Headers. The
// factory and Send both call it.
func (c Config) validate() (map[string]string, error) {
	if err := checkURL(c.URL); err != nil {
		return nil, regconfig.Invalid("webhook", "url", err)
	}
	headers, err := parseHeaders(c.Headers)
	if err != nil {
		return nil, regconfig.Invalid("webhook", "headers", err)
	}
	switch c.Method {
	case "", http.MethodPost, http.MethodPut:
	default:
		return nil, regconfig.Invalid("webhook", "method", errors.New(`webhook method must be "POST" or "PUT"`))
	}
	switch c.BodyFormat {
	case "", "json":
	case "form":
		// parseHeaders returns canonical names.
		if value, ok := headers["Content-Type"]; ok && !isFormContentType(value) {
			return nil, regconfig.Invalid("webhook", "headers",
				errors.New("webhook Content-Type header does not match the form body format"))
		}
	default:
		return nil, regconfig.Invalid("webhook", "body_format",
			errors.New(`webhook body format must be "json" or "form"`))
	}
	return headers, nil
}

// isFormContentType reports whether value names the form media type. A value
// that does not parse does not.
func isFormContentType(value string) bool {
	mediaType, _, err := mime.ParseMediaType(value)
	return err == nil && mediaType == formContentType
}

// parseHeaders reads Config.Headers and checks it with the rules that
// transport.Request.CustomHeaders applies. Its errors give the line number and
// do not quote the line: a mistyped one can hold a token where the name goes.
func parseHeaders(raw string) (map[string]string, error) {
	headers := map[string]string{}
	number := 0
	for line := range strings.SplitSeq(raw, "\n") {
		number++
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, found := strings.Cut(line, ":")
		if !found {
			return nil, fmt.Errorf(`webhook header line %d must be "Name: value"`, number)
		}
		name, value, err := headerrule.Check(strings.TrimSpace(name), value)
		if err != nil {
			return nil, fmt.Errorf("webhook header line %d: %w", number, err)
		}
		// Check returns the canonical name, so this ignores case.
		if _, ok := headers[name]; ok {
			return nil, fmt.Errorf("webhook header line %d: header name is repeated", number)
		}
		headers[name] = value
	}
	// The count and the total size are limits of the whole set.
	if _, err := headerrule.CheckAll(headers); err != nil {
		return nil, fmt.Errorf("webhook headers: %w", err)
	}
	return headers, nil
}

// checkURL rejects a destination that could never be sent to. Its errors do not
// quote raw.
func checkURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("webhook URL is not configured")
	}
	u, err := neturl.Parse(raw)
	switch {
	case err != nil:
		// The parse error quotes the URL, so it is not wrapped.
		return errors.New("webhook URL is invalid")
	case !regconfig.IsHTTP(u) || u.Hostname() == "":
		return errors.New("webhook URL must use http or https")
	// An empty fragment is dropped when sending, so it is let through.
	case u.User != nil || u.Fragment != "":
		return errors.New("webhook URL must not contain userinfo or a fragment")
	}
	return nil
}

// Send renders msg using the configured template and dispatches the JSON
// payload as-is or, when Config.BodyFormat is "form", as form fields — no
// provider-specific field requirements — via the shared transport.Wrapper,
// with the configured method and headers. In form mode the template must
// render a JSON object. See
// transport.Request.CustomHeaders for how header values are redacted from
// errors; redirects are followed only within the same origin.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	headers, err := c.cfg.validate()
	if err != nil {
		return err
	}
	url := strings.TrimSpace(c.cfg.URL)

	tmplStr := render.SelectTemplate(c.cfg.Template, c.cfg.CustomTemplate, render.MinimalTemplate, render.DetailedTemplate)
	rendered, err := render.Render(tmplStr, render.TemplateData(msg))
	if err != nil {
		return err
	}

	if !json.Valid([]byte(rendered)) {
		return fmt.Errorf("invalid JSON payload")
	}
	body, contentType := []byte(rendered), "application/json"
	if c.cfg.BodyFormat == "form" {
		if body, err = encodeForm(body); err != nil {
			return err
		}
		contentType = formContentType
	}

	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL:    url,
		Method: c.cfg.Method,
		Headers: map[string]string{
			"Content-Type": contentType,
			"User-Agent":   render.DefaultUserAgent,
		},
		CustomHeaders: headers,
		Body:          body,
		Secrets:       append(secretparts.URL(url), url),
	}); err != nil {
		return fmt.Errorf("failed to send webhook: %w", err)
	}

	return nil
}
