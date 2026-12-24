// Package ntfy implements notify.Sender for ntfy.sh (or a self-hosted
// ntfy server).
//
// A notification is published as JSON to the server root (or the sub-path
// the server sits under), with the topic in the body. One that is too big for
// ntfy's JSON endpoint is published to the topic URL instead, as plain text
// with the other fields as query parameters.
package ntfy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/providers/internal/secretparts"
	"github.com/styxworks/hermes/transport"
)

// Config configures an ntfy Sender.
type Config struct {
	// URL is the ntfy topic URL, e.g. https://ntfy.sh/my-topic: its last path
	// segment is the topic. If the template sets "topic" instead, URL is the
	// server root or a sub-path ending in "/". Without that slash the last
	// segment of a sub-path is read as the topic. It must be an http or https
	// URL with a host name. Required.
	URL string

	// Token is an optional ntfy access token, sent as an
	// "Authorization: Bearer <token>" header when non-empty.
	Token string

	// Template selects the JSON payload shape: "minimal", "detailed" or
	// "custom". "custom", unset or any other value uses CustomTemplate if it
	// is not empty, and otherwise the minimal payload. "detailed"
	// sends the same fields as "minimal", so Message.Data is not shown; a
	// custom template can put a value into "message".
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed". It must render a JSON object with a "message"
	// that is a string (or null). Besides that, only "topic" (used when URL
	// names none), "title", "priority" (1 to 5), "tags" (a list of strings),
	// "click", "icon" (an http:// or https:// URL) and "markdown" are sent;
	// every other key is dropped. An optional value of the wrong type or out
	// of range is dropped too, as is a "click" or "icon" over 4096 bytes; a
	// title is cut to 1024 bytes, and tags past 512 bytes in total are
	// dropped.
	CustomTemplate string
}

// Client dispatches notify.Message values to a configured ntfy topic.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs an ntfy Client. w performs the actual dispatch — see
// transport.NewWrapper.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

// template returns the template in effect.
func (c Config) template() string {
	return render.SelectTemplate(c.Template, c.CustomTemplate, render.MinimalTemplate, render.DetailedTemplate)
}

// validate checks the settings, offline. The factory and Send both call it.
func (c Config) validate() error {
	invalid := func(err error) error { return regconfig.Invalid("ntfy", "url", err) }
	rawURL := strings.TrimSpace(c.URL)
	if rawURL == "" {
		return invalid(errors.New("ntfy topic URL is not configured"))
	}
	_, topic, err := splitTopicURL(rawURL)
	if err != nil {
		return invalid(err)
	}
	// The built-in templates set no topic, so the URL has to.
	if t := c.template(); topic == "" && (t == render.MinimalTemplate || t == render.DetailedTemplate) {
		return invalid(errNoTopic)
	}
	return nil
}

// Send renders msg using the configured template and publishes it to the ntfy
// topic via the shared transport.Wrapper.
//
// It POSTs JSON to the server URL: Config.URL without its topic segment. If
// the message is over 4096 bytes, or the JSON over 8192 bytes, it POSTs the
// message as plain text to the topic URL instead, with the other fields as
// query parameters, so they can appear in server or proxy access logs.
//
// Some query parameters of Config.URL are removed, so that the rendered message
// is the one sent. The message, template and filename parameters are always
// removed: "message", "m", "x-message", "template", "tpl", "x-template",
// "filename", "file", "f" and "x-filename". If the URL turns ntfy templating on
// (a non-empty template parameter), so is every other parameter whose value
// contains "{{". The rest are kept as written.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	if err := c.cfg.validate(); err != nil {
		return err
	}
	rawURL := strings.TrimSpace(c.cfg.URL)
	server, topic, _ := splitTopicURL(rawURL) // validate has checked it
	server.RawQuery = dropIgnoredParams(server.RawQuery)

	rendered, err := render.Render(c.cfg.template(), render.TemplateData(msg))
	if err != nil {
		return err
	}

	payload, err := buildPayload(rendered)
	if err != nil {
		return err
	}

	switch {
	case topic != "":
		payload.Topic = topic
	case payload.Topic == "":
		return regconfig.Invalid("ntfy", "url", errNoTopic)
	case !topicPattern.MatchString(payload.Topic):
		return errInvalidTopic
	}

	target, contentType, body, err := publishRequest(server, payload)
	if err != nil {
		return err
	}

	headers := map[string]string{
		"Content-Type": contentType,
		"User-Agent":   render.DefaultUserAgent,
	}
	if token := strings.TrimSpace(c.cfg.Token); token != "" {
		headers["Authorization"] = "Bearer " + token
	}

	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL:     target,
		Headers: headers,
		Body:    body,
		Secrets: append(secretparts.URL(rawURL), rawURL, strings.TrimSpace(c.cfg.Token)),
	}); err != nil {
		return fmt.Errorf("failed to send webhook: %w", err)
	}

	return nil
}

