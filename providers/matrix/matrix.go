// Package matrix implements notify.Sender for Matrix (https://matrix.org)
// rooms through the Client-Server API. Messages are not end-to-end encrypted,
// including in encrypted rooms, unless Config.Encrypt is set.
package matrix

import (
	"context"
	crand "crypto/rand"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"

	notify "github.com/styxworks/hermes"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/transport"
)

const (
	msgTypeText   = "m.text"
	msgTypeNotice = "m.notice"

	// maxRoomIDBytes is the longest room ID the Matrix specification allows.
	maxRoomIDBytes = 255
)

// Config configures a Matrix Sender.
type Config struct {
	// HomeserverURL is the base URL of the homeserver's Client-Server API,
	// e.g. https://matrix.example.org, optionally with a sub-path. It is not
	// the server name: no .well-known discovery is done. Userinfo, a query
	// and a fragment are rejected. Required.
	HomeserverURL string

	// RoomID is the room to send to, e.g. "!abc123:example.org" or, in newer
	// room versions, "!abc123". Room aliases ("#name:server") are not
	// supported. The token's user must already have joined the room.
	// Required.
	RoomID string

	// AccessToken is the access token of the sending user, sent as
	// "Authorization: Bearer <token>". It is not refreshed. Required.
	// Secret: do not print a Config.
	AccessToken string

	// MsgType is "m.text" (default) or "m.notice". Matrix's default push
	// rules do not notify for "m.notice".
	MsgType string

	// Template selects the payload: "minimal" (default), "detailed", or
	// "custom" (uses CustomTemplate). "detailed" sends the same content as
	// "minimal", so Message.Data is not shown.
	Template string

	// CustomTemplate is a Go text/template string, used when Template is
	// "custom". It must render a JSON object with a string "message" (or
	// "body"). It may set "title" and "formatted_body" (HTML, sent as
	// written). Only a string "title" is used; any other type is ignored.
	// Other keys are dropped.
	//
	// If "body" is present, it is used instead of "message". When
	// "formatted_body" is set, "title" is not sent: include it in both
	// "message" and "formatted_body".
	//
	// The html function escapes for HTML only: inside a JSON string, a
	// backslash or line break in a value breaks or changes the JSON. Build
	// formatted_body from html values and pass the whole string to toJSON:
	//
	//	"formatted_body": {{toJSON (printf "<i>%s</i>" (html .Message))}}
	//
	// Line breaks in a value are not turned into <br>.
	CustomTemplate string

	// Encrypt turns on end-to-end encryption. If it is true and the message
	// cannot be encrypted, Send returns an error and sends nothing. It never
	// falls back to plain text.
	Encrypt bool

	// Encryptor does the encryption. Required when Encrypt is true and
	// ignored otherwise.
	Encryptor Encryptor
}

// Client dispatches notify.Message values to a Matrix room.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a Matrix Client. w performs the actual dispatch.
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

// content is the content of an m.room.message event.
type content struct {
	MsgType       string `json:"msgtype"`
	Body          string `json:"body"`
	Format        string `json:"format,omitempty"`
	FormattedBody string `json:"formatted_body,omitempty"`
	// Mentions is always the empty object, so that text such as "@room"
	// mentions nobody.
	Mentions struct{} `json:"m.mentions"`
}

