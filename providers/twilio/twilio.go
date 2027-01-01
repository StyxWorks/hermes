// Package twilio implements notify.Sender for Twilio
// (https://www.twilio.com) Programmable Messaging via the
// POST /2010-04-01/Accounts/{AccountSID}/Messages.json REST API.
package twilio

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
	"unicode/utf16"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	render "github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/transport"
)

const (
	// minimalTemplate and detailedTemplate are deliberately identical so
	// Message.Data, Message.EventType, and Message.Timestamp are never sent
	// over SMS by default.
	minimalTemplate  = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
	detailedTemplate = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`

	defaultBaseURL        = "https://api.twilio.com"
	apiVersionPath        = "/2010-04-01/Accounts/"
	messagesSuffix        = "/Messages.json"
	maxBodyUnits          = 1600
	whatsappPrefix        = "whatsapp:"
	allowedPayloadKeyList = "body, message, title"
)

var (
	accountSIDPattern          = regexp.MustCompile(`^AC[0-9a-fA-F]{32}$`)
	apiKeySIDPattern           = regexp.MustCompile(`^SK[0-9a-fA-F]{32}$`)
	messagingServiceSIDPattern = regexp.MustCompile(`^MG[0-9a-fA-F]{32}$`)
	e164Pattern                = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
	shortCodePattern           = regexp.MustCompile(`^[0-9]{3,7}$`)
	alphanumericSenderPattern  = regexp.MustCompile(`^[A-Za-z0-9 +_&.-]{1,11}$`)
	allowedPayloadKeys         = map[string]bool{
		"body":    true,
		"message": true,
		"title":   true,
	}
)

// Config configures a Twilio Sender. Do not print a Config: it holds the
// account Auth Token or API Key Secret.
type Config struct {
	// AccountSID is the Twilio Account SID ("AC" followed by 32 hex
	// characters). It is placed in the request URL path, and is also used as
	// the HTTP Basic Auth username when APIKeySID is empty. Required.
	AccountSID string

	// AuthToken is the HTTP Basic Auth password: the Twilio Account Auth Token
	// when APIKeySID is empty, or the API Key Secret when APIKeySID is set. It
	// is sent only in the Authorization header and is never included in
	// returned errors. Must not contain control characters. Required. Secret.
	AuthToken string

	// APIKeySID is an optional Twilio API Key SID ("SK" followed by 32 hex
	// characters) for least-privilege authentication. When set, it is used as
	// the HTTP Basic Auth username and AuthToken must hold the matching API Key
	// Secret; AccountSID is still used in the request URL path. Optional.
	APIKeySID string

	// From is the sender identity: an E.164 phone number (e.g. "+15550100100"),
	// a WhatsApp-prefixed E.164 number (e.g. "whatsapp:+15550100100"), a 3-7
	// digit short code, or an alphanumeric sender ID (1-11 ASCII letters,
	// digits, spaces, '+', '_', '&', '.', or '-', containing at least one
	// ASCII letter; '.' and alphanumeric sender IDs are not supported in all
	// countries or on WhatsApp). Mutually exclusive with MessagingServiceSID:
	// set one or the other, not both.
	From string

	// MessagingServiceSID is the Twilio Messaging Service SID ("MG" followed by
	// 32 hex characters). Mutually exclusive with From: set one or the other,
	// not both.
	MessagingServiceSID string

	// To is the single recipient: an E.164 phone number (e.g. "+15550100199")
	// or a WhatsApp-prefixed E.164 number (e.g. "whatsapp:+15550100199"). When
	// From is set, From and To must both use or both omit the "whatsapp:"
	// prefix. Required.
	To string

	// BaseURL overrides Twilio's API base (default https://api.twilio.com) —
	// for example a regional data-residency endpoint such as
	// "https://api.dublin.ie1.twilio.com", a proxy, or a test server. It must
	// be an http or https URL with a host name and without userinfo, a query,
	// or a fragment. "/2010-04-01/Accounts/{AccountSID}/Messages.json" is
	// appended. Credentials are sent to it, and the Wrapper's URLValidator
	// still applies. Optional.
	BaseURL string

	// Template selects the intermediate JSON payload shape rendered into the
	// form Body: "minimal", "detailed", or "custom". "custom", unset, or any
	// other value uses CustomTemplate if it is not empty, and otherwise the
	// minimal payload. "minimal" and "detailed" render identically so
	// Message.Data is never sent over SMS by default.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is not "minimal" or "detailed". It must render a JSON object
	// whose only allowed keys are "body", "message", and "title". Setting both
	// "body" and "message" is an error. When "body" is set, it is sent
	// verbatim without prepending "title". Routing keys such as "to", "from",
	// "messaging_service_sid", "media_url", and "status_callback" can never be
	// set by a template.
	CustomTemplate string
}

// Client dispatches notify.Message values to a single Twilio recipient.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs a Twilio Client. w performs the actual dispatch — see
// transport.NewWrapper. New checks nothing; Send validates Config before
// dispatching (and notify.New validates Config at construction time).
func New(cfg Config, w *transport.Wrapper) *Client {
	return &Client{cfg: cfg, wrapper: w}
}

type resolvedConfig struct {
	target              string
	authUser            string
	authToken           string
	from                string
	messagingServiceSID string
	to                  string
	template            string
	customTemplate      string
}

// resolveConfig trims and validates c, returning *notify.SettingError values
// that never quote configured input.
func resolveConfig(c Config) (resolvedConfig, error) {
	invalid := func(key, msg string) (resolvedConfig, error) {
		return resolvedConfig{}, regconfig.Invalid("twilio", key, errors.New(msg))
	}

	base, err := resolveBaseURL(c.BaseURL)
	if err != nil {
		return resolvedConfig{}, regconfig.Invalid("twilio", "base_url", err)
	}

	accountSID := strings.TrimSpace(c.AccountSID)
	switch {
	case accountSID == "":
		return invalid("account_sid", "twilio account SID is not configured")
	case !accountSIDPattern.MatchString(accountSID):
		return invalid("account_sid", `twilio account SID must be "AC" followed by 32 hex characters`)
	}

	authToken := strings.TrimSpace(c.AuthToken)
	switch {
	case authToken == "":
		return invalid("auth_token", "twilio auth token is not configured")
	case hasControl(authToken):
		return invalid("auth_token", "twilio auth token must not contain control characters")
	}

	apiKeySID := strings.TrimSpace(c.APIKeySID)
	if apiKeySID != "" && !apiKeySIDPattern.MatchString(apiKeySID) {
		return invalid("api_key_sid", `twilio API key SID must be "SK" followed by 32 hex characters`)
	}

	from := strings.TrimSpace(c.From)
	messagingServiceSID := strings.TrimSpace(c.MessagingServiceSID)
	switch {
	case from == "" && messagingServiceSID == "":
		return invalid("from", "twilio: either from or messaging_service_sid must be configured")
	case from != "" && messagingServiceSID != "":
		return invalid("from", "twilio: messaging_service_sid must not be set when from is set")
	case from != "" && hasControl(from):
		return invalid("from", "twilio from must not contain control characters")
	case from != "" && !isValidFrom(from):
		return invalid("from", "twilio from must be an E.164 number, whatsapp: E.164 number, short code, or alphanumeric sender ID")
	}

	if messagingServiceSID != "" && !messagingServiceSIDPattern.MatchString(messagingServiceSID) {
		return invalid("messaging_service_sid", `twilio messaging service SID must be "MG" followed by 32 hex characters`)
	}

	to := strings.TrimSpace(c.To)
	switch {
	case to == "":
		return invalid("to", "twilio to is not configured")
	case hasControl(to):
		return invalid("to", "twilio to must not contain control characters")
	case !isValidTo(to):
		return invalid("to", "twilio to must be an E.164 number or whatsapp: E.164 number")
	case from != "" && strings.HasPrefix(from, whatsappPrefix) != strings.HasPrefix(to, whatsappPrefix):
		return invalid("to", `twilio to and from must both use or both omit the "whatsapp:" prefix`)
	}

	authUser := accountSID
	if apiKeySID != "" {
		authUser = apiKeySID
	}

	return resolvedConfig{
		target:              base + apiVersionPath + accountSID + messagesSuffix,
		authUser:            authUser,
		authToken:           authToken,
		from:                from,
		messagingServiceSID: messagingServiceSID,
		to:                  to,
		template:            c.Template,
		customTemplate:      c.CustomTemplate,
	}, nil
}

func resolveBaseURL(raw string) (string, error) {
	if err := regconfig.CheckAPIBaseURL("twilio", raw); err != nil {
		return "", err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultBaseURL, nil
	}
	// CheckAPIBaseURL has already parsed raw.
	u, _ := url.Parse(raw)
	origin := url.URL{Scheme: u.Scheme, Host: u.Host}
	return origin.String() + strings.TrimRight(u.EscapedPath(), "/"), nil
}

// Send renders msg using the configured template, encodes an
// application/x-www-form-urlencoded body for
// POST <BaseURL>/2010-04-01/Accounts/<AccountSID>/Messages.json, and
// dispatches it via the shared transport.Wrapper using HTTP Basic Auth.
//
// Because Twilio's Messages endpoint does not accept an Idempotency-Key
// header, Send sets transport.Request.RetryOnlyIfUnsent: the Wrapper retries
// only a failed dial before request headers are written or HTTP 429, and never
// after a followed redirect or an ambiguous failure (such as a 5xx or client
// timeout). An error does not prove that no SMS was accepted or billed;
// calling Send again may send a duplicate message.
//
// A 2xx response whose complete JSON body reports status "failed" or
// "undelivered", or a non-zero error_code, returns a fixed error without
// echoing error_message. If the 2xx body is incomplete or unreadable, Send
// treats the message as accepted and returns nil so callers do not retry and
// send a duplicate billable SMS.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	cfg, err := resolveConfig(c.cfg)
	if err != nil {
		return err
	}

	tmplStr := render.SelectTemplate(cfg.template, cfg.customTemplate, minimalTemplate, detailedTemplate)
	rendered, err := render.Render(tmplStr, render.TemplateData(msg))
	if err != nil {
		return err
	}

	body, err := resolvePayload(rendered)
	if err != nil {
		return err
	}

	form := url.Values{}
	form.Set("To", cfg.to)
	if cfg.from != "" {
		form.Set("From", cfg.from)
	} else {
		form.Set("MessagingServiceSid", cfg.messagingServiceSID)
	}
	form.Set("Body", body)

	creds := base64.StdEncoding.EncodeToString([]byte(cfg.authUser + ":" + cfg.authToken))
	result, err := c.wrapper.Send(ctx, transport.Request{
		URL: cfg.target,
		Headers: map[string]string{
			"Content-Type":  "application/x-www-form-urlencoded",
			"Accept":        "application/json",
			"User-Agent":    render.DefaultUserAgent,
			"Authorization": "Basic " + creds,
		},
		Body:    []byte(form.Encode()),
		Secrets: []string{cfg.authToken},
		// POST /Messages.json does not accept Idempotency-Key.
		RetryOnlyIfUnsent: true,
	})
	if err != nil {
		return fmt.Errorf("failed to send twilio notification: %w", err)
	}
	// An incomplete body counts as accepted: an error would invite a duplicate SMS.
	if !result.ResponseBodyIncomplete && isRejection(result.ResponseBody) {
		return errors.New("twilio rejected the notification (message failed or error_code was set)")
	}
	return nil
}

func resolvePayload(rendered string) (string, error) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(rendered), &raw); err != nil {
		return "", fmt.Errorf("invalid JSON payload: %w", err)
	}
	if raw == nil {
		return "", errors.New("twilio payload must be a JSON object")
	}

	keys := slices.Sorted(maps.Keys(raw))
	for _, key := range keys {
		if !allowedPayloadKeys[key] {
			return "", fmt.Errorf("twilio payload key %q is not allowed (allowed: %s)", key, allowedPayloadKeyList)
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
			return "", fmt.Errorf("twilio payload %q must be a string", key)
		}
		payload[key] = s
	}

	rawBody, hasBody := payload["body"]
	text, hasMessage := payload["message"]
	switch {
	case hasBody && hasMessage:
		return "", errors.New(`twilio payload must not set both "body" and "message"`)
	case !hasBody && !hasMessage:
		return "", errors.New("twilio payload must include a 'body' or 'message' field")
	}

	effectiveTitle := payload["title"]
	if strings.TrimSpace(effectiveTitle) == "" {
		effectiveTitle = ""
	}

	var body string
	if hasBody {
		body = rawBody
	} else {
		body = render.MessageWithTitle(text, effectiveTitle, 0).(string)
	}

	if strings.TrimSpace(body) == "" {
		return "", errors.New("twilio message body is empty")
	}
	if utf16Len(body) > maxBodyUnits {
		return "", errors.New("twilio message body exceeds 1600 UTF-16 code units")
	}
	return body, nil
}

func isValidTo(s string) bool {
	if rest, ok := strings.CutPrefix(s, whatsappPrefix); ok {
		return e164Pattern.MatchString(rest)
	}
	return e164Pattern.MatchString(s)
}

func isValidFrom(s string) bool {
	if isValidTo(s) || shortCodePattern.MatchString(s) {
		return true
	}
	return alphanumericSenderPattern.MatchString(s) && hasASCIILetter(s)
}

func hasASCIILetter(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			return true
		}
	}
	return false
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}

func utf16Len(s string) int {
	units := 0
	for _, r := range s {
		units += utf16.RuneLen(r)
	}
	return units
}

func isRejection(body []byte) bool {
	var response map[string]json.RawMessage
	if json.Unmarshal(body, &response) != nil {
		return false
	}
	if raw, ok := response["error_code"]; ok {
		var code int
		if json.Unmarshal(raw, &code) == nil {
			if code != 0 {
				return true
			}
		} else {
			var codeStr string
			if json.Unmarshal(raw, &codeStr) == nil {
				if code, err := strconv.Atoi(strings.TrimSpace(codeStr)); err == nil && code != 0 {
					return true
				}
			}
		}
	}
	var status string
	if json.Unmarshal(response["status"], &status) == nil {
		switch strings.ToLower(strings.TrimSpace(status)) {
		case "failed", "undelivered":
			return true
		}
	}
	return false
}