// The limits of an ntfy server with its default configuration.
const (
	maxJSONMessageBytes = 4096 // ntfy's default message-size-limit
	maxJSONBodyBytes    = 8192 // twice that, ntfy's JSON body limit
	maxTitleBytes       = 1024
	maxTagsBytes        = 512
)

// maxLinkBytes is the longest click or icon forwarded. ntfy sets no limit, but
// a plain-text publish carries both in the URL, which a server can refuse.
const maxLinkBytes = 4096

var (
	// topicPattern is the server's rule for topic names.
	topicPattern = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)
	// iconPattern is the server's rule for icon URLs.
	iconPattern = regexp.MustCompile(`^https?://`)

	errInvalidTopic = errors.New("ntfy topic is invalid")
	errInvalidURL   = errors.New("ntfy topic URL is invalid")
	errNoTopic      = errors.New("ntfy topic URL has no topic")
)

// splitTopicURL splits a configured URL into the server URL to publish JSON to
// and the topic, which is the last path segment. topic is "" when the path is
// empty or ends in "/"; server is then the configured URL unchanged. Its errors
// never quote raw.
func splitTopicURL(raw string) (server *url.URL, topic string, err error) {
	server, err = url.Parse(raw)
	if err != nil || server.Scheme == "" || server.Hostname() == "" {
		// The parse error quotes the URL, so it is not wrapped.
		return nil, "", errInvalidURL
	}
	if !regconfig.IsHTTP(server) {
		return nil, "", errors.New("ntfy topic URL must use http or https")
	}

	escaped := server.EscapedPath()
	cut := strings.LastIndexByte(escaped, '/') + 1
	topic = escaped[cut:]
	if topic == "" {
		return server, "", nil
	}
	if !topicPattern.MatchString(topic) {
		return nil, "", errInvalidTopic
	}

	path, err := url.PathUnescape(escaped[:cut])
	if err != nil {
		return nil, "", errInvalidURL
	}
	server.Path, server.RawPath = path, escaped[:cut]
	return server, topic, nil
}

// topicEndpoint returns a copy of server with topic appended to its path.
func topicEndpoint(server *url.URL, topic string) *url.URL {
	endpoint := *server
	path, escaped := server.Path, server.EscapedPath()
	if path == "" {
		path, escaped = "/", "/"
	}
	// A valid topic needs no escaping.
	endpoint.Path, endpoint.RawPath = path+topic, escaped+topic
	return &endpoint
}

// The query parameters, by the names ntfy reads, that act on the request body.
// ntfy matches them in lower case only.
var (
	templateParams = []string{"x-template", "template", "tpl"}
	bodyParams     = []string{"x-message", "message", "m", "x-filename", "filename", "file", "f"}
)

// dropIgnoredParams returns rawQuery without the parameters that no longer work
// now that the body is not the rendered template: the message, template and
// filename parameters, and, if rawQuery turns templating on, those holding a
// placeholder. The other parameters are kept as written.
func dropIgnoredParams(rawQuery string) string {
	params := strings.Split(rawQuery, "&")
	templating := slices.ContainsFunc(params, func(param string) bool {
		name, value := decodeParam(param)
		return slices.Contains(templateParams, name) && strings.TrimSpace(value) != ""
	})

	kept := make([]string, 0, len(params))
	dropped := false
	for _, param := range params {
		name, value := decodeParam(param)
		switch {
		case slices.Contains(templateParams, name), slices.Contains(bodyParams, name),
			templating && strings.Contains(value, "{{"):
			dropped = true
		case param != "":
			kept = append(kept, param)
		}
	}
	if !dropped {
		return rawQuery
	}
	return strings.Join(kept, "&")
}

