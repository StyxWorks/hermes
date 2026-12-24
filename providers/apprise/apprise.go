// Package apprise implements notify.Sender for forwarding notifications to
// a self-hosted Apprise API server (https://github.com/caronc/apprise-api).
// It does not implement any of Apprise's own notification-service URL
// schemes — that logic runs entirely on the Apprise server this package
// talks to.
package apprise

import (
	"context"
	"encoding/base64"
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
	"github.com/styxworks/hermes/providers/internal/secretparts"
	"github.com/styxworks/hermes/transport"
)

// minimalTemplate and detailedTemplate are Apprise-specific built-ins.
// Apprise's primary message field is named "body", not "message" — the
// shared render.MinimalTemplate/DetailedTemplate would send the wrong field
// name entirely, so this package defines its own. detailedTemplate is
// deliberately byte-identical to minimalTemplate (Decision D4): Apprise's
// JSON schema has no generic "extra data" field equivalent to
// notify.Message.Data, so there is nothing for "detailed" to add.
const (
	minimalTemplate  = `{"body": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
	detailedTemplate = `{"body": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
)

// configKeyPattern matches the Apprise server's own constraint on
// configuration keys: 1-128 characters, alphanumeric plus "_"/"-".
var configKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

var (
	validNotifyTypes = map[string]bool{"info": true, "success": true, "warning": true, "failure": true}
	validFormats     = map[string]bool{"text": true, "markdown": true, "html": true}
)

// allowedPayloadKeys are the only top-level keys a rendered template may
// produce; allowedPayloadKeyList is their order in the error message.
var allowedPayloadKeys = map[string]bool{
	"body": true, "title": true, "type": true, "format": true, "tag": true, "template": true,
}

const allowedPayloadKeyList = "body, title, type, format, tag, template"

// Config configures an apprise Sender, which forwards notifications to a
// user-operated Apprise API server (https://github.com/caronc/apprise-api)
// over its JSON /notify (or /notify/{key}) endpoint. It does not implement
// any Apprise notification-service URL scheme itself — all of that runs on
// the Apprise server BaseURL points at.
type Config struct {
	// BaseURL is the root of the Apprise API server, e.g.
	// "http://apprise.internal:8000". Required: Apprise API has no
	// documented public/hosted instance, so unlike providers/ntfy or
	// providers/pinglet there is no default host. It must be an http or https
	// URL with a host name; userinfo, query and fragment are rejected. The resulting URL is still validated by the
	// Wrapper's URLValidator — a private-network/plain-HTTP BaseURL (the
	// common case for a self-hosted Apprise server) requires the same
	// WithAllowHTTP(true)/WithURLValidator override documented for
	// providers/ntfy and providers/gotify.
	//
	// Caution: the Apprise server blocks on /notify until every
	// destination in the request's fan-out has been attempted, so this
	// package sets transport.Request.RetryOnlyIfUnsent: the Wrapper does
	// not re-send after an ambiguous failure (a timeout, a 5xx and so on).
	// It retries only if the connection could not be dialled or the
	// response was HTTP 429, and never after a followed redirect.
	//
	// The host's transport.ClientFactory timeout (the default is a plain
	// 10s *http.Client) must still be long enough for the whole fan-out: a
	// ConfigKey with many saved destinations, or a large URLs list, can
	// legitimately take longer. Otherwise Send returns an error although
	// delivery may succeed, and a caller that re-sends it will duplicate
	// notifications.
	BaseURL string

	// ConfigKey selects stateful mode: when non-empty, Send POSTs to
	// "{BaseURL}/notify/{ConfigKey}" (the Apprise server's own saved
	// configuration, addressed by this key) and never sends URLs. 1-128
	// characters, alphanumeric plus "_"/"-" (the Apprise server's own
	// constraint on configuration keys).
	//
	// Mutually exclusive with URLs: configuring both is a validation
	// error, not a silent precedence rule.
	ConfigKey string

	// URLs are the destination Apprise URLs (e.g. "discord://...",
	// "mailto://user:pass@example.com") sent in the stateless "urls" JSON
	// field. Required when ConfigKey is empty (stateless mode); must be
	// empty when ConfigKey is set.
	//
	// These are opaque strings from this package's point of view: Hermes
	// never parses, resolves, or dials them. The receiving Apprise server
	// interprets and dispatches each one itself — SSRF protection for
	// whatever a given Apprise URL points at is entirely that server's
	// responsibility, outside transport.Wrapper's destination-validation
	// boundary (which only ever sees BaseURL). See §3.6 for the full
	// reasoning.
	URLs []string

	// Tag is an Apprise tag expression used to select a subset of
	// destinations by tag. A space (or "+", "&") means AND and a comma (or
	// "|") means OR: "devops urgent" matches destinations with both tags,
	// "devops, qa" matches either. There is no NOT operator and no
	// "and"/"or" keyword. "all" is a special tag.
	//
	// A non-empty Tag always overrides a "tag" key rendered by a custom
	// template. When Tag is empty, a rendered "tag" is passed through, so
	// the template author chooses the audience.
	//
	// Sent in BOTH stateless and stateful mode whenever non-empty: the
	// Apprise server documents "tag" identically for its stateless and
	// stateful request schemas, and applies tag filtering against
	// whatever URLs it has loaded for the request, regardless of whether
	// they came from a saved configuration or this request's own URLs
	// field. Not locally parsed or validated; passed through verbatim.
	// The Apprise server's own rejection of tag="all" for locked/public-
	// access configurations is that server's concern, not enforced here.
	Tag string

	// NotifyType is the default Apprise "type": "info" (default),
	// "success", "warning", or "failure" (case-insensitive). Empty omits
	// the field (server default "info"). A "type" key produced by the
	// template wins. Deliberately NOT derived from notify.Message.EventType
	// — EventType is host-opaque per message.go's doc comment and is never
	// used for routing/classification decisions by any provider package.
	NotifyType string

	// Format is the default Apprise content format: "text", "markdown",
	// "html", or "" (case-insensitive; empty omits the field, letting
	// content pass through untouched or the server's own
	// APPRISE_DEFAULT_FORMAT apply). A "format" key produced by the
	// template wins.
	Format string

	// BasicAuthUser and BasicAuthPassword supply optional HTTP Basic Auth
	// credentials for an Apprise server with APPRISE_AUTH_REQUIRED=yes.
	// Sent as "Authorization: Basic base64(user:password)" whenever either
	// is non-empty. Secret: never logged, never included in returned
	// errors.
	BasicAuthUser     string
	BasicAuthPassword string

	// Template selects the JSON payload shape: "minimal", "detailed" or
	// "custom". "custom", unset or any other value uses CustomTemplate if it
	// is not empty, and otherwise the minimal payload. NOTE: this is
	// Hermes's own Go text/template selection for building the outgoing
	// JSON request — it has nothing to do with Apprise's own "template"
	// JSON field (server-side ${NAME} substitution into a saved
	// configuration), which this package never sets itself, though a
	// custom template may render it. "minimal" and "detailed" currently
	// render identically for this provider:
	// Apprise's JSON schema has no generic "extra data" field equivalent
	// to notify.Message.Data, so there is nothing for "detailed" to add.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed". It must render a JSON object containing
	// "body". The only allowed top-level keys are "body", "title", "type",
	// "format", "tag" and "template" (Apprise's own field, see Template's
	// doc comment); any other key makes Send fail without a request. In
	// particular, "urls" and attachments cannot be set from a template.
	//
	// A non-empty Tag overrides a rendered "tag". When Tag is empty, the
	// template author chooses the audience.
	CustomTemplate string
}

// Client dispatches notify.Message values to a configured Apprise API
// server.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs an apprise Client. w performs the actual dispatch — see
// transport.NewWrapper.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

// validate checks the settings, offline. The factory and Send both call it.
func (c Config) validate() error {
	invalid := func(key string, err error) error {
		return regconfig.Invalid("apprise", key, err)
	}
	if _, err := resolveBaseURL(c.BaseURL); err != nil {
		return invalid("base_url", err)
	}

	// An error about both config_key and urls names config_key.
	key := strings.TrimSpace(c.ConfigKey)
	switch {
	case key != "" && !configKeyPattern.MatchString(key):
		return invalid("config_key",
			errors.New("apprise config key must be 1-128 characters of letters, digits, '_' or '-'"))
	case key != "" && len(c.URLs) > 0:
		return invalid("config_key", errors.New("apprise: URLs must not be set when ConfigKey is set (stateful mode)"))
	case key == "" && len(c.URLs) == 0:
		return invalid("config_key",
			errors.New("apprise: URLs must be non-empty when ConfigKey is not set (stateless mode)"))
	}
	if slices.ContainsFunc(c.URLs, func(u string) bool { return strings.TrimSpace(u) == "" }) {
		return invalid("urls", errors.New("apprise: URLs must not contain an empty value"))
	}

	if _, err := normalizeEnum("type", c.NotifyType, validNotifyTypes); err != nil {
		return invalid("notify_type", err)
	}
	if _, err := normalizeEnum("format", c.Format, validFormats); err != nil {
		return invalid("format", err)
	}
	return nil
}

// Send renders msg using the configured template and POSTs it to the
// Apprise server's /notify or /notify/{key} endpoint via the shared
// transport.Wrapper. The response body is discarded.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	if err := c.cfg.validate(); err != nil {
		return err
	}
	// validate has checked what these can reject.
	base, _ := resolveBaseURL(c.cfg.BaseURL)
	notifyType, _ := normalizeEnum("type", c.cfg.NotifyType, validNotifyTypes)
	format, _ := normalizeEnum("format", c.cfg.Format, validFormats)

	key := strings.TrimSpace(c.cfg.ConfigKey)
	stateful := key != ""

	var urls []string
	if !stateful {
		urls = make([]string, len(c.cfg.URLs))
		for i, u := range c.cfg.URLs {
			urls[i] = strings.TrimSpace(u)
		}
	}

	target := base + "/notify"
	if stateful {
		target = base + "/notify/" + url.PathEscape(key)
	}

	tmplStr := render.SelectTemplate(c.cfg.Template, c.cfg.CustomTemplate, minimalTemplate, detailedTemplate)
	rendered, err := render.Render(tmplStr, render.TemplateData(msg))
	if err != nil {
		return err
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(rendered), &payload); err != nil {
		return fmt.Errorf("invalid JSON payload: %w", err)
	}

	if !hasNonEmptyStringField(payload, "body") {
		return fmt.Errorf("apprise payload must include a 'body' field")
	}
	if err := checkPayloadEnum(payload, "type", validNotifyTypes); err != nil {
		return err
	}
	if err := checkPayloadEnum(payload, "format", validFormats); err != nil {
		return err
	}

	if err := checkPayloadKeys(payload); err != nil {
		return err
	}

	if _, ok := payload["type"]; !ok && notifyType != "" {
		payload["type"] = notifyType
	}
	if _, ok := payload["format"]; !ok && format != "" {
		payload["format"] = format
	}
	if tag := strings.TrimSpace(c.cfg.Tag); tag != "" {
		payload["tag"] = tag
	}
	if !stateful {
		payload["urls"] = urls
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal apprise payload: %w", err)
	}

	headers := map[string]string{
		"Content-Type": "application/json",
		"User-Agent":   render.DefaultUserAgent,
	}
	if c.cfg.BasicAuthUser != "" || c.cfg.BasicAuthPassword != "" {
		creds := base64.StdEncoding.EncodeToString([]byte(c.cfg.BasicAuthUser + ":" + c.cfg.BasicAuthPassword))
		headers["Authorization"] = "Basic " + creds
	}

	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL:     target,
		Headers: headers,
		Body:    body,
		Secrets: secretValues(key, urls, c.cfg.BasicAuthPassword),
		// The server fans out before responding, so a repeat can
		// duplicate notifications.
		RetryOnlyIfUnsent: true,
	}); err != nil {
		return fmt.Errorf("failed to send apprise notification: %w", err)
	}
	return nil
}

