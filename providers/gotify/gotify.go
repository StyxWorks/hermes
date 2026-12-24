// Package gotify implements notify.Sender for Gotify push servers.
package gotify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/transport"
)

// Config configures a Gotify Sender.
type Config struct {
	// BaseURL is the Gotify server address, e.g. https://gotify.example.com,
	// sub-path allowed: an http or https URL with a host name. /message is
	// appended unless the path already ends in it. Userinfo and a fragment are
	// rejected. Required.
	BaseURL string

	// Token is the Gotify application token, sent as the X-Gotify-Key
	// header when non-empty.
	Token string

	// Template selects the JSON payload shape: "minimal", "detailed" or
	// "custom". "custom", unset or any other value uses CustomTemplate if it
	// is not empty, and otherwise the minimal payload.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed".
	CustomTemplate string
}

// Client dispatches notify.Message values to a configured Gotify server.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a Gotify Client. w performs the actual dispatch — see
// transport.NewWrapper.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

// validate checks the settings, offline. The factory and Send both call it.
func (c Config) validate() error {
	if _, err := messageURL(c.BaseURL); err != nil {
		return regconfig.Invalid("gotify", "base_url", err)
	}
	return nil
}

// Send renders msg using the configured template and dispatches it to the
// Gotify server via the shared transport.Wrapper.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	if err := c.cfg.validate(); err != nil {
		return err
	}
	target, _ := messageURL(c.cfg.BaseURL) // validate has checked it

	tmplStr := render.SelectTemplate(c.cfg.Template, c.cfg.CustomTemplate, render.MinimalTemplate, render.DetailedTemplate)
	rendered, err := render.Render(tmplStr, render.TemplateData(msg))
	if err != nil {
		return err
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(rendered), &payload); err != nil {
		return fmt.Errorf("invalid JSON payload: %w", err)
	}

	if _, hasMessage := payload["message"]; !hasMessage {
		return fmt.Errorf("gotify payload requires 'message' field")
	}

	headers := map[string]string{
		"Content-Type": "application/json",
		"User-Agent":   render.DefaultUserAgent,
	}
	if token := strings.TrimSpace(c.cfg.Token); token != "" {
		headers["X-Gotify-Key"] = token
	}

	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL:     target,
		Headers: headers,
		Body:    []byte(rendered),
		Secrets: []string{strings.TrimSpace(c.cfg.Token)},
	}); err != nil {
		return fmt.Errorf("failed to send webhook: %w", err)
	}

	return nil
}

// messageURL checks the base URL and returns the URL of its message endpoint,
// with the query kept. Percent escapes in the path are kept as written, unless
// the path also holds a character that needs escaping, such as a space or "é":
// the path is then re-encoded as a whole, and %2F becomes "/". The scheme must
// be http or https; the Wrapper's URLValidator decides between them. No error
// quotes raw.
func messageURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("gotify base URL is not configured")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return "", fmt.Errorf("gotify base URL is invalid")
	}
	if !regconfig.IsHTTP(u) {
		return "", fmt.Errorf("gotify base URL must use http or https")
	}
	if u.User != nil || strings.Contains(raw, "#") {
		return "", fmt.Errorf("gotify base URL must not contain userinfo or a fragment")
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	// EscapedPath is always validly escaped, so unescaping cannot fail.
	if last, _ := url.PathUnescape(path[strings.LastIndex(path, "/")+1:]); last != "message" {
		path += "/message"
	}
	origin := url.URL{Scheme: u.Scheme, Host: u.Host}
	target := origin.String() + path
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}
	return target, nil
}
