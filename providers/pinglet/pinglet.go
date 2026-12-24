// Package pinglet implements notify.Sender for Pinglet (https://pinglet.dev).
package pinglet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/transport"
)

const defaultBaseURL = "https://pinglet.dev"

// minimalTemplate and detailedTemplate are Pinglet-specific built-ins. They
// deliberately omit the time/event fields of the shared templates (Pinglet
// does not document accepting unknown fields) and omit "title" when empty so
// Pinglet's default (the topic name) applies.
const (
	minimalTemplate  = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
	detailedTemplate = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}{{if .Data}}, "data": {{toJSON .Data}}{{end}}}`
)

var topicPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,30}[a-z0-9])?$`)

var (
	validPriorities = map[string]bool{"silent": true, "normal": true, "urgent": true}
	validLevels     = map[string]bool{"info": true, "success": true, "warning": true, "error": true}
)

// Config configures a Pinglet Sender.
type Config struct {
	// Namespace is the Pinglet namespace that owns the topic and that
	// APIKey is scoped to (the "acme" in https://pinglet.dev/acme/alerts).
	// Only unreserved characters (letters, digits, ".", "_", "~", "-") are
	// accepted, and "." / ".." are rejected. Required.
	Namespace string

	// Topic is the topic name within Namespace: 1-32 characters of
	// a-z, 0-9, "-" or "_", starting and ending with a letter or digit.
	// The topic is created on first publish. Required.
	Topic string

	// APIKey is a Pinglet publish key ("pinglet_" + 64 hex characters),
	// sent as "Authorization: Bearer <APIKey>". Required. Secret: never
	// logged, never included in returned errors; do not print a Config.
	APIKey string

	// BaseURL overrides the Pinglet API base (default
	// https://pinglet.dev). Pinglet documents no self-hosted deployment,
	// so this is a test/compatible-host override: an http or https URL with a
	// host name. Userinfo, query and fragment are rejected. Optional. The resulting URL is still
	// validated by the Wrapper's URLValidator.
	BaseURL string

	// Priority is the default message priority: "silent", "normal" or
	// "urgent" (case-insensitive). Empty omits the field (server default
	// "normal"). A "priority" key produced by the template wins.
	Priority string

	// Level is the default display level: "info", "success", "warning" or
	// "error" (case-insensitive). Empty omits the field (server default
	// "info"). A "level" key produced by the template wins.
	Level string

	// Template selects the JSON payload shape: "minimal", "detailed" (adds
	// "data", a Pinglet Pro feature holding flat scalars) or "custom".
	// "custom", unset or any other value uses CustomTemplate if it is not
	// empty, and otherwise the minimal payload.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed". It must render a JSON object containing
	// "message" (or its alias "body").
	CustomTemplate string
}

// Client dispatches notify.Message values to a configured Pinglet topic.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a Pinglet Client. w performs the actual dispatch — see
// transport.NewWrapper.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

// validate checks the settings, offline. The factory and Send both call it.
func (c Config) validate() error {
	invalid := func(key string, err error) error {
		return regconfig.Invalid("pinglet", key, err)
	}
	ns := strings.TrimSpace(c.Namespace)
	if ns == "" {
		return invalid("namespace", errors.New("pinglet namespace is not configured"))
	}
	topic := strings.TrimSpace(c.Topic)
	if topic == "" {
		return invalid("topic", errors.New("pinglet topic is not configured"))
	}
	if strings.TrimSpace(c.APIKey) == "" {
		return invalid("api_key", errors.New("pinglet API key is not configured"))
	}
	if !topicPattern.MatchString(topic) {
		return invalid("topic", errors.New("pinglet topic must be 1-32 characters of a-z, 0-9, '-' or '_', "+
			"starting and ending with a letter or digit"))
	}
	if err := validateNamespace(ns); err != nil {
		return invalid("namespace", err)
	}
	if _, err := normalizeEnum("priority", c.Priority, validPriorities); err != nil {
		return invalid("priority", err)
	}
	if _, err := normalizeEnum("level", c.Level, validLevels); err != nil {
		return invalid("level", err)
	}
	if _, err := resolveBaseURL(c.BaseURL); err != nil {
		return invalid("base_url", err)
	}
	return nil
}

