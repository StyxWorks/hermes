# Spec: Notifiarr provider (`providers/notifiarr`)

## 1. Introduction

Add a `notify.Sender` that posts a message to a Discord channel through Notifiarr's passthrough
integration.

**Why in scope:** the maintainer asked for it: "in the same way we did apprise and gotify (external
running self hosted services) research and plan implementation for notifiarr". This is the explicit
ask CLAUDE.md requires for a new provider. It covers Notifiarr only. Notifiarr is not part of the
Charon port.

### Premise correction: Notifiarr is not a self-hosted receiver

Unlike Apprise and Gotify, **Notifiarr cannot be self-hosted as a notification receiver.**

- Custom notifications go to the hosted service:
  `POST https://notifiarr.com/api/v1/notification/passthrough/{APIKEY}`. That service posts them to a
  Discord channel.
- The self-hosted Notifiarr client has `/api/trigger/notification/{content}`, but it only shows a
  local toast and writes a log line (`pkg/triggers/handler.go` in `github.com/Notifiarr/notifiarr`).
  It does not relay anything.

So this provider is like `providers/telegram` or `providers/pinglet` (a hosted service with a default
base URL), not like `providers/gotify` or `providers/apprise`. Messages leave the host's network and
need a notifiarr.com account and a Discord server.

## 2. Research findings

### Sources

- Official wiki, Passthrough integration page (the payload shape and examples).
- `github.com/Notifiarr/notifiarr` (the official client).
- `github.com/nicholas-fedor/shoutrrr`, `pkg/services/specialized/notifiarr` (a third-party sender).
- Apprise's `apprise/plugins/notifiarr.py`.

### Payload (wiki)

```json
{
  "notification": {"update": false, "name": "Local App", "event": "0"},
  "discord": {
    "color": "FFFFFF",
    "ping": {"pingUser": 0, "pingRole": 0},
    "images": {"thumbnail": "https://...", "image": "https://..."},
    "text": {
      "title": "", "icon": "", "content": "", "description": "",
      "fields": [{"title": "", "text": "", "inline": false}],
      "footer": ""
    },
    "ids": {"channel": 735481457153277994}
  }
}
```

- Required: `notification.name` and `discord.ids.channel` (an integer).
- `discord.text.description` is optional if `fields` is used, and `fields` is optional if
  `description` is used.
- `fields` holds at most 25 items. `color` is a 6-digit HTML color code without `#`.
- `content` is the text above the embed, "seen in toast notifications and wearables".
- `update: true` updates an existing message instead of posting a new one; `event` is a unique ID for
  the notification.

### Responses (poorly documented)

- The wiki's first PowerShell sample treats `details.response == "Pass through payload processed."`
  as success and prints `result.details` otherwise.
- The wiki's second PowerShell sample (`Send-NotifiarrPassthroughNotification`, whose example posts
  to the passthrough URL) treats `result != "success"` (case-insensitive, as PowerShell compares) as
  failure and reads `reason`. It also sends `ids.channel` as a JSON string.
- The official client's test server answers `{"result":"success"}`
  (`pkg/website/website_test.go`).
- The official client decodes `{"result": string, "details": {"response": any, "help": string, ...}}`,
  treats non-2xx as an error, and 401/403 as a bad key.
- Shoutrrr treats any 2xx as success.
- No status codes or rate limits are documented for passthrough. Apprise throttles its own Notifiarr
  requests to 0.04 per second (one per 25 s) to reduce 429 responses. It uses a different endpoint
  (`/api/v1/notification/apprise`), so passthrough's limit may differ.

### Existing code

