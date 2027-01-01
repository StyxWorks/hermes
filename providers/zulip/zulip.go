// Package zulip implements notify.Sender for Zulip (https://zulip.com)
// channel (stream) and direct messages via the POST /api/v1/messages REST API.
package zulip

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
	"strconv"
	"strings"
	"unicode"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/transport"
)

const (
	// minimalTemplate and detailedTemplate are deliberately identical so
	// Message.Data is never leaked into a Zulip channel or DM by default.
	minimalTemplate  = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
	detailedTemplate = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`

	messagesPath          = "/api/v1/messages"
	maxDerivedTopicRunes  = 60
	allowedPayloadKeyList = "content, message, title, topic"
)

var (
	positiveIntPattern = regexp.MustCompile(`^[1-9][0-9]*$`)
	allowedPayloadKeys = map[string]bool{
		"content": true,
		"message": true,
		"title":   true,
		"topic":   true,
	}
)

// Config configures a Zulip Sender. Do not print a Config: it holds the bot's
// API key.
type Config struct {
	// BaseURL is the root URL of the Zulip server, e.g.
	// "https://acme.zulipchat.com" or "https://zulip.example.com" (a sub-path
	// is allowed). "/api/v1/messages" is appended. It must be an http or https
	// URL with a host name; userinfo, query and fragment are rejected. The
	// resulting URL is still validated by the Wrapper's URLValidator.
	// Required.
	BaseURL string

	// BotEmail is the email address of the Zulip bot (the HTTP Basic Auth
	// username), e.g. "alerts-bot@acme.zulipchat.com". It must not contain ":"
	// or control characters. Required.
	BotEmail string

	// APIKey is the Zulip bot's API key (the HTTP Basic Auth password). It is
	// sent only in the Authorization header and is never included in returned
	// errors. It must not contain control characters. Required. Secret.
	APIKey string

	// Channel is the destination Zulip channel (formerly "stream") name or
	// numeric channel ID, e.g. "alerts" or "42". Sends a channel message
	// (type="stream"). Mutually exclusive with Recipients: set one or the
	// other, not both.
	//
	// A positive base-10 integer Channel value (such as "42") is sent unquoted
	// as a numeric channel ID; any other value is JSON-encoded as a channel
	// name string.
	Channel string

	// Recipients are the destination user email addresses (e.g.
	// "ops@example.com") or numeric user IDs (e.g. "9") for a direct message
	// (type="direct", requires Zulip Server 7.0+). All entries must be either
	// emails or positive integer user IDs, not mixed. Mutually exclusive with
	// Channel: set one or the other, not both.
	Recipients []string

	// Topic is the fixed topic name for channel messages (e.g. "Alerts"). When
	// non-empty in channel mode, it overrides any "topic" rendered by a custom
	// template, and the message title is prepended to content (unless a custom
	// template sets "content" directly). When empty in channel mode, the topic
	// comes from a rendered "topic" or is derived from the message title (or
	// the first non-blank line of the message), cut to 60 Unicode code points.
	// Must not contain control characters. Ignored for direct messages.
	// Optional.
	Topic string

	// Template selects the JSON payload shape: "minimal", "detailed" or
	// "custom". "custom", unset or any other value uses CustomTemplate if it
	// is not empty, and otherwise the minimal payload. "detailed" currently
	// renders the same fields as "minimal", so Message.Data is not shown by
	// default.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed". It must render a JSON object
	// whose only allowed keys are "content", "message", "title" and "topic".
	// Setting both "content" and "message" is an error. When "content" is set,
	// it is sent as Zulip Markdown verbatim without prepending "title". When
	// Topic is empty in channel mode, a rendered "topic" chooses the thread; a
	// non-empty Config.Topic overrides it. "type" and "to" can never be set by
	// a template.
	CustomTemplate string
}

// Client dispatches notify.Message values to a Zulip channel or direct message
// recipients.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a Zulip Client. w performs the actual dispatch — see
// transport.NewWrapper. New checks nothing; Send validates Config before
// dispatching (and notify.New validates Config at construction time).
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

type resolvedConfig struct {
	target          string
	botEmail        string
	apiKey          string
	channel         string
	hasChannelID    bool
	recipientIDs    []int64
	recipientEmails []string
	topic           string
	template        string
	customTemplate  string
}

func (r resolvedConfig) isChannel() bool {
	return r.channel != ""
}

// validate checks the settings, offline.
func (c Config) validate() error {
	_, err := resolveConfig(c)
	return err
}

// resolveConfig trims and validates c, returning *notify.SettingError values
// that never quote configured input.
func resolveConfig(c Config) (resolvedConfig, error) {
	invalid := func(key, msg string) (resolvedConfig, error) {
		return resolvedConfig{}, regconfig.Invalid("zulip", key, errors.New(msg))
	}

	target, err := resolveBaseURL(c.BaseURL)
	if err != nil {
		return resolvedConfig{}, regconfig.Invalid("zulip", "base_url", err)
	}

	botEmail := strings.TrimSpace(c.BotEmail)
	switch {
	case botEmail == "":
		return invalid("bot_email", "zulip bot email is not configured")
	case strings.ContainsRune(botEmail, ':') || hasControl(botEmail):
		return invalid("bot_email", "zulip bot email must not contain ':' or control characters")
	}

	apiKey := strings.TrimSpace(c.APIKey)
	switch {
	case apiKey == "":
		return invalid("api_key", "zulip API key is not configured")
	case hasControl(apiKey):
		return invalid("api_key", "zulip API key must not contain control characters")
	}

	channel := strings.TrimSpace(c.Channel)
	hasRecipients := len(c.Recipients) > 0
	switch {
	case channel == "" && !hasRecipients:
		return invalid("channel", "zulip: either channel or recipients must be configured")
	case channel != "" && hasRecipients:
		return invalid("channel", "zulip: recipients must not be set when channel is set")
	case channel != "" && hasControl(channel):
		return invalid("channel", "zulip channel must not contain control characters")
	}

	resolved := resolvedConfig{
		target:         target,
		botEmail:       botEmail,
		apiKey:         apiKey,
		channel:        channel,
		topic:          strings.TrimSpace(c.Topic),
		template:       c.Template,
		customTemplate: c.CustomTemplate,
	}

	if channel != "" {
		_, resolved.hasChannelID = parsePositiveInt64(channel)
	} else {
		ids, emails, err := resolveRecipients(c.Recipients)
		if err != nil {
			return resolvedConfig{}, regconfig.Invalid("zulip", "recipients", err)
		}
		resolved.recipientIDs = ids
		resolved.recipientEmails = emails
	}

	if resolved.topic != "" && hasControl(resolved.topic) {
		return invalid("topic", "zulip topic must not contain control characters")
	}
	return resolved, nil
}

func resolveBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("zulip base URL is not configured")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", errors.New("zulip base URL is invalid")
	}
	if !regconfig.IsHTTP(u) {
		return "", errors.New("zulip base URL must use http or https")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", errors.New("zulip base URL must not contain userinfo, a query or a fragment")
	}
	origin := url.URL{Scheme: u.Scheme, Host: u.Host}
	return origin.String() + strings.TrimRight(u.EscapedPath(), "/") + messagesPath, nil
}

func resolveRecipients(raw []string) ([]int64, []string, error) {
	var ids []int64
	var emails []string
	for _, entry := range raw {
		s := strings.TrimSpace(entry)
		switch {
		case s == "":
			return nil, nil, errors.New("zulip: recipients must not contain an empty value")
		case hasControl(s):
			return nil, nil, errors.New("zulip recipients must not contain control characters")
		}
		if id, ok := parsePositiveInt64(s); ok {
			ids = append(ids, id)
		} else if isEmail(s) {
			emails = append(emails, s)
		} else {
			return nil, nil, errors.New("zulip recipients must be positive integer user IDs or email addresses")
		}
	}
	if len(ids) > 0 && len(emails) > 0 {
		return nil, nil, errors.New("zulip recipients must be either all user IDs or all email addresses")
	}
	return ids, emails, nil
}

// Send renders msg using the configured template, encodes a form body for
// POST <BaseURL>/api/v1/messages, and dispatches it via the shared
// transport.Wrapper using HTTP Basic Auth.
//
// Because POST /api/v1/messages is not idempotent on Zulip servers before 14.0,
// Send sets transport.Request.RetryOnlyIfUnsent: the Wrapper retries only a
// failed dial before request headers are written or HTTP 429, and never after a
// followed redirect or an ambiguous failure (such as a 5xx or client timeout).
// An error does not prove that nothing was delivered; calling Send again may
// post a duplicate message.
//
// A 2xx response whose complete JSON body reports a non-"success" "result"
// returns an error. If the 2xx body is incomplete or unreadable, Send treats
// the message as delivered and returns nil so callers do not post duplicates.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	if err := c.cfg.validate(); err != nil {
		return err
	}
	cfg, _ := resolveConfig(c.cfg) // validate has checked it

	tmplStr := render.SelectTemplate(cfg.template, cfg.customTemplate, minimalTemplate, detailedTemplate)
	rendered, err := render.Render(tmplStr, render.TemplateData(msg))
	if err != nil {
		return err
	}

	topic, content, err := resolvePayload(rendered, cfg)
	if err != nil {
		return err
	}

	form := encodeForm(cfg, topic, content)
	creds := base64.StdEncoding.EncodeToString([]byte(cfg.botEmail + ":" + cfg.apiKey))
	result, err := c.wrapper.Send(ctx, transport.Request{
		URL: cfg.target,
		Headers: map[string]string{
			"Content-Type":  "application/x-www-form-urlencoded",
			"Accept":        "application/json",
			"User-Agent":    render.DefaultUserAgent,
			"Authorization": "Basic " + creds,
		},
		Body:    []byte(form.Encode()),
		Secrets: []string{cfg.apiKey},
		// POST /api/v1/messages is not idempotent on Zulip servers < 14.0.
		RetryOnlyIfUnsent: true,
	})
	if err != nil {
		return fmt.Errorf("failed to send zulip notification: %w", err)
	}
	// An incomplete body counts as sent: an error would invite a duplicate post.
	if !result.ResponseBodyIncomplete && isRejection(result.ResponseBody) {
		return errors.New(`zulip rejected the notification (result was not "success")`)
	}
	return nil
}

func resolvePayload(rendered string, cfg resolvedConfig) (topic, content string, err error) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(rendered), &raw); err != nil {
		return "", "", fmt.Errorf("invalid JSON payload: %w", err)
	}
	if raw == nil {
		return "", "", errors.New("zulip payload must be a JSON object")
	}

	keys := slices.Sorted(maps.Keys(raw))
	for _, key := range keys {
		if !allowedPayloadKeys[key] {
			return "", "", fmt.Errorf("zulip payload key %q is not allowed (allowed: %s)", key, allowedPayloadKeyList)
		}
	}

	payload := make(map[string]string, len(raw))
	for _, key := range keys {
		v := raw[key]
		if v == nil {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return "", "", fmt.Errorf("zulip payload %q must be a string", key)
		}
		payload[key] = s
	}

	rawContent, hasContent := payload["content"]
	text, hasMessage := payload["message"]
	switch {
	case hasContent && hasMessage:
		return "", "", errors.New(`zulip payload must not set both "content" and "message"`)
	case !hasContent && !hasMessage:
		return "", "", errors.New("zulip payload must include a 'content' or 'message' field")
	}

	effectiveTitle := payload["title"]
	if strings.TrimSpace(effectiveTitle) == "" {
		effectiveTitle = ""
	}
	tmplTopic := strings.TrimSpace(payload["topic"])
	if cfg.isChannel() && cfg.topic == "" && hasControl(tmplTopic) {
		return "", "", errors.New(`zulip payload "topic" must not contain control characters`)
	}

	switch {
	case hasContent:
		content = rawContent
		if cfg.isChannel() {
			topic = pickChannelTopic(cfg.topic, tmplTopic, effectiveTitle, rawContent)
		}
	case !cfg.isChannel() || cfg.topic != "" || tmplTopic != "":
		if cfg.isChannel() {
			if cfg.topic != "" {
				topic = cfg.topic
			} else {
				topic = tmplTopic
			}
		}
		content = render.MessageWithTitle(text, effectiveTitle, 0).(string)
	default:
		derivedTitle := deriveTopic(effectiveTitle)
		if derivedTitle != "" {
			topic = derivedTitle
		} else {
			topic = deriveTopic(text)
		}
		// Deduplicate only when the derived topic kept the entire trimmed title.
		if effectiveTitle != "" && derivedTitle == strings.TrimSpace(effectiveTitle) {
			if strings.TrimSpace(text) != "" {
				content = text
			} else {
				content = effectiveTitle
			}
		} else {
			content = render.MessageWithTitle(text, effectiveTitle, 0).(string)
		}
	}

	if strings.TrimSpace(content) == "" {
		return "", "", errors.New("zulip message content is empty")
	}
	if cfg.isChannel() && topic == "" {
		return "", "", errors.New("zulip topic is empty")
	}
	return topic, content, nil
}

func pickChannelTopic(cfgTopic, tmplTopic, title, body string) string {
	switch {
	case cfgTopic != "":
		return cfgTopic
	case tmplTopic != "":
		return tmplTopic
	}
	if derived := deriveTopic(title); derived != "" {
		return derived
	}
	return deriveTopic(body)
}

func encodeForm(cfg resolvedConfig, topic, content string) url.Values {
	form := url.Values{}
	if cfg.isChannel() {
		form.Set("type", "stream")
		if cfg.hasChannelID {
			form.Set("to", cfg.channel)
		} else {
			// Marshalling a string cannot fail.
			encoded, _ := json.Marshal(cfg.channel)
			form.Set("to", string(encoded))
		}
		form.Set("topic", topic)
	} else {
		form.Set("type", "direct")
		// Marshalling []int64 or []string cannot fail.
		var to []byte
		if len(cfg.recipientIDs) > 0 {
			to, _ = json.Marshal(cfg.recipientIDs)
		} else {
			to, _ = json.Marshal(cfg.recipientEmails)
		}
		form.Set("to", string(to))
	}
	form.Set("content", content)
	return form
}

// deriveTopic picks the first non-empty line of s after replacing tabs with
// spaces and stripping other control characters, cut to maxDerivedTopicRunes
// Unicode code points.
func deriveTopic(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	for line := range strings.SplitSeq(s, "\n") {
		cleaned := sanitizeTopicLine(line)
		if cleaned != "" {
			return truncateRunes(cleaned, maxDerivedTopicRunes)
		}
	}
	return ""
}

func sanitizeTopicLine(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	for _, r := range line {
		if r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func truncateRunes(s string, maxRunes int) string {
	count := 0
	for i := range s {
		if count == maxRunes {
			return strings.TrimSpace(s[:i])
		}
		count++
	}
	return s
}

func parsePositiveInt64(s string) (int64, bool) {
	if !positiveIntPattern.MatchString(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func isEmail(s string) bool {
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return false
	}
	local, domain, ok := strings.Cut(s, "@")
	return ok && local != "" && domain != "" && !strings.ContainsRune(domain, '@')
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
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