// Send renders msg using the configured template and publishes it to the
// Pinglet topic via the shared transport.Wrapper. The response body, which
// contains a share link, is discarded.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	if err := c.cfg.validate(); err != nil {
		return err
	}
	// validate has checked what these can reject.
	ns := strings.TrimSpace(c.cfg.Namespace)
	topic := strings.TrimSpace(c.cfg.Topic)
	key := strings.TrimSpace(c.cfg.APIKey)
	priority, _ := normalizeEnum("priority", c.cfg.Priority, validPriorities)
	level, _ := normalizeEnum("level", c.cfg.Level, validLevels)
	base, _ := resolveBaseURL(c.cfg.BaseURL)
	target := base + "/" + url.PathEscape(ns) + "/" + url.PathEscape(topic)

	tmplStr := render.SelectTemplate(c.cfg.Template, c.cfg.CustomTemplate, minimalTemplate, detailedTemplate)
	rendered, err := render.Render(tmplStr, render.TemplateData(msg))
	if err != nil {
		return err
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(rendered), &payload); err != nil {
		return fmt.Errorf("invalid JSON payload: %w", err)
	}

	if !hasStringField(payload, "message") && !hasStringField(payload, "body") {
		return fmt.Errorf("pinglet payload must include a 'message' field")
	}
	if err := checkPayloadEnum(payload, "priority", validPriorities); err != nil {
		return err
	}
	if err := checkPayloadEnum(payload, "level", validLevels); err != nil {
		return err
	}
	if _, ok := payload["priority"]; !ok && priority != "" {
		payload["priority"] = priority
	}
	if _, ok := payload["level"]; !ok && level != "" {
		payload["level"] = level
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal pinglet payload: %w", err)
	}

	headers := map[string]string{
		"Content-Type":  "application/json",
		"User-Agent":    render.DefaultUserAgent,
		"Authorization": "Bearer " + key,
	}

	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL:     target,
		Headers: headers,
		Body:    body,
		Secrets: []string{key},
	}); err != nil {
		return fmt.Errorf("failed to send pinglet notification: %w", err)
	}
	return nil
}

// validateNamespace accepts only RFC 3986 unreserved characters
// ([A-Za-z0-9._~-]) and rejects "." and "..", so a namespace is always one
// path segment that is sent as written. This is a conservative rule of this
// package; Pinglet's own rule may differ.
func validateNamespace(ns string) error {
	if ns == "" || ns == "." || ns == ".." {
		return fmt.Errorf("pinglet namespace is invalid")
	}
	for _, r := range ns {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '~', r == '-':
		default:
			return fmt.Errorf("pinglet namespace is invalid")
		}
	}
	return nil
}

func normalizeEnum(field, value string, allowed map[string]bool) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return "", nil
	}
	if !allowed[v] {
		return "", fmt.Errorf("pinglet %s is not supported", field)
	}
	return v, nil
}

func resolveBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultBaseURL, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("pinglet base URL is invalid")
	}
	if !regconfig.IsHTTP(u) {
		return "", fmt.Errorf("pinglet base URL must use http or https")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", fmt.Errorf("pinglet base URL must not contain userinfo, a query or a fragment")
	}
	return strings.TrimRight(raw, "/"), nil
}

func hasStringField(payload map[string]any, key string) bool {
	s, ok := payload[key].(string)
	return ok && s != ""
}

// checkPayloadEnum validates a template-produced priority/level value.
func checkPayloadEnum(payload map[string]any, key string, allowed map[string]bool) error {
	raw, ok := payload[key]
	if !ok {
		return nil
	}
	s, isString := raw.(string)
	if !isString || !allowed[s] {
		return fmt.Errorf("pinglet payload %q is not a supported value", key)
	}
	return nil
}
