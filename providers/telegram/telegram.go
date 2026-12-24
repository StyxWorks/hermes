// Package telegram implements notify.Sender for Telegram bots.
package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/transport"
)

// defaultBaseURL is the Telegram Bot API's production base.
const defaultBaseURL = "https://api.telegram.org"

// maxTextUnits is the longest text Telegram takes. Its documentation says
// "characters"; UTF-16 code units are the strictest way to count them.
const maxTextUnits = 4096

// Config configures a Telegram Sender.
type Config struct {
	// BotToken is the Telegram bot token, embedded directly in the
	// dispatch URL path per the Telegram Bot API's own convention (not
	// sent as a header). Surrounding space is removed; the rest may hold
	// only letters, digits, "_", "-" and ":". Required.
	BotToken string

	// ChatID is the destination chat ID, sent as the payload's "chat_id"
	// field. Required.
	ChatID string

	// BaseURL overrides the Telegram Bot API base (default
	// https://api.telegram.org): an http or https URL without userinfo, a
	// query or a fragment. Intended for tests; production callers should
	// leave this empty.
	BaseURL string

	// Template selects the JSON payload shape: "minimal", "detailed" or
	// "custom". "custom", unset or any other value uses CustomTemplate if it
	// is not empty, and otherwise the minimal payload.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed".
	CustomTemplate string
}

// Client dispatches notify.Message values to a configured Telegram bot/chat.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a Telegram Client. w performs the actual dispatch — see
// transport.NewWrapper.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

// botTokenPattern admits nothing that could change the URL path.
var botTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_:-]+$`)

// dispatchURL builds the Telegram sendMessage endpoint URL for the
// configured bot token and (optionally overridden) API base.
func (c *Client) dispatchURL() string {
	base := strings.TrimSpace(c.cfg.BaseURL)
	if base == "" {
		base = defaultBaseURL
	}
	return base + "/bot" + strings.TrimSpace(c.cfg.BotToken) + "/sendMessage"
}

// validate checks the settings, offline. The factory and Send both call it.
func (c Config) validate() error {
	invalid := func(key string, err error) error {
		return regconfig.Invalid("telegram", key, err)
	}
	token := strings.TrimSpace(c.BotToken)
	if token == "" {
		return invalid("bot_token", errors.New("telegram bot token is not configured"))
	}
	if !botTokenPattern.MatchString(token) {
		return invalid("bot_token",
			errors.New("telegram bot token may contain only letters, digits, '_', '-' and ':'"))
	}
	if strings.TrimSpace(c.ChatID) == "" {
		return invalid("chat_id", errors.New("telegram chat ID is not configured"))
	}
	if err := regconfig.CheckAPIBaseURL("telegram", c.BaseURL); err != nil {
		return invalid("base_url", err)
	}
	return nil
}

// Send renders msg using the configured template, normalizes the payload
// to Telegram's expected shape (text, chat_id), and dispatches it via the
// shared transport.Wrapper.
//
// Telegram shows no title of its own. When the payload has no "text", the text
// sent is its "title" and "message" on separate lines. If that is over 4096
// characters and "message" alone is not, it is cut to 4096. "message" is sent
// without the title if it is over 4096 itself, or if the cut would keep nothing
// of it but whitespace. A payload with "parse_mode" or "entities" gets
// "message" alone, as a title or a cut could break its markup or shift its
// offsets.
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

	// Telegram requires a 'text' field; fall back to the generic 'message'
	// field, with its 'title', if it is not present.
	if _, hasText := payload["text"]; !hasText {
		messageValue, hasMessage := payload["message"]
		if !hasMessage {
			return fmt.Errorf("telegram payload requires 'text' field")
		}
		_, hasParseMode := payload["parse_mode"]
		_, hasEntities := payload["entities"]
		if !hasParseMode && !hasEntities {
			messageValue = render.MessageWithTitle(messageValue, payload["title"], maxTextUnits)
		}
		payload["text"] = messageValue
	}

	payload["chat_id"] = c.cfg.ChatID

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal telegram payload with chat_id: %w", err)
	}

	token := strings.TrimSpace(c.cfg.BotToken)
	// The part after the bot's ID is secret on its own.
	_, key, _ := strings.Cut(token, ":")

	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL: c.dispatchURL(),
		Headers: map[string]string{
			"Content-Type": "application/json",
			"User-Agent":   render.DefaultUserAgent,
		},
		Body:    body,
		Secrets: []string{token, key},
	}); err != nil {
		return fmt.Errorf("failed to send webhook: %w", err)
	}

	return nil
}
