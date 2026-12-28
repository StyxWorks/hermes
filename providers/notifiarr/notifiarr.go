// Package notifiarr implements notify.Sender for Notifiarr's passthrough
// integration (https://notifiarr.com), which posts a notification to a Discord
// channel. Notifiarr is a hosted service: the self-hosted Notifiarr client does
// not relay notifications.
package notifiarr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/transport"
)

const (
	defaultBaseURL  = "https://notifiarr.com"
	defaultName     = "Hermes"
	passthroughPath = "/api/v1/notification/passthrough/"
)

// minimalTemplate and detailedTemplate are Notifiarr-specific built-ins. They
// are deliberately identical: showing Message.Data would publish host data to
// a Discord channel by default, so only a custom template does it.
const (
	minimalTemplate  = `{"discord": {"text": {"description": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}}}`
	detailedTemplate = `{"discord": {"text": {"description": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}}}`
)

var (
	// apiKeyPattern admits nothing that could change the URL path.
	apiKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
	// channelIDPattern rejects a leading zero, which is not a JSON number.
	channelIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	colorPattern     = regexp.MustCompile(`^[0-9A-Fa-f]{6}$`)
)

// Config configures a Notifiarr Sender.
type Config struct {
	// APIKey is the Notifiarr API key, 16-128 characters of letters, digits,
	// "_" or "-". Required. Secret: it is part of the request URL, so the
	// Wrapper's URLValidator, the HTTP client and any proxy see it. The
	// Wrapper keeps request secrets out of the errors it returns, within the
	// limits described on transport.Wrapper.Send. Do not print a Config.
	APIKey string

	// ChannelID is the Discord channel to post to, as a decimal string
	// (Discord IDs do not fit in a float64). Required. It always replaces
	// "discord.ids" from a template.
	ChannelID string

	// Name is the application name Notifiarr records for the notification
	// (default "Hermes"). A non-empty "notification.name" rendered by a
	// template wins; a rendered name that is not a string or null is an
	// error.
	Name string

	// Color is the default embed color, six hex digits without "#". Empty
	// omits it. A non-empty "discord.color" rendered by a template wins.
	Color string

	// BaseURL overrides https://notifiarr.com, for a proxy or a test server:
	// an http or https URL with a host name. The API key is sent to it.
	// Userinfo, query and fragment are rejected.
	// The resulting URL is still validated by the Wrapper's URLValidator.
	BaseURL string

	// Template selects the JSON payload shape: "minimal", "detailed" or
	// "custom". "custom", unset or any other value uses CustomTemplate if it
	// is not empty, and otherwise the minimal payload. "detailed"
	// currently renders the same as "minimal", so Message.Data is not shown.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed". It must render a JSON object whose only top-level
	// keys are "notification" and "discord", with a non-empty
	// "discord.text.description" or "discord.text.fields". For ping IDs from
	// Message.Data, store int64 or uint64 values (parse strings first) and
	// render them with toJSON.
	CustomTemplate string
}

// Client dispatches notify.Message values to a Discord channel through
// Notifiarr.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a Notifiarr Client. w performs the actual dispatch.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

// Send renders msg and posts it to Notifiarr. It retries only a failed
// connection or HTTP 429, because a repeat can post a duplicate message. An
// error from a timeout or a 5xx does not mean the message was not posted.
//
// A 2xx response whose body is too large or cannot be read to its end, even
// because ctx ended, counts as sent, so that a caller does not post a duplicate
// by sending again. If that body reported a rejection, Send does not notice it
// and returns nil.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	if err := c.cfg.validate(); err != nil {
		return err
	}
	cfg, _ := resolveConfig(c.cfg) // validate has checked it

	tmplStr := render.SelectTemplate(cfg.Template, cfg.CustomTemplate, minimalTemplate, detailedTemplate)
	rendered, err := render.Render(tmplStr, render.TemplateData(msg))
	if err != nil {
		return err
	}
	body, err := buildPayload(rendered, cfg)
	if err != nil {
		return err
	}

	result, err := c.wrapper.Send(ctx, transport.Request{
		URL: cfg.BaseURL + passthroughPath + cfg.APIKey,
		Headers: map[string]string{
			"Content-Type": "application/json",
			"User-Agent":   render.DefaultUserAgent,
		},
		Body:    body,
		Secrets: []string{cfg.APIKey},
		// A repeat would post a duplicate Discord message.
		RetryOnlyIfUnsent: true,
	})
	if err != nil {
		return fmt.Errorf("failed to send notifiarr notification: %w", err)
	}
	// An incomplete body counts as sent: an error would invite a duplicate post.
	if !result.ResponseBodyIncomplete && isRejection(result.ResponseBody) {
		return errors.New(`notifiarr rejected the notification (result was not "success")`)
	}
	return nil
}

// validate checks the settings, offline. The factory and Send both call it.
func (c Config) validate() error {
	_, err := resolveConfig(c)
	return err
}