// secretValues returns the values of transport.Request.Secrets: the
// configuration key, each of the trimmed URLs with its parts, and the password.
func secretValues(key string, urls []string, password string) []string {
	secrets := []string{key, strings.TrimSpace(password)}
	for _, u := range urls {
		secrets = append(secrets, u)
		secrets = append(secrets, secretparts.Apprise(u)...)
	}
	return secrets
}

// resolveBaseURL validates and normalizes Config.BaseURL. Unlike
// providers/ntfy or providers/pinglet, there is no default host (Decision
// D10): Apprise API has no documented public/hosted instance.
func resolveBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("apprise base URL is not configured")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("apprise base URL is invalid")
	}
	if !regconfig.IsHTTP(u) {
		return "", fmt.Errorf("apprise base URL must use http or https")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", fmt.Errorf("apprise base URL must not contain userinfo, a query or a fragment")
	}
	return strings.TrimRight(raw, "/"), nil
}

func normalizeEnum(field, value string, allowed map[string]bool) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return "", nil
	}
	if !allowed[v] {
		return "", fmt.Errorf("apprise %s is not supported", field)
	}
	return v, nil
}

func hasNonEmptyStringField(payload map[string]any, key string) bool {
	s, ok := payload[key].(string)
	return ok && s != ""
}

// checkPayloadKeys rejects any top-level key outside allowedPayloadKeys, so a
// template cannot set "urls", attachments or other server-side fields. The
// error names the first such key in sorted order, never its value.
func checkPayloadKeys(payload map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(payload)) {
		if !allowedPayloadKeys[key] {
			return fmt.Errorf("apprise payload key %q is not allowed (allowed: %s)", key, allowedPayloadKeyList)
		}
	}
	return nil
}

// checkPayloadEnum validates a template-produced type/format value.
func checkPayloadEnum(payload map[string]any, key string, allowed map[string]bool) error {
	raw, ok := payload[key]
	if !ok {
		return nil
	}
	s, isString := raw.(string)
	if !isString || !allowed[s] {
		return fmt.Errorf("apprise payload %q is not a supported value", key)
	}
	return nil
}
