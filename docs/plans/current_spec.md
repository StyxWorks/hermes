# Spec: Trigv provider

Issue [#12](https://github.com/StyxWorks/hermes/issues/12), listed in
[#116](https://github.com/StyxWorks/hermes/issues/116). Branch: `feat/trigv-provider` (already
checked out, off `development`).

## 1. Introduction

Add `providers/trigv`, which sends a `notify.Message` to a [Trigv](https://trigv.com) channel. Trigv
is a hosted push service with one ingest endpoint. It asks for an `Accept` header, which the shared
transport drops today, so the transport's header allowlist gains it first (§3.0).

In scope because the maintainer asked for planning of issue #12. The issue says not to implement
without maintainer sign-off: implementation waits for approval of this plan.

### 1.1 Approved design (not reopened)

- New package `providers/trigv`, in the shape of `providers/pinglet`.
- Settings: API key (required, secret), channel (required), optional default `level` and
  `delivery_urgency`, and a `base_url` override with Pinglet's rules.
- The same custom-template mechanism as other providers. `message` is sent as Trigv's
  `description`. Values the template sets win over the configured defaults.
- No title: the start of the body is the title, since Trigv requires one.
- A new random idempotency key for each `Send`, reused across that `Send`'s transport retries. The
  key is always the provider's: a template-set `idempotency_key` is overwritten.
- One channel per `Sender`.
- The only change to the shared transport is allowing the `Accept` header. The provider sends
  `Accept: application/json`.
- A description over 1000 characters, or a caller's title over 255, is sent as is and Trigv rejects
  it. The user's text is never silently cut. A title derived from the body is our own, so it is
  fitted to 255; the full body still goes in the description.
- Only the `detailed` template sends `event_type`.
- A custom template with no `title` gets one derived from its description.

## 2. Research findings

### 2.1 Trigv API

Fetched 2026-12-26 from `https://trigv.com/docs/{api,events,errors}/` and
`https://api.trigv.com/openapi.yaml`.

- `POST https://api.trigv.com/v1/events`, `Authorization: Bearer trgv_<8>_<32>`, JSON body. The key
  needs the `events:write` scope.
- The API page says: "Always send `Accept: application/json` so errors return JSON, not HTML
  redirects."
- `channel` (required, max 120, case-sensitive slug), `title` (required, max 255), `description`
  (max 1000), `event_type` (max 120), `level` (`info|success|warning|error`, default `info`),
  `delivery_urgency` (`standard|time_sensitive`, default `standard`), `url` and `image_url` (max
  2048), `idempotency_key` (max 190, unique per workspace; an empty string counts as none).
- `api_key` and `icon` body fields are rejected with 422. Unknown fields are ignored.
- 202 new event. 200 the key was already delivered (`already stored`). 401, 403, 404 (unknown or
  inactive channel), 409 (another request is delivering the key), 422 `{message, errors}`, 429 (60
  requests per minute per workspace), 503 (retry with the same key). 409, 429 and 503 send
  `Retry-After`; the API page says to honour it on 429 and 503.
- Checks run in this order (OpenAPI): API key (401), body (422), key and workspace usable (403),
  rate limit (429), channel lookup (404). So a 422 is returned before the rate limit check and a
  404 after it.
- Error bodies are JSON with a `message` string.

**Not documented, so not relied on:** whether length limits count characters as code points (assumed,
as in OpenAPI `maxLength`), the channel slug grammar, how long idempotency keys are kept, and whether
rejected requests count towards the rate limit. There is no documented self-hosting (Apprise
documents a self-hosted form of `trigv://` URLs, which Trigv's docs do not confirm), so `base_url` is
a test/compatible-host override only.

Nothing here has been checked against a live Trigv account.

### 2.2 Existing code used

| Need | Existing code |
|---|---|
| Package shape | `providers/pinglet/{pinglet,register,describe}.go` |
| Template selection and rendering | `render.SelectTemplate`, `render.Render`, `render.TemplateData`, `render.DefaultUserAgent` |
| Base URL rules | `regconfig.CheckAPIBaseURL` (same accept set as Pinglet's `resolveBaseURL`; used by `telegram` and `pushover`) |
| Setting errors and factory checks | `regconfig.Invalid`, `CheckFormerKeys`, `CheckTypes`, `StringField`, `TransportSetting`, `TemplateSettings` |
| Destination set by config, not template | `telegram` overwrites `chat_id`, `pushover` overwrites `token` and `user` |
| Random per-send ID reused by retries | `providers/matrix/matrix.go`, `crand.Text()` |
| Header allowlist | `sanitizeOutboundHeaders` in `transport/wrapper.go` |

`render.MessageWithTitle` does not apply: Trigv shows its own title.

## 3. Technical specification

### 3.0 Transport: allow `Accept`

In `transport/wrapper.go`:

- Add `accept` to the map in `sanitizeOutboundHeaders`.
- The `Request.Headers` doc comment lists the allowed headers (today it only names the unexported
  function): `Content-Type`, `User-Agent`, `Accept`, `X-Request-ID`, `X-Gotify-Key`,
  `Authorization`, `Content-Encoding`, `TTL`, `Urgency`, `Topic`. Names match ignoring case; others
  are dropped.

No signature or exported identifier changes. No default `Accept` is added.

**Behaviour change to record:** a host that calls `Wrapper.Send` directly with an `Accept` header
had it silently dropped; it is now sent, on every attempt and on a followed redirect. A server may
answer in another format because of it. The value is not treated as a secret by the error excerpt
filter.

**Providers are not affected.** All twelve HTTP providers build their header maps with fixed names,
and none takes a header name from host config or a template. Header values come from config (tokens;
Web Push TTL, urgency and topic) or are fixed (`ntfy` picks one of two content types by message
size). None sets `Accept` today. `Wrapper.HTTPClient` has no allowlist and is unchanged.

**Documentation.** Only `README.md` ("Transport" section) lists the allowlist, and its list is
already incomplete: replace it with the ten names above. `ARCHITECTURE.md` §1.1, `SECURITY.md` and
`docs/INTEGRATION.md` mention the allowlist without listing it, and the list of header values that
`SECURITY.md` and the `Send` doc comment treat as secrets is unchanged.

**Why Trigv needs it:** without it, Trigv documents that errors can come back as HTML redirects. The
transport refuses 301, 302 and 303, so a validation failure would reach the caller as a redirect
error instead of Trigv's message.

**Commit prefix: `feat(transport):`.** Under the release rules only `feat:`, `fix:`, `perf:` and
breaking changes release and appear in the changelog. Hosts can observe this change, so it must be
listed; `chore:` or `docs:` would hide it. It is not `fix:`, because dropping unlisted headers is
documented behaviour, and not breaking, since no API changes. The earlier allowlist addition
(`99549d1`) was also `feat(transport):`.

### 3.1 Exported API of `trigv`

New, all in package `trigv`. No existing exported identifier or signature changes. Standard library
and this module only; no `github.com/Wikid82/charon` import.

```go
// Package trigv implements notify.Sender for Trigv (https://trigv.com).
package trigv

// Config configures a Trigv Sender.
type Config struct {
	APIKey          string // required, secret
	Channel         string // required
	BaseURL         string // default https://api.trigv.com
	Level           string // "", "info", "success", "warning", "error"
	DeliveryUrgency string // "", "standard", "time_sensitive"
	Template        string // "minimal", "detailed", "custom"
	CustomTemplate  string
}

// Client dispatches notify.Message values to one Trigv channel.
type Client struct{ /* unexported: cfg Config; wrapper *transport.Wrapper */ }

var _ notify.Sender = (*Client)(nil)

// New constructs a Trigv Client. w performs the actual dispatch.
func New(cfg Config, w *transport.Wrapper) *Client

// Send renders msg using the configured template and publishes it to the channel.
func (c *Client) Send(ctx context.Context, msg notify.Message) error
```

Doc comments must say:

- `Config`: do not print it. `APIKey` is sent only as a bearer token and is never in a returned
  error. `Channel` is case-sensitive and always sent, whatever the template says. `Level` and
  `DeliveryUrgency` are case-insensitive; empty omits the field; a template value wins. `BaseURL` is
  an http or https URL with a host name, without userinfo, query or fragment; `/v1/events` is
  appended; the key is sent to it; the Wrapper's `URLValidator` still applies.
- `Config.CustomTemplate`: what it must render (as `pinglet` documents there): a JSON object;
  `message` or `description`, not both; `body` without either is an error; `channel` and
  `idempotency_key` are overwritten.
- `Send`: how the title is chosen; that each call uses a new idempotency key, which a template
  cannot set; that the response body is discarded; and that an error does not prove nothing was
  delivered. In particular, a network error or client timeout while the response body is read is not
  retried, even after a 202, so calling `Send` again can push twice.

Also public API, because hosts store them: the registry name `trigv` and the config keys
`transport`, `api_key`, `channel`, `base_url`, `level`, `delivery_urgency`, `template`,
`custom_template`.

DI seams: none new. `*transport.Wrapper` is injected as for every HTTP provider.

### 3.2 Configuration checks

`(Config) validate()` is unexported, called by the factory and by `Send`, and returns
`*notify.SettingError` with fixed messages that never hold the value. Order:

| Key | Rule (after trimming space) | Error |
|---|---|---|
| `channel` | not empty | `trigv channel is not configured` |
| `api_key` | not empty | `trigv API key is not configured` |
| `channel` | at most 120 code points | `trigv channel must be at most 120 characters` |
| `level` | empty or a known value | `trigv level is not supported` |
| `delivery_urgency` | empty or a known value | `trigv delivery_urgency is not supported` |
| `base_url` | `regconfig.CheckAPIBaseURL("trigv", ...)` | from the helper |

Neither the key format nor the slug grammar is checked: the provider does not guess them.

The target is the trimmed `BaseURL` (or the default) without trailing slashes, plus `/v1/events`.

### 3.3 Built-in templates

Trigv has no free-form data field and ignores unknown fields, so `msg.Data` and `msg.Timestamp` are
**not sent** by the built-ins, and `data` is not folded into the description. The shared
`render.MinimalTemplate`/`DetailedTemplate` are not used.

| Template | Content |
|---|---|
| minimal (default) | `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}` |
| detailed | `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}{{if .EventType}}, "event_type": {{toJSON .EventType}}{{end}}}` |

`event_type`:

- Only `detailed` sends `msg.EventType`. The default therefore never fails because of host metadata.
- Empty: the field is omitted.
- Over 120 characters: sent as is and Trigv answers 422. It is not cut (that would change an
  identifier) or dropped silently. The host can use `minimal`, or a custom template.

### 3.4 Payload processing

After rendering, in this order:

1. Parse the output as a JSON object. A parse error is `invalid JSON payload: ...`. A rendered
   `null` (which parses into a nil map) is `trigv payload must be a JSON object`. This check comes
   before anything writes to the map.
2. For `title`, `message`, `description`, `body`, `level` and `delivery_urgency`: a value of `null`
   or `""` counts as not set and the key is removed. So `{{toJSON .Data.x}}` with a missing key (it
   renders `null`) falls back to the default.
3. `title`, `message`, `description`, if present, must be strings:
   `trigv payload "<key>" must be a string`.
4. Both `message` and `description` present: `trigv payload must not set both "message" and
   "description"`. Picking one would silently drop the other.
5. `body` present with neither `message` nor `description`:
   `trigv payload uses "body", which Trigv ignores; use "message" or "description"`. `body` is
   Pinglet's alias for `message`; without this check such a template would send only the title.
   There is no alias here. Beside `message` or `description`, `body` is an unknown field like any
   other: it passes through, Trigv ignores it and its text is not shown.
6. `message` alone is renamed to `description`. The text is not altered.
7. `level` and `delivery_urgency`, if present, must be one of the exact lower-case values, as in
   Pinglet: `trigv payload "<key>" is not a supported value`.
8. Title (§3.5).
9. Set `level` and `delivery_urgency` from the config if the key is absent.
10. Set `idempotency_key` to `crand.Text()` (26 characters, under the 190 limit), overwriting
    whatever the template put there. The body is marshalled once, so every transport retry repeats
    the key.
11. Set `channel` to the configured channel, overwriting a template's (as `telegram` does with
    `chat_id`): one channel per Sender. Template keys are therefore not `Destination` settings.
12. Marshal and send.

Every other key passes through unchanged, including `url`, `image_url` and `event_type`, so custom
templates can use them. Fields Trigv does not know (`time`, `event`, `data` from a template copied
from another provider) are ignored by Trigv; `api_key` and `icon` get a 422.

A custom template using `message` works as in other providers. One that sets no `title` gets a title
derived from the rendered description, **not** from `msg.Title`: the template controls the content.
One that wants the caller's title sets `"title": {{toJSON .Title}}`.

### 3.5 Title and required content

`channel` comes from config, so only the title can be missing.

- A `title` that is not blank (not only white space) is sent as is, at any length.
- Otherwise it is derived from the final `description`, never from `msg.Body` directly (a template
  may have left out or redacted the body): trim space, take the first line (up to the first CR or
  LF), trim again, keep at most 255 code points cutting between runes, trim trailing space. No
  ellipsis. The description is unchanged.
- No title and no description that is not blank: `trigv payload must include a 'title' or a
  'message'`. Nothing is sent. This is a plain error, not a `SettingError`.
- A title with an empty body is valid: `description` is omitted and Trigv uses the title as the push
  text. There is no "message required" check as other providers have.

### 3.6 Request

Headers `Content-Type: application/json`, `Accept: application/json`,
`User-Agent: render.DefaultUserAgent`, `Authorization: Bearer <key>`. `Secrets: []string{key}`.
`RetryOnlyIfUnsent` stays false: the idempotency key makes a repeat safe. The response body and
status (200 or 202) are discarded. Transport errors are wrapped as
`failed to send trigv notification: %w`. The provider logs nothing.

### 3.7 Retries and what the caller sees

Default policy: 3 attempts, 200 ms base and 2 s maximum backoff plus jitter.

| Case | Retried | `Send` returns |
|---|---|---|
| 202, or 200 `already stored`, body read | no | nil |
| Network error or client timeout before the response headers arrive | yes, same key | nil if a retry gets 202 or 200; else `outbound request failed: <fixed reason>` |
| Network error or client timeout while the response body is read, any status, **including 202** | **no** | `read response body: <fixed reason>`, although the push may be delivered |
| 429 | yes, same key | `provider returned status 429: Too many requests. ...` if it persists |
| 503 and other 5xx | yes, same key | `provider returned status 503: Push delivery is temporarily unavailable. ...` if it persists |
| 409 | **no** | `provider returned status 409: This event is being delivered by another request. ...` |
| 401, 403, 404, 422 | no | `provider returned status N: <message>` |
| Context ends | no | error matching `context.Canceled` or `context.DeadlineExceeded` |

Each error is prefixed with `failed to send trigv notification:`. The retry rows apply only when the
response body was read; otherwise the third row applies.

**Known limitations** (recorded, not fixed here):

1. `Retry-After` is not honoured, for 429 or for 503 (Trigv documents it on both, and on 409, which
   is not retried at all). Retries come within about a second, so a 429 or 503 asking for a longer
   wait normally fails after three requests. A host can set `transport.WithRetryPolicy`.
2. `Send` can return an error for a delivered push: a failure while reading the response body is not
   retried, even on a 202, and a retry after an ambiguous failure can get 409 while the earlier
   attempt is still being delivered.
3. The key is new for every `Send`, is not exposed and cannot be chosen. Calling `Send` again after
   an error creates a new event and can push twice. Trigv's "retry with the same idempotency_key"
   message (409, 503) is not something the caller can act on.
4. Success does not prove a device received the push: the response (with `target_device_count`) is
   discarded.

### 3.8 Error messages and secrets

- `transport` puts Trigv's `message` field in the error, so 404 `Channel not found.` and 422
  validation messages reach the caller. It is cut at 100 bytes. The 422 `errors` object is not shown,
  so only the first validation error is visible.
- The excerpt is withheld, leaving only the status, if it holds the key, or shares 8 or more
  characters in a row with the key or with a word of the request body (channel, title, description
  and so on). A message about "characters" is hidden if the user's text contains that word.
- The key is in no URL, the transport reports fixed reasons for destination, network and redirect
  failures, cross-origin redirects are not followed, and the provider writes no log. The limits in
  `SECURITY.md` ("Limits of secret redaction") still apply.

### 3.9 Factory and description

`register.go` follows `ARCHITECTURE.md` §3.5 exactly (`providers/all/source_test.go` reads it): one
`notify.RegisterDescription(description)` and one `notify.Register("trigv", ...)` function literal,
a nil or wrong `transport` rejected with `regconfig.Invalid`, `CheckFormerKeys` and `CheckTypes` once
each, one `regconfig.StringField` per `Config` field with a literal key, then `validate`.

`describe.go`: `Name` `trigv`, `DisplayName` `Trigv`, `Categories` `push`, `Connection` HTTP, not
`SelfHosted`, no `HostCode`. Settings in this order:

| Key | Type | Flags | Label, example, default, choices |
|---|---|---|---|
| `transport` | from `regconfig.TransportSetting()` | | |
| `channel` | string | Required, Destination | "Channel"; example `general` |
| `api_key` | string | Required, Secret, Destination | "API key"; example `trgv_not-a-real-key` |
| `base_url` | URL | Destination, Advanced | "API address"; example `https://trigv.example.com`; default `https://api.trigv.com` |
| `level` | select | | "Level"; `info`, `success`, `warning`, `error` |
| `delivery_urgency` | select | | "Delivery urgency"; `standard`, `time_sensitive` |
| `template`, `custom_template` | `regconfig.TemplateSettings(false)...` | | |

`api_key` is a `Destination` because the key alone selects the workspace, and so who receives the
message (like `gotify`'s token; Pinglet differs because its namespace is a separate setting). Every
setting has `Help`; `level` and `delivery_urgency` help says that unset uses Trigv's default and a
custom template value wins.

### 3.10 Wiring and listings

| File | Change | Commit |
|---|---|---|
| `transport/wrapper.go`, `transport/wrapper_test.go` | §3.0 and its tests | 1 |
| `README.md` | the outbound header list | 1 |
| `providers/all/all.go` | blank import | 3 |
| `providers/all/all_test.go` | `wantProviderCount` 14, add `trigv` to the list | 3 |
| `providers/all/construction_test.go` | `usableConfigs` (`channel` `general`, `api_key` `FAKE`); `constructionCases` for every rule in §3.2, with `apiBaseCases("trigv")` | 3 |
| `providers/all/content_test.go` | `TestEveryProviderDeliversTitleAndBody`: title in `title`, body in `description` | 3 |
| `providers/all/description_test.go` | `wiringFixtures` (distinct values for every key); `TestDescriptions_Flags`: secret `api_key`, destination `api_key`, `base_url`, `channel` | 3 |
| `providers/all/secrets_test.go` | a `secretCases` entry with `secrets: []string{"api_key"}` and `invalid: {"api_key": badKeys}` (without `invalid`, `TestUnusableSecretsAreNotShown` checks nothing for Trigv); rows in `TestErrorsDoNotQuoteSettings` for `level` and `delivery_urgency`. The fake key is short and holds a character outside `crand.Text`'s alphabet (such as `Tv9q`), so the random key cannot contain it | 3 |
| `providers/all/testdata/settings.golden` | regenerate with `-update`, check the diff adds only the `trigv` block | 3 |
| `message.go` | add Trigv to the package doc comment | 3 |
| `docs/providers/trigv.md` | new page | 4 |
| `docs/providers/index.md` | row between Telegram and Webhook | 4 |
| `docs-site/zensical.toml` | `"providers/trigv.md"` after `telegram.md` | 4 |
| `docs/INTEGRATION.md` | a short bullet in the provider callouts (no `Retry-After`, an error can follow delivery, re-sending duplicates) | 4 |
| `ARCHITECTURE.md` §1 | add `trigv` to the package list | 4 |
| `SECURITY.md` "Credentials in providers" | Trigv's key goes in `Authorization: Bearer` | 4 |

Not changed: the `README.md` provider lists (only popular services, plus a link to the index), the
`docs/INTEGRATION.md` upgrade table (a new provider has no stored settings to upgrade),
`docs-site/ARCHITECTURE.md` and `docs-site/docs/` (not sources), `CHANGELOG.md` (release-please),
`providers/internal/render` (its golden test covers the existing built-ins). The provider lists in
`CLAUDE.md` and `GEMINI.md` are agent instructions: left to the maintainer.

## 4. Implementation plan

Every test command is memory-capped and run in the foreground (see `CLAUDE.md`). If
`systemd-run --user` is unavailable, stop and report. Fake transports are in-process; any fake that
redirects or could repeat stops on its own after a fixed number of requests; retry tests set a small
`MaxAttempts` and millisecond delays; generated long inputs have a fixed size set in the test.

### Phase 1: failing tests (Red)

Write them first in each commit and see them fail for the expected reason.

Commit 1, `transport/wrapper_test.go`:

- `sanitizeOutboundHeaders` keeps `Accept`, also given as `accept`.
- Through `Wrapper.Send` with one attempt, the server receives `Accept: application/json`; a request
  without it sends no `Accept` header. The two checks that `Accept` arrives fail before the
  change; the unset case already passes and guards against adding a default.

`providers/trigv/trigv_test.go` (table-driven, with a round tripper that records every body):

- Missing or invalid settings: the errors of §3.2, no request sent. Channel of 120 accepted, 121
  rejected.
- Request shape: method, `https://api.trigv.com/v1/events`, all four headers (`Accept` included),
  channel trimmed with case kept. Base URL: default, override, sub-path, trailing slash, rejected
  forms.
- Minimal and detailed payloads exactly (ignoring the random key); `Data` and time never sent; empty
  `EventType` omitted; a 121-character one sent as is.
- Title: caller's title unchanged, including 256 characters; derived from one line, from several
  lines, with leading blank lines, with CRLF; blank title replaced; 255 and 256 multi-byte runes;
  cut ending in a space; description unchanged; template without `title` ignores `msg.Title`.
- Description of 1001 characters sent whole.
- Title only; body only; neither (also white space only): error and no request.
- Template: `message` renamed; `description` kept; both is an error; `null`/`""` treated as unset;
  non-string values; `null`, array and invalid JSON output; `channel` overwritten; `url` and
  `image_url` passed through; `level`/`delivery_urgency` win over config and bad values rejected;
  config values applied, lower-cased, omitted when empty.
- `body`: alone, and with only a `title`, is an error and no request; `null` or `""` is ignored;
  beside `message` or `description` it passes through and the description is unchanged.
- Idempotency: non-empty and at most 190; same key on all attempts (503, 503, 202); different across
  two `Send` calls; a template-set key (constant string, number, `null`) is overwritten, and two
  sends with a constant one still differ.
- Status: 202 and 200 are nil; 409 makes one request; 429 is retried; 404 and 422 (with `errors`)
  messages appear in the error.
- A 202 whose body read fails: an error, and exactly one request.
- Secrets: the key is in no error for 4xx echoes, a transport error and a validator rejection.
- SSRF: validator rejection sends nothing; a cross-origin redirect is not followed and
  `Authorization` is not forwarded.
- Context cancellation matches `context.Canceled`.

`providers/trigv/register_test.go`: every config key reaches `cfg`; missing and nil `transport`;
registered name. `providers/trigv/main_test.go`: `TestMain` calling `testguard.Run(m)`, with the
first test. `providers/trigv/example_test.go`: `Example` in `package trigv_test`, fake key
`trgv_not-a-real-key`, context with timeout, no `// Output:` comment.

`providers/all`: the table rows of §3.10.

### Phase 2: implementation (Green)

The allowlist and doc comment (§3.0), then `providers/trigv/trigv.go`, then `register.go` and
`describe.go`, to the specification above.

### Phase 3: lint and coverage

```bash
go build ./... && go vet ./... && staticcheck ./...
GOARCH=386 go vet ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s -tags=integration ./...
grep -rn "github.com/Wikid82/charon" --include=*.go .   # expect nothing
```

Never raise or remove the `testguard` limit. `Terminated` or exit 143: check `journalctl -k` before
retrying.

### Phase 4: documentation

`docs/providers/trigv.md`, in the layout of `pinglet.md`: config table; typed and registry examples
with the key from the environment; built-in templates and what they do not send; the title rule;
custom-template keys including `url` and `image_url`, the `body` error, that `body` beside
`message` or `description` is ignored by Trigv, and that `idempotency_key` and `channel` are
overwritten; retries, the known limitations of §3.7 (`Retry-After` on 429 and 503,
errors after delivery, duplicates on re-send) and the rate limit; build-time errors; the
`events:write` scope; `base_url` is not a self-hosting claim. Then the other documentation rows of
§3.10.

## 5. Commit slicing strategy

One PR, merged with its commits kept so that the transport change gets its own changelog line. The
plan is committed by the main session (`docs: plan the Trigv provider`). Each commit builds and
passes all tests alone.

| # | Commit | Files | Depends on | Gate |
|---|---|---|---|---|
| 1 | `feat(transport): allow the Accept outbound header` | `transport/{wrapper.go,wrapper_test.go}`, `README.md` | none | Phase 3 in full |
| 2 | `feat: add the Trigv sender` | `providers/trigv/{trigv.go,trigv_test.go,main_test.go,example_test.go}` | 1 | build, vet, staticcheck; capped `scripts/test-coverage.sh` (`providers/trigv` at least 85%) |
| 3 | `feat: register and describe the Trigv provider` | `providers/trigv/{register.go,describe.go,register_test.go}`, `providers/all/*` and golden file, `message.go` | 2 | Phase 3 in full |
| 4 | `docs: document the Trigv provider` | `docs/providers/{trigv,index}.md`, `docs-site/zensical.toml`, `docs/INTEGRATION.md`, `ARCHITECTURE.md`, `SECURITY.md` | 3 | `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` |

Commit 2 needs commit 1: its request-shape test expects `Accept` to arrive. Registration and the
`providers/all` changes must share commit 3: `source_test.go` fails if a package calls
`notify.Register` without being imported by `all.go`. Commit 2 registers nothing, so it passes alone.

The commands for commit 2's gate and for the golden file:

```bash
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./providers/all -run TestSettingNamesAreStable -update
```

## 6. Acceptance criteria

- [ ] `go build ./...`, `go vet ./...`, `staticcheck ./...` and `GOARCH=386 go vet ./...` clean.
- [ ] Capped `scripts/test-coverage.sh` passes; `providers/trigv` and `transport` at least 85%.
- [ ] Every new exported identifier has a doc comment; no existing exported API changed.
- [ ] `Accept` is sent when set and absent when not; the README list and `Request.Headers` comment
      name it.
- [ ] No `github.com/Wikid82/charon` import; no new dependency.
- [ ] `providers/trigv/example_test.go` is in the commit that adds the provider, uses a fake key and
      touches no network.
- [ ] `notify.New("trigv", ...)` works through `providers/all`, and all conformance tests pass.
- [ ] The golden file diff only adds `trigv`.
- [ ] One random key per `Send`, the same on every retry, never the template's; the API key in no
      error.
- [ ] Title and description are never cut, except a derived title; a `body`-only template is an
      error.
- [ ] Docs site builds with `--strict`.

## 7. Before release

Recommended: a live test with a real key and channel, to confirm the success path, that error
responses come back as JSON with `Accept`, and how the 255 and 1000 limits are counted.
