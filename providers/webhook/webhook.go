// Package webhook implements notify.Sender for generic/custom JSON
// webhooks — arbitrary destinations with no provider-specific payload
// shape or host allowlist.
package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	neturl "net/url"
	"strings"

	notify "github.com/styxworks/hermes"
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
	// URL is the arbitrary destination to POST the rendered JSON payload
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

// validate checks the settings, offline. The factory and Send both call it.
func (c Config) validate() error {
	if err := checkURL(c.URL); err != nil {
		return regconfig.Invalid("webhook", "url", err)
	}
	return nil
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

// Send renders msg using the configured template and dispatches the raw
// JSON payload as-is — no provider-specific field requirements — via the
// shared transport.Wrapper.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	if err := c.cfg.validate(); err != nil {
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

	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL: url,
		Headers: map[string]string{
			"Content-Type": "application/json",
			"User-Agent":   render.DefaultUserAgent,
		},
		Body:    []byte(rendered),
		Secrets: append(secretparts.URL(url), url),
	}); err != nil {
		return fmt.Errorf("failed to send webhook: %w", err)
	}

	return nil
}
