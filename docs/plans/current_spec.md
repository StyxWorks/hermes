# Technical Spec: `providers/pinglet` — Pinglet push notifications

- **Source**: GitHub issue #11, "Add provider: Pinglet".
- **Scope authorization**: the maintainer explicitly asked, in the conversation that produced this
  spec, for issue #11 to be planned. That clears CLAUDE.md's "no new provider integrations without
  an explicit ask" gate **for planning only**. The issue's own note ("do not implement without
  maintainer sign-off") still applies: **implementation requires the maintainer's explicit approval
  of this plan.**
- **Status**: plan approved by the maintainer (2026-12-18); implementation may begin per §6. Maintainer
  decisions: edit `CLAUDE.md` and `GEMINI.md` in lockstep; the §5 item 9 redirect/`transport/` question
  is deferred ("cross that bridge when we get there").
- **Research date**: 2026-12-18 (Pinglet docs fetched live; see §2.1 for citations and confidence).

---

## 1. Introduction

### 1.1 What this adds

A new provider package, `providers/pinglet`, implementing `notify.Sender` for
[Pinglet](https://pinglet.dev/): an HTTP-POST-to-push service (iOS/Android/desktop). The sender POSTs
a JSON message to a Pinglet topic address, authenticated with a namespace-scoped publish key sent as
`Authorization: Bearer pinglet_<64 hex>`. It is a sibling of `providers/ntfy` and `providers/gotify`
and goes through the shared `transport.Wrapper` like them.

### 1.2 Why it is in scope

Issue #11: newest entrant in the "HTTP POST -> push" niche this module already covers, and not in
Apprise's catalog (per the issue). The maintainer's explicit ask clears the scope gate for
planning. It is the module's second post-extraction provider addition, after `webpush` (#14).

### 1.3 Non-goals

- No other new provider. No Charon-side wiring (and no `github.com/Wikid82/charon/*` import — module
  path is `github.com/styxworks/hermes`).
- **No receiving/subscription side**: no topic creation API, no `/v1/{ns}/topics`, no history,
  devices, check-ins/heartbeats, or key management (`/v1/keys`, `/v1/whoami`). Publish only.
- **No `?rewrite=` support** (server-side translation of Alertmanager/Uptime Kuma/Komodo payloads).
  Hermes always sends its own native JSON.
- **No key-addressed endpoint** (`POST /v1/{ns}/{topic-key}/publish`) in v1; see §8 Decision D4.
- No change to `transport/` and no new exported identifier outside `providers/pinglet`.
- **No click/tap URL or icon field** in v1 (decided; see §8).
- No client-side enforcement of Pinglet's ~4 KB payload budget or plan limits (server truncates or
  returns 413; see §3.5).

---

## 2. Research Findings

### 2.1 Pinglet API (fetched from pinglet.dev docs; not invented)

