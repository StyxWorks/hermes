# Twilio

`providers/twilio` sends SMS (and WhatsApp-prefixed) notifications to a single recipient via
[Twilio](https://www.twilio.com)'s Programmable Messaging REST API
(`POST <base_url>/2010-04-01/Accounts/{AccountSID}/Messages.json`). It uses only the Go standard
library, so it lives in the root module and is included in `providers/all`.

What this page says about Twilio's side comes from Twilio's Programmable Messaging REST API
documentation. The provider has not been verified against a live Twilio account, regional
data-residency endpoint, or WhatsApp sender.

## Config

| Field (`Config` / registry key) | Go / registry type | Required | Flags | Description |
|---|---|---|---|---|
| `transport` (registry only) | `*transport.Wrapper` / `InputObject` | Yes | `Required`, `HostProvided` | Shared HTTP dispatch wrapper supplied by the host application. |
| `AccountSID` / `account_sid` | `string` / `InputString` | Yes | `Required`, `Destination` | Twilio Account SID (`AC` followed by 32 hex characters). Placed in the request URL path, and used as the HTTP Basic Auth username when `APIKeySID` is empty. |
| `AuthToken` / `auth_token` | `string` / `InputString` | Yes | `Required`, `Secret` | Twilio Account Auth Token when `APIKeySID` is empty, or the matching API Key Secret when `APIKeySID` is set (HTTP Basic Auth password). Sent only in the `Authorization` header. Must not contain control characters. |
| `APIKeySID` / `api_key_sid` | `string` / `InputString` | No | `Advanced` | Optional Twilio API Key SID (`SK` followed by 32 hex characters) for least-privilege authentication. When set, it is used as the HTTP Basic Auth username and `AuthToken` must hold the matching API Key Secret; `AccountSID` is still used in the request URL path. |
| `From` / `from` | `string` / `InputString` | One of `From`/`MessagingServiceSID` | `Destination` | Sender identity: E.164 phone number, `whatsapp:`-prefixed E.164 number, 3–7 digit short code, or 1–11 character alphanumeric sender ID. Mutually exclusive with `MessagingServiceSID`. Must not contain control characters. |
| `MessagingServiceSID` / `messaging_service_sid` | `string` / `InputString` | One of `From`/`MessagingServiceSID` | `Destination` | Twilio Messaging Service SID (`MG` followed by 32 hex characters). Mutually exclusive with `From`. Accepted with either plain E.164 or `whatsapp:`-prefixed `To`. |
| `To` / `to` | `string` / `InputString` | Yes | `Required`, `Destination` | Single recipient: an E.164 phone number or a `whatsapp:`-prefixed E.164 number. When `From` is set, `From` and `To` must both use or both omit the `whatsapp:` prefix. Must not contain control characters. |
| `BaseURL` / `base_url` | `string` / `InputURL` | No | `Destination`, `Advanced` | Overrides Twilio's API base (default `https://api.twilio.com`) — for example a regional data-residency endpoint such as `https://api.dublin.ie1.twilio.com`, a proxy, or a test server. Must be `http` or `https` with a host and without userinfo, a query, or a fragment. Credentials are sent to it. |
| `Template` / `template` | `string` / `InputSelect` | No | `Advanced` | Intermediate JSON payload shape rendered into the form `Body`: `"minimal"`, `"detailed"`, or `"custom"`. Unset, `"custom"`, or any other value uses `CustomTemplate` if non-empty, and otherwise the minimal payload. `"detailed"` renders the same fields as `"minimal"`. |
| `CustomTemplate` / `custom_template` | `string` / `InputMultiline` | No | `Advanced` | Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`. Must render a JSON object with allowlisted keys only. See [Custom templates](#custom-templates). |

Surrounding whitespace is trimmed from `AccountSID`, `AuthToken`, `APIKeySID`, `From`,
`MessagingServiceSID`, `To`, and `BaseURL`. `Template` and `CustomTemplate` are not trimmed.

## Usage

SMS with `From` (typed constructor):

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := twilio.New(twilio.Config{
	AccountSID: "AC00000000000000000000000000000000",
	AuthToken:  os.Getenv("TWILIO_AUTH_TOKEN"), // load from your secret store
	From:       "+15550100100",
	To:         "+15550100199",
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Deploy finished",
	Body:  "api v1.4.2 is live",
})
if err != nil {
	// Errors never contain AuthToken, but do not print Config itself.
	log.Printf("send via Twilio: %v", err)
}
```

SMS with `MessagingServiceSID` and `APIKeySID` (typed constructor — `AuthToken` holds the matching
API Key Secret):

```go
sender := twilio.New(twilio.Config{
	AccountSID:          "AC00000000000000000000000000000000",
	APIKeySID:           "SK00000000000000000000000000000000",
	AuthToken:           os.Getenv("TWILIO_AUTH_TOKEN"),
	MessagingServiceSID: "MG00000000000000000000000000000000",
	To:                  "+15550100199",
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk warning",
	Body:  "/var is 92% full",
})
```

WhatsApp (typed constructor — both `From` and `To` must carry the lowercase `whatsapp:` prefix;
`MessagingServiceSID` accepts either plain E.164 or `whatsapp:`-prefixed `To`):

```go
sender := twilio.New(twilio.Config{
	AccountSID: "AC00000000000000000000000000000000",
	AuthToken:  os.Getenv("TWILIO_AUTH_TOKEN"),
	From:       "whatsapp:+15550100100",
	To:         "whatsapp:+15550100199",
}, wrapper)
```

Regional data-residency `BaseURL` (typed constructor — requires credentials created in that
region):

```go
sender := twilio.New(twilio.Config{
	AccountSID: "AC00000000000000000000000000000000",
	AuthToken:  os.Getenv("TWILIO_AUTH_TOKEN"),
	From:       "+15550100100",
	To:         "+15550100199",
	BaseURL:    "https://api.dublin.ie1.twilio.com",
}, wrapper)
```

Registry form:

```go
sender, err := notify.New("twilio", map[string]any{
	"transport":   wrapper,
	"account_sid": "AC00000000000000000000000000000000",
	"auth_token":  os.Getenv("TWILIO_AUTH_TOKEN"),
	"from":        "+15550100100",
	"to":          "+15550100199",
})
```

The other registry keys are `api_key_sid`, `messaging_service_sid`, `base_url`, `template`, and
`custom_template`, all strings.

## Payload and message rules

`Send` encodes the request body as `application/x-www-form-urlencoded` and sends
`Accept: application/json`, `User-Agent: notify-transport/1.0`, and
`Authorization: Basic <base64(user:auth_token)>` (where `user` is `APIKeySID` when set, otherwise
`AccountSID`) to `<base_url>/2010-04-01/Accounts/{AccountSID}/Messages.json`. Trailing slashes on
`BaseURL` are stripped, and percent-escaped proxy sub-paths are preserved without double-encoding.

Form parameters:

- `To`: `Config.To` (`+` encodes as `%2B`, and `:` in `whatsapp:` encodes as `%3A`).
- `From`: `Config.From` (sent only when `From` is set).
- `MessagingServiceSid`: `Config.MessagingServiceSID` (sent only when `MessagingServiceSID` is set).
- `Body`: composed message text.

### Sender and recipient formats

- **E.164 phone number (`To`, `From`):** `+` followed by 7–15 digits starting with `1`–`9`
  (`^\+[1-9][0-9]{6,14}$`). The 7-digit minimum is a typo guard (ITU-T E.164 defines a 15-digit
  maximum without a universal 7-digit floor).
- **WhatsApp prefix (`To`, `From`):** lowercase `whatsapp:` followed by an E.164 number. When
  `From` is set, `From` and `To` must both use or both omit `whatsapp:`. With `MessagingServiceSID`,
  `To` may use either form because a Messaging Service pool can hold either sender type.
- **Short code (`From` only):** 3–7 ASCII digits (`^[0-9]{3,7}$`).
- **Alphanumeric sender ID (`From` only):** 1–11 characters matching `[A-Za-z0-9 +_&.-]` containing
  at least one ASCII letter (`A`–`Z` or `a`–`z`). Note that `.` is not supported in all countries,
  and alphanumeric sender IDs are not supported in some countries (including the US and Canada) or on
  WhatsApp; Twilio enforces country eligibility.
- **SIDs:** `AccountSID` is `AC` + 32 hex chars, `APIKeySID` is `SK` + 32 hex chars, and
  `MessagingServiceSID` is `MG` + 32 hex chars (upper- or lowercase hex accepted). `AuthToken` has no
  length or character-set restriction beyond being non-empty and free of control characters.

### Title, length limit, and segmentation

- A whitespace-only `title` is normalized to empty before combining with `message`, so no leading
  `\n` is prepended.
- When `"message"` is used, `title` and `message` are combined as `"title\nmessage"` when both are
  non-empty, `"title"` when `message` is empty, and `"message"` when `title` is empty.
- When a custom template sets `"body"`, that string is sent verbatim without prepending `title`.
- If the final `body` is blank (`strings.TrimSpace(body) == ""`), `Send` returns
  `twilio message body is empty` without making an HTTP request.
- **1,600 UTF-16 code-unit limit (no silent truncation):** `Send` counts UTF-16 code units across
  the composed `Body` (non-BMP emoji count as 2 units; invalid UTF-8 bytes are replaced with U+FFFD
  and count as 1). If the count exceeds 1,600, `Send` returns
  `twilio message body exceeds 1600 UTF-16 code units` without sending a request. Even 1,600
  4-byte UTF-8 characters percent-encode to ~19 KiB, well within `transport.MaxRequestBodyBytes`
  (256 KiB).
- **SMS segmentation and billing:** Twilio splits outbound SMS into billable segments —
  160 septets for a single GSM-7 segment (153 septets per concatenated segment), or 70 UTF-16 code
  units for a single UCS-2 segment (67 per concatenated segment) when non-GSM characters or emoji are
  present. GSM-7 extension characters (`^`, `{`, `}`, `\`, `[`, `~`, `]`, `|`, `€`) consume 2
  septets each toward the 160/153-septet segment limits. Twilio recommends keeping SMS messages to
  320 characters or fewer for deliverability and cost control.

## Custom templates

The built-in `minimal` and `detailed` templates are deliberately identical — both render only
`"message"` and (when non-empty) `"title"` — so `Message.Data`, `Message.EventType`, and
`Message.Timestamp` are never sent over SMS by default.

A custom template receives `.Title`, `.Message` (`Message.Body`), `.Time`, `.EventType`, and
`.Data`, plus the `toJSON` helper, within the shared [template limits](../INTEGRATION.md#template-limits).
It must render a non-null JSON object (`invalid JSON payload: ...` for non-JSON;
`twilio payload must be a JSON object` for JSON `null`).

```go
const twilioTemplate = `{"body": {{toJSON (printf "[%s] %s" .EventType .Message)}}}`

sender := twilio.New(twilio.Config{
	AccountSID:     "AC00000000000000000000000000000000",
	AuthToken:      os.Getenv("TWILIO_AUTH_TOKEN"),
	From:           "+15550100100",
	To:             "+15550100199",
	Template:       "custom",
	CustomTemplate: twilioTemplate,
}, wrapper)
```

| Key | Behaviour |
|---|---|
| `body` | Sent verbatim as the form `Body` without prepending `title`. Cannot be set with `message`. |
| `message` | Combined with `title` per [Title, length limit, and segmentation](#title-length-limit-and-segmentation). Cannot be set with `body`. |
| `title` | Optional string prepended to `message` when `message` is used. Ignored when `body` is used. |

- JSON `null` is treated as unset; any other non-string value for an allowed key returns
  `twilio payload "<key>" must be a string`.
- Any key outside `body`, `message`, and `title` (including routing and media keys such as `to`,
  `from`, `messaging_service_sid`, `media_url`, and `status_callback`) is rejected without sending a
  request; the error names the first disallowed key in sorted order:
  `twilio payload key "<key>" is not allowed (allowed: body, message, title)`.
- Setting both `body` and `message` returns `twilio payload must not set both "body" and "message"`.
- Setting neither (both absent or `null`) returns
  `twilio payload must include a 'body' or 'message' field`.

## Response check

Twilio normally answers an accepted request with HTTP `201 Created` (any 2xx status is treated as
accepted unless rejected below). A status such as `"queued"` means Twilio accepted the message for
asynchronous delivery; it does not confirm handset receipt (`StatusCallback` delivery-receipt
webhooks are out of scope).

A non-2xx HTTP status is an error (`failed to send twilio notification: ...`).

A 2xx response returns an error only if its complete JSON body is a JSON object where either:

- `"error_code"` is a non-zero integer (e.g. `30007`) or a numeric string whose trimmed value parses
  via `strconv.Atoi` to a non-zero integer (e.g. `"30007"`), or
- `"status"` (trimmed, ignoring case) is `"failed"` or `"undelivered"`.

In either case `Send` returns the fixed error
`twilio rejected the notification (message failed or error_code was set)` — it never echoes
`error_message` or any response body text, which may contain recipient phone numbers. Anything else
on a 2xx — including an empty body, `{}`, non-object JSON, `{"sid":"SM..."}`,
`{"status":"queued","error_code":null}`, `{"status":"accepted"}`, `{"error_code":0}`,
`{"error_code":"0"}`, `{"error_code":""}`, `{"error_code":"foo"}`, or `{"error_code":false}` —
returns `nil`.

Twilio documents `error_code` as a nullable integer and advises against relying on `error_code` or
`error_message` for core programmatic control flow. This check is a conservative best-effort guard
on terminal failure fields only.

**A rejection can be missed.** If a 2xx response body exceeds `transport.MaxResponseBodyBytes`
(1 MiB) or cannot be read to its end, `Result.ResponseBodyIncomplete` is true and `Send` returns
`nil`, treating the message as accepted so callers do not retry and send a duplicate billable SMS.

## Retries, errors, and rate limits

Because `POST /Messages.json` does not accept an `Idempotency-Key` header
(`I-Twilio-Idempotency-Token` is outbound on Twilio webhooks, not inbound on `Messages.json`), `Send`
sets `transport.Request.RetryOnlyIfUnsent: true`:

- **Retried:** only a failed dial before request headers are written (`*net.OpError` with
  `Op == "dial"`) and HTTP `429 Too Many Requests` (Twilio error `20429`), up to
  `RetryPolicy.MaxAttempts` (default 3, 200 ms base delay capped at 2 s plus jitter).
- **Not retried:** HTTP `5xx`, client timeouts, dropped connections after write, and anything after
  a followed redirect.
- An error does not prove that no SMS was accepted or billed; calling `Send` again may send a
  duplicate message.
- **`Retry-After` and `Twilio-Concurrent-Requests` are not honoured:** neither header controls the
  retry delay, and this provider performs no client-side rate limiting or concurrency throttling.
- **Error hints:** `transport` extracts Twilio's `"message"` field (checked after `"description"`,
  before `"error"`, `"error_description"`, and `"msg"`), so an error like
  `{"code":21211,"message":"invalid_payload"}` surfaces as
  `failed to send twilio notification: provider returned status 400: invalid_payload`.
- **Secret and form-body redaction:** `AuthToken` is passed in `Request.Secrets` (catching values
  shorter than 8 characters on word boundaries). `transport` also filters runs of 8 or more
  consecutive characters matching:
  - the `Authorization: Basic` header and its decoded `user:password` string (`AccountSID` or
    `APIKeySID`, and `AuthToken`),
  - form-body values (`application/x-www-form-urlencoded`) as sent and as decoded
    whitespace-separated words (`+` is replaced with space before percent-decoding, so
    `%2B15550100199` decodes back to `+15550100199`) — covering E.164 `To`/`From` numbers,
    `MessagingServiceSID`, and 8+ character words from `Body`, and
  - URL path segments — covering the 34-character `AccountSID`, and also `2010-04-01` (10 chars),
    `Accounts` (8 chars), and `Messages.json` (13 chars).

  An error hint containing any of those is reduced to status-only (`provider returned status 400`);
  shorter substrings such as `"Account"` (7 chars) remain visible. See
  [SECURITY.md](../../SECURITY.md#scope) for the limits of secret redaction.
- **Context cancellation:** handled by `transport.Wrapper.Send`; errors match `context.Canceled` or
  `context.DeadlineExceeded` unless a 2xx status has already arrived.

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns the same error for
a client constructed with `twilio.New`. Error messages are fixed strings and never quote configured
values.

- `transport` (registry only): `twilio: config["transport"] must be a non-nil *transport.Wrapper`
  (wrong Go types for other settings are also rejected by `notify.New` only).
- `base_url`:
  - `twilio dispatch URL validation failed: invalid hostname`
  - `twilio base URL must use http or https`
  - `twilio base URL must not contain userinfo, a query or a fragment`
- `account_sid`:
  - `twilio account SID is not configured`
  - `twilio account SID must be "AC" followed by 32 hex characters`
- `auth_token`:
  - `twilio auth token is not configured`
  - `twilio auth token must not contain control characters`
- `api_key_sid`:
  - `twilio API key SID must be "SK" followed by 32 hex characters`
- `from`:
  - `twilio: either from or messaging_service_sid must be configured`
  - `twilio: messaging_service_sid must not be set when from is set`
  - `twilio from must not contain control characters`
  - `twilio from must be an E.164 number, whatsapp: E.164 number, short code, or alphanumeric sender ID`
- `messaging_service_sid`:
  - `twilio messaging service SID must be "MG" followed by 32 hex characters`
- `to`:
  - `twilio to is not configured`
  - `twilio to must not contain control characters`
  - `twilio to must be an E.164 number or whatsapp: E.164 number`
  - `twilio to and from must both use or both omit the "whatsapp:" prefix`

Templates are not parsed or validated until `Send`.

## Notes / caveats

- **Billable SMS and duplicate risk:** every accepted request can incur Twilio and carrier charges,
  and because `Messages.json` has no `Idempotency-Key`, an error after sending (timeout, `5xx`, or
  dropped connection) does not prove nothing was accepted or billed. Calling `Send` again may send a
  duplicate billable SMS.
- **Regional data-residency endpoints:** Twilio's regional endpoints follow
  `https://api.<edge>.<region>.twilio.com` (for example `https://api.dublin.ie1.twilio.com` and
  `https://api.sydney.au1.twilio.com`) and require region-specific credentials. The legacy
  `api.ie1.twilio.com` and `api.au1.twilio.com` endpoints are retired.
- **`BaseURL` HTTPS and SSRF policy:** `AccountSID` (or `APIKeySID`) and `AuthToken` are sent in
  the `Authorization: Basic` header to `BaseURL`, which passes through `transport.Wrapper`'s
  `URLValidator`. Point `BaseURL` only at a trusted `https://` host — plain `http://` sends Basic
  Auth credentials unencrypted. Reaching a local proxy or test server over plain HTTP or a private
  network requires `transport.WithAllowHTTP(true)`, `transport.WithURLValidator`, and/or
  `transport.WithClientFactory` with [`transport.NewDialer`](../INTEGRATION.md#guarded-dialer); see
  ["Bringing your own SSRF policy"](../../README.md#bringing-your-own-ssrf-policy).
- **Alphanumeric sender ID country limits:** country-level rules (for example, alphanumeric sender
  IDs are not supported in the US or Canada, and `.` is not supported in all countries) are not
  checked offline; Twilio enforces them.
- **`AccountSID` and `APIKeySID` are `Secret: false`:** Twilio treats both SIDs as identifiers
  rather than secrets, so only `auth_token` carries `Secret: true` (`account_sid` is
  `Destination: true` because it selects the URL path; `api_key_sid` is `Advanced: true`).
  `transport` still redacts both from error hints via URL-path and Basic Auth 8-character run
  matching. Prefer a least-privilege API Key (`APIKeySID` with its secret in `AuthToken`) over the
  Account Auth Token.
- **Out of scope:** `StatusCallback` delivery-receipt webhooks, MMS (`MediaUrl`), voice calls,
  scheduled messages, Content API templates, Verify, multi-recipient fan-out in one `Client`, and
  client-side rate limiting are not supported.
- **Redirects:** only same-origin `307`/`308` redirects (or an `http` to `https` upgrade on default
  ports) are followed; see [Redirects](../INTEGRATION.md#redirects).
- **Not verified live:** wire behaviour is derived from Twilio's REST API documentation and has not
  been verified against a live Twilio account, regional endpoint, or WhatsApp sender.
