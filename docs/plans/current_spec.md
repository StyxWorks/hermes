# Spec: Zulip provider (issue #223)

This specification covers adding a [Zulip](https://zulip.com) notification provider (`providers/zulip`) to Hermes, following the maintainer's explicit request to review and plan [StyxWorks/hermes#223](https://github.com/StyxWorks/hermes/issues/223) (tracked under [issue #116](https://github.com/StyxWorks/hermes/issues/116), "Chat, Messaging & Community Platforms"). Implementation waits for supervisor review and maintainer approval of this plan.

All work ships in a **single PR** from branch `feat/zulip-provider` (branched off `development`) into `development`, sliced into four independently buildable, bisectable commits (Section 5).

## 1. Introduction

`providers/zulip` adds a `notify.Sender` implementation in the root Go module (`github.com/styxworks/hermes/providers/zulip`) that sends notifications to a Zulip **channel** (formerly "stream") or **direct message** recipients via Zulip's REST API (`POST <base_url>/api/v1/messages`).

It uses only the Go standard library and Hermes's own packages (`notify`, `transport`, `providers/internal/regconfig`, `providers/internal/render`) — **zero third-party dependencies** and **zero imports of `github.com/Wikid82/charon/*`**. Because it has no external dependencies, it lives in the root module and is included in `providers/all`.

### 1.1 Decisions at a glance

Recommended defaults (open trade-offs for maintainer confirmation are detailed in Section 7):

| Topic | Recommendation | Alternative (not chosen) |
|---|---|---|
| Module placement | Root module `providers/zulip` + included in `providers/all` | Nested module (unnecessary: zero third-party deps) |
| Destination model | `ExactlyOne: [["channel", "recipients"]]` + optional `topic` | `type` select (`stream`/`direct`) + overloaded `to` string |
| Channel field naming | `Channel` (`channel`) in Go/config, `type=stream` on wire | `Stream` (`stream`) in Go/config, `type=channel` on wire |
| Direct message wire type | `type=direct` (Zulip 7.0+ / FL 174) | Legacy `type=private` or a compatibility toggle |
| Retry safety | `RetryOnlyIfUnsent: true` (no `Idempotency-Key` in v1) | Add `Idempotency-Key` to `transport` allowlist and retry 5xx |
| 4xx/5xx error hints | Add `"msg"` to `transport.extractProviderErrorHint` | Leave `transport` untouched (status-only Zulip errors) |
| 2xx rejection check | Reject 2xx JSON body when `"result"` is non-empty and not `"success"` (if body complete) | Discard 2xx response body unconditionally |
| Template payload keys | Allowlist `content`, `message`, `title`, `topic`; reject other keys | Silently drop unknown keys |
| Built-in `detailed` template | Same fields as `minimal` (does not leak `Message.Data` into chat) | Fold `Message.Data` into Markdown body |

## 2. Research findings

### 2.1 Zulip REST API (`POST /api/v1/messages`)

Verified against official Zulip REST API documentation (`zulip.com/api/send-message`):

- **Endpoint & method**: `POST <base_url>/api/v1/messages`. Zulip has no single global host: cloud workspaces live at `https://<org>.zulipchat.com`, and self-hosted deployments live at an arbitrary host (optionally under a sub-path).
- **Authentication**: HTTP Basic Auth (`Authorization: Basic <base64(bot_email:api_key)>`), where the username is the bot's email address and the password is the bot's API key.
- **Request encoding**: `application/x-www-form-urlencoded` (NOT JSON). Parameters:
  - `type`: `"stream"` for channel/stream messages (supported across every Zulip server version; `"channel"` was added in Zulip 9.0 / feature level 248 as an alias while `"stream"` remains fully supported); `"direct"` for direct messages (introduced in Zulip 7.0 / feature level 174, replacing deprecated `"private"`).
  - `to`:
    - For `type=stream`: the integer channel ID (e.g. `42`) or the channel name as a JSON-encoded string (e.g. `"alerts"`). Zulip's backend parses `to` as JSON first, and official Zulip `curl` examples pass `--data-urlencode to=123` for numeric IDs and `--data-urlencode 'to="Your-Stream-Name"'` for names; JSON-encoding non-ID channel names also prevents Zulip from misinterpreting names like `true`, `false`, `null`, `1.5`, or `[a,b]` as JSON literals. A purely numeric positive integer like `42` is sent unquoted and interpreted as a channel ID.
    - For `type=direct`: a JSON-encoded array of either integer user IDs (e.g. `[9,10]`) or email strings (e.g. `["alice@example.com","bob@example.com"]`). Mixing integer IDs and email addresses in the same array is rejected by Zulip.
  - `topic`: Required when `type=stream`; ignored by Zulip when `type=direct`. Historically capped at 60 Unicode code points (`MAX_TOPIC_NAME_LENGTH`), dynamically configurable per server via `max_topic_length` since Zulip 4.0 (FL 53) — Zulip docs recommend clients do not hardcode a rejection limit on user-specified topics.
  - `content`: Required non-empty message body in Zulip-flavored Markdown. Default server cap is 10,000 Unicode code points (`MAX_MESSAGE_LENGTH`), dynamically configurable per server.
- **Responses**:
  - Success: HTTP `200 OK`, JSON `{"result": "success", "msg": "", "id": 105, ...}`.
  - Errors: HTTP `4xx`/`5xx`, JSON `{"result": "error", "msg": "...", "code": "BAD_REQUEST" | "UNAUTHORIZED" | "INVALID_API_KEY" | "STREAM_DOES_NOT_EXIST" | "RATE_LIMIT_HIT" | ...}`.
- **Rate limits**: Default 200 requests/minute per user (configurable per server). Exceeding the limit returns HTTP `429 Too Many Requests` with `"code": "RATE_LIMIT_HIT"`, JSON `"retry-after"` (seconds), HTTP `Retry-After` header, and `X-RateLimit-*` headers.
- **Retry safety & idempotency**:
  - `POST /api/v1/messages` is **non-idempotent** on Zulip servers `< 14.0`: retrying after a 5xx or client timeout can post duplicate messages.
  - Zulip Server `14.0` (FL 529) added an optional `Idempotency-Key` request header (UUID, returning `400 INVALID_IDEMPOTENCY_KEY` if malformed, `409 IDEMPOTENCY_KEY_IN_USE` while in flight); older servers ignore it.
- **Prior art**: Shoutrrr (`zulip://bot_email:api_key@host/?stream=...&topic=...`), Apprise (`zulip://{botname}@{organization}/{token}/{stream}` or `/{email}`). Hermes configures providers via structured `Config` structs and `notify.New(name, map[string]any)` rather than URL schemes.

### 2.2 Hermes codebase conventions & seams

Inspected root package (`sender.go`, `message.go`, `factory.go`, `description.go`, `setting_error.go`, `dependencies_test.go`, `testguard_coverage_test.go`), `transport/`, `providers/internal/`, `providers/all/`, and sibling providers (`trigv`, `apprise`, `notifiarr`, `matrix`, `webhook`, `telegram`, `pushover`, `ntfy`, `gotify`, `pinglet`, `slack`, `email`):

- **HTTP transport seam (`*transport.Wrapper`)**:
  - `transport.Wrapper.Send` validates the destination URL via the host's `URLValidator` (or `DefaultURLValidator`), checks query-auth keys, enforces `MaxRequestBodyBytes` (256 KiB) and `MaxResponseBodyBytes` (1 MiB), guards redirects (307/308 same-origin only), runs retries per `RetryPolicy`, and redacts secrets from error hints.
  - `transport.Request.RetryOnlyIfUnsent`: already used by `providers/apprise` and `providers/notifiarr` for non-idempotent POST endpoints. When `true`, `Wrapper.Send` retries **only** pre-write dial failures (`*net.OpError` with `Op == "dial"` before headers are written) and HTTP `429`, and never after a followed redirect or on ambiguous failures (5xx, timeouts, dropped connections after write).
  - `transport.Request.Headers` allowlist (`sanitizeOutboundHeaders` in `transport/wrapper.go`) permits `Content-Type`, `User-Agent`, `Accept`, `X-Request-ID`, `X-Gotify-Key`, `Authorization`, `Content-Encoding`, `TTL`, `Urgency`, and `Topic`. `Idempotency-Key` is not on the allowlist.
  - **Secret redaction for Basic Auth and form bodies is already built into `transport/hint_filter.go`**:
    - `requestSecrets` decodes `Authorization: Basic <b64>` and tracks both the header value and the decoded `user:pass` string.
    - When `Content-Type` is `application/x-www-form-urlencoded`, `addFormValues` automatically extracts form values (as written, decoded words, and JSON array/object string words).
    - Passing `Secrets: []string{apiKey}` handles short API keys (`< 8` characters) on word boundaries as well.
  - **Gap found in `transport/wrapper.go`**: `extractProviderErrorHint` currently checks JSON keys `["description", "message", "error", "error_description"]`. Zulip returns error text in `"msg"`. Appending `"msg"` to the end of that slice (lowest priority) enables secret-filtered Zulip error hints with zero breaking changes and zero conflicts with existing tests.
  - `transport.Wrapper` does **not** honor `Retry-After` headers (documented explicitly in `docs/providers/trigv.md` and `docs/INTEGRATION.md`).
- **Registration & description invariants (`providers/all/*_test.go`)**:
  - `source_test.go` parses every `providers/*` package calling `notify.Register`:
    - Must call `notify.Register("<pkg>", func(config map[string]any) (notify.Sender, error) { ... })` exactly once with a function literal.
    - Factory must call `regconfig.CheckFormerKeys(description, config)` and `regconfig.CheckTypes(description, config)` exactly once, and read every described key (no more, no fewer) via `config["key"]` or `regconfig.*Field`.
    - `providers/all/all.go` must blank-import every registering package (this dictates Commit Slicing: `register.go` lands in the same commit as `providers/all/*`).
  - `description_test.go`:
    - Exported `Config` fields converted to `snake_case` must match `description.Settings` (minus `"transport"`) 1:1.
    - Every non-`HostProvided` `InputString`, `InputURL`, `InputList`, `InputNumber` setting must have a non-empty `Example` accepted by `notify.New` and `Send`.
    - `TestDescriptions_ValuesAreAccepted` constructs every `ExactlyOne` minimal variant and adds **every** other non-grouped setting's `Example`, `Default`, and `Choices` — all must succeed! Therefore `Topic` MUST be accepted (and ignored) when `Recipients` is configured.
    - `TestDescriptions_ValuesAreRejected` verifies missing `Required` settings, none/both of `ExactlyOne` (expecting `SettingError.Key == group[0]`), wrong Go types, and unknown choices all return `*notify.SettingError` without quoting the rejected marker `"Mk1"`.
  - `construction_test.go`: verifies every validation rule runs in **both** `notify.New` and `(*Client).Send` (for typed constructors) and returns the same `*notify.SettingError` without quoting the value.
  - `content_test.go`: verifies every built-in provider delivers `Title` and `Body` without a template; supports a `decode` hook to adapt non-JSON bodies (like form-urlencoded) for JSON field assertions.
  - `secrets_test.go`: verifies no secret value leaks on echoed URL/headers/body, transport/validator errors, template parse/execute errors, or invalid secret inputs, and verifies unrelated 400 error excerpts are still shown.
  - `golden_test.go`: locks `providers/all/testdata/settings.golden` (regenerated with `-update`).
  - `dependencies_test.go`: enforces zero third-party imports in the root module.
  - `testguard_coverage_test.go`: enforces `TestMain` calling `testguard.Run(m)` in every test directory.

### 2.3 Not verified

- Behavior has not been verified against a live Zulip Cloud (`*.zulipchat.com`) or self-hosted Zulip server; wire behavior is derived from Zulip's official REST API documentation. Docs (`docs/providers/zulip.md`) will note this explicitly, matching `docs/providers/trigv.md`.

## 3. Technical specification

### 3.1 Internal `transport` enhancement (no public API change)

In `transport/wrapper.go`, extend `extractProviderErrorHint`'s key search order from:

```go
for _, key := range []string{"description", "message", "error", "error_description"} {
```

to:

```go
for _, key := range []string{"description", "message", "error", "error_description", "msg"} {
```

- **Priority**: `"msg"` is checked last so no existing provider's hint selection changes.
- **Redaction**: passes through the exact same `messageHoldsSecret` (100-byte truncation after full-string secret check) and `hintRepeatsSecret` gates in `Wrapper.Send`.
- **Public API impact**: none (`extractProviderErrorHint` is unexported).

### 3.2 Package `providers/zulip` — exported API surface

Package path: `github.com/styxworks/hermes/providers/zulip` (package name `zulip`).

No new DI seam is required: Zulip is a standard outbound HTTP provider using the existing `*transport.Wrapper` seam (`ClientFactory` + `URLValidator`).

```go
// Package zulip implements notify.Sender for Zulip (https://zulip.com)
// channel (stream) and direct messages via the POST /api/v1/messages REST API.
package zulip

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
func New(cfg Config, w *transport.Wrapper) *Client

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
func (c *Client) Send(ctx context.Context, msg notify.Message) error
```

### 3.3 Registry wiring (`register.go`) and metadata (`describe.go`)

`providers/zulip/describe.go`:

- `Name`: `"zulip"`
- `DisplayName`: `"Zulip"`
- `Categories`: `[]notify.Category{notify.CategoryChat}`
- `Connection`: `notify.ConnectionHTTP`
- `SelfHosted`: `true`
- `ExactlyOne`: `[][]string{{"channel", "recipients"}}`
- `Settings` (in form order):

| Key | Type | Flags | Example | Notes |
|---|---|---|---|---|
| `transport` | `InputObject` | `Required`, `HostProvided` | *(empty)* | `regconfig.TransportSetting()` |
| `base_url` | `InputURL` | `Required`, `Destination` | `https://zulip.example.com` | Root server URL |
| `bot_email` | `InputString` | `Required` | `alerts-bot@zulip.example.com` | HTTP Basic Auth username |
| `api_key` | `InputString` | `Required`, `Secret` | `not-a-real-api-key` | HTTP Basic Auth password |
| `channel` | `InputString` | `Destination` | `alerts` | `ExactlyOne[0][0]` |
| `recipients` | `InputList` | `Destination` | `ops@example.com` | `ExactlyOne[0][1]` |
| `topic` | `InputString` | `Destination` | `Alerts` | Optional fixed topic for channel mode; ignored for DMs |
| `template` | `InputSelect` | `Advanced`, `Destination` | *(empty)* | `regconfig.TemplateSettings(true)` (choices: `minimal`, `detailed`, `custom`) |
| `custom_template` | `InputMultiline` | `Advanced`, `Destination` | *(empty)* | `regconfig.TemplateSettings(true)` |

Why `regconfig.TemplateSettings(true)`: a custom template can set `"topic"` when `Config.Topic` is unset, which changes which Zulip topic/thread receives the message (`notify.Setting.Destination` explicitly covers "which recipient, room, channel, topic or thread receives the message").

`providers/zulip/register.go`:
- `init()` calls `notify.RegisterDescription(description)` and `notify.Register("zulip", func(config map[string]any) (notify.Sender, error) { ... })`.
- Checks `config["transport"].(*transport.Wrapper)` non-nil (returns `regconfig.Invalid("zulip", "transport", ...)`).
- Calls `regconfig.CheckFormerKeys(description, config)` and `regconfig.CheckTypes(description, config)`.
- Decodes `BaseURL`, `BotEmail`, `APIKey`, `Channel`, `Topic`, `Template`, `CustomTemplate` via `regconfig.StringField`, and `Recipients` via `regconfig.StringSliceField`.
- Calls `cfg.validate()`; returns `New(cfg, w), nil`.

### 3.4 Offline config & URL validation (`Config.validate`)

All errors are `*notify.SettingError` built via `regconfig.Invalid("zulip", key, err)` and **never quote any configured value**. Both `notify.New("zulip", ...)` and `(*Client).Send` call `cfg.validate()`.

1. **`base_url`** (`resolveBaseURL(c.BaseURL)`):
   - Trim whitespace. Empty -> `"zulip base URL is not configured"`.
   - `url.Parse` fails or `u.Hostname() == ""` -> `"zulip base URL is invalid"`.
   - `!regconfig.IsHTTP(u)` -> `"zulip base URL must use http or https"`.
   - `u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#")` -> `"zulip base URL must not contain userinfo, a query or a fragment"`.
   - Normalized endpoint: `origin := url.URL{Scheme: u.Scheme, Host: u.Host}; target := origin.String() + strings.TrimRight(u.EscapedPath(), "/") + "/api/v1/messages"` (preserves percent-escaped sub-paths without double-encoding, matching `providers/matrix`).
2. **`bot_email`**:
   - Trim whitespace. Empty -> `"zulip bot email is not configured"`.
   - Contains `:` (which splits HTTP Basic Auth `user:password` per RFC 7617 §2) or any Unicode control character (`unicode.IsControl(r)`) -> `"zulip bot email must not contain ':' or control characters"`.
3. **`api_key`**:
   - Trim whitespace. Empty -> `"zulip API key is not configured"`.
   - Contains any Unicode control character (`unicode.IsControl(r)`) -> `"zulip API key must not contain control characters"`.
4. **`channel` & `recipients`** (`ExactlyOne` group; group errors report key `"channel"`):
   - `channel := strings.TrimSpace(c.Channel)`; `hasRecipients := len(c.Recipients) > 0` (an empty non-nil `[]string{}` beside `Channel` is treated as unset, matching `providers/apprise`).
   - `channel == "" && !hasRecipients` -> key `"channel"`, `"zulip: either channel or recipients must be configured"`.
   - `channel != "" && hasRecipients` -> key `"channel"`, `"zulip: recipients must not be set when channel is set"`.
   - If `channel != ""` and contains any Unicode control character -> key `"channel"`, `"zulip channel must not contain control characters"`.
   - If `hasRecipients`:
     - Trim each element. Any empty element -> key `"recipients"`, `"zulip: recipients must not contain an empty value"`.
     - Any element with a Unicode control character -> key `"recipients"`, `"zulip recipients must not contain control characters"`.
     - Every trimmed element must be **either**:
       - a positive integer user ID (`^[1-9][0-9]*$` parseable as `int64`), **or**
       - an email address: contains a single `@` with non-empty local and domain parts and no whitespace (`!strings.ContainsFunc(s, unicode.IsSpace)`).
     - Any element that is neither (including `"0"`, `"-1"`, `"007"`, `int64` overflow, bare strings without `@`, multiple `@`, empty local/domain part, or whitespace inside an email) -> key `"recipients"`, `"zulip recipients must be positive integer user IDs or email addresses"`.
     - If both user IDs and email addresses appear in the same list -> key `"recipients"`, `"zulip recipients must be either all user IDs or all email addresses"`.
5. **`topic`**:
   - Trim whitespace. If non-empty and contains any Unicode control character (including `\r`, `\n`, `\x00`) -> key `"topic"`, `"zulip topic must not contain control characters"`.
   - No hardcoded 60-character rejection on explicit `Config.Topic` (Zulip's `max_topic_length` is server-configurable).
   - Accepted and ignored when `Recipients` is set.

**SSRF protection**: `resolveBaseURL` enforces URL structure only; `*transport.Wrapper` enforces the host's `URLValidator` (or `DefaultURLValidator`: HTTPS-only unless `WithAllowHTTP(true)`, private/loopback/link-local/cloud-metadata IP blocking, DNS check), `ClientFactory` dial-time IP checks, and same-origin 307/308-only redirect validation. Self-hosted private-network Zulip servers use the standard host `WithURLValidator` / `WithClientFactory` / `WithAllowHTTP` seam documented in `docs/INTEGRATION.md`.

### 3.5 Templates, topic resolution, and title/body mapping

**Built-in templates** (deliberately identical so `Message.Data` is never leaked into chat by default, matching `providers/matrix`, `providers/apprise`, and `providers/notifiarr`):

```go
const (
	minimalTemplate  = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
	detailedTemplate = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
)
```

**Rendered JSON object rules**:
1. Rendered string must unmarshal into a non-nil JSON object (`map[string]any`).
2. Allowed top-level keys: `"content"`, `"message"`, `"title"`, `"topic"`. Any other key (including `"to"`, `"type"`, `"channel"`, `"recipients"`, `"body"`) returns an error naming the first disallowed key in sorted order (`zulip payload key %q is not allowed (allowed: content, message, title, topic)`), never its value.
3. For each allowed key, JSON `null` is treated as unset; any other non-string value returns an error (`zulip payload %q must be a string`).
4. Setting both `"content"` and `"message"` returns an error (`zulip payload must not set both "content" and "message"`).
5. If neither `"content"` nor `"message"` is present (as a key with a non-null string value), returns an error (`zulip payload must include a 'content' or 'message' field`).

**Content & topic resolution**:

- Let `explicitContent` be true when `"content"` was provided; otherwise `text` comes from `"message"` and `title` from `"title"`.
- Normalize a whitespace-only `title` to empty before combining with `text`: `effectiveTitle := title; if strings.TrimSpace(effectiveTitle) == "" { effectiveTitle = "" }`. This ensures `render.MessageWithTitle(text, effectiveTitle, 0)` never prepends a leading blank line (`"   \n" + text`) in DM mode or fixed/template-topic channel mode.
- Let `cfgTopic = strings.TrimSpace(c.cfg.Topic)` and `tmplTopic = strings.TrimSpace(payload["topic"])`.
- If `tmplTopic` contains control characters (only relevant in channel mode when `cfgTopic == ""`), return an error (`zulip payload "topic" must not contain control characters`).
- **Derived-topic sanitization** (`deriveTopic(s string) string`):
  1. Split `s` on `\r` and `\n`.
  2. For each line, replace `\t` with `' '`, strip all remaining `unicode.IsControl(r)` runes, and trim whitespace (`strings.TrimSpace`).
  3. Pick the first non-empty sanitized line, and cut it to `maxDerivedTopicRunes = 60` Unicode code points (`utf8`), trimming any trailing whitespace created by the cut.
  4. Return `""` if no non-empty sanitized line exists.

| Mode | `topic` sent | `content` sent (when `"message"` used) | `content` sent (when `"content"` used) |
|---|---|---|---|
| **Channel, `Config.Topic` set** | `cfgTopic` (overrides template `"topic"`) | `render.MessageWithTitle(text, effectiveTitle, 0)` (i.e. `effectiveTitle + "\n" + text`, or whichever is non-empty) | `content` verbatim |
| **Channel, `Config.Topic` empty, template `"topic"` set** | `tmplTopic` | `render.MessageWithTitle(text, effectiveTitle, 0)` | `content` verbatim |
| **Channel, `Config.Topic` empty, no template `"topic"`** | `deriveTopic(effectiveTitle)` if non-empty; else `deriveTopic(text)` (or `deriveTopic(content)` when `"content"` used) | If `effectiveTitle != ""` and `derivedTopic == strings.TrimSpace(effectiveTitle)` (single-line, no control chars stripped, `<= 60` runes): `text` if `strings.TrimSpace(text) != ""`, else `effectiveTitle`. If `effectiveTitle != ""` and sanitization, multi-line splitting, or truncation changed `strings.TrimSpace(effectiveTitle)`: `render.MessageWithTitle(text, effectiveTitle, 0)` so no part of `title` is lost. If `effectiveTitle == ""`: `text`. | `content` verbatim |
| **Direct message (`Recipients` set)** | *(omitted from form)* | `render.MessageWithTitle(text, effectiveTitle, 0)` | `content` verbatim |

- Finally, verify `strings.TrimSpace(finalContent) != ""` (Zulip rejects empty/whitespace-only `content`); if blank, return `errors.New("zulip message content is empty")` without making an HTTP request.
- In channel mode, verify `finalTopic != ""`; if no non-empty sanitized line could be derived (for example, a control-char-only message that passed `strings.TrimSpace(finalContent) != ""`), return `errors.New("zulip topic is empty")` without making an HTTP request.
- **No body truncation**: `content` is never silently cut at 10,000 code points because `max_message_length` is server-configurable. `transport.MaxRequestBodyBytes` (256 KiB) bounds total outbound request size.

### 3.6 Wire format, auth, and secret redaction

`Send` builds a `url.Values` form body (`form.Encode()` -> `[]byte`):

- **Channel mode**:
  - `type`: `"stream"`
  - `to`: if `channel` is a positive base-10 integer (`^[1-9][0-9]*$` parseable as `int64`, e.g. `42`), send bare digits (`42`); otherwise send `json.Marshal(channel)` (e.g. `"alerts"`, `"true"`, `"null"`, `"1.5"`) so Zulip's JSON parser always treats non-ID channel names as strings rather than JSON literals.
  - `topic`: `finalTopic`
  - `content`: `finalContent`
- **Direct message mode**:
  - `type`: `"direct"`
  - `to`: JSON-encoded array of `[]int64` (when all entries are positive integer user IDs, e.g. `[9,10]`) or `[]string` (when all entries are emails, e.g. `["alice@example.com","bob@example.com"]`)
  - `content`: `finalContent`
  - *(no `topic` parameter)*

HTTP request passed to `c.wrapper.Send`:

```go
creds := base64.StdEncoding.EncodeToString([]byte(botEmail + ":" + apiKey))
result, err := c.wrapper.Send(ctx, transport.Request{
	URL: target,
	Headers: map[string]string{
		"Content-Type":  "application/x-www-form-urlencoded",
		"Accept":        "application/json",
		"User-Agent":    render.DefaultUserAgent,
		"Authorization": "Basic " + creds,
	},
	Body:              []byte(form.Encode()),
	Secrets:           []string{apiKey},
	RetryOnlyIfUnsent: true,
})
```

**Secret redaction verification**:
- `apiKey` is in `Request.Secrets` (catches whole-word matches even if `< 8` chars, plus percent/form-decoded and case-folded variants).
- `Authorization: Basic <creds>` is automatically inspected by `transport/hint_filter.go`: both the encoded credential and the base64-decoded `botEmail:apiKey` are checked for 8+ char runs.
- Form body values are automatically inspected by `transport/hint_filter.go` because `Content-Type` is `application/x-www-form-urlencoded`.
- Neither `APIKey` nor `BotEmail` is ever placed in the URL or returned in any validation/send error.

### 3.7 Responses, errors, rate limits, and retries

- **Transport errors / 4xx / 5xx**: `Send` returns `fmt.Errorf("failed to send zulip notification: %w", err)`. Because `transport.extractProviderErrorHint` now includes `"msg"`, Zulip JSON error bodies like `{"result":"error","msg":"Stream 'alerts' does not exist","code":"STREAM_DOES_NOT_EXIST"}` surface as `failed to send zulip notification: provider returned status 400: Stream 'alerts' does not exist` (and fall back to status-only if any secret could leak).
- **2xx responses**:
  - Standard Zulip `200 OK` with `{"result":"success","msg":"","id":105}` -> returns `nil`.
  - If `!result.ResponseBodyIncomplete && isRejection(result.ResponseBody)` — where `isRejection` checks whether the JSON object has a non-empty string `"result"` other than `"success"` (case-insensitive), matching `providers/notifiarr` — `Send` returns `errors.New(`zulip rejected the notification (result was not "success")`)`. Never echoes untrusted body text.
  - If `result.ResponseBodyIncomplete` is `true` on a 2xx, `Send` returns `nil` (counts as delivered so callers do not retry and duplicate).
  - If the 2xx body is `{}` or lacks `"result"`, `isRejection` returns `false` -> returns `nil`.
- **Retries**: `RetryOnlyIfUnsent: true` retries only pre-write dial failures and HTTP `429 Too Many Requests` (up to `RetryPolicy.MaxAttempts`, default 3, exponential backoff 200ms–2s + jitter), and never after a redirect, 5xx, or client timeout.
- **Rate limits**: Zulip's default limit is 200 req/min per user. `Retry-After` / JSON `retry-after` is **not** honoured by `transport.Wrapper`, and `providers/zulip` performs no client-side rate limiting. Documented in `docs/providers/zulip.md` and `docs/INTEGRATION.md`.
- **Context cancellation**: handled by `transport.Wrapper.Send` (`errors.Is(err, context.Canceled)` / `context.DeadlineExceeded`), preserving the `Wrapper.Send` contract.

### 3.8 Out of scope

- File uploads / attachments, message editing/deletion, reactions, scheduled messages, `read_by_sender` / `queue_id` / `local_id` event-queue echo suppression.
- `POST /api/v1/register` server capability discovery (`max_message_length`, `max_topic_length`).
- Legacy `type="private"` for Zulip Server `< 7.0`.
- `Idempotency-Key` header (Zulip 14.0+ only; see Section 7).
- Apprise/Shoutrrr `zulip://...` URL-scheme parsing.
- Client-side rate limiting or `Retry-After` delay parsing.

## 4. Implementation plan

Strict TDD (Red/Green) in every commit. **Every test run MUST run in the foreground inside the memory-capped scope:**

```bash
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
```

### 4.1 Phase 1 — `transport` error hint support for `"msg"`

- Write failing tests in `transport/wrapper_test.go` (`extractProviderErrorHint` extracts `"msg"`, priority is lower than `description`/`message`/`error`/`error_description`, empty/non-string `"msg"` ignored) and `transport/hint_filter_test.go` (include `"msg"` in `TestHintDroppedForPathEchoInEveryField` so secret redaction on `"msg"` is pinned).
- Update `extractProviderErrorHint` in `transport/wrapper.go`.
- Verify build, vet, `staticcheck`, and memory-capped tests.

### 4.2 Phase 2 — `providers/zulip` core `Sender`

- Add `providers/zulip/main_test.go` (`TestMain` calling `testguard.Run(m)`) first so `testguard_coverage_test.go` passes from the start.
- Write comprehensive unit tests in `providers/zulip/zulip_test.go` (all fake HTTP servers/round-trippers bounded — max request count / `RetryPolicy{MaxAttempts: 1}` or bounded retry server):
  - Channel message dispatch: method `POST`, URL `<base>/api/v1/messages` (root, trailing slash, sub-path, percent-escaped sub-path), `Content-Type: application/x-www-form-urlencoded`, `Accept: application/json`, `User-Agent: notify-transport/1.0`, `Authorization: Basic ...`, form params `type=stream`, `to="alerts"` (JSON-encoded string for non-ID names, including JSON-literal names like `"true"`, `"false"`, `"null"`, `"1.5"`, `"[a,b]"`), `topic`, `content`.
  - Numeric channel ID (e.g. `Channel: "42"`) sent as unquoted `to=42`.
  - Direct message dispatch: `type=direct`, `to=["alice@example.com","bob@example.com"]` for emails, `to=[9,10]` for positive integer user IDs, `topic` omitted (even when `Config.Topic` is set).
  - Topic & title resolution matrix:
    - Fixed `Config.Topic` + `Title` + `Body` -> `topic=Config.Topic`, `content=Title+"\n"+Body`.
    - Fixed `Config.Topic` overrides custom template `"topic"`.
    - Unset `Config.Topic` + custom template `"topic"` -> uses template `"topic"`, prepends `Title` to `message` (unless `"content"` was set directly).
    - Whitespace-only `Title` (e.g. `"   \t "`) in DM mode, fixed-topic mode, and template-topic mode -> treated as empty so no leading blank line is prepended to `content`.
    - Unset `Config.Topic` + single-line `Title` (`<= 60` runes) + `Body` -> `topic=Title`, `content=Body` (no duplication).
    - Unset `Config.Topic` + multi-line or `> 60`-rune `Title` (including multi-byte UTF-8 / emoji rune boundary!) -> `topic` cut to 60 runes, `content` preserves full `Title+"\n"+Body`.
    - Unset `Config.Topic` + `Title` containing control characters (e.g. `\t`, `\x00`, `\x07`, `\x7f`) -> `\t` becomes space, other control runes stripped for `topic`, and because sanitization altered `strings.TrimSpace(title)`, full `Title` is preserved in `content` via `render.MessageWithTitle`.
    - Unset `Config.Topic` + `Title` only (`Body == ""`) -> `topic=derived`, `content=Title`.
    - Unset `Config.Topic` + `Body` only (`Title == ""`) -> `topic` derived from first non-blank sanitized line of `Body` (cut to 60 runes), `content=Body`.
    - Unset `Config.Topic` + control-char-only message (e.g. `Body: "\x00\x07"`, `Title: ""`, which passes `strings.TrimSpace(finalContent) != ""`) -> returns `zulip topic is empty` with zero HTTP requests.
    - Blank `Title` and blank `Body` -> returns `zulip message content is empty`, zero HTTP requests.
  - Template handling: `minimal`, `detailed`, `custom` (`"content"` verbatim, `"message"`, `"title"`, `"topic"`, `null` treated as unset), disallowed keys (`"to"`, `"type"`, `"body"`, etc.), wrong types, both `"content"` and `"message"` set, invalid JSON, non-object JSON (`null`, `[]`), template parse/exec error.
  - Validation matrix (every `SettingError` key & fixed message, verifying no value quoting): missing/invalid/non-HTTP/userinfo/query/bare-`?`/fragment/bare-`#` `BaseURL`; empty/`:`/control-char `BotEmail`; empty/control-char `APIKey`; neither/both `Channel` & `Recipients`; empty `[]string{}` beside `Channel` accepted; control-char `Channel`; empty/whitespace/control-char `Recipients`; invalid `Recipients` entries (`"0"`, `"-1"`, `"007"`, `int64` overflow `"99999999999999999999"`, bare string `"alice"`, `"a@b@c"`, `"@example.com"`, `"alice@"`, `"a b@example.com"`) rejected with `"zulip recipients must be positive integer user IDs or email addresses"`; mixed user IDs and emails rejected with `"zulip recipients must be either all user IDs or all email addresses"`; control-char `Topic`.
  - Retry safety (`RetryOnlyIfUnsent: true`): 500/502/503 is NOT retried (1 attempt); 429 IS retried (bounded mock server returns 429 then 200); pre-write dial error IS retried; context cancellation returns wrapped `context.Canceled`/`context.DeadlineExceeded`.
  - Response handling: 200 `{"result":"success","msg":"","id":1}` -> `nil`; 200 `{}` -> `nil`; 200 `{"result":"error","msg":"bad"}` -> error without echoing `"bad"`; 200 with `ResponseBodyIncomplete` (oversized > 1 MiB body) -> `nil`; 400 `{"result":"error","msg":"Stream 'alerts' does not exist","code":"STREAM_DOES_NOT_EXIST"}` -> error includes hint; 401 echoing `APIKey` or `Authorization` header -> excerpt withheld (status only).
- Implement `providers/zulip/zulip.go`.
- Add `providers/zulip/example_test.go` (package `zulip_test`): `Example` (channel message) and `Example_directMessage` (direct message), both with obviously fake credentials (`not-a-real-api-key`, `zulip.example.com`) and no `// Output:` comment so they compile without touching the network.

### 4.3 Phase 3 — Registration, `notify.Description`, and `providers/all` wiring

- Add `providers/zulip/describe.go`, `providers/zulip/register.go`, and `providers/zulip/register_test.go`.
- Update `message.go` package doc comment to list Zulip alongside sibling providers.
- Wire `providers/all`:
  - `providers/all/all.go`: blank-import `"github.com/styxworks/hermes/providers/zulip"`.
  - `providers/all/all_test.go`: bump `wantProviderCount` from `14` to `15`, add `"zulip"` to `want`.
  - `providers/all/construction_test.go`: add `"zulip"` to `usableConfigs` and `constructionCases` (including invalid `recipients` such as `"0"`, `"-1"`, `"007"`, bare string without `@`, and mixed user IDs + emails).
  - `providers/all/content_test.go`: add `"zulip"` to `TestEveryProviderDeliversTitleAndBody` with a small form-to-JSON `decode` helper (`url.ParseQuery` -> JSON map of first values) verifying `topic` shows `titleMarker` and `content` shows `bodyMarker` (`to` is JSON-encoded for non-ID channel names, while `topic` and `content` remain plain form strings).
  - `providers/all/description_test.go`: add `"zulip"` to `wiringFixtures` and `TestDescriptions_Flags` (`secret: ["api_key"]`, `destination: ["base_url", "channel", "custom_template", "recipients", "template", "topic"]`).
  - `providers/all/secrets_test.go`: add `"zulip"` to `secretCases` (short `api_key`, e.g. `"Zk7p"`, with `badKeys`).
  - `providers/all/testdata/settings.golden`: regenerate via capped `go test ./providers/all -update`.
- Run full capped `scripts/test-coverage.sh`, `go vet ./...`, `GOARCH=386 go vet ./...`, `staticcheck ./...`.

### 4.4 Phase 4 — Documentation & docs site

- Create `docs/providers/zulip.md` (following `docs/providers/trigv.md` & `docs/providers/notifiarr.md` structure: Config table, Typed & Registry Usage examples for channel & DM, Payload & Topic rules, Custom templates, Retries & errors including `RetryOnlyIfUnsent` and `Retry-After` note, a `## Response check` section documenting the 2xx `"result"` rejection check and `ResponseBodyIncomplete` behavior so `#response-check` links resolve under `zensical build --strict`, Rate limits, Build-time errors, Caveats including Zulip 7.0+ for DMs, numeric channel IDs vs JSON-quoted channel names, self-hosted SSRF/HTTP notes, and live-server verification note).
- Update `docs/providers/index.md` (add alphabetical row for Zulip).
- Update `docs-site/zensical.toml` (add `"providers/zulip.md"` under `Providers` nav).
- Update `ARCHITECTURE.md` (add `zulip` to the `providers/*` list).
- Update `SECURITY.md` under `**Credentials in providers**`: explicitly note that Zulip sends `BotEmail` and `APIKey` in the `Authorization: Basic` header to `BaseURL` (never in the URL or request body), so `BaseURL` receives the credentials and should be HTTPS / trusted.
- Update `docs/INTEGRATION.md`:
  - Add a Zulip provider callout bullet under Step 4 (noting `RetryOnlyIfUnsent`, Zulip 7.0+ for DMs, `Retry-After` not honoured, and self-hosted `WithAllowHTTP`/`WithURLValidator`).
  - Under `### Response bodies`, update *"The built-in providers ignore the body of a success, except [Notifiarr](providers/notifiarr.md#response-check), which can miss a rejection in an incomplete body."* to also mention `[Zulip](providers/zulip.md#response-check)` alongside Notifiarr.
  - Do **not** add Zulip to the historical "Upgrading: settings New now rejects" table (matching `trigv` and `mqtt`).
- Check `README.md` for any provider list needing updates (none expected if it only lists popular services + links to `docs/providers/index.md`, verify during docs pass).
- Verify docs site build in foreground: `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)`.

## 5. Commit slicing strategy

All commits land in one PR on `feat/zulip-provider` (after the orchestrator commits this spec as the first commit on the branch). Each commit builds cleanly, passes `go vet`, `staticcheck`, and memory-capped `go test` / coverage gates on its own.

| # | Commit message | Scope & exact files | Depends on | Validation gate |
|---|---|---|---|---|
| 1 | `feat(transport): extract "msg" as a provider error hint` | Add `"msg"` as lowest-priority key in `extractProviderErrorHint` and test extraction + secret redaction. Files: `transport/wrapper.go`, `transport/wrapper_test.go`, `transport/hint_filter_test.go`. | none | `go build ./...`, `go vet ./...`, `staticcheck ./...`, capped `go test -timeout 60s ./transport/...` + coverage ≥ 85% |
| 2 | `feat(zulip): add the Zulip sender` | Implement `Config`, `Client`, `New`, `Send`, offline validation, channel & DM form encoding, topic derivation, Basic Auth, `RetryOnlyIfUnsent`, 2xx rejection check, full unit tests, `TestMain` (`testguard.Run`), and `example_test.go`. Files: `providers/zulip/zulip.go`, `providers/zulip/zulip_test.go`, `providers/zulip/main_test.go`, `providers/zulip/example_test.go`. | 1 | `go build ./...`, `go vet ./...`, `GOARCH=386 go vet ./...`, `staticcheck ./...`, capped `bash scripts/test-coverage.sh` (all packages ≥ 85%) |
| 3 | `feat(zulip): register and describe the Zulip provider` | Add `notify.Register` + `notify.RegisterDescription` and wire every `providers/all` cross-provider test + golden file + root package doc. Files: `providers/zulip/describe.go`, `providers/zulip/register.go`, `providers/zulip/register_test.go`, `message.go`, `providers/all/all.go`, `providers/all/all_test.go`, `providers/all/construction_test.go`, `providers/all/content_test.go`, `providers/all/description_test.go`, `providers/all/secrets_test.go`, `providers/all/testdata/settings.golden`. | 2 | `go build ./...`, `go vet ./...`, `GOARCH=386 go vet ./...`, `staticcheck ./...`, capped `bash scripts/test-coverage.sh` (all packages ≥ 85%, including `providers/all` invariants & `dependencies_test.go` & `testguard_coverage_test.go`) |
| 4 | `docs: document the Zulip provider` | Add provider reference doc (including `## Response check`), index entry, Zensical nav entry, and update `docs/INTEGRATION.md` (Step 4 callout + `### Response bodies` mention of `[Zulip](providers/zulip.md#response-check)`, excluding the historical upgrade table), `ARCHITECTURE.md`, and `SECURITY.md` (`**Credentials in providers**`). Files: `docs/providers/zulip.md`, `docs/providers/index.md`, `docs-site/zensical.toml`, `docs/INTEGRATION.md`, `ARCHITECTURE.md`, `SECURITY.md` (and `README.md` if applicable). | 3 | `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` + capped `go test -timeout 60s ./...` |

Note on bisection: keeping `register.go` out of Commit 2 and bundling it with `providers/all/*` in Commit 3 ensures `providers/all/source_test.go` (`TestEveryRegisteringPackageIsImported`) passes at **every** commit (mirroring how `providers/trigv` was committed in `92d9217` / `3580984`).

## 6. Acceptance criteria

Mapped directly to `CLAUDE.md`'s Definition of Done:

1. `go build ./...` succeeds across all modules (`GOWORK=off`).
2. `go vet ./...`, `GOARCH=386 go vet ./...`, and `staticcheck ./...` report zero issues.
3. Memory-capped `bash scripts/test-coverage.sh` passes with **≥ 85% coverage per package** (including `providers/zulip` and `transport`).
4. Every new/changed exported identifier (`zulip.Config`, `zulip.Client`, `zulip.New`, `(*zulip.Client).Send`, and all `Config` fields) has clear Go doc comments.
5. Zero imports of `github.com/Wikid82/charon/*` anywhere in the module, and `TestRootModuleHasNoThirdPartyImports` passes (zero third-party dependencies added to `go.mod`).
6. `providers/zulip/example_test.go` ships in Commit 2 (package `zulip_test`), uses obviously fake credentials, never touches the network (no `// Output:`), and compiles cleanly under `go test`.
7. `providers/zulip/main_test.go` defines `TestMain` calling `testguard.Run(m)` (`TestEveryTestPackageUsesTestguard` passes).
8. All `providers/all` cross-provider suites pass (`all_test`, `construction_test`, `content_test`, `description_test`, `secrets_test`, `source_test`, `golden_test`), confirming no secret leaks and complete metadata alignment.
9. `RetryOnlyIfUnsent: true` is verified by tests (5xx not retried; 429 and pre-write dial failures retried).
10. `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` succeeds with zero warnings/errors.

## 7. Open design decisions / trade-offs

Please confirm the following choices before implementation begins:

1. **`Channel` (`channel`) vs `Stream` (`stream`) config key**: Zulip renamed "streams" to "channels" in Zulip 9.0 (2024), and its current UI/docs use "channel" (which also matches `providers/trigv`'s `channel`). On the wire we still send `type=stream` so all Zulip server versions (including `< 9.0`) work. If you prefer `Stream` (`stream`) for Shoutrrr/legacy-Zulip familiarity, changing the key before v1 is trivial; renaming later would require `FormerKeys`.
2. **`type="direct"` (Zulip 7.0+) vs legacy `type="private"`**: Sending `type="direct"` matches current Zulip docs (Zulip 7.0 was released in May 2023). Supporting Zulip `< 7.0` for DMs would require either using deprecated `"private"` or adding a server-version setting. Recommend `"direct"` only (channel messages work on all Zulip versions).
3. **`RetryOnlyIfUnsent: true` without `Idempotency-Key` in v1**: Because self-hosted Zulip servers `< 14.0` silently ignore `Idempotency-Key`, retrying 5xx/timeouts would duplicate messages; `RetryOnlyIfUnsent: true` prevents duplicates on every Zulip version without modifying `transport`'s header allowlist. Sending `Idempotency-Key` (UUID v4) alongside `RetryOnlyIfUnsent: true` could be added later if desired.
4. **Adding `"msg"` to `transport.extractProviderErrorHint`**: Keeps error reporting consistent with every other provider (`provider returned status 400: Stream 'alerts' does not exist`, still fully secret-filtered) with no exported API change. Alternative is leaving `transport` untouched and surfacing status-only errors for Zulip.
5. **Allowlisting custom template keys (`content`, `message`, `title`, `topic`) vs silently dropping unknown keys**: Allowlisting (matching `apprise` and `notifiarr`) catches typos like `"body"` or attempts to set `"to"`/`"type"` immediately. Trade-off: pasting `webhook.MinimalTemplate` verbatim (which also emits `"time"` and `"event"`) as a `CustomTemplate` is rejected rather than ignoring `"time"`/`"event"`.
