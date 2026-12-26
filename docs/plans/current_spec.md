# Spec: Trigv provider

Issue [#12](https://github.com/StyxWorks/hermes/issues/12), listed in
[#116](https://github.com/StyxWorks/hermes/issues/116). Branch: `feat/trigv-provider` (already
checked out, off `development`).

## 1. Introduction

Add `providers/trigv`, which sends a `notify.Message` to a [Trigv](https://trigv.com) channel. Trigv
is a hosted push service with one ingest endpoint.

In scope because the maintainer asked for planning of issue #12. The issue says not to implement
without maintainer sign-off: implementation waits for approval of this plan.

### 1.1 Approved design (not reopened)

- New package `providers/trigv`, in the shape of `providers/pinglet`.
- Settings: API key (required, secret), channel (required), optional default `level` and
  `delivery_urgency`, and a `base_url` override with Pinglet's rules.
- The same custom-template mechanism as other providers. `message` is sent as Trigv's
  `description`. Values the template sets win over the configured defaults.
- No title: the start of the body is the title, since Trigv requires one.
- A new random idempotency key for each `Send`, reused across that `Send`'s transport retries.
- One channel per `Sender`. No change to the shared transport.
- A description over 1000 characters, or a caller's title over 255, is sent as is and Trigv rejects
  it. The user's text is never silently cut. A title derived from the body is our own, so it is
  fitted to 255; the full body still goes in the description.

## 2. Research findings

### 2.1 Trigv API

Fetched 2026-12-26 from `https://trigv.com/docs/{api,events,errors}/` and
`https://api.trigv.com/openapi.yaml`.

- `POST https://api.trigv.com/v1/events`, `Authorization: Bearer trgv_<8>_<32>`, JSON body. The key
  needs the `events:write` scope.
- `channel` (required, max 120, case-sensitive slug), `title` (required, max 255), `description`
  (max 1000), `event_type` (max 120), `level` (`info|success|warning|error`, default `info`),
  `delivery_urgency` (`standard|time_sensitive`, default `standard`), `url` and `image_url` (max
  2048), `idempotency_key` (max 190, unique per workspace; an empty string counts as none).
- `api_key` and `icon` body fields are rejected with 422. Unknown fields are ignored.
- 202 new event. 200 the key was already delivered (`already stored`). 401, 403, 404 (unknown or
  inactive channel), 409 (another request is delivering the key), 422 `{message, errors}`, 429 (60
  requests per minute per workspace), 503 (retry with the same key). 409, 429 and 503 send
  `Retry-After`.
- Error bodies are JSON with a `message` string.

**Not documented, so not relied on:** whether length limits count characters as code points (assumed,
as in OpenAPI `maxLength`), the channel slug grammar, how long idempotency keys are kept, what
happens when a key is reused with another body, and whether rejected requests count towards the rate
limit. There is no documented self-hosting (Apprise documents a self-hosted form of `trigv://` URLs,
which Trigv's docs do not confirm), so `base_url` is a test/compatible-host override only.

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

`render.MessageWithTitle` does not apply: Trigv shows its own title.

## 3. Technical specification

### 3.1 Exported API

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
- `Send`: how the title is chosen, that each call uses a new idempotency key unless the template sets
  one, that the response body is discarded, and that an error does not prove nothing was delivered.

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
2. For `title`, `message`, `description`, `level`, `delivery_urgency` and `idempotency_key`: a value
   of `null` or `""` counts as not set and the key is removed. So `{{toJSON .Data.x}}` with a missing
   key (it renders `null`) falls back to the default.
3. `title`, `message`, `description`, `idempotency_key`, if present, must be strings:
   `trigv payload "<key>" must be a string`.
4. Both `message` and `description` present: `trigv payload must not set both "message" and
   "description"`. Picking one would silently drop the other.
5. `message` alone is renamed to `description`. There is no `body` alias. The text is not altered.
6. `level` and `delivery_urgency`, if present, must be one of the exact lower-case values, as in
   Pinglet: `trigv payload "<key>" is not a supported value`.
7. Title (§3.5).
8. Set `level` and `delivery_urgency` from the config if the key is absent.
9. `idempotency_key`: a template's non-empty value is kept. Otherwise set `crand.Text()` (26
   characters, under the 190 limit). The body is marshalled once, so every transport retry repeats
   the key.
10. `channel` is always set to the configured channel, overwriting a template's (as `telegram` does
    with `chat_id`): one channel per Sender. Template keys are therefore not `Destination` settings.
11. Marshal and send.

Every other key passes through unchanged, including `url`, `image_url` and `event_type`, so custom
templates can use them. Fields Trigv does not know (`time`, `event`, `data` from a template copied
from another provider) are ignored by Trigv; `api_key` and `icon` get a 422.

A custom template using `message` works as in other providers. One that sets no `title` gets a title
derived from the rendered description, **not** from `msg.Title`: the template controls the content.
One that wants the caller's title sets `"title": {{toJSON .Title}}`.

A template-set `idempotency_key` lets a host deduplicate across `Send` calls. The cost: a key that
repeats for different messages makes Trigv answer 200 `already stored`, `Send` returns nil and
nothing is pushed. The provider page must say so.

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

Headers `Content-Type: application/json`, `User-Agent: render.DefaultUserAgent`,
`Authorization: Bearer <key>`. `Secrets: []string{key}`. `RetryOnlyIfUnsent` stays false: the
idempotency key makes a repeat safe. The response body and status (200 or 202) are discarded.
Transport errors are wrapped as `failed to send trigv notification: %w`. The provider logs nothing.

### 3.7 Retries and what the caller sees

Default policy: 3 attempts, 200 ms base and 2 s maximum backoff plus jitter.

| Case | Retried | `Send` returns |
|---|---|---|
| 202, or 200 `already stored` | no | nil |
| Network error or client timeout | yes, same key | nil if a retry gets 202 or 200; else `outbound request failed: <fixed reason>` |
| 429 | yes, same key | `provider returned status 429: Too many requests. ...` if it persists |
| 503 and other 5xx | yes, same key | `provider returned status 503: Push delivery is temporarily unavailable. ...` if it persists |
| 409 | **no** | `provider returned status 409: This event is being delivered by another request. ...` |
| 401, 403, 404, 422 | no | `provider returned status N: <message>` |
| Context ends | no | error matching `context.Canceled` or `context.DeadlineExceeded` |

Each error is prefixed with `failed to send trigv notification:`.

**Known limitations** (recorded, not fixed here; the transport does not change):

1. `Retry-After` is not honoured. A 429 asking for 60 s is retried within about a second, so it
   normally fails, after using three requests. A host can set `transport.WithRetryPolicy`.
2. After an ambiguous failure, a retry can get 409 while the earlier attempt is still being
   delivered. `Send` returns an error although the push may arrive.
3. The generated key is not exposed. Calling `Send` again after an error creates a new event and can
   push twice. Trigv's "retry with the same idempotency_key" message is only actionable with a
   template-set key.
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

| File | Change |
|---|---|
| `providers/all/all.go` | blank import |
| `providers/all/all_test.go` | `wantProviderCount` 14, add `trigv` to the list |
| `providers/all/construction_test.go` | `usableConfigs` (`channel` `general`, `api_key` `FAKE`); `constructionCases` for every rule in §3.2, with `apiBaseCases("trigv")` |
| `providers/all/content_test.go` | `TestEveryProviderDeliversTitleAndBody`: title in `title`, body in `description` |
| `providers/all/description_test.go` | `wiringFixtures` (distinct values for every key); `TestDescriptions_Flags`: secret `api_key`, destination `api_key`, `base_url`, `channel` |
| `providers/all/secrets_test.go` | a `secretCases` entry; rows in `TestErrorsDoNotQuoteSettings` for `level` and `delivery_urgency`. The fake key is short and holds a character outside `crand.Text`'s alphabet (such as `Tv9q`), so the random key cannot contain it |
| `providers/all/testdata/settings.golden` | regenerate with `-update`, check the diff adds only the `trigv` block |
| `message.go` | add Trigv to the package doc comment |
| `docs/providers/trigv.md` | new page |
| `docs/providers/index.md` | row between Telegram and Webhook |
| `docs-site/zensical.toml` | `"providers/trigv.md"` after `telegram.md` |
| `docs/INTEGRATION.md` | a short bullet in the provider callouts (no `Retry-After`, duplicates on re-send) |
| `ARCHITECTURE.md` §1 | add `trigv` to the package list |
| `SECURITY.md` "Credentials in providers" | Trigv's key goes in `Authorization: Bearer` |

Not changed: `README.md` (it lists only popular services and links the index), the
`docs/INTEGRATION.md` upgrade table (a new provider has no stored settings to upgrade),
`docs-site/ARCHITECTURE.md` and `docs-site/docs/` (not sources), `CHANGELOG.md` (release-please),
`providers/internal/render` (its golden test covers the existing built-ins), `transport/`. The
provider lists in `CLAUDE.md` and `GEMINI.md` are agent instructions: left to the maintainer.

## 4. Implementation plan

Every test command is memory-capped and run in the foreground (see `CLAUDE.md`). If
`systemd-run --user` is unavailable, stop and report. Fake transports are in-process; any fake that
redirects or could repeat stops on its own after a fixed number of requests; retry tests set a small
`MaxAttempts` and millisecond delays; generated long inputs have a fixed size set in the test.

### Phase 1: failing tests (Red)

Write them first in each commit and see them fail for the expected reason.

`providers/trigv/trigv_test.go` (table-driven, with a round tripper that records every body):

- Missing or invalid settings: the errors of §3.2, no request sent. Channel of 120 accepted, 121
  rejected.
- Request shape: method, `https://api.trigv.com/v1/events`, headers, channel trimmed with case kept.
  Base URL: default, override, sub-path, trailing slash, rejected forms.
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
- Idempotency: non-empty and at most 190; same key on all attempts (503, 503, 202); different across
  two `Send` calls; template key kept; `.Data` key missing gives a generated one.
- Status: 202 and 200 are nil; 409 makes one request; 429 is retried; 404 and 422 (with `errors`)
  messages appear in the error.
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

`providers/trigv/trigv.go`, then `register.go` and `describe.go`, to the specification above.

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
custom-template keys including `url`, `image_url`, `idempotency_key` and its repeat hazard;
retries, the known limitations of §3.7 and the rate limit; build-time errors; the `events:write`
scope; `base_url` is not a self-hosting claim. Then the other documentation rows of §3.10.

## 5. Commit slicing strategy

One PR. The plan itself is committed first by the main session (`docs: plan the Trigv provider`).
Each commit builds and passes all tests alone.

| # | Commit | Files | Depends on | Gate |
|---|---|---|---|---|
| 1 | `feat: add the Trigv sender` | `providers/trigv/{trigv.go,trigv_test.go,main_test.go,example_test.go}` | none | build, vet, staticcheck; capped `scripts/test-coverage.sh` (`providers/trigv` at least 85%) |
| 2 | `feat: register and describe the Trigv provider` | `providers/trigv/{register.go,describe.go,register_test.go}`, `providers/all/*` and golden file, `message.go` | 1 | Phase 3 in full |
| 3 | `docs: document the Trigv provider` | `docs/providers/{trigv,index}.md`, `docs-site/zensical.toml`, `docs/INTEGRATION.md`, `ARCHITECTURE.md`, `SECURITY.md` | 2 | `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` |

Registration and the `providers/all` changes must share commit 2: `source_test.go` fails if a
package calls `notify.Register` without being imported by `all.go`. Commit 1 registers nothing, so it
passes alone.

The commands for commit 1's gate and for the golden file:

```bash
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./providers/all -run TestSettingNamesAreStable -update
```

## 6. Acceptance criteria

- [ ] `go build ./...`, `go vet ./...`, `staticcheck ./...` and `GOARCH=386 go vet ./...` clean.
- [ ] Capped `scripts/test-coverage.sh` passes; `providers/trigv` at least 85%.
- [ ] Every new exported identifier has a doc comment; no existing exported API changed.
- [ ] No `github.com/Wikid82/charon` import; no new dependency.
- [ ] `providers/trigv/example_test.go` is in the commit that adds the provider, uses a fake key and
      touches no network.
- [ ] `notify.New("trigv", ...)` works through `providers/all`, and all conformance tests pass.
- [ ] The golden file diff only adds `trigv`.
- [ ] One random key per `Send`, the same on every retry; the API key in no error.
- [ ] Title and description are never cut, except a derived title.
- [ ] Docs site builds with `--strict`.

## 7. Open for the maintainer

The plan proceeds on the choice shown; say so to change it.

1. `event_type` is sent by `detailed` only (§3.3), not also by `minimal`.
2. A template may set `idempotency_key` (§3.4 step 9). The alternative is to always overwrite it,
   which removes the silent-repeat hazard and the only way to deduplicate across `Send` calls.
3. A custom template with no `title` does not fall back to `msg.Title` (§3.4).
4. A live test with a real key before release, to confirm the success path and how 255 and 1000 are
   counted.