// resolveConfig returns cfg trimmed, validated and with BaseURL and Name
// defaulted. Its errors are *notify.SettingError and quote no configured value.
func resolveConfig(cfg Config) (Config, error) {
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.ChannelID = strings.TrimSpace(cfg.ChannelID)
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.Color = strings.TrimSpace(cfg.Color)

	invalid := func(key, message string) (Config, error) {
		return Config{}, regconfig.Invalid("notifiarr", key, errors.New(message))
	}
	switch {
	case cfg.APIKey == "":
		return invalid("api_key", "notifiarr API key is not configured")
	case cfg.ChannelID == "":
		return invalid("channel_id", "notifiarr channel ID is not configured")
	case !apiKeyPattern.MatchString(cfg.APIKey):
		return invalid("api_key", "notifiarr API key must be 16-128 characters of letters, digits, '_' or '-'")
	case !channelIDPattern.MatchString(cfg.ChannelID):
		return invalid("channel_id", "notifiarr channel ID must be a numeric Discord channel ID")
	case cfg.Color != "" && !colorPattern.MatchString(cfg.Color):
		return invalid("color", "notifiarr color must be six hex digits without '#'")
	}

	base, err := resolveBaseURL(cfg.BaseURL)
	if err != nil {
		return Config{}, regconfig.Invalid("notifiarr", "base_url", err)
	}
	cfg.BaseURL = base
	if cfg.Name == "" {
		cfg.Name = defaultName
	}
	return cfg, nil
}

// resolveBaseURL validates and normalizes Config.BaseURL. A query or fragment,
// even an empty one, would move the API key out of the path.
func resolveBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultBaseURL, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", errors.New("notifiarr base URL is invalid")
	}
	if !regconfig.IsHTTP(u) {
		return "", errors.New("notifiarr base URL must use http or https")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", errors.New("notifiarr base URL must not contain userinfo, a query or a fragment")
	}
	return strings.TrimRight(raw, "/"), nil
}

// buildPayload checks the rendered template and applies cfg's name, color and
// channel ID. Each object it reads or edits is decoded into raw messages, so
// that Discord IDs never pass through a float64.
func buildPayload(rendered string, cfg Config) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rendered), &top); err != nil {
		return nil, fmt.Errorf("invalid JSON payload: %w", err)
	}
	for _, key := range slices.Sorted(maps.Keys(top)) {
		if key != "notification" && key != "discord" {
			return nil, fmt.Errorf("notifiarr payload key %q is not allowed (allowed: notification, discord)", key)
		}
	}

	notification, err := decodeObject(top["notification"], "notification")
	if err != nil {
		return nil, err
	}
	discord, err := decodeObject(top["discord"], "discord")
	if err != nil {
		return nil, err
	}
	text, err := decodeObject(discord["text"], "discord.text")
	if err != nil {
		return nil, err
	}

	var name string
	if raw, ok := notification["name"]; ok {
		if err := json.Unmarshal(raw, &name); err != nil {
			return nil, errors.New("notifiarr payload 'notification.name' must be a string")
		}
	}
	if !hasText(text) {
		return nil, errors.New("notifiarr payload must include 'discord.text.description' or 'discord.text.fields'")
	}

	if name == "" {
		// Marshalling a string cannot fail.
		notification["name"], _ = json.Marshal(cfg.Name)
	}
	if cfg.Color != "" && isBlank(discord["color"]) {
		// The pattern leaves nothing to escape.
		discord["color"] = json.RawMessage(`"` + cfg.Color + `"`)
	}
	// Remove every case variant, so a template cannot name a second channel.
	maps.DeleteFunc(discord, func(key string, _ json.RawMessage) bool {
		return strings.EqualFold(key, "ids")
	})
	discord["ids"] = json.RawMessage(`{"channel":` + cfg.ChannelID + `}`)

	body, err := json.Marshal(map[string]any{"notification": notification, "discord": discord})
	if err != nil {
		return nil, fmt.Errorf("marshal notifiarr payload: %w", err)
	}
	return body, nil
}

// decodeObject decodes the object at path. An absent or null value is an empty,
// writable object.
func decodeObject(raw json.RawMessage, path string) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if raw != nil {
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, fmt.Errorf("notifiarr payload %q must be an object", path)
		}
	}
	if obj == nil {
		obj = map[string]json.RawMessage{}
	}
	return obj, nil
}

// hasText reports whether text has a non-empty description or fields.
func hasText(text map[string]json.RawMessage) bool {
	var description string
	if json.Unmarshal(text["description"], &description) == nil && description != "" {
		return true
	}
	var fields []json.RawMessage
	return json.Unmarshal(text["fields"], &fields) == nil && len(fields) > 0
}

// isBlank reports whether raw is absent, null or the empty string.
func isBlank(raw json.RawMessage) bool {
	s := string(raw)
	return s == "" || s == "null" || s == `""`
}

// isRejection reports whether a 2xx response body says the notification was
// not accepted: a JSON object whose "result" is a non-empty string other than
// "success".
func isRejection(body []byte) bool {
	var response map[string]json.RawMessage
	if json.Unmarshal(body, &response) != nil {
		return false
	}
	var result string
	if json.Unmarshal(response["result"], &result) != nil {
		return false
	}
	return result != "" && !strings.EqualFold(result, "success")
}
