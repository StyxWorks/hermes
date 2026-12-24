// Package discord implements notify.Sender for Discord webhooks.
package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	neturl "net/url"
	"regexp"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/providers/internal/secretparts"
	"github.com/styxworks/hermes/transport"
)

// maxContentUnits is the longest content Discord takes. Its documentation says
// "characters"; UTF-16 code units are the strictest way to count them.
const maxContentUnits = 2000

// Config configures a Discord webhook Sender.
type Config struct {
	// WebhookURL is the Discord webhook destination, e.g.
	// https://discord.com/api/webhooks/<id>/<token>.
	WebhookURL string

	// Template selects the JSON payload shape: "minimal", "detailed" or
	// "custom". "custom", unset or any other value uses CustomTemplate if it
	// is not empty, and otherwise the minimal payload.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed".
	CustomTemplate string
}

// Client dispatches notify.Message values to a configured Discord webhook.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a Discord Client. w performs the actual dispatch — see
// transport.NewWrapper. Unlike some ad hoc Discord integrations (where
// dispatch bypasses SSRF-safe wrappers entirely), Send always goes through
// w, gaining retry/backoff.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

var webhookURLRegex = regexp.MustCompile(`^https://discord(?:app)?\.com/api/webhooks/(\d+)/([a-zA-Z0-9_-]+)`)

var allowedWebhookHosts = map[string]struct{}{
	"discord.com":        {},
	"canary.discord.com": {},
}

// NormalizeURL converts a standard HTTPS Discord webhook URL into its
// discord://token@id shorthand form. URLs that don't match the expected
// shape are returned unchanged. This is a pure convenience/display helper —
// validation and dispatch both operate on the caller-supplied URL as-is.
func NormalizeURL(rawURL string) string {
	matches := webhookURLRegex.FindStringSubmatch(rawURL)
	if len(matches) == 3 {
		id, token := matches[1], matches[2]
		return fmt.Sprintf("discord://%s@%s", token, id)
	}
	return rawURL
}

// ValidateWebhookURL checks that rawURL is a well-formed Discord webhook
// destination: either the discord:// shorthand, or an HTTPS URL whose host
// is discord.com or canary.discord.com — never an IP literal.
func ValidateWebhookURL(rawURL string) error {
	parsed, err := neturl.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid Discord webhook URL: failed to parse URL; use the HTTPS webhook URL provided by Discord")
	}

	if strings.EqualFold(parsed.Scheme, "discord") {
		return nil
	}

	if !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("invalid Discord webhook URL: URL must use HTTPS and the hostname URL provided by Discord")
	}

	hostname := strings.ToLower(parsed.Hostname())
	if hostname == "" {
		return fmt.Errorf("invalid Discord webhook URL: missing hostname; use the HTTPS webhook URL provided by Discord")
	}

	if net.ParseIP(hostname) != nil {
		return fmt.Errorf("invalid Discord webhook URL: IP address hosts are not allowed; use the hostname URL provided by Discord (discord.com or canary.discord.com)")
	}

	if _, ok := allowedWebhookHosts[hostname]; !ok {
		return fmt.Errorf("invalid Discord webhook URL: host must be discord.com or canary.discord.com; use the hostname URL provided by Discord")
	}

	return nil
}

// isValidRedirectURL is a generic http(s)-with-hostname sanity check
// applied to the webhook URL before dispatch (its only call site in the
// ported original was Discord dispatch).
func isValidRedirectURL(rawURL string) bool {
	u, err := neturl.Parse(rawURL)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Hostname() != ""
}

// validate checks the settings, offline. The factory and Send both call it.
func (c Config) validate() error {
	err := ValidateWebhookURL(c.WebhookURL)
	if err == nil && !isValidRedirectURL(c.WebhookURL) {
		err = errors.New("invalid webhook url")
	}
	if err != nil {
		return regconfig.Invalid("discord", "webhook_url", err)
	}
	return nil
}

// Send renders msg using the configured template, normalizes the payload
// to Discord's expected shape (content/embeds), and dispatches it via the
// shared transport.Wrapper.
//
// Discord shows no title of its own. When the payload has neither "content"
// nor "embeds", the content sent is its "title" and "message" on separate
// lines. If that is over 2000 characters and "message" alone is not, it is cut
// to 2000. "message" is sent without the title if it is over 2000 itself, or if
// the cut would keep nothing of it but whitespace.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	if err := c.cfg.validate(); err != nil {
		return err
	}

	tmplStr := render.SelectTemplate(c.cfg.Template, c.cfg.CustomTemplate, render.MinimalTemplate, render.DetailedTemplate)
	rendered, err := render.Render(tmplStr, render.TemplateData(msg))
	if err != nil {
		return err
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(rendered), &payload); err != nil {
		return fmt.Errorf("invalid JSON payload: %w", err)
	}

	// Discord requires either 'content' or 'embeds'; fall back to the
	// generic 'message' field, with its 'title', if neither is present.
	if _, hasContent := payload["content"]; !hasContent {
		if _, hasEmbeds := payload["embeds"]; !hasEmbeds {
			messageValue, hasMessage := payload["message"]
			if !hasMessage {
				return fmt.Errorf("discord payload requires 'content' or 'embeds' field")
			}
			payload["content"] = render.MessageWithTitle(messageValue, payload["title"], maxContentUnits)
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to normalize discord payload: %w", err)
	}

	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL: c.cfg.WebhookURL,
		Headers: map[string]string{
			"Content-Type": "application/json",
			"User-Agent":   render.DefaultUserAgent,
		},
		Body:    body,
		Secrets: append(secretparts.DiscordWebhook(c.cfg.WebhookURL), strings.TrimSpace(c.cfg.WebhookURL)),
	}); err != nil {
		return fmt.Errorf("failed to send webhook: %w", err)
	}

	return nil
}