Sources: [home](https://pinglet.dev/), [docs index](https://pinglet.dev/docs/),
[publishing](https://pinglet.dev/docs/publishing/), [message anatomy](https://pinglet.dev/docs/messages/),
[plans, limits & errors](https://pinglet.dev/docs/plans-limits-errors/),
[API reference](https://pinglet.dev/docs/api-reference/),
[webhooks guide](https://pinglet.dev/docs/webhooks/), [Apprise guide](https://pinglet.dev/docs/apprise/).
Note: the pages were retrieved through a summarizing fetcher, not read raw. Confidence labels below
reflect that; the maintainer should confirm against a live key before merge (§7 manual smoke).

| Fact | Detail | Confidence |
|---|---|---|
| Base URL | `https://pinglet.dev`. Only host documented. `pinglet.net` is an unaffiliated company. | High |
| Publish by name | `POST https://pinglet.dev/{namespace}/{topic-name}`; topic auto-created on first publish. | High (stated on 3 pages) |
| Publish by key | `POST https://pinglet.dev/v1/{namespace}/{topic-key}/publish`; never auto-creates; unknown key -> 404. Topic keys are random, not choosable. | High |
| Auth | `Authorization: Bearer pinglet_<64 hex chars>`. Key is namespace-scoped, scope `publish` or `admin`, minted in web dashboard, shown once, revocable. Required to **send**; no account needed to **receive**. | High |
| Content type | `Content-Type: application/json`. | High |
| Topic name rules | 1-32 chars of `a-z 0-9 - _`, starting and ending with letter/digit. Namespace rules **not documented**. | High (topic) / none (namespace) |
| Body fields | `message` (required; alias `body`), `title` (default: topic name), `priority` (`silent`/`normal`/`urgent`, default `normal`; numeric rejected 400), `level` (`error`/`warning`/`success`/`info`, display colour only, default `info`), `badges` (flat object, max 3 pairs, key <=24, value <=32 chars; over-length -> 400), `data` (flat object of scalars, **Pro plan only**, key <=64, string value <=256; dropped silently on Solo). | High for names/enums; medium for limits |
| Unknown fields | **Undocumented** whether extra top-level fields (e.g. Hermes `time`/`event`) are ignored or rejected. | Unknown |
| Click/tap URL / icon | Landing page says the Send API can set "a title and a tap-through URL", but the message-anatomy page documents **no** URL/click or icon field. Contradictory; no field name available. | Unresolved |
| Size limit | Whole payload ~4 KB. Over-long `message` is truncated (ends with an ellipsis, response `truncated: true`). Title+data+badges alone over budget -> 413. | High |
| Success response | JSON: `message_id`, `topic`, `key`, `name`, `url` (share link), `subscribers`, `delivered`, `failed`, optional `truncated`. Success status code (200 vs 201/202) **not documented**. | High (fields) / none (code) |
| Errors | 400 malformed JSON / empty message / bad priority or level / over-length badges+data / invalid topic name; 401 missing/invalid/revoked key; 402 monthly cap or billing; 403 key not scoped to namespace or topic cap; 404 unknown key; 413; 429 rate limit. Body is JSON with a human-readable explanation, schema unspecified. | High |
| Retry guidance | Reported by the summarizing fetcher as: retry 429 and 5xx with backoff; other 4xx are request bugs. **Unverified**: the publishing page gave no retry guidance and the plans-limits-errors page was not independently re-fetched for this revision, so this row is not cited to a page. The transport's retry set is the standard one regardless. `Retry-After` not documented. No numeric rate limits. | Unverified |
| Quotas | Solo 10,000/mo, Pro 250,000/mo; every publish counts >= 1. | High |
| Self-hosting | **Not mentioned anywhere.** Treated as a hosted-only service. | High (that docs are silent) |

### 2.2 Existing code (read directly)

- `providers/ntfy/ntfy.go` / `register.go`: `Config{URL, Token, Template, CustomTemplate}`;
  `New(cfg, w) *Client`; `Send` selects template via `render.SelectTemplate(c.cfg.Template,
  c.cfg.CustomTemplate, render.MinimalTemplate, render.DetailedTemplate)`, renders with
  `render.TemplateData(msg)`, unmarshals into `map[string]any`, requires `message`, then sends via
  `wrapper.Send(ctx, transport.Request{URL, Headers, Body})`. Bearer token goes in
  `Authorization`. Registered with `notify.Register("ntfy", ...)`; factory reads
  `config["transport"].(*transport.Wrapper)` and uses `regconfig.StringField`.
- `providers/pushover/pushover.go`: `BaseURL` override with a package-level `defaultBaseURL`
  constant — the pattern to reuse for `BaseURL`.
- `providers/internal/render`: `SelectTemplate` already takes the built-in minimal/detailed
  templates **as parameters**, so a provider may supply its own built-ins without touching the
  shared package. `render.MinimalTemplate` emits `message,title,time,event`; `DetailedTemplate`
  adds `data` — both include top-level fields Pinglet is not documented to accept (§2.1 "Unknown
  fields").
- `transport/wrapper.go`: `sanitizeOutboundHeaders` already allowlists `content-type`,
  `user-agent`, `x-request-id`, `x-gotify-key`, `authorization` — **no allowlist change needed.**
  `Send` treats status `>= 400` as error (L223-228; hint from `extractProviderErrorHint`, L387-410:
  only `description`/`message`/`error`/`error_description` string fields, truncated to 100 chars)
  and anything below as success. `transport/retry.go` `shouldRetry` retries network errors, 429 and
  5xx — consistent with the (unverified, see §2.1) Pinglet retry guidance; 401/402/403/404/413/400 fail
  immediately. `hasDisallowedQueryAuthKey` rejects `token/auth/apikey/api_key` query params; not an
  issue because Pinglet's key travels in the header and the URL has no query.
- **Wrapper error/secret findings (read directly):** (a) transport failures are reduced to a fixed
  reason string by `sanitizeTransportErrorReason` (`wrapper.go` L206, L238, L360-381) so the
  underlying error text (URL, etc.) is not echoed; (b) HTTP >= 400 errors include only the
  provider-supplied hint (L223-227) — the request headers/body are never put in an error, so the key
  can only leak if Pinglet itself echoes it in an error `message`, which is not expected; (c)
  `validateDestination` returns fixed strings (L251-278) and **rejects userinfo and fragments at
  L272**, so a `BaseURL` of `https://u:p@host` is rejected by the Wrapper even if the injected
  validator passes it through; (d) 2xx response bodies are returned in `Result.ResponseBody` (L230)
  and are not placed in errors by the Wrapper.
- **Redirect / Authorization finding:** `applyRedirectGuard` (L304-324) only chains the host's
  `CheckRedirect` and re-runs `validateDestination` on the target; **it does not strip or filter the
  `Authorization` header itself.** Whether the header survives a cross-host redirect therefore
  depends on the `*http.Client` the host's `ClientFactory` returns. Go's standard `net/http` client
  drops `Authorization` when a redirect goes to a different, non-subdomain host (stdlib behavior, not
  verified in this repo's code or tests; the existing redirect tests at `wrapper_test.go` L201-237
  only cover blocked targets and never assert on `Authorization`). A custom client/`CheckRedirect`
  that re-adds headers would leak the key. **Test requirement added (§5, Phase 1 item 9):** a
  pinglet-level test with the standard-library client proves the key is not sent to a second host
  after a cross-host redirect. If that test fails, escalate to the maintainer — the fix would be a
  `transport/` change (strip `Authorization` in the redirect guard), which this plan does not
  currently include.
- `providers/internal/regconfig` already has `StringField`, `IntField`, `StringSliceField`.
- `providers/all/all.go` + `all_test.go`: blank-import list and `wantProviderCount = 9` (currently
  includes webpush); both must change together.
- `factory.go`: no changes; Pinglet fits `Factory func(map[string]any) (Sender, error)`.

### 2.3 Documentation touchpoints (each line reference verified by reading the file)

Edit:
- `README.md`: L4-5 provider sentence; provider table (row for `providers/ntfy` at L99, add a
  `providers/pinglet` row alongside); "Project status" paragraph L225-232 (L228 names webpush as "the
  one deliberate, maintainer-approved exception").
- `ARCHITECTURE.md`: L4-5 intro provider list (starts "Discord, Slack, Gotify, Pushover,") and L19-20
  numbered provider list (`... ntfy, telegram, webhook, email, webpush`).
- `docs/INTEGRATION.md`: L26-27 provider sentence, L43-44 "two or more of {...}" list, optional example
  near L165.
- `message.go` L3-5: **exported package doc comment** listing providers (Discord, Slack, Gotify,
  Pushover, Ntfy, Telegram, generic webhook, and email). Comment-only change to a `.go` file;
  delegate to `go-dev`/`docs-writer`, not a behavior change.
- `SECURITY.md` L46-50 "Credentials in providers": the paragraph enumerating where each provider
  carries its secret ("Gotify and ntfy send their token in a request header; Web Push sends a signed
  VAPID token"). Add Pinglet: sends a Bearer key in the `Authorization` header (no secret in the URL
  or body).
- `GEMINI.md` L8-9: same provider list as CLAUDE.md. It is an agent-instruction file mirroring
  CLAUDE.md; update it in the docs commit and flag it in the PR (its list, like CLAUDE.md's, is
  scope-gate text).

Edit, **approved by the maintainer** (keep in lockstep with `GEMINI.md`):
- `CLAUDE.md` L8-9 Big Picture provider list. Make the identical provider-list change as in
  `GEMINI.md`, in the same docs commit. Touch only the provider list; do not alter the scope-gate
  wording otherwise.

Checked, no change needed:
- `ARCHITECTURE.md` L79 (naming example `webpush`), L91 (webpush-specific `Config` note), L185
  (naming example `webpush`) are webpush-specific illustrations. ARCHITECTURE.md has **no
  per-provider table or section** (grep for provider names shows only the L4-5 intro and L19-20
  list), so there is no `providers/pinglet` row/section to add beyond those two list edits.
  Pinglet is an ordinary `Config{...Template, CustomTemplate}` HTTP provider that follows §3.2
  unchanged (it has a `Template`/`CustomTemplate` pair), so no new convention note is warranted.

`CHANGELOG.md` is generated by release-please — do not edit. `docs-site/docs/` is generated by
`docs-site/scripts/sync-docs.sh` — do not edit.

---

## 3. Technical Specification

### 3.1 Package layout

```
providers/pinglet/
  pinglet.go         # Config, Client, New, Send, built-in templates, helpers
  pinglet_test.go
  register.go        # init(): notify.Register("pinglet", ...)
  register_test.go
```

Package doc comment: `Package pinglet implements notify.Sender for Pinglet (https://pinglet.dev).`

### 3.2 `Config` (exported, `pinglet.go`)

```go
// Config configures a Pinglet Sender.
type Config struct {
	// Namespace is the Pinglet namespace that owns the topic and that
	// APIKey is scoped to (the "acme" in https://pinglet.dev/acme/alerts).
	// Required.
	Namespace string

	// Topic is the topic name within Namespace: 1-32 characters of
	// a-z, 0-9, "-" or "_", starting and ending with a letter or digit.
	// The topic is created on first publish. Required.
	Topic string

	// APIKey is a Pinglet publish key ("pinglet_" + 64 hex characters),
	// sent as "Authorization: Bearer <APIKey>". Required. Secret: never
	// logged, never included in returned errors.
	APIKey string

	// BaseURL overrides the Pinglet API base (default
	// https://pinglet.dev). Pinglet documents no self-hosted deployment,
	// so this is a documented test/compatible-host override (Decision D3).
	// Userinfo, query and fragment are rejected.
	// Optional. The resulting URL is still validated by the Wrapper's
	// URLValidator.
	BaseURL string

	// Priority is the default message priority: "silent", "normal" or
	// "urgent" (case-insensitive). Empty omits the field (server default
	// "normal"). A "priority" key produced by the template wins.
	Priority string

	// Level is the default display level: "info", "success", "warning" or
	// "error" (case-insensitive). Empty omits the field (server default
	// "info"). A "level" key produced by the template wins.
	Level string

	// Template selects the JSON payload shape: "minimal" (default),
	// "detailed", or "custom" (uses CustomTemplate).
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is "custom". It must render a JSON object containing
	// "message" (or its alias "body").
	CustomTemplate string
}

type Client struct{ cfg Config; wrapper *transport.Wrapper }
var _ notify.Sender = (*Client)(nil)
func New(cfg Config, w *transport.Wrapper) *Client
func (c *Client) Send(ctx context.Context, msg notify.Message) error
```

Required: `Namespace`, `Topic`, `APIKey`. Secret: `APIKey` only (the Topic is not a secret; the
topic-*key* share link is out of scope). Rationale for `Namespace`+`Topic` rather than the issue's
sketched `TopicURL`: the URL shape is fixed by Pinglet (`{base}/{ns}/{topic}`), so two typed fields
let the provider validate the topic grammar and percent-escape path segments instead of trusting a
caller-built URL; the `BaseURL` seam still covers alternate hosts.

`Client.cfg` has no `String()`/`GoString()`, and the package must never print it; the doc comment on
`APIKey` states this. A redacting `String()`/`GoString()` on `Config` was **considered and rejected**
(Decision D11): no other provider's `Config` does it, and adding it only here would be inconsistent
surface area. Tests assert the key never appears in any returned error.

### 3.3 Payload and `notify.Message` mapping

| `notify.Message` | Pinglet field | Notes |
|---|---|---|
| `Body` | `message` | Required by Pinglet. |
| `Title` | `title` | **Omitted when empty** (built-in templates use a conditional), so Pinglet's default (topic name) applies. |
| `Data` | `data` (detailed template only) | Flat scalars only; Pro-only (silently dropped on Solo); nested values dropped silently server-side; over-length -> 400. Documented caveat. The minimal template does not send `data`. |
| `EventType`, `Timestamp` | not sent by built-ins | Not documented fields; available to custom templates (`.EventType`, `.Time`). |
| `Config.Priority` / `Config.Level` | `priority` / `level` | Injected after render when the rendered object does not already set them (mirrors pushover's token/user injection). |

**Template handling — deliberate deviation from ntfy.** Same engine and selection
(`render.SelectTemplate`, `render.TemplateData`, `render.Render`), but the provider passes its **own**
built-in templates instead of `render.MinimalTemplate`/`render.DetailedTemplate`, because the shared
ones carry `time`/`event` top-level fields that Pinglet is not documented to accept:

- `minimalTemplate`: a JSON object with `"message": {{toJSON .Message}}` and, **only when `.Title`
  is non-empty** (`{{if .Title}}...{{end}}`, with the comma placed inside the conditional so output
  is always valid JSON), `"title": {{toJSON .Title}}`.
- `detailedTemplate`: the same, plus `"data": {{toJSON .Data}}`.

Unknown-field handling (Decision D1): keep these Pinglet-specific templates (no `time`/`event`);
a live probe of whether Pinglet ignores unknown fields is part of the manual smoke (§7). If it does,
the maintainer may later reuse the shared constants; that is not part of this plan.
Test requirement: whitespace-only vs empty title behavior is exactly "empty string omits"; tests
cover both a non-empty and empty title producing valid JSON.

### 3.4 `Send` algorithm (`pinglet.go`)

1. Trim and validate `Namespace`, `Topic`, `APIKey` non-empty; error text of the form
   `pinglet namespace is not configured` (matching ntfy's "is not configured" wording).
2. Validate `Topic` against `^[a-z0-9]([a-z0-9_-]{0,30}[a-z0-9])?$` (1 char allowed; 1-32 total).
   Validate `Namespace` (grammar undocumented; do not over-constrain): reject `/`, any whitespace,
   any control character, and a `.` or `..` path segment (i.e. the namespace equals `.` or `..`). Validate `Priority`/`Level` (if set) against the enums, lower-casing.
   All as fail-fast errors before any network I/O.
3. Build URL: `base + "/" + url.PathEscape(ns) + "/" + url.PathEscape(topic)` where `base` is
   `strings.TrimRight(BaseURL, "/")` or `defaultBaseURL = "https://pinglet.dev"`. Reject a
   `BaseURL` that does not parse or carries userinfo, a query or a fragment (the Wrapper also rejects
   userinfo at `wrapper.go` L272 as defense in depth). The URL is **not** pre-validated
   here; `transport.Wrapper` runs `URLValidator` (SSRF policy) — no bypass.
4. Select template, `render.Render`, `json.Unmarshal` into `map[string]any` (`invalid JSON
   payload: %w`).
5. Require a non-empty string `message` (or `body`) in the payload; otherwise
   `pinglet payload must include a 'message' field`. Reject non-string `priority` (numeric is a 400
   upstream) and out-of-enum `priority`/`level` from a custom template with a local error.
6. Inject `priority`/`level` from Config when absent (a template-produced value wins; the injected
   Config value is enum-validated in step 2); re-marshal.
7. Headers: `Content-Type: application/json`, `User-Agent: render.DefaultUserAgent`,
   `Authorization: Bearer <APIKey>`.
8. `c.wrapper.Send(ctx, transport.Request{URL, Headers, Body})`; wrap failure as
   `fmt.Errorf("failed to send pinglet notification: %w", err)`. The 2xx response body (which contains
   a share-link `url`) is discarded: never logged, never placed in an error.

### 3.5 Error handling / retry / status behavior (no transport changes)

| Case | Behavior |
|---|---|
| 2xx | Success. `delivered`/`failed`/`subscribers` ignored: a 2xx with `failed > 0` or `subscribers == 0` is **not an error** (Decision D5). |
| 429, 5xx, network errors | Retried by `transport.Wrapper` per its `RetryPolicy` (standard retry set; Pinglet's own guidance is unverified, §2.1). `Retry-After` is not honored (undocumented; shared wrapper behavior). |
| 400, 401, 402, 403, 404, 413 | Non-retryable; surfaced as `provider returned status N[: hint]` wrapped by `Send`. 402 (quota/billing) and 403 are host-actionable and distinct from transient failures, but no typed/sentinel error is added (Decision D10); hosts match on the message text like with every other provider. |
| Body > ~4 KB | Server truncates `message` (still 2xx) or returns 413 when title/data/badges alone overflow. Not pre-checked. |
| Context cancel/timeout | Propagated through the Wrapper. |
| Error hygiene | The key is only ever placed in a request header. Evidence (§2.2): transport failures are reduced to fixed reason strings (`wrapper.go` L206/L238/L360-381) and HTTP errors carry only a <=100-char provider hint (L223-227, L387-410). The plan does not rely on the Wrapper alone: the guarantee is **verified by the secret-hygiene tests** (§5 items 5, 9, 10, 11), which must pass. |

### 3.6 SSRF / DI seams

No new DI seam. Destination validation is entirely the injected `transport.URLValidator` +
`ClientFactory`; the default validator requires `https://` unless `WithAllowHTTP(true)`. Default
destination is a fixed public host; `BaseURL` is the only caller-influenced part of the destination
and still goes through the validator (and the Wrapper rejects userinfo/fragment, L272). `Namespace`/`Topic` are path-escaped and grammar-checked, so
they cannot inject path traversal, query, or userinfo into the URL.

### 3.7 `register.go`

`notify.Register("pinglet", factory)` — lowercase, no underscores (ARCHITECTURE §3.1/§3.6 convention).
Factory: assert `config["transport"].(*transport.Wrapper)` non-nil else
`pinglet: config["transport"] must be a non-nil *transport.Wrapper`; build `Config` from
`regconfig.StringField` keys `namespace`, `topic`, `api_key`, `base_url`, `priority`, `level`,
`template`, `custom_template`; return `New(cfg, w), nil`. No panics; config validation happens in
`Send` (same as ntfy). Doc comment lists every key like ntfy's.

### 3.8 `providers/all`

Add `_ "github.com/styxworks/hermes/providers/pinglet"` (alphabetical, between `ntfy` and
`pushover`); bump `wantProviderCount` from 9 to 10 and add `"pinglet"` to the `want` list.

### 3.9 Public API diff

Additive only: package `github.com/styxworks/hermes/providers/pinglet` exporting `Config`, `Client`,
`New`, `(*Client).Send`, plus registry key `"pinglet"`. No existing exported identifier changes.

---

## 4. Documentation updates (done in the final commit)

- `README.md`: L4-5 provider sentence; add a `providers/pinglet` table row
  (`Namespace`, `Topic`, `APIKey`, `BaseURL` optional test/compatible-host override, `Priority`/`Level`
  optional; "Sends `APIKey` as `Authorization: Bearer`; hosted service, topic auto-created on first
  publish; `data` field is Pro-only"); extend the "Project status" paragraph (L225-232: webpush is no
  longer the *one* exception — Pinglet is the **second**, maintainer-approved via #11).
- `ARCHITECTURE.md`: L4-5 and L19-20 provider lists only (no per-provider table/section exists; no
  other change — see §2.3).
- `docs/INTEGRATION.md`: L26-27 sentence, L43-44 list, short `notify.New("pinglet", ...)` /
  `pinglet.New` example.
- `message.go` L3-5 exported package doc comment: add Pinglet to the provider list.
- `SECURITY.md` L46-50: add Pinglet to the credentials paragraph (Bearer key in the `Authorization`
  header).
- `GEMINI.md` L8-9: add Pinglet to the provider list (flag in PR).
- `CLAUDE.md` L8-9: add Pinglet to the provider list, identical to `GEMINI.md` (maintainer-approved).
- Doc comments on every new exported identifier (in the code commits).
- Do **not** edit `CHANGELOG.md` (release-please) or `docs-site/docs/` (generated); verify with
  `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)`.

---

## 5. Implementation Plan

**Phase 1 — Red (tests first, `pinglet_test.go`, table-driven where possible; reuse the
`capturingRoundTripper` / `newTestWrapper` / passthrough-validator scaffold from ntfy's tests):**

1. Config validation: empty namespace/topic/key; topic grammar table (valid: `a`, `prod-errors`,
   `a_b`, 32 chars; invalid: empty, 33 chars, uppercase, leading/trailing `-`/`_`, `a/b`, `a b`,
   `..`); namespace rejection table (`/`, whitespace, control chars, `.`, `..`; `a.b` and `acme` accepted); bad `Priority`/`Level` enums; case-insensitive enums accepted.
2. Request shape: method POST, URL `https://pinglet.dev/<ns>/<topic>` by default, `BaseURL` override
   (with and without trailing slash), `BaseURL` with query rejected, `BaseURL` with userinfo (`https://u:p@host`) rejected (by pinglet, or
   at minimum by the Wrapper at L272 when the injected validator passes it through; assert no request
   is made and the error contains neither `u` nor `p` credentials), path escaping of namespace,
   headers (`Authorization: Bearer <key>`, `Content-Type`, `User-Agent`).
3. Payload: minimal template body exactly `{message,title}` for a non-empty title and `{message}`
   (no `title` key, still valid JSON) for an empty title; detailed adds `data`; custom template;
   missing `message` rejected; `body` alias accepted; numeric `priority` from custom template
   rejected; Config `Priority`/`Level` injected when absent and not overriding template values.
4. Status behavior with `MaxAttempts` > 1 and a stub sleeper/retry policy: 200/201/202 succeed;
   429 then 200 retries and succeeds; 500 retries; 400/401/402/403/404/413 fail after exactly one
   attempt with `provider returned status N`.
5. Secret hygiene: error strings from 401, from transport failure, and from invalid template never
   contain the API key.
9. Redirect: with the standard-library `http.Client` (via `ClientFactory`) and two distinct hosts
   (e.g. `localhost` and `127.0.0.1` httptest servers, passthrough validator), a 302/307 from the first
   to the second must not deliver the `Authorization` header to the second host. Records the finding
   in §2.2; failure means escalate (possible `transport/` change), not silently skip.
10. 2xx success-body non-echo: a 2xx response whose body contains the API key (and a share `url`)
    returns `nil`, and a failing call's error never contains any 2xx body text; confirms the response
    body is discarded.
11. 4xx hint hygiene: a 4xx whose JSON `message` echoes the key is documented behavior (hint is
    provider-controlled); the test asserts that a normal 401 body does not contain the key and records
    that the module does not scrub provider hints (matches every other provider).
6. SSRF: validator rejecting the URL surfaces an error and makes no request (inject a rejecting
   validator).
7. `register_test.go`: factory round trip threads every key into `client.cfg`; missing/nil
   transport returns error not panic; `"pinglet"` appears in `RegisteredTypes()`.
8. `providers/all/all_test.go`: count 10 and `"pinglet"` in `want` (fails until import added).

**Phase 2 — Green:** implement `pinglet.go`, then `register.go`, then the `all` import.

Non-goal: a redacting `String()`/`GoString()` on `Config` (considered and rejected, Decision D11).

**Phase 3 — Lint/coverage:** `go build ./...`, `go vet ./...`, `staticcheck ./...`,
`go test ./...`, `scripts/test-coverage.sh` (>= 85% for `providers/pinglet`; target >= 90%),
`grep -r "Wikid82/charon" --include=*.go .` empty.

**Phase 4 — Docs:** §4.

---

## 6. Commit Slicing Strategy

Single PR, four ordered commits; each builds and passes tests alone.

1. `feat(pinglet): add Pinglet Sender with Config, New and Send`
   - Files: `providers/pinglet/pinglet.go`, `providers/pinglet/pinglet_test.go`.
   - Depends on: nothing (uses existing `render`, `transport`, `notify`).
   - Gate: build/vet/staticcheck clean; `go test ./providers/pinglet/...` passes, coverage >= 85%;
     doc comments on all exports; no charon import.
2. `feat(pinglet): register "pinglet" in the provider registry`
   - Files: `providers/pinglet/register.go`, `providers/pinglet/register_test.go`.
   - Depends on: 1.
   - Gate: as above; `notify.New("pinglet", ...)` round-trip test passes. (Note: `providers/all`
     is not yet updated; its test, still expecting 9, passes only if no test binary imports
     `providers/pinglet` — it does not, so it stays green.)
3. `feat(all): include pinglet in providers/all`
   - Files: `providers/all/all.go`, `providers/all/all_test.go` (count 9 -> 10, `want` list).
   - Depends on: 2.
   - Gate: `go test ./...` passes.
4. `docs: document the pinglet provider`
   - Files: `README.md`, `ARCHITECTURE.md`, `docs/INTEGRATION.md`, `message.go` (doc comment only),
     `SECURITY.md`, `GEMINI.md`, `CLAUDE.md` (provider list only, in lockstep with GEMINI.md).
   - Depends on: 3.
   - Gate: docs-site `sync-docs.sh` + `zensical build --strict` succeed; `go build ./...`, `go vet`,
     `go test ./...` still pass (the `message.go` edit is comment-only).

Conventional-commit effect: commits 1-3 are `feat:` and release-triggering (minor); commit 4 is
`docs:` and non-releasable. Commit 1 can be squashed with 2 if the maintainer prefers fewer
commits; keep 3 separate so the `providers/all` count change is isolated and bisectable.

---

## 7. Acceptance Criteria (Definition of Done)

1. `go build ./...` succeeds.
2. `go vet ./...` and `staticcheck ./...` clean.
3. `go test ./...` passes; `scripts/test-coverage.sh` >= 85% for `providers/pinglet`.
4. All new exported identifiers have doc comments; README table/sentence/status paragraph,
   ARCHITECTURE lists, INTEGRATION, `message.go` package doc, SECURITY.md and GEMINI.md updated;
   CLAUDE.md and GEMINI.md provider lists identical.
5. No import of `github.com/Wikid82/charon/*` anywhere.
6. API key never appears in any error string (**verified by the secret-hygiene tests**, §5 items
   5/9/10/11, not assumed from Wrapper behavior); no `transport/` change (unless the §5 item 9 redirect
   test forces an escalation); no existing exported
   signature changed.
7. **Manual smoke (maintainer, not CI):** one publish against pinglet.dev with a real Solo-plan key
   confirming success status code, behavior with and without `time`/`event`-style extra fields (the
   live probe for Decision D1), empty-title default, and (optionally) a tap-URL field if one turns out
   to exist. Record results in the PR description.

---

## 8. Decisions and open items

### Recorded decisions (apply in implementation)

- **D1 Unknown fields**: keep Pinglet-specific built-in templates (no `time`/`event`); live probe in
  the manual smoke.
- **D2 Click URL / icon**: excluded from v1 (additive later if a field is confirmed).
- **D3 `BaseURL`**: kept as a documented test/compatible-host override (not a claim of self-hosting).
- **D4 Key-addressed `/v1/{ns}/{topic-key}/publish`**: excluded from v1; additive later via an
  optional `TopicKey` field.
- **D5 2xx semantics**: 2xx with `failed > 0` or `subscribers == 0` is not an error.
- **D6 Namespace check**: reject `/`, whitespace, control characters, and `.`/`..` segments only.
- **D7 `data`**: detailed template keeps `data` (flat scalars; Pro-only caveat documented in README
  and doc comment); minimal template does not send it.
- **D8 Priority/Level**: static per-sender `Config` defaults; a template-produced value wins; the
  injected Config value is enum-validated.
- **D9 Empty title**: omit `title` when empty via a conditional in the built-in templates so
  Pinglet's topic-name default applies.
- **D10 402/403**: no typed sentinel error; plain wrapped error like every provider.
- **D11 Redacting `String()`/`GoString()` on `Config`**: considered and rejected; no other provider
  has it, so adding it here alone would be inconsistent. Mitigation is the no-print rule plus tests.

### Still needs maintainer confirmation

1. Approve the plan itself (implementation is gated on it, per the issue).
2. ~~Update `CLAUDE.md`?~~ **Resolved**: yes, in lockstep with `GEMINI.md`.
3. If §5 item 9 (cross-host redirect `Authorization` test) fails, whether to accept a `transport/`
   change to strip `Authorization` in the redirect guard. **Deferred by the maintainer**: decide if
   and when the test fails; stop and ask rather than changing `transport/` unilaterally.
4. Confirm the retry guidance and success status code against a live key / the plans-limits-errors
   page (both unverified here).
