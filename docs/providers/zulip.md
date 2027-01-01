# Zulip

`providers/zulip` sends notifications to a [Zulip](https://zulip.com) channel (formerly "stream")
or direct message recipients via `POST <base_url>/api/v1/messages`. It uses only the Go standard
library, so it lives in the root module and is included in `providers/all`.

What this page says about Zulip's side comes from
[Zulip's REST API documentation](https://zulip.com/api/send-message). The provider has not been
verified against a live Zulip Cloud or self-hosted server.

## Config

| Field (`Config` / registry key) | Go / registry type | Required | Flags | Description |
|---|---|---|---|---|
| `transport` (registry only) | `*transport.Wrapper` / `InputObject` | Yes | `Required`, `HostProvided` | Shared HTTP dispatch wrapper supplied by the host application. |
| `BaseURL` / `base_url` | `string` / `InputURL` | Yes | `Required`, `Destination` | Root URL of the Zulip server, e.g. `https://acme.zulipchat.com` or `https://zulip.example.com` (a sub-path is allowed). `/api/v1/messages` is appended. Must be `http` or `https` with a host; userinfo, query and fragment are rejected. |
| `BotEmail` / `bot_email` | `string` / `InputString` | Yes | `Required` | Email address of the Zulip bot (HTTP Basic Auth username). Must not contain `:` or control characters. |
| `APIKey` / `api_key` | `string` / `InputString` | Yes | `Required`, `Secret` | Zulip bot API key (HTTP Basic Auth password). Sent only in the `Authorization` header. Must not contain control characters. |
| `Channel` / `channel` | `string` / `InputString` | One of `Channel`/`Recipients` | `Destination` | Destination channel (formerly "stream") name or positive integer channel ID, e.g. `"alerts"` or `"42"`. Sends `type=stream`. Mutually exclusive with `Recipients`. Must not contain control characters. |
| `Recipients` / `recipients` | `[]string` / `InputList` | One of `Channel`/`Recipients` | `Destination` | User email addresses or positive integer user IDs for a direct message (`type=direct`, Zulip Server 7.0+). In the registry, accepts `[]string` or `[]any` of strings. All entries must be either emails or IDs, not mixed. Mutually exclusive with `Channel`. |
| `Topic` / `topic` | `string` / `InputString` | No | `Destination` | Fixed topic name for channel messages. When non-empty in channel mode, overrides any template `"topic"`. Must not contain control characters (checked even in direct-message mode). Ignored when sending direct messages. |
| `Template` / `template` | `string` / `InputSelect` | No | `Advanced`, `Destination` | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if non-empty, and otherwise the minimal payload. `"detailed"` renders the same fields as `"minimal"`. |
| `CustomTemplate` / `custom_template` | `string` / `InputMultiline` | No | `Advanced`, `Destination` | Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`. Must render a JSON object with allowlisted keys only. See [Custom templates](#custom-templates). |

Surrounding whitespace is trimmed from `BaseURL`, `BotEmail`, `APIKey`, `Channel`, each entry of
`Recipients`, and `Topic`. An empty non-nil `[]string{}` for `Recipients` beside `Channel` is
treated as unset.

## Usage

Channel message (typed constructor):

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := zulip.New(zulip.Config{
	BaseURL:  "https://zulip.example.com",
	BotEmail: "alerts-bot@zulip.example.com",
	APIKey:   os.Getenv("ZULIP_API_KEY"), // such as "not-a-real-api-key"; load from your secret store
	Channel:  "alerts",
	Topic:    "Deployments",
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Deploy finished",
	Body:  "api v1.4.2 is live",
})
if err != nil {
	// Errors never contain APIKey, but do not print Config itself.
	log.Printf("send to Zulip: %v", err)
}
```

Direct message (typed constructor, Zulip Server 7.0+):

```go
sender := zulip.New(zulip.Config{
	BaseURL:    "https://zulip.example.com",
	BotEmail:   "alerts-bot@zulip.example.com",
	APIKey:     os.Getenv("ZULIP_API_KEY"),
	Recipients: []string{"ops@zulip.example.com"},
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk warning",
	Body:  "/var is 92% full",
})
```

Channel message (registry form):

```go
sender, err := notify.New("zulip", map[string]any{
	"transport": wrapper,
	"base_url":  "https://zulip.example.com",
	"bot_email": "alerts-bot@zulip.example.com",
	"api_key":   os.Getenv("ZULIP_API_KEY"),
	"channel":   "alerts",
	"topic":     "Deployments",
})
```

Direct message (registry form):

```go
sender, err := notify.New("zulip", map[string]any{
	"transport":  wrapper,
	"base_url":   "https://zulip.example.com",
	"bot_email":  "alerts-bot@zulip.example.com",
	"api_key":    os.Getenv("ZULIP_API_KEY"),
	"recipients": []string{"ops@zulip.example.com"},
})
```

The other registry keys are `template` and `custom_template`, both strings.

## Payload and topic rules

`Send` encodes the request body as `application/x-www-form-urlencoded` and sends `Accept:
application/json`, `User-Agent: notify-transport/1.0`, and `Authorization: Basic
<base64(bot_email:api_key)>` to `<base_url>/api/v1/messages` (preserving percent-escaped sub-paths
without double-encoding).

| Mode | `type` | `to` | `topic` |
|---|---|---|---|
| Channel (`Channel` set) | `"stream"` | Unquoted positive base-10 `int64` ID (e.g. `42`) if `Channel` matches `^[1-9][0-9]*$` and fits in `int64`; otherwise a JSON-encoded string (e.g. `"alerts"`, `"true"`, `"null"`, `"1.5"`, `"[a,b]"`, `"0"`, `"007"`). | Resolved as below. |
| Direct message (`Recipients` set) | `"direct"` | JSON array of `int64` user IDs (e.g. `[9,10]`) or email strings (e.g. `["ops@example.com"]`). Mixing IDs and emails is rejected. | Omitted, even if `Config.Topic` is set. |

### Topic and content resolution

- A whitespace-only `title` is normalized to empty before combining with `message`, so no leading
  blank line is prepended in direct-message mode or when a fixed or template topic is used.
- When `Config.Topic` is non-empty in channel mode, it overrides any `"topic"` rendered by a custom
  template.
- When `Config.Topic` is empty in channel mode and a custom template sets `"topic"`, that value is
  used. Control characters in a template `"topic"` are rejected only when it is actually used
  (channel mode with empty `Config.Topic`).
- When neither `Config.Topic` nor a template `"topic"` is set in channel mode, `topic` is derived
  from `title` if it yields a non-empty topic, and otherwise from `message` (or `content` when
  `"content"` is used):
  1. Split on `\r\n`, `\r`, and `\n`.
  2. In each line, replace `\t` with `' '`, strip all remaining Unicode control characters, and trim
     whitespace.
  3. Take the first non-empty sanitized line and cut it to 60 Unicode code points, trimming any
     trailing whitespace created by the cut.
- When `"message"` is used and the topic was derived:
  - If `title` is non-empty and the derived topic equals the trimmed `title` (single-line, no
    control characters removed, 60 code points or fewer), `content` is `message` (or `title` if
    `message` is blank) so the title is not repeated.
  - If sanitization, multi-line splitting, or the 60-code-point cut altered the trimmed `title`,
    `title` is preserved in `content` as `title + "\n" + message` (or `title` alone if `message` is
    blank).
- When a custom template sets `"content"`, that string is sent verbatim without prepending `title`.
- If the final `content` is blank (`strings.TrimSpace(content) == ""`), `Send` returns
  `zulip message content is empty` without making an HTTP request.
- In channel mode, if no non-empty sanitized `topic` could be derived (for example, a
  control-character-only message), `Send` returns `zulip topic is empty` without making an HTTP
  request.
- Explicit `Config.Topic` values and `content` are never silently truncated because Zulip's
  `max_topic_length` and `max_message_length` limits are server-configurable.
  `transport.MaxRequestBodyBytes` (256 KiB) bounds the total outbound request body.

## Custom templates

The built-in `minimal` and `detailed` templates are deliberately identical — both render only
`"message"` and (when non-empty) `"title"` — so `Message.Data`, `Message.EventType`, and
`Message.Timestamp` are never leaked into a Zulip channel or direct message by default.

A custom template receives `.Title`, `.Message` (`Message.Body`), `.Time`, `.EventType`, and
`.Data`, plus the `toJSON` helper, within the shared [template limits](../INTEGRATION.md#template-limits).
It must render a non-null JSON object.

```go
const zulipTemplate = `{
	"topic": {{toJSON (printf "Alerts: %s" .EventType)}},
	"content": {{toJSON (printf "**%s**\n%s" .Title .Message)}}
}`

sender := zulip.New(zulip.Config{
	BaseURL:        "https://zulip.example.com",
	BotEmail:       "alerts-bot@zulip.example.com",
	APIKey:         os.Getenv("ZULIP_API_KEY"),
	Channel:        "alerts",
	Template:       "custom",
	CustomTemplate: zulipTemplate,
}, wrapper)
```

| Key | Behaviour |
|---|---|
| `content` | Sent as Zulip Markdown verbatim without prepending `title`. Cannot be set with `message`. |
| `message` | Combined with `title` per [Topic and content resolution](#topic-and-content-resolution). Cannot be set with `content`. |
| `title` | Optional string used for topic derivation and prepending when `message` is used. |
| `topic` | Optional string choosing the channel thread when `Config.Topic` is empty. Overridden by a non-empty `Config.Topic`; ignored for direct messages. |

- JSON `null` is treated as unset; any other non-string value for an allowed key returns
  `zulip payload "<key>" must be a string`.
- Any key outside `content`, `message`, `title`, and `topic` (including `type`, `to`, `channel`,
  `recipients`, and `body`) is rejected without sending a request; the error names the first
  disallowed key in sorted order:
  `zulip payload key "<key>" is not allowed (allowed: content, message, title, topic)`.
- `type` and `to` can never be set by a template.
- Setting both `content` and `message` returns `zulip payload must not set both "content" and "message"`.
- Setting neither (both absent or `null`) returns `zulip payload must include a 'content' or 'message' field`.

## Response check

A non-2xx HTTP status is an error (`failed to send zulip notification: ...`).

A 2xx response returns an error only if its complete JSON body is a JSON object whose `"result"`
field is a non-empty string other than `"success"` (ignoring case):
`zulip rejected the notification (result was not "success")`. The error never echoes the server's
`"msg"` or other response text. Anything else on a 2xx — including an empty body, `{}`,
`{"result":"success","msg":"","id":1}`, `{"result":""}`, `{"result":null}`, a non-string
`"result"`, or non-JSON — returns `nil`.

**A rejection can be missed.** If a 2xx response body exceeds `transport.MaxResponseBodyBytes`
(1 MiB) or cannot be read to its end, `Result.ResponseBodyIncomplete` is true and `Send` returns
`nil`, treating the message as delivered so callers do not retry and post a duplicate message.

## Retries, errors, and rate limits

Because `POST /api/v1/messages` is not idempotent on Zulip servers before 14.0 (this provider does
not send `Idempotency-Key` in v1), `Send` sets `transport.Request.RetryOnlyIfUnsent: true`:

- **Retried:** only a failed dial before request headers are written (`*net.OpError` with
  `Op == "dial"`) and HTTP `429 Too Many Requests`, up to `RetryPolicy.MaxAttempts` (default 3,
  200 ms base delay capped at 2 s plus jitter).
- **Not retried:** HTTP `5xx`, client timeouts, dropped connections after write, and anything after
  a followed redirect.
- An error does not prove that nothing was delivered; calling `Send` again may post a duplicate
  message.
- **`Retry-After` is not honoured:** neither the HTTP `Retry-After` header nor Zulip's JSON
  `"retry-after"` field controls the retry delay.
- **Rate limits:** Zulip defaults to 200 requests per minute per user (configurable per server).
  Each retry counts as a request, and this provider performs no client-side rate limiting.
- **Error hints:** `transport` extracts Zulip's `"msg"` field (after checking `"description"`,
  `"message"`, `"error"`, and `"error_description"`), so errors like
  `{"result":"error","msg":"Stream 'alerts' does not exist","code":"STREAM_DOES_NOT_EXIST"}` surface
  as `failed to send zulip notification: provider returned status 400: Stream 'alerts' does not exist`.
  The excerpt is withheld (leaving only the status) when it contains `APIKey` (passed in
  `Request.Secrets`, catching keys shorter than 8 characters on word boundaries) or shares 8 or more
  consecutive characters with a secret in the request (including the `Authorization: Basic` header,
  its decoded `bot_email:api_key` string, and form-body values). Because Zulip sends
  `application/x-www-form-urlencoded`, `transport`'s form-body secret redactor treats form values of
  8 or more characters as potential secrets, so a `"msg"` that echoes one (for example, a longer
  channel name like `"production"` in `"Stream 'production' does not exist"`) may be reduced to
  status-only, while shorter names like `"alerts"` remain visible. See
  [SECURITY.md](../../SECURITY.md#scope) for the limits of secret redaction.
- **Context cancellation:** handled by `transport.Wrapper.Send`; errors match `context.Canceled` or
  `context.DeadlineExceeded` unless a 2xx status has already arrived.

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns the same error for
a client constructed with `zulip.New`. Error messages are fixed strings and never quote configured
values.

- `transport` (registry only): `zulip: config["transport"] must be a non-nil *transport.Wrapper`
  (wrong Go types for other settings are also rejected by `notify.New` only).
- `base_url`:
  - `zulip base URL is not configured`
  - `zulip base URL is invalid`
  - `zulip base URL must use http or https`
  - `zulip base URL must not contain userinfo, a query or a fragment`
- `bot_email`:
  - `zulip bot email is not configured`
  - `zulip bot email must not contain ':' or control characters`
- `api_key`:
  - `zulip API key is not configured`
  - `zulip API key must not contain control characters`
- `channel`:
  - `zulip: either channel or recipients must be configured`
  - `zulip: recipients must not be set when channel is set`
  - `zulip channel must not contain control characters`
- `recipients`:
  - `zulip: recipients must not contain an empty value`
  - `zulip recipients must not contain control characters`
  - `zulip recipients must be positive integer user IDs or email addresses`
  - `zulip recipients must be either all user IDs or all email addresses`
- `topic`:
  - `zulip topic must not contain control characters`

Templates are not parsed or validated until `Send`.

## Notes / caveats

- **Zulip 7.0+ for direct messages:** direct messages send `type=direct`, introduced in Zulip
  Server 7.0 (feature level 174). Channel messages send `type=stream`, which works on all Zulip
  server versions.
- **Numeric vs. named channels:** a positive integer `Channel` like `"42"` is sent unquoted as a
  channel ID. Any other string (including `"0"`, `"007"`, `"true"`, `"false"`, `"null"`, `"1.5"`,
  and `"[a,b]"`) is JSON-encoded so Zulip treats it as a channel name rather than a JSON literal.
- **Self-hosted and private-network servers:** `BaseURL` passes through `transport.Wrapper`'s
  `URLValidator`. The built-in `DefaultURLValidator` requires `https://` and blocks private,
  loopback, link-local, and cloud-metadata addresses. To reach a self-hosted Zulip server over plain
  HTTP or on a private network, supply `transport.WithAllowHTTP(true)`,
  `transport.WithURLValidator`, and/or `transport.WithClientFactory` with
  [`transport.NewDialer`](../INTEGRATION.md#guarded-dialer); see
  ["Bringing your own SSRF policy"](../../README.md#bringing-your-own-ssrf-policy).
- **Credentials in `Authorization: Basic`:** `BotEmail` and `APIKey` are sent in the
  `Authorization: Basic` header to `BaseURL`, never in the URL or request body. Point `BaseURL` only
  at a trusted host and prefer `https://` — plain `http://` sends Basic Auth credentials
  unencrypted. Never log `APIKey` or print a `Config`.
- **Redirects:** only same-origin `307`/`308` redirects (or an `http` to `https` upgrade on default
  ports) are followed; see [Redirects](../INTEGRATION.md#redirects).
- **Not verified live:** wire behaviour is derived from Zulip's REST API documentation and has not
  yet been tested against a live Zulip Cloud or self-hosted server.