- `providers/apprise` is the closest pattern: its own built-in templates, a top-level key allowlist,
  `transport.Request.RetryOnlyIfUnsent`, and a success response body that is discarded (a non-2xx
  error can still carry the Wrapper's hint).
- `providers/pinglet`, `telegram` and `pushover` have a default base URL with a `BaseURL` override.
  `providers/ntfy` and `gotify` require a URL.
- `providers/telegram` puts its secret in the URL path.
- `transport.Wrapper` sends only allowlisted headers; `X-API-Key` is not one of them.
- On a non-2xx response the Wrapper appends up to 100 bytes of the body's top-level `description`,
  `message`, `error` or `error_description` string to the error (`extractProviderErrorHint`).
  Notifiarr's documented `{"result", "details"}` shape has none of these, but a framework's own error
  page may (see D5).
- `render.TemplateData`, `render.Render`, `render.SelectTemplate` and `regconfig.StringField` cover
  everything else needed.
- The Charon extraction spec was not found at `/projects/Charon/docs/plans/`. It is not needed here,
  because this provider does not come from Charon.

## 3. Approaches

| Approach | For | Against |
|---|---|---|
| **A. Native `providers/notifiarr`** (chosen) | No extra service. Typed config, correct JSON by default, safe retries, key redaction. | A new provider to maintain against a poorly documented API. |
| B. Existing `providers/apprise` with a `notifiarr://` URL | No Hermes code. | Needs a running Apprise server. Uses Notifiarr's Apprise endpoint and integration, not passthrough. Little control over the Discord embed. |
| C. Existing `providers/webhook` pointed at the passthrough URL | No Hermes code. | The host writes all the JSON and must quote IDs correctly. It retries 5xx and timeouts, which can post duplicates. A 200 with `"result":"error"` counts as success, and an error response that quotes the URL can put the key in the host's logs. |

## 4. Decisions

**D1. A native package** (approach A), laid out like `apprise` and `gotify`, registered as
`"notifiarr"` and added to `providers/all`.

**D2. Default host `https://notifiarr.com`, with an optional `BaseURL` override.** It follows
`pinglet`, `telegram` and `pushover`, and lets a host use an outbound proxy or a test server. The
override receives the API key, which the docs must say.

**D3. The key goes in the URL path; `transport` is unchanged.** Passthrough header authentication is
undocumented (Apprise sends `X-api-Key`, but only to the Apprise endpoint), so it would mean widening
the header allowlist on a guess. Consequence to document: the host's `URLValidator`, `ClientFactory`
transport and any proxy see the full URL, including the key.

**D4. `APIKey` is required and must match `^[A-Za-z0-9_-]{16,128}$`** after trimming. The set cannot
change the path (no `/`, `.`, `?`, `#` or `%`). The official client expects 36 characters; the exact
length is not enforced. With at least 16, the 7 characters that D5 can miss are under half the key.

**D5. The key is redacted from returned errors.** The risk is real: a web framework's 404 such as
`{"message": "The route api/v1/notification/passthrough/<key> could not be found."}` reaches the
Wrapper's error hint.

- If the Wrapper's error text contains the first 8 characters of the key, compared ignoring ASCII
  case, `Send` returns the text cut at that point plus `[redacted]`, as a new error that wraps
  nothing. The status code survives. The offset must come from a comparison that keeps byte
  positions (`strings.ToLower` can change the length of non-ASCII text).
- An error matching `context.Canceled` or `context.DeadlineExceeded` is not redacted; it is wrapped
  with `%w`, as is any error without a match.
- **Limits:** the guarantee is that no error contains the key's first 8 characters, not that it
  contains no part of the key. A hint cut off at 100 bytes can show up to 7 leading characters, and
  a response that echoes only a later part of the key, or a transformed key, is not detected. A
  host-supplied transport whose error both wraps a context sentinel and quotes the URL is also
  passed through unredacted.

**D6. `ChannelID` is a required string matching `^[1-9][0-9]{0,19}$`** and the provider always sets
`discord.ids` to `{"channel": <ChannelID>}`, replacing whatever a template rendered. The destination
is the host's choice, not the template's (like `apprise`'s `Tag`). A leading zero is rejected because
it is not a valid JSON number. The registry takes a string only: a `float64` cannot hold a snowflake.

Before setting it, delete every `discord` key that matches `ids` under `strings.EqualFold`, so that a
template's `IDs` or `Ids` cannot name a second channel if the server ignores case. The top level
needs no such step: the D11 allowlist compares names exactly, so `Discord` is rejected.

**D7. Integers in the template keep every digit.** Discord snowflakes exceed 2^53,
so the rendered JSON must never go through `float64`. Decode each object level that the provider
reads or edits (top, `notification`, `discord`, `discord.text`) into `map[string]json.RawMessage`,
and write `ids` as a raw number. Untouched values such as `ping` keep their digits, and
`json.Unmarshal` still rejects trailing data. No `json.Number` handling is needed. `json.Marshal`
compacts and HTML-escapes the raw values, so other content is the same JSON, not the same bytes.

A host must hold ping IDs in `Message.Data` as `int64` or `uint64` (parsing a string first) and
render them with `toJSON`. A `float64` has already lost digits, and a string from `Data` inserted
without `toJSON` could inject arbitrary JSON.

**D8. `Name` and `Color` are defaults that a template can override.** This matches `apprise`'s
`NotifyType`/`Format` and `pinglet`'s `Priority`/`Level`.

- `notification.name`: if the template renders none (absent, `null` or `""`), use `Name`, else
  `"Hermes"`. Any other non-string value is an error.
- `discord.color`: if the template renders none (absent, `null` or `""`) and `Color` is set, use
  `Color`. `Color` must match `^[0-9A-Fa-f]{6}$`. It is never derived from `Message.EventType`.

**D9. `notification.update` and `notification.event` are custom-template only.** `event` is a unique
ID, which `EventType` (a category) is not; reusing it could make messages overwrite each other.

**D10. Built-ins set only `description` and, when non-empty, `title`. `detailed` equals `minimal`.**
Turning `Message.Data` into fields would need rules for order, value formatting and the 25-field
limit, and would publish host data to a Discord channel by default. A custom template does it
explicitly. `content` is not set: it sits outside the embed, so message text there could ping
(`@everyone`).

**D11. Check only what the wiki says is required.**

- The only top-level keys a template may render are `notification` and `discord`.
- `discord.text` must have a non-empty string `description` or a non-empty `fields` array. This
  stops an empty post without relying on the undocumented error response.
- `name` and `channel` are guaranteed by D8 and D6.
- Lengths, the 25-field limit, `color` from a template, URLs and ping IDs are left to the server.
  Local copies of those limits can drift and nested keys stay open for new server features.

**D12. `RetryOnlyIfUnsent: true`.** A repeat would post a duplicate Discord message. Retries happen
only on a failed dial or HTTP 429.

**D13. A 2xx response is a failure only if its body is a JSON object whose `result` is a non-empty
string other than `"success"`** (compared ignoring case). Everything else on 2xx is success: an empty
or unparseable body, no `result`, `null`, `""` or a non-string.

The wiki's second sample and the official client's test server both use `"success"`, so `"error"` or
any other word means Notifiarr did not accept the message. Treating only `"error"` as failure would
report other rejections as delivered. The cost: if passthrough has another success word, delivered
messages are reported as errors and a caller may send them again (section 9). `details.response` is
not required, since the samples disagree on the shape. Neither `reason`, `details` nor the `result`
value is put in the error.

## 5. Technical specification

### 5.1 Files

| File | Change |
|---|---|
| `providers/notifiarr/notifiarr.go` | New: `Config`, `Client`, `New`, `Send` |
| `providers/notifiarr/register.go` | New: registry factory |
| `providers/notifiarr/notifiarr_test.go`, `register_test.go` | New |
| `providers/all/all.go`, `all_test.go` | Import; `wantProviderCount` 11 to 12; add `"notifiarr"` |
| `message.go` | Add Notifiarr to the package comment |

No change to `transport`, `sender.go`, `factory.go`, `go.mod` or `go.sum`. No new DI seam: the only
dependency is the existing `*transport.Wrapper`.

### 5.2 Exported API

The whole addition. All new, nothing breaks.

```go
// Package notifiarr implements notify.Sender for Notifiarr's passthrough
// integration (https://notifiarr.com), which posts a notification to a Discord
// channel. Notifiarr is a hosted service: the self-hosted Notifiarr client does
// not relay notifications.
package notifiarr

// Config configures a Notifiarr Sender.
type Config struct {
	// APIKey is the Notifiarr API key, 16-128 characters of letters, digits,
	// "_" or "-". Required. Secret: it is part of the request URL, so the
	// Wrapper's URLValidator, the HTTP client and any proxy see it. Returned
	// errors are redacted so that they never contain its first 8 characters;
	// do not print a Config.
	APIKey string

	// ChannelID is the Discord channel to post to, as a decimal string
	// (Discord IDs do not fit in a float64). Required. It always replaces
	// "discord.ids" from a template.
	ChannelID string

	// Name is the application name Notifiarr records for the notification
	// (default "Hermes"). A non-empty "notification.name" rendered by a
	// template wins; a rendered name that is not a string or null is an
	// error.
	Name string

	// Color is the default embed color, six hex digits without "#". Empty
	// omits it. A non-empty "discord.color" rendered by a template wins.
	Color string

	// BaseURL overrides https://notifiarr.com, for a proxy or a test server.
	// The API key is sent to it. Userinfo, query and fragment are rejected.
	// The resulting URL is still validated by the Wrapper's URLValidator.
	BaseURL string

	// Template selects the JSON payload shape: "minimal" (default),
	// "detailed", or "custom" (uses CustomTemplate). "detailed" currently
	// renders the same as "minimal", so Message.Data is not shown.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is "custom". It must render a JSON object whose only top-level
	// keys are "notification" and "discord", with a non-empty
	// "discord.text.description" or "discord.text.fields". For ping IDs from
	// Message.Data, store int64 or uint64 values (parse strings first) and
	// render them with toJSON.
	CustomTemplate string
}

// Client dispatches notify.Message values to a Discord channel through
// Notifiarr.
type Client struct { /* cfg, wrapper */ }

// New constructs a Notifiarr Client. w performs the actual dispatch.
func New(cfg Config, w *transport.Wrapper) *Client

// Send renders msg and posts it to Notifiarr. It retries only a failed
// connection or HTTP 429, because a repeat can post a duplicate message. An
// error from a timeout or a 5xx does not mean the message was not posted.
func (c *Client) Send(ctx context.Context, msg notify.Message) error
```

Also `var _ notify.Sender = (*Client)(nil)`.

Unexported constants: `defaultBaseURL = "https://notifiarr.com"`, `defaultName = "Hermes"`, the path
`/api/v1/notification/passthrough/`, and:

```
minimalTemplate  = {"discord": {"text": {"description": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}}}
detailedTemplate = (identical)
```

### 5.3 Registry factory

`notify.New("notifiarr", config)`. A missing, nil or wrong-typed `"transport"` returns
`notifiarr: config["transport"] must be a non-nil *transport.Wrapper`. Other keys are read with
`regconfig.StringField` and validated by `Send`, like every other provider.

| Key | Field | Required |
|---|---|---|
| `transport` | (`*transport.Wrapper`) | Yes |
| `api_key` | `APIKey` | Yes |
| `channel_id` | `ChannelID` (a string; a number reads as unset) | Yes |
| `name` | `Name` | No |
| `color` | `Color` | No |
| `base_url` | `BaseURL` | No |
| `template` | `Template` | No |
| `custom_template` | `CustomTemplate` | No |

### 5.4 `Send` flow

1. Trim `APIKey`, `ChannelID`, `Name`, `Color`, `BaseURL` and validate (table below). No request is
   made on failure.
2. Target: `<base>/api/v1/notification/passthrough/<key>`, where `<base>` is `BaseURL` without
   trailing slashes or the default.
3. Render the selected template with `render.TemplateData(msg)`.
4. Decode and check (D7, D11). An absent or `null` `notification`, `discord`, or whole payload is an
   empty object; writing to a nil map must not panic.
5. Apply `name` and `color` (D8), delete every case variant of `ids` and set it (D6), then marshal.
6. `wrapper.Send` with `Content-Type: application/json`, `User-Agent: render.DefaultUserAgent`,
   `RetryOnlyIfUnsent: true`. Redact per D5.
7. Check the body per D13.

With `Message{Title: "t", Body: "b"}` and only the required config, the body is equivalent to:

```json
{"discord":{"ids":{"channel":735481457153277994},"text":{"description":"b","title":"t"}},"notification":{"name":"Hermes"}}
```

### 5.5 Errors

Checked in this order. No message quotes a configured value or a rendered value.

| Condition | Error text |
|---|---|
| Empty `APIKey` | `notifiarr API key is not configured` |
| Empty `ChannelID` | `notifiarr channel ID is not configured` |
| Bad key | `notifiarr API key must be 16-128 characters of letters, digits, '_' or '-'` |
| Bad channel | `notifiarr channel ID must be a numeric Discord channel ID` |
| Bad color | `notifiarr color must be six hex digits without '#'` |
| `BaseURL` unparseable or without host | `notifiarr base URL is invalid` |
| `BaseURL` with userinfo, query or fragment, including a bare `?` or `#` | `notifiarr base URL must not contain userinfo, a query or a fragment` |
| Template failure | the `render.Render` error, unchanged |
| Output is not a JSON object | `invalid JSON payload: %w` |
| Other top-level key (first in sorted order) | `notifiarr payload key %q is not allowed (allowed: notification, discord)` |
| `notification`, `discord` or `discord.text` present but not an object or `null` | `notifiarr payload %q must be an object` |
| `notification.name` not a string or `null` | `notifiarr payload 'notification.name' must be a string` |
| No description and no fields | `notifiarr payload must include 'discord.text.description' or 'discord.text.fields'` |
| Wrapper error | `failed to send notifiarr notification: %w` (or redacted, D5) |
| 2xx with a failing `result` (D13) | `notifiarr rejected the notification (result was not "success")` |

`BaseURL` uses the same checks as `resolveBaseURL` in `apprise` and `pinglet`: `u.User != nil`,
`u.RawQuery != ""`, `u.ForceQuery`, `u.Fragment != ""` and `strings.Contains(raw, "#")`. Without the
last three, a bare `?` or `#` would move the key out of the path.

Context cancellation still matches `errors.Is` through the `%w` wrap.

## 6. Implementation plan

Strict Red/Green. No test uses the network: use a `capturingRoundTripper`, a passthrough
`URLValidator` and a `newTestWrapper(rt, attempts)` helper as in `providers/apprise/apprise_test.go`,
with millisecond backoff. Any redirect stub must stop on its own after a fixed number of requests.

### Phase 1: failing tests

`notifiarr_test.go`:

| Test | Asserts |
|---|---|
| Missing and invalid config | Each row of 5.5 up to `BaseURL`; zero requests. `BaseURL` cases: userinfo, a query, a bare `?`, a fragment, a bare `#`. Key cases: 15 and 129 chars rejected (16 and 128 accepted), `/`, `..`, `?`, `#`, `%2F`, space. Channel cases: `0`, `0123`, `-1`, `1.5`, `1e3`, 21 digits. Color cases: `#FF0000`, `FFF`, `red` |
| Secrets not in validation errors | A distinctive bad key or channel value never appears in the error text |
| Default and override URL | `https://notifiarr.com/api/v1/notification/passthrough/<key>`; `BaseURL` with and without trailing slash and with a sub-path; `POST`; headers; no `Authorization` or `X-API-Key` |
| Minimal payload | Exact decoded JSON with and without a title; quotes and newlines in the body survive; no `content`, `event` or `update` |
| Detailed equals minimal | Byte-identical bodies with `Data` set |
| Exact integers | Body contains `"channel":735481457153277994`; a custom template with `pingUser` 543077981707436033 (a literal, and `toJSON` of an `int64` and of a `uint64` in `Data`) and a large `pingRole` keeps every digit. Assert on body bytes, not on a `float64` decode |
| Channel ID wins | A template's `discord.ids` (other channel, extra keys) is replaced; `IDs` and `Ids` are removed, alone or beside `ids` |
| Name precedence | Default; config; template over config; template `""` and `null` fall back; a number, object, array or boolean is an error |
| Color precedence | Omitted; config; template over config; template `""` falls back |
| Custom pass-through | `event`, `update`, `ping`, `images`, `content`, `footer`, `fields` and an unknown nested key arrive with the same decoded values |
| Top-level allowlist | Extra key, `Discord` and `Notification` rejected; first in sorted order; value not echoed |
| Shape errors | Array, scalar, trailing data; non-object `notification`, `discord`, `discord.text` |
| Required text | Neither, `""` description, `[]` fields rejected; fields only and description only accepted; empty `Body` with minimal rejected |
| `null` inputs | Payload `null`, `"notification": null` (accepted with a valid `discord`), `"discord": null`: no panic |
| Template errors | Parse error and oversize template; zero requests |
| Retries (3 attempts) | 429 then 200: two calls, success. 500 and 502: one call. Dial `*net.OpError`: retried |
| Success bodies | 200 with empty, HTML, `[]`, `{"result":"success"}`, `{"result":"success","details":{"response":"Pass through payload processed."}}`, `"SUCCESS"`, `""`, `null`, a number or object `result`, and `details.response` without `result`: all nil |
| Failing result | 200 with `result` `"error"`, `"Error"`, `"failure"` and `"ok"`: error; the `result`, `reason` and `details` texts are not in it |
| Non-2xx | 401: error contains `401` |
| Key redaction | 404 whose `message` quotes the URL, one with the key upper-cased after text that `strings.ToLower` lengthens (`Ⱥ`, U+023A), and one where the hint truncates after 8 or more key characters: error contains `404` and `[redacted]`, not the key's first 8 characters in any case |
| Truncation limit | A hint that truncates after 7 key characters: error contains `404` and those 7, not the 8th, and no `[redacted]` |
| Context | Cancelled context: `errors.Is(err, context.Canceled)`; an expired deadline: `errors.Is(err, context.DeadlineExceeded)` |

`register_test.go`: every config key reaches `Config`; missing, nil and wrong-typed transport return
an error and a nil Sender; `"notifiarr"` is in `RegisteredTypes()`.

`providers/all/all_test.go`: count 12 and `"notifiarr"` in the list.

### Phase 2: implementation

`notifiarr.go`, then `register.go` and `providers/all`, as in section 5.

### Phase 3: hardening

`gofmt`, `go vet`, `staticcheck`; per-package coverage at least 85%.

### Phase 4: documentation

| File | Change |
|---|---|
| `docs/providers/notifiarr.md` | New, shaped like `gotify.md`: hosted-service notice, config table, typed and registry examples, a custom template with fields and a ping, caveats (below) |
| `docs/providers/index.md` | Table row, alphabetical (before Ntfy) |
| `docs-site/zensical.toml` | `"providers/notifiarr.md",` in the Providers nav, before Ntfy |
| `README.md` | Intro list; provider table row; "Project status": a fourth approved exception, added by maintainer request. Change its two references to `docs/plans/current_spec.md` for Apprise to point at git history, since this spec replaces that one |
| `docs/INTEGRATION.md` | "eleven" to "twelve"; both provider lists (What it does, When to reach for it); the provider-page links; a short callout |
| `ARCHITECTURE.md` | Provider list in section 1; "the existing ten providers" in 3.8 to "the existing providers" |
| `SECURITY.md` | "Credentials in providers": Notifiarr's key is in the URL path; `BaseURL` receives it |
| `message.go` | Package comment (commit 3) |
| `CLAUDE.md`, `GEMINI.md` | "Big Picture" provider list |

`CLAUDE.md` and `GEMINI.md` are agent instruction files: the maintainer is asked to approve these
two edits along with this plan.

Do not edit `docs-site/docs/` (generated) or `CHANGELOG.md` (release automation).

Caveats the provider page must state:

- Hosted, not self-hosted; the self-hosted client does not relay.
- The key is in the URL: do not log request URLs, and point `BaseURL` only at a host you trust.
- No duplicate-risk retries; after a timeout or 5xx, re-sending may post twice.
- Notifiarr rate limits; Hermes does not throttle, and its short backoff may not outlast a 429.
- The default client timeout is 10 s; a slow response returns an error although the message may post
  (Shoutrrr allows 30 s).
- Ping IDs from `Data`: hold them as `int64` or `uint64` (parse strings first) and render them with
  `toJSON`. Never insert a `Data` string into the template without `toJSON`.
- What error redaction does and does not cover (D5).
- A 2xx whose `result` is a string other than `"success"` is reported as an error. State whether
  that success word has been confirmed against a live account.
- A custom template controls pings and `content`; treat template authors as trusted.

## 7. Commit slicing strategy

One PR from `feat/notifiarr-provider` into `development`. Each commit builds and passes on its own.

| # | Commit | Files | Depends on | Gate |
|---|---|---|---|---|
| 1 | `docs: plan the Notifiarr provider` | `docs/plans/current_spec.md` | — | Plan approved by `supervisor` and the maintainer |
| 2 | `feat(notifiarr): add Notifiarr passthrough Sender` | `providers/notifiarr/notifiarr.go`, `notifiarr_test.go` | 1 | Full Go gates (8) |
| 3 | `feat(notifiarr): register the provider` | `register.go`, `register_test.go`, `providers/all/*`, `message.go` | 2 | Full Go gates (8) |
| 4 | `docs: document the Notifiarr provider` | The Phase 4 files except `message.go` | 3 | Docs build, Go gates |
| 5 | `docs: add QA report for Notifiarr` | `docs/reports/qa_report.md` | 4 | `qa-security` pass |

## 8. Validation gates and acceptance criteria

```bash
go build ./...
go vet ./...
staticcheck ./...
gofmt -l .
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s -cover ./providers/notifiarr/ ./providers/all/
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
git grep -n 'github.com/Wikid82/charon' -- '*.go' go.mod
bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)
```

Run everything in the foreground. Never run tests uncapped; if `systemd-run --user` is unavailable,
stop and report it. `scripts/test-coverage.sh` checks only the total, so read the per-package figure
from the `-cover` line.

Accepted when:

- [ ] Build, vet and staticcheck are clean; `gofmt -l` prints nothing.
- [ ] All tests pass; coverage is at least 85% for each touched package.
- [ ] Every new exported identifier has a doc comment.
- [ ] The Charon grep prints nothing; `go.mod`, `go.sum` and `transport/` are unchanged.
- [ ] `notify.New("notifiarr", ...)` works with `providers/all` imported.
- [ ] Snowflake IDs reach the wire digit for digit.
- [ ] No error contains the API key's first 8 characters (limits in D5).
- [ ] The docs build passes and every file in Phase 4 is updated.

## 9. Unverified: needs a real Notifiarr account

Only a live smoke test can confirm these. None blocks implementation; the PR should say which were
checked.

| Question | If the assumption is wrong |
|---|---|
| A minimal payload (name, channel, description, title) is accepted and posted | Fix the built-in templates |
| Which key to use (account key or a Passthrough integration key), its format, and whether the integration must be enabled first | Adjust D4 and the docs |
| Status code and body for a bad key, bad channel and missing field; whether a 2xx failure carries a `result` string | Adjust D13 |
| The success body: `result` is `"success"` or absent | Delivered messages are reported as errors; fix D13 before release |
| Channel and ping IDs sent as JSON numbers arrive intact | Fix the encoding (the wiki's second sample sends the channel as a string) |
| The request works without `Accept`: the wiki's Python sample sends `Accept: text/plain`, and the Wrapper's header allowlist drops it | Allowlist `Accept` in `transport`, changing D3 |
| Whether a push notification has a useful preview without `content` | Consider setting `content` from the title |
| Omitting `update` and `event` posts a new message every time | Send `"update": false` |
| Rate limit, 429 behaviour and `Retry-After` | Document it |
| Over-limit title, description or fields: rejected or cut | Document it |
| Response time against the 10 s default timeout | Document a longer client timeout |
| Whether `color` and `ping` can be left out, as the built-ins do | Adjust the built-ins |
