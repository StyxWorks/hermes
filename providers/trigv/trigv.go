// Package trigv implements notify.Sender for Trigv (https://trigv.com).
package trigv

import (
	"context"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/transport"
)

const (
	defaultBaseURL = "https://api.trigv.com"
	eventsPath     = "/v1/events"

	// maxChannelLen and maxTitleLen are Trigv's limits, in code points.
	maxChannelLen = 120
	maxTitleLen   = 255
)

// minimalTemplate and detailedTemplate are Trigv-specific built-ins. Trigv has
// no free-form data field, so msg.Data and msg.Timestamp are not sent.
const (
	minimalTemplate  = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
	detailedTemplate = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}{{if .EventType}}, "event_type": {{toJSON .EventType}}{{end}}}`
)

var (
	validLevels    = map[string]bool{"info": true, "success": true, "warning": true, "error": true}
	validUrgencies = map[string]bool{"standard": true, "time_sensitive": true}
)

// Config configures a Trigv Sender. Do not print a Config: it holds the API
// key.
type Config struct {
	// APIKey is a Trigv API key with the "events:write" scope. It is sent
	// only as a bearer token and is never in a returned error. Required.
	// Secret.
	APIKey string

	// Channel is the slug of the channel to publish to. It is case-sensitive,
	// at most 120 characters, and always sent, whatever the template says.
	// Required.
	Channel string

	// BaseURL overrides the Trigv API base (default https://api.trigv.com):
	// an http or https URL with a host name, without userinfo, query or
	// fragment. "/v1/events" is appended and the API key is sent to it. The
	// Wrapper's URLValidator still applies. Optional.
	BaseURL string

	// Level is the default level: "info", "success", "warning" or "error"
	// (case-insensitive). Empty omits the field. A "level" the template
	// sets wins.
	Level string

	// DeliveryUrgency is the default delivery urgency: "standard" or
	// "time_sensitive" (case-insensitive). Empty omits the field. A
	// "delivery_urgency" the template sets wins.
	DeliveryUrgency string

	// Template selects the JSON payload shape: "minimal", "detailed" (adds
	// "event_type" from the message's EventType) or "custom". "custom",
	// unset or any other value uses CustomTemplate if it is not empty, and
	// otherwise the minimal payload.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed". It must render a JSON object.
	// "message" is sent as Trigv's "description"; do not set both. "body"
	// without either is an error. "channel" and "idempotency_key" are
	// overwritten.
	CustomTemplate string
}

// Client dispatches notify.Message values to one Trigv channel.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a Trigv Client. w performs the actual dispatch — see
// transport.NewWrapper.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

// validate checks the settings, offline. The errors never hold a value.
func (c Config) validate() error {
	invalid := func(key string, err error) error {
		return regconfig.Invalid("trigv", key, err)
	}
	channel := strings.TrimSpace(c.Channel)
	if channel == "" {
		return invalid("channel", errors.New("trigv channel is not configured"))
	}
	if strings.TrimSpace(c.APIKey) == "" {
		return invalid("api_key", errors.New("trigv API key is not configured"))
	}
	if utf8.RuneCountInString(channel) > maxChannelLen {
		return invalid("channel", errors.New("trigv channel must be at most 120 characters"))
	}
	if level := normalize(c.Level); level != "" && !validLevels[level] {
		return invalid("level", errors.New("trigv level is not supported"))
	}
	if urgency := normalize(c.DeliveryUrgency); urgency != "" && !validUrgencies[urgency] {
		return invalid("delivery_urgency", errors.New("trigv delivery_urgency is not supported"))
	}
	if err := regconfig.CheckAPIBaseURL("trigv", c.BaseURL); err != nil {
		return invalid("base_url", err)
	}
	return nil
}

// Send renders msg using the configured template and publishes it to the
// channel.
//
// Trigv requires a title. A title that is not blank is sent as is. Otherwise
// one is derived from the first line of the rendered description, cut to 255
// characters. A custom template that sets no "title" therefore does not use
// msg.Title.
//
// Each call uses a new random idempotency key, repeated on every retry of that
// call, which a template cannot set. The response body is discarded.
//
// An error does not prove that nothing was delivered. For example, the request
// can time out, or ctx can end, before Trigv's response arrives, and a retry
// after an ambiguous failure can get a 409. Calling Send again can then push
// twice.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	if err := c.cfg.validate(); err != nil {
		return err
	}
	key := strings.TrimSpace(c.cfg.APIKey)

	payload, err := c.payload(msg)
	if err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal trigv payload: %w", err)
	}

	base := strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/")
	if base == "" {
		base = defaultBaseURL
	}

	// The idempotency key in the body makes a repeat safe, so
	// RetryOnlyIfUnsent is left false.
	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL: base + eventsPath,
		Headers: map[string]string{
			"Content-Type":  "application/json",
			"Accept":        "application/json",
			"User-Agent":    render.DefaultUserAgent,
			"Authorization": "Bearer " + key,
		},
		Body:    body,
		Secrets: []string{key},
	}); err != nil {
		return fmt.Errorf("failed to send trigv notification: %w", err)
	}
	return nil
}

// payload renders the template and turns its output into the request body.
func (c *Client) payload(msg notify.Message) (map[string]any, error) {
	tmplStr := render.SelectTemplate(c.cfg.Template, c.cfg.CustomTemplate, minimalTemplate, detailedTemplate)
	rendered, err := render.Render(tmplStr, render.TemplateData(msg))
	if err != nil {
		return nil, fmt.Errorf("render trigv payload: %w", err)
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(rendered), &payload); err != nil {
		return nil, fmt.Errorf("invalid JSON payload: %w", err)
	}
	if payload == nil {
		return nil, errors.New("trigv payload must be a JSON object")
	}

	// null and "" count as not set.
	for _, field := range []string{"title", "message", "description", "body", "level", "delivery_urgency"} {
		if v, ok := payload[field]; ok && (v == nil || v == "") {
			delete(payload, field)
		}
	}
	if err := normalizeText(payload); err != nil {
		return nil, err
	}
	if err := checkEnum(payload, "level", validLevels); err != nil {
		return nil, err
	}
	if err := checkEnum(payload, "delivery_urgency", validUrgencies); err != nil {
		return nil, err
	}
	if err := setTitle(payload); err != nil {
		return nil, err
	}

	setDefault(payload, "level", normalize(c.cfg.Level))
	setDefault(payload, "delivery_urgency", normalize(c.cfg.DeliveryUrgency))
	// Both are the provider's: whatever the template set is overwritten.
	payload["idempotency_key"] = crand.Text()
	payload["channel"] = strings.TrimSpace(c.cfg.Channel)
	return payload, nil
}

// normalizeText checks the text fields and renames "message" to Trigv's
// "description".
func normalizeText(payload map[string]any) error {
	for _, field := range []string{"title", "message", "description"} {
		if v, ok := payload[field]; ok {
			if _, isString := v.(string); !isString {
				return fmt.Errorf("trigv payload %q must be a string", field)
			}
		}
	}
	message, hasMessage := payload["message"]
	_, hasDescription := payload["description"]
	_, hasBody := payload["body"]
	switch {
	case hasMessage && hasDescription:
		return errors.New(`trigv payload must not set both "message" and "description"`)
	case hasBody && !hasMessage && !hasDescription:
		return errors.New(`trigv payload uses "body", which Trigv ignores; use "message" or "description"`)
	case hasMessage:
		payload["description"] = message
		delete(payload, "message")
	}
	return nil
}

// checkEnum validates a template-produced level or delivery_urgency value.
func checkEnum(payload map[string]any, field string, allowed map[string]bool) error {
	raw, ok := payload[field]
	if !ok {
		return nil
	}
	if s, isString := raw.(string); !isString || !allowed[s] {
		return fmt.Errorf("trigv payload %q is not a supported value", field)
	}
	return nil
}

// setTitle keeps a title that is not blank, and otherwise derives one from the
// description.
func setTitle(payload map[string]any) error {
	if title, _ := payload["title"].(string); strings.TrimSpace(title) != "" {
		return nil
	}
	description, _ := payload["description"].(string)
	title := deriveTitle(description)
	if title == "" {
		return errors.New("trigv payload must include a 'title' or a 'message'")
	}
	payload["title"] = title
	return nil
}

// deriveTitle returns the first line of description that is not blank, cut to
// maxTitleLen code points.
func deriveTitle(description string) string {
	line := strings.TrimSpace(description)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(line)

	count := 0
	for i := range line {
		if count == maxTitleLen {
			line = line[:i]
			break
		}
		count++
	}
	return strings.TrimSpace(line)
}

func setDefault(payload map[string]any, field, value string) {
	if _, ok := payload[field]; !ok && value != "" {
		payload[field] = value
	}
}

func normalize(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