// decodeParam splits a query parameter into its decoded name and value. A part
// that does not decode is "", as ntfy ignores such a parameter.
func decodeParam(param string) (name, value string) {
	key, raw, _ := strings.Cut(param, "=")
	// QueryUnescape returns "" with its error.
	name, _ = url.QueryUnescape(key)
	value, _ = url.QueryUnescape(raw)
	return name, value
}

// publishPayload holds the ntfy publish fields this provider forwards.
type publishPayload struct {
	Topic    string   `json:"topic"`
	Title    string   `json:"title,omitempty"`
	Message  string   `json:"message"`
	Priority int      `json:"priority,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Click    string   `json:"click,omitempty"`
	Icon     string   `json:"icon,omitempty"`
	Markdown bool     `json:"markdown,omitempty"`
}

// buildPayload decodes a rendered template, keeping only publishPayload's
// fields and only values ntfy accepts.
func buildPayload(rendered string) (publishPayload, error) {
	var fields map[string]any
	if err := json.Unmarshal([]byte(rendered), &fields); err != nil {
		return publishPayload{}, fmt.Errorf("invalid JSON payload: %w", err)
	}

	value, hasMessage := fields["message"]
	if !hasMessage {
		return publishPayload{}, fmt.Errorf("ntfy payload must include a 'message' field")
	}
	message, isString := value.(string)
	if !isString && value != nil {
		return publishPayload{}, fmt.Errorf(`ntfy payload field "message" must be a string`)
	}

	// A wrong-typed optional field is skipped: Unmarshal fills the others and
	// then reports an UnmarshalTypeError, which is ignored.
	var p publishPayload
	var typeErr *json.UnmarshalTypeError
	if err := json.Unmarshal([]byte(rendered), &p); err != nil && !errors.As(err, &typeErr) {
		return publishPayload{}, fmt.Errorf("invalid JSON payload: %w", err)
	}
	p.Message = message

	if p.Priority < 0 || p.Priority > 5 {
		p.Priority = 0
	}
	p.Tags = limitTags(p.Tags)
	p.Title = cutString(p.Title, maxTitleBytes)
	if len(p.Click) > maxLinkBytes {
		p.Click = ""
	}
	p.Icon = strings.TrimSpace(p.Icon)
	if !iconPattern.MatchString(p.Icon) || len(p.Icon) > maxLinkBytes {
		p.Icon = ""
	}
	return p, nil
}

// limitTags removes empty tags, then keeps the leading tags whose total length
// is at most maxTagsBytes.
func limitTags(tags []string) []string {
	tags = slices.DeleteFunc(tags, func(tag string) bool { return tag == "" })
	total := 0
	for i, tag := range tags {
		total += len(tag)
		if total > maxTagsBytes {
			return tags[:i]
		}
	}
	return tags
}

// cutString cuts the UTF-8 string s to at most limit bytes, on a rune boundary.
func cutString(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// publishRequest returns the URL, content type and body that publish p.
func publishRequest(server *url.URL, p publishPayload) (target, contentType string, body []byte, err error) {
	if len(p.Message) <= maxJSONMessageBytes {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		// Keep <, > and & at one byte each.
		enc.SetEscapeHTML(false)
		if err := enc.Encode(p); err != nil {
			return "", "", nil, fmt.Errorf("encode ntfy payload: %w", err)
		}
		if buf.Len() <= maxJSONBodyBytes {
			return server.String(), "application/json", buf.Bytes(), nil
		}
	}

	endpoint := topicEndpoint(server, p.Topic)
	// ntfy reads the first value of a parameter, so the templated fields go
	// before the configured query, which is left as written.
	if query := queryParams(p).Encode(); query != "" {
		if endpoint.RawQuery != "" {
			query += "&" + endpoint.RawQuery
		}
		endpoint.RawQuery = query
	}
	return endpoint.String(), "text/plain; charset=utf-8", []byte(p.Message), nil
}

// queryParams returns p's optional fields as ntfy publish parameters. The x-
// names take precedence over their aliases in a configured query.
func queryParams(p publishPayload) url.Values {
	params := url.Values{}
	set := func(name, value string) {
		if value != "" {
			params.Set(name, value)
		}
	}
	set("x-title", p.Title)
	if p.Priority != 0 {
		set("x-priority", strconv.Itoa(p.Priority))
	}
	set("x-tags", strings.Join(p.Tags, ","))
	set("x-click", p.Click)
	set("x-icon", p.Icon)
	if p.Markdown {
		set("x-markdown", "yes")
	}
	return params
}