// Send renders msg and sends it to the room as one m.room.message event, or,
// with Config.Encrypt, as one m.room.encrypted event made by Config.Encryptor.
// Retries within one call reuse its transaction ID and body, so the homeserver
// does not post it twice. A second call to Send uses a new one.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	homeserver := strings.TrimSpace(c.cfg.HomeserverURL)
	if homeserver == "" {
		return fmt.Errorf("matrix homeserver URL is not configured")
	}
	roomID := strings.TrimSpace(c.cfg.RoomID)
	if roomID == "" {
		return fmt.Errorf("matrix room ID is not configured")
	}
	token := strings.TrimSpace(c.cfg.AccessToken)
	if token == "" {
		return fmt.Errorf("matrix access token is not configured")
	}
	if !strings.HasPrefix(roomID, "!") || len(roomID) == 1 || len(roomID) > maxRoomIDBytes {
		return fmt.Errorf(`matrix room ID must start with "!" and be at most %d bytes; room aliases are not supported`, maxRoomIDBytes)
	}
	msgType := strings.TrimSpace(c.cfg.MsgType)
	switch msgType {
	case "":
		msgType = msgTypeText
	case msgTypeText, msgTypeNotice:
	default:
		return fmt.Errorf(`matrix message type must be "m.text" or "m.notice"`)
	}
	base, err := resolveBaseURL(homeserver)
	if err != nil {
		return err
	}
	if c.cfg.Encrypt && isNil(c.cfg.Encryptor) {
		return fmt.Errorf("matrix encryption is on but no encryptor is configured")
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

	event, err := buildContent(payload, msgType)
	if err != nil {
		return err
	}
	body, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal matrix payload: %w", err)
	}

	eventType := "m.room.message"
	if c.cfg.Encrypt {
		eventType = "m.room.encrypted"
		body, err = encrypt(ctx, c.cfg.Encryptor, EncryptRequest{
			HomeserverURL: base,
			AccessToken:   token,
			RoomID:        roomID,
			Content:       body,
		})
		if err != nil {
			return err
		}
	}

	// The transaction ID is chosen once, so that every retry repeats it.
	target := base + "/_matrix/client/v3/rooms/" + url.PathEscape(roomID) + "/send/" + eventType + "/" + crand.Text()

	if _, err := c.wrapper.Send(ctx, transport.Request{
		URL:    target,
		Method: http.MethodPut,
		Headers: map[string]string{
			"Content-Type":  "application/json",
			"User-Agent":    render.DefaultUserAgent,
			"Authorization": "Bearer " + token,
		},
		Body: body,
	}); err != nil {
		return fmt.Errorf("failed to send webhook: %w", err)
	}
	return nil
}

// resolveBaseURL checks the homeserver URL and returns it with its path
// escaped and without a trailing slash. The scheme is left to the Wrapper's
// URLValidator. No error quotes raw.
func resolveBaseURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("matrix homeserver URL is invalid")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", fmt.Errorf("matrix homeserver URL must not contain userinfo, a query or a fragment")
	}
	origin := url.URL{Scheme: u.Scheme, Host: u.Host}
	return origin.String() + strings.TrimRight(u.EscapedPath(), "/"), nil
}

// buildContent turns a rendered template payload into event content. A
// "formatted_body" in the payload is used as written; otherwise HTML is built
// only when there is a title.
func buildContent(payload map[string]any, msgType string) (content, error) {
	value, ok := payload["body"]
	if !ok {
		value = payload["message"]
	}
	text, ok := value.(string)
	if !ok {
		return content{}, fmt.Errorf(`matrix payload must include a string "message" or "body"`)
	}
	var formatted string
	if raw := payload["formatted_body"]; raw != nil {
		if formatted, ok = raw.(string); !ok {
			return content{}, fmt.Errorf(`matrix payload "formatted_body" must be a string`)
		}
	}
	title, _ := payload["title"].(string)

	event := content{MsgType: msgType, Body: text}
	switch {
	case formatted != "":
		event.FormattedBody = formatted
	case title != "":
		event.Body = title
		event.FormattedBody = "<strong>" + escapeHTML(title) + "</strong>"
		if text != "" {
			event.Body += "\n" + text
			event.FormattedBody += "<br>" + escapeHTML(text)
		}
	}
	if event.Body == "" {
		return content{}, fmt.Errorf("matrix message is empty")
	}
	if event.FormattedBody != "" {
		event.Format = "org.matrix.custom.html"
	}
	return event, nil
}

// escapeHTML escapes s for use in formatted_body, keeping its line breaks.
func escapeHTML(s string) string {
	s = html.EscapeString(strings.ReplaceAll(s, "\r\n", "\n"))
	return strings.ReplaceAll(s, "\n", "<br>")
}
