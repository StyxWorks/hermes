# Technical Spec: `providers/apprise` — forward to a self-hosted Apprise API server

- **Source**: direct maintainer request in the planning conversation that produced this spec
  (2026-12-19). There is no GitHub issue for this one — it was asked in chat, not filed — so this
  spec is the only record of the scope authorization; do not invent an issue number.
- **Scope authorization**: CLAUDE.md's Big Picture section says "Do not add new provider
  integrations ... without an explicit ask." The maintainer explicitly asked, in the conversation
  that produced this spec, for a provider that forwards Hermes notifications to a self-hosted
  [Apprise API](https://github.com/caronc/apprise-api) server over HTTP. That clears the scope gate
  **for planning only**, the same way issue #11 cleared it for Pinglet (see
  `git show 774fb6a:docs/plans/current_spec.md`). **Implementation still requires the maintainer's
  explicit approval of this plan**, per the same convention.
- **Status**: draft, awaiting maintainer review (not yet approved for implementation).
- **Research date**: 2026-12-19 (Apprise API README and swagger fetched live; see §2.1 for citations
  and confidence; existing Hermes code read directly, see §2.2).

---

## 1. Introduction

### 1.1 What this adds — and, emphatically, what it does not

A new provider package, `providers/apprise`, implementing `notify.Sender` for forwarding a
`notify.Message` to a **user-already-running** self-hosted
[Apprise API server](https://github.com/caronc/apprise-api) — a lightweight Django/Flask REST
wrapper around the Python [Apprise](https://github.com/caronc/apprise) library that people
self-host, typically on a LAN or internal host, to get Apprise's ~200-service notification catalog
behind a simple HTTP API.

**This is not "build Apprise into Hermes."** It does not reimplement any of Apprise's own
`discord://`, `slack://`, `mailto://`, ... URL-scheme catalog, and it does not give Hermes a
URL-scheme dispatch convention of its own. All of that logic already lives on the user's Apprise
server. `providers/apprise` is a thin, SSRF-safe HTTP client that POSTs a JSON payload to that
already-running server's `POST /notify` or `POST /notify/{key}` endpoint — structurally the same
kind of thing `providers/webhook` (generic/custom JSON POST, no destination allowlist) and
`providers/ntfy` (generic self-hosted HTTP-POST-JSON sender) already are. No new transport
mechanism, no new DI seam beyond ordinary `Config` fields.

### 1.2 Why it is in scope

The module's long-term direction (`CLAUDE.md` Big Picture, `README.md` "Project status",
`/projects/Charon/docs/plans/notifications_extraction_spec.md` §8) is "a Go equivalent of Apprise —
one common interface across a large, open-ended catalog of notification services," with the
near-term provider list frozen to what Charon ported, plus explicit, maintainer-approved exceptions
(`providers/webpush`, issue #14; `providers/pinglet`, issue #11 — see `README.md`'s "Project
status" paragraph). This provider is a **third** such exception, authorized the same way (explicit
maintainer ask, recorded here since there is no issue number for it this time).

It is worth being precise about *why* this doesn't count as "building the Apprise-style registry"
that the extraction spec explicitly deferred (`notifications_extraction_spec.md` lines 1073–1099,
"what this spec deliberately does do, to keep the Apprise path open without building it now" / "no
URL-scheme parsing/dispatch convention ... is designed or built here"): that deferred work item is
about Hermes *becoming* Apprise — parsing `discord://` style scheme strings and dispatching to each
service directly, inside Hermes. This provider does none of that. It is a forwarding client to
*someone else's* Apprise server, exactly as generic and exactly as scoped as `providers/webhook` is
a forwarding client to *someone else's* arbitrary HTTP endpoint. The two are unrelated pieces of
work; this spec only covers the latter.

### 1.3 Non-goals

- **No new Apprise-the-library functionality in Hermes.** No URL-scheme catalog, no scheme parsing,
  no per-service payload shapes. Everything after the Apprise API server's `/notify` boundary is
  that server's problem, not this module's.
- **No wrapping of any other Apprise API endpoint.** Only `/notify` and `/notify/{key}`. Not `/add`,
  `/del`, `/move`, `/cfg`, `/get`, `/auth`, `/resolve`, `/attach`, `/json/urls`, `/reminder`,
  `/status`, `/details`, or any config-management/inspection endpoint. This provider only sends
  notifications.
- **No attachment support.** Apprise's JSON content-type path (the one every other Hermes provider
  convention uses) has no `attach` field — attachments are multipart-form-only on the Apprise side.
  Staying JSON-only keeps this provider on the same shared `render`/`transport.Request{Body
  []byte}` pattern as every sibling provider; multipart is a different shape entirely and is out of
  scope.
- **No streaming.** `?stream=yes` / `Accept: text/event-stream` is irrelevant to a one-shot library
  call that discards the response body.
- **No exposure of Apprise's own `template` substitution field in v1** (Jinja2-style `${NAME}`
  variable substitution into a saved stateful configuration). See §3.2 and §3.3 for the naming
  collision this would create with Hermes's own `Config.Template`/`Config.CustomTemplate`
  convention, and Decision D1.
- **No local parsing/validation of Apprise tag-expression syntax** (`tag=devops`, `tag=devops and
  not urgent`, etc.) or of the `tag=all` restriction specific to `locked`/`public` access modes.
  That is the receiving Apprise server's own access-control concern; this provider passes `Tag`
  through verbatim.
- **No other new provider.** No change to `transport/` (see §3.6 for why none is needed) and no new
  exported identifier outside `providers/apprise`.

---

## 2. Research Findings

### 2.1 Apprise API (fetched live 2026-12-19: README and swagger.yaml, both from
`https://raw.githubusercontent.com/caronc/apprise-api/master/`)

| Fact | Detail | Confidence |
|---|---|---|
| What it is | A self-hosted Django/Flask REST wrapper around the Apprise library. No documented public/hosted instance — self-hosted by design ("messages go straight from your own server to each service, with no third party in between" — README line 16). | High |
| Endpoints used here | `POST /notify` (stateless: caller supplies `urls` directly) and `POST /notify/{key}` (stateful: server already has URLs/tags saved under `{key}`, caller never sends `urls`). | High (README + swagger `/notify`, `/notify/{key}` operations) |
| `urls` field shape (JSON) | Swagger `StatelessNotificationRequest.urls`: `type: array, items: {type: string}` — a JSON array of strings, **not** a comma-separated string. The comma-separated-string shape exists only for the multipart/form-urlencoded request variants (`StatelessNotificationMultipart`/`StatelessNotificationForm`), which this provider does not use. | High (swagger schema, directly read) |
| `body` required | `StatelessNotificationRequest.required: [body]` and `PersistentNotificationRequest.required: [body]` (swagger). README: "This is a required field" for `/notify`'s `body`. | High |
| `title` | Optional string. | High |
| `type` enum | **`info`, `success`, `warning`, `failure`** — default `info`. Confirmed directly from swagger's `NotificationType` schema. **Not `error`** — some third-party summaries/mirrors get this wrong; swagger is authoritative here. | High |
| `format` enum | `text`, `markdown`, `html`, or `""` (nullable, no default). Omitted/empty passes content through untouched unless the server sets `APPRISE_DEFAULT_FORMAT`. | High |
| `tag` | Present in both `StatelessNotificationRequest` and `PersistentNotificationRequest` schemas with the **same substantive description** in both ("Optional Apprise tag expression. Supports tag, priority:tag, tag:retry, and priority:tag:retry tokens..." — swagger, read directly). The `/notify` operation's own description additionally states "Title, type, tag, and template values come from the payload first, then the X-Apprise-* headers, then the query string" — `tag` is explicitly one of the payload-derived values for `/notify`, not stateful-only. The README's `/notify` payload-parameter list (line 330) omits `tag` from its bullet list, but that is a README documentation gap, not evidence `tag` is inert there: Apprise applies tag filtering against whatever URLs it has loaded for the request regardless of whether they came from a saved config or the `urls` array. See Decision D2 (corrected from an earlier draft that read the README omission as "no effect" — swagger's schema description was the authoritative source once the two were compared directly). | High (tag is meaningful in both modes) |
| `template` (Apprise's own) | Object of string(≤1024)/number/bool values substituted into a saved config's `${NAME}` markers. **Naming collision**: unrelated to Hermes's own `Config.Template`/`Config.CustomTemplate` (Go `text/template` selection for building the outgoing JSON). Deferred — see Decision D1. | High |
| `{key}` constraint | Swagger: string, `minLength: 1`, `maxLength: 128`; description "Configuration key (1-128 chars, alphanumeric, `_`, `-`)." No `pattern` keyword in the schema itself, but the prose constraint is unambiguous. README line 741 confirms the same prose. | High |
| Content-Type requirement | README line 743: "Specify the `Content-Type` of `application/json` to use the JSON support otherwise the default expected format is `application/x-www-form-urlencoded`." This provider always sends `Content-Type: application/json` (same as every sibling provider), so this is satisfied automatically. | High |
| Success status | **200**, not 204. Swagger `/notify` 200 response: `application/json` content is `$ref: LogResponse` (`{error: string\|null, details: [[level, date, message], ...]}` — `error` confirmed as a plain nullable string field, not an object), but that content type is only served when the client's `Accept` header asks for it; the examples in the README default to `text/plain` log lines. This provider discards the 2xx body entirely (§3.4 step 10), so the exact negotiated content type doesn't matter functionally — see Decision D6 on why this provider does not set an `Accept` header. | High (status code, schema); High (that body is discardable) |
| **424 is the main partial-failure signal** | Swagger and README's full status table (README line 730) agree: **424 Failed Dependency** = "At least one notification failed, no requested tag matched, ..." This means Apprise's own semantics are closer to all-or-nothing than Pinglet's (which returns 2xx with a `failed` count even on partial delivery failure) — a 200 here means every requested destination succeeded; any failure elevates the response to 424. No "ignore `failed > 0` in a 2xx" carve-out is needed (contrast with Pinglet's Decision D5). | High |
| Other status codes | 400 (malformed payload/key/tag/format; stateless `/notify` with no valid URLs), 401 (Basic Auth required/invalid), 403 (access-mode/stateless-mode denial), 404 (`/notify/{key}` with no saved config under that key), 406 (recursion-limit), 424 (see above), 429 (rate limit — README: "Packaged deployments return `Retry-After: 60`"; Nginx-layer, not the Apprise application itself), 431 (payload too large; Django-layer), 500/502/503/504 (server/proxy errors). Full table at README lines 712–736, read directly. | High |
| Auth (server-side config) | Default: unauthenticated. `APPRISE_AUTH_REQUIRED=yes` enables HTTP Basic Auth; `APPRISE_USER`/`APPRISE_PASSWORD` set an administrator account (password alone is valid; username requires a password). These are **server-side** env vars — informational only, confirming this client needs to be able to *supply* Basic Auth credentials when the user's server has them enabled, not that Hermes needs to implement anything server-side. | High |
| Self-hosted / private-network tension | No documented public/hosted instance exists; this module's existing convention (ntfy, Gotify, Pinglet's `BaseURL` override) already covers "destination is commonly a LAN/private-IP/plain-HTTP host" via `transport.DefaultURLValidator` + `WithURLValidator`/`WithAllowHTTP(true)`. No new design needed — see §3.6. | High |

### 2.2 Existing code (read directly, this session)

- `providers/pinglet/pinglet.go` + `register.go` (most recent, most directly analogous addition —
  also an HTTP-POST-JSON sender to a configurable base URL with a required non-empty payload
  field, enum-validated static `Config` defaults that a template can override, and path-escaped
  identifiers): `Config{Namespace, Topic, APIKey, BaseURL, Priority, Level, Template,
  CustomTemplate}`; `New(cfg, w) *Client`; `Send` trims/validates required fields before any
  network I/O, builds the target URL by hand (`base + "/" + url.PathEscape(ns) + "/" +
  url.PathEscape(topic)`), selects a **package-local** built-in minimal/detailed template pair
  (not the shared `render.MinimalTemplate`/`DetailedTemplate`, because Pinglet's field names and
  accepted top-level keys differ from the shared templates' `message/title/time/event` shape),
  renders, unmarshals into `map[string]any`, requires a non-empty string message field, validates
  any template-produced enum value, injects `Config`-level enum defaults only when the template
  didn't already set them, re-marshals, and sends via `c.wrapper.Send(ctx, transport.Request{URL,
  Headers, Body})`. Every field-presence/format error happens before `wrapper.Send` is called, so
  validation never makes a network call.
- `providers/ntfy/ntfy.go`: same overall shape, simpler — one required `URL` field, optional
  `Token` sent as `Authorization: Bearer <token>`, uses the **shared** `render.MinimalTemplate`/
  `DetailedTemplate` directly (its field names, `message`/`title`, happen to match what ntfy
  expects).
- `providers/webhook/webhook.go` + `register.go`: the generic/no-allowlist, no-required-field
  sibling — confirms the convention that a provider with no destination allowlist still goes
  through the same `transport.Wrapper` with no special-casing.
- `providers/internal/render/render.go`: `SelectTemplate(selector, custom, minimalTemplate,
  detailedTemplate string) string` takes the built-in minimal/detailed templates **as parameters**
  — a provider is free to supply its own built-ins (as Pinglet does) without touching this shared
  package. `TemplateData(msg) map[string]any` exposes `Title`, `Message` (from `msg.Body`), `Time`
  (RFC3339 string), `EventType`, `Data` to any template, built-in or custom — so even though this
  provider's built-ins don't emit `EventType`/`Data`/`Time` as top-level JSON fields (per §3.3), a
  `CustomTemplate` can still reach them via `{{.EventType}}`/`{{toJSON .Data}}`/`{{.Time}}`.
  `DefaultUserAgent = "notify-transport/1.0"`. `Render` enforces `MaxTemplateSize` (10 KiB) and a
  5s `ExecTimeout`.
- `providers/internal/regconfig/regconfig.go`: `StringField`, `IntField`, `StringSliceField`
  already exist and are sufficient — no new helper needed. `StringSliceField` already accepts both
  `[]string` and `[]any`-of-strings, which is exactly the shape `Config.URLs` needs from a
  `map[string]any`-based factory config.
- `transport/wrapper.go`:
  - `sanitizeOutboundHeaders` (L336–358) allowlists `content-type`, `user-agent`, `x-request-id`,
    `x-gotify-key`, `authorization`, `content-encoding`, `ttl`, `urgency`, `topic`. **`authorization`
    is already allowlisted** — no change needed to send HTTP Basic Auth as an `Authorization`
    header (same mechanical pattern as ntfy's/Pinglet's Bearer token, just a different header
    value: `Basic base64(user:pass)` instead of `Bearer <token>`). **`accept` is not allowlisted**
    — relevant to Decision D6 (this provider does not need it; see there).
  - `Send` (L167–242) treats any HTTP status `>= 400` as a terminal or retryable error depending on
    `shouldRetry`; a 2xx response is returned as a `*Result{StatusCode, ResponseBody, Attempts}`
    with the body capped at `MaxResponseBodyBytes` (1 MiB) and never otherwise inspected by the
    Wrapper itself — callers decide what to do with `ResponseBody` (this provider discards it, same
    as Pinglet/ntfy/webhook).
  - `extractProviderErrorHint` (L387–410) looks for a **string**-typed `description`, `message`,
    `error`, or `error_description` top-level JSON field in an error response body, truncated to
    100 chars. Apprise's `LogResponse.error` is exactly a nullable **string** field (confirmed via
    swagger, §2.1), so when the server does return a JSON error body with `Accept: application/json`
    negotiated, the existing generic hint extraction already works unmodified — no `transport/`
    change needed for this either.
  - `validateDestination` (L248–282) rejects userinfo and fragments on the *outer* request
    destination (the Apprise server's own URL) regardless of what the injected `URLValidator`
    allows — defense in depth, applies here exactly as it does for every other provider's
    `BaseURL`.
  - `sanitizeTransportErrorReason` (L360–381) reduces network-level transport failures to one of a
    handful of fixed strings — the underlying error text (which could contain the destination URL)
    is never echoed.
- `transport/retry.go` `shouldRetry` (L31–50): retries network errors (timeout/connection-related,
  or any `net.Error`), HTTP 429, and any HTTP `>= 500`. Everything else — **424 included** — is
  not retried. This matches exactly what §2.1's research says Apprise's 424 means (a terminal,
  request-level partial-failure signal, not a transient one) — no `transport/` change needed.
- `transport/validate_default.go` `DefaultURLValidator`: HTTPS-only unless `allowHTTP` is true;
  rejects userinfo; blocks RFC1918/loopback/link-local/IANA-reserved ranges by both IP-literal and
  DNS-resolved-address checks, with a loopback exception reserved for `allowHTTP && hostname ==
  "localhost"`/loopback-IP-literal. This is the same default every self-hosted-target provider
  (ntfy, Gotify, Pinglet via its `BaseURL` override) already works within — a host pointing
  `BaseURL` at a LAN Apprise server supplies `WithAllowHTTP(true)` and/or its own `WithURLValidator`
  exactly as documented for those providers today (§4, README table).
- `providers/all/all.go` + `all_test.go`: alphabetical blank-import list, `wantProviderCount = 10`
  (discord, email, gotify, ntfy, pinglet, pushover, slack, telegram, webhook, webpush); both must
  change together. `apprise` sorts **before** `discord` alphabetically.
- `message.go`: `notify.Message{Title, Body, EventType, Timestamp, Data}`. `EventType`'s doc
  comment (L25–29) is explicit: "Provider packages treat it as an opaque template field only —
  never for routing, access-control, or filtering decisions." This provider does not auto-map
  `EventType` to Apprise's `type` field, for the same reason Pinglet didn't map it to Pinglet's own
  fields — `type` comes from the static `Config.NotifyType` (or a custom template), never from
  `Message.EventType`.
- `factory.go`: no changes; `apprise` fits the existing `Factory func(map[string]any) (Sender,
  error)` shape exactly like every other provider.

### 2.3 Documentation touchpoints (each line reference verified by reading the file, 2026-12-19)

Edit:
- `README.md`: L4–5 provider sentence; provider table (new `providers/apprise` row, alphabetically
  first, immediately above the `providers/discord` row at L95); L224–236 "Project status" paragraph
  (currently names `webpush` and `pinglet` as the two maintainer-approved exceptions — becomes
  three).
- `ARCHITECTURE.md`: L19–20 numbered provider-package list only. (Correction: an earlier draft of
  this spec also claimed an "L4–5 intro `Sender` interface summary" needing the same edit — grepped
  directly and that phrase does not exist anywhere in `ARCHITECTURE.md`; it only appears in
  `README.md:4`, `message.go:3`, `GEMINI.md:8`, `CLAUDE.md:8`, and `docs/INTEGRATION.md:26`/`:43`.
  `ARCHITECTURE.md`'s only provider list is the L19–20 one.)
- `docs/INTEGRATION.md`: L26–27 "uniform `Sender` interface across ten/eleven built-in provider
  types" sentence, L43–44 "two or more of {...}" list, a new short example section (model it on the
  existing `<a id="pinglet"></a>` section at L198–226: anchor, one-paragraph description,
  `notify.New("apprise", ...)` config-key list, a short `apprise.New(apprise.Config{...})` example,
  and a bullet list of limitations/caveats mirroring Pinglet's `BaseURL`/Pro-feature-caveat bullets
  at L226+).
- `message.go` L3–5: exported package doc comment's provider list — comment-only change.
- `SECURITY.md` L45–51 "Credentials in providers": extend the sentence enumerating where each
  provider's secret travels ("Gotify, ntfy and Pinglet send their token in a request header
  (Pinglet's key goes in `Authorization: Bearer`...)") to add: Apprise sends optional HTTP Basic
  Auth credentials as an `Authorization: Basic` header when `BasicAuthUser`/`BasicAuthPassword` are
  configured; never in the URL or body.
- `GEMINI.md` L8–9: same provider-list sentence as `CLAUDE.md` — update in the same docs commit,
  flag in the PR (mirrors how the Pinglet spec treated this file).

Edit, **requires explicit maintainer approval** (keep in lockstep with `GEMINI.md`, same as
Pinglet's precedent):
- `CLAUDE.md` L8–9 Big Picture provider list. Add `Apprise` to the parenthetical list. Touch only
  the provider list; do not alter the scope-gate wording otherwise.

Checked, no change needed:
- `ARCHITECTURE.md` has no per-provider table — confirmed again by grep, same as the Pinglet
  spec's §2.3 finding; nothing beyond the two list edits above.
- `CHANGELOG.md` is generated by release-please — do not edit. `docs-site/docs/` is generated by
  `docs-site/scripts/sync-docs.sh` — do not edit.

---

## 3. Technical Specification

### 3.1 Package layout

```
providers/apprise/
  apprise.go         # Config, Client, New, Send, built-in templates, helpers
  apprise_test.go
  register.go        # init(): notify.Register("apprise", ...)
  register_test.go
```

Package doc comment: `Package apprise implements notify.Sender for forwarding notifications to a
self-hosted Apprise API server (https://github.com/caronc/apprise-api). It does not implement any
of Apprise's own notification-service URL schemes — that logic runs entirely on the Apprise server
this package talks to.`

### 3.2 `Config` (exported, `apprise.go`)

```go
// Config configures an apprise Sender, which forwards notifications to a
// user-operated Apprise API server (https://github.com/caronc/apprise-api)
// over its JSON /notify (or /notify/{key}) endpoint. It does not implement
// any Apprise notification-service URL scheme itself — all of that runs on
// the Apprise server BaseURL points at.
type Config struct {
	// BaseURL is the root of the Apprise API server, e.g.
	// "http://apprise.internal:8000". Required: Apprise API has no
	// documented public/hosted instance, so unlike providers/ntfy or
	// providers/pinglet there is no default host. Userinfo, query and
	// fragment are rejected. The resulting URL is still validated by the
	// Wrapper's URLValidator — a private-network/plain-HTTP BaseURL (the
	// common case for a self-hosted Apprise server) requires the same
	// WithAllowHTTP(true)/WithURLValidator override documented for
	// providers/ntfy and providers/gotify.
	//
	// Caution: the Apprise server blocks on /notify until every
	// destination in the request's fan-out has been attempted. A
	// ConfigKey with many saved destinations, or a large URLs list, can
	// legitimately take longer than the host's transport.ClientFactory
	// timeout (the default is a plain 10s *http.Client). transport/
	// retry.go's shouldRetry treats a client-side timeout as retryable,
	// so a slow-but-otherwise-healthy fan-out can look like a timeout and
	// trigger a retry that re-runs the ENTIRE server-side fan-out again —
	// risking duplicate notifications to every downstream service, not
	// just a slower retry. Hosts with many-destination configs should
	// raise their ClientFactory's timeout and/or lower RetryPolicy.
	// MaxAttempts via the existing transport.Wrapper options; no new seam
	// is needed for this.
	BaseURL string

	// ConfigKey selects stateful mode: when non-empty, Send POSTs to
	// "{BaseURL}/notify/{ConfigKey}" (the Apprise server's own saved
	// configuration, addressed by this key) and never sends URLs. 1-128
	// characters, alphanumeric plus "_"/"-" (the Apprise server's own
	// constraint on configuration keys).
	//
	// Mutually exclusive with URLs: configuring both is a validation
	// error, not a silent precedence rule.
	ConfigKey string

	// URLs are the destination Apprise URLs (e.g. "discord://...",
	// "mailto://user:pass@example.com") sent in the stateless "urls" JSON
	// field. Required when ConfigKey is empty (stateless mode); must be
	// empty when ConfigKey is set.
	//
	// These are opaque strings from this package's point of view: Hermes
	// never parses, resolves, or dials them. The receiving Apprise server
	// interprets and dispatches each one itself — SSRF protection for
	// whatever a given Apprise URL points at is entirely that server's
	// responsibility, outside transport.Wrapper's destination-validation
	// boundary (which only ever sees BaseURL). See §3.6 for the full
	// reasoning.
	URLs []string

	// Tag is an Apprise tag-expression string (e.g. "devops" or "devops
	// and not urgent") used to select a subset of destinations by tag.
	// Sent in BOTH stateless and stateful mode whenever non-empty: the
	// Apprise server documents "tag" identically for its stateless and
	// stateful request schemas, and applies tag filtering against
	// whatever URLs it has loaded for the request, regardless of whether
	// they came from a saved configuration or this request's own URLs
	// field. Not locally parsed or validated; passed through verbatim.
	// The Apprise server's own rejection of tag="all" for locked/public-
	// access configurations is that server's concern, not enforced here.
	Tag string

	// NotifyType is the default Apprise "type": "info" (default),
	// "success", "warning", or "failure" (case-insensitive). Empty omits
	// the field (server default "info"). A "type" key produced by the
	// template wins. Deliberately NOT derived from notify.Message.EventType
	// — EventType is host-opaque per message.go's doc comment and is never
	// used for routing/classification decisions by any provider package.
	NotifyType string

	// Format is the default Apprise content format: "text", "markdown",
	// "html", or "" (case-insensitive; empty omits the field, letting
	// content pass through untouched or the server's own
	// APPRISE_DEFAULT_FORMAT apply). A "format" key produced by the
	// template wins.
	Format string

	// BasicAuthUser and BasicAuthPassword supply optional HTTP Basic Auth
	// credentials for an Apprise server with APPRISE_AUTH_REQUIRED=yes.
	// Sent as "Authorization: Basic base64(user:password)" whenever either
	// is non-empty. Secret: never logged, never included in returned
	// errors.
	BasicAuthUser     string
	BasicAuthPassword string

	// Template selects the JSON payload shape: "minimal" (default),
	// "detailed", or "custom" (uses CustomTemplate). NOTE: this is
	// Hermes's own Go text/template selection for building the outgoing
	// JSON request — it has nothing to do with Apprise's own "template"
	// JSON field (server-side ${NAME} substitution into a saved
	// configuration), which this package does not expose in v1. "minimal"
	// and "detailed" currently render identically for this provider:
	// Apprise's JSON schema has no generic "extra data" field equivalent
	// to notify.Message.Data, so there is nothing for "detailed" to add.
	Template string

	// CustomTemplate is a user-supplied Go text/template string, used when
	// Template is "custom". It must render a JSON object containing
	// "body". See Template's doc comment for the naming-collision caveat
	// with Apprise's own "template" field — a CustomTemplate may still
	// render Apprise's "template" JSON key by hand if the caller wants
	// that feature; this package just doesn't do it automatically.
	CustomTemplate string
}

// Client dispatches notify.Message values to a configured Apprise API
// server.
type Client struct {
	cfg     Config
	wrapper *transport.Wrapper
}

var _ notify.Sender = (*Client)(nil)

// New constructs an apprise Client. w performs the actual dispatch — see
// transport.NewWrapper.
func New(cfg Config, w *transport.Wrapper) *Client

// Send renders msg using the configured template and POSTs it to the
// Apprise server's /notify or /notify/{key} endpoint via the shared
// transport.Wrapper. The response body is discarded.
func (c *Client) Send(ctx context.Context, msg notify.Message) error
```

Required: `BaseURL` always; exactly one of `ConfigKey` or a non-empty `URLs` (never both, never
neither). Secret: `BasicAuthUser`/`BasicAuthPassword` only — `Client.cfg` has no `String()`/
`GoString()` (same considered-and-rejected decision as Pinglet's D11: no other provider's `Config`
has a redacting stringer, so adding one only here would be inconsistent surface area; tests assert
credentials never appear in any returned error instead).

### 3.3 Payload and `notify.Message` mapping

| `notify.Message` / `Config` | Apprise field | Notes |
|---|---|---|
| `Body` | `body` | Required by Apprise's own schema; this package enforces the same "must be a non-empty string" rule ntfy/Pinglet already apply to their required message field. |
| `Title` | `title` | Omitted entirely when empty (conditional in the built-in templates), matching Pinglet's D9 pattern, so Apprise's own "no title" behavior applies. |
| `EventType`, `Timestamp`, `Data` | not sent by built-ins | `EventType` is never auto-mapped to `type` (see `Config.NotifyType`'s doc comment). `Data` has no Apprise JSON-schema equivalent (no generic "extra fields" object) — not mapped by the built-ins at all. All three remain available to a `CustomTemplate` via `{{.EventType}}`, `{{.Time}}`, `{{toJSON .Data}}`. |
| `Config.NotifyType` | `type` | Injected after render only if the rendered payload doesn't already set `type`; a template-produced value wins (same injection-order convention as Pinglet's `Priority`/`Level`, Decision mirrors Pinglet's D8). Enum-validated either way: `info`/`success`/`warning`/`failure`. |
| `Config.Format` | `format` | Same injection rule as `NotifyType`. Enum-validated: `text`/`markdown`/`html`/empty (empty = omit, not literal `""`). |
| `Config.Tag` | `tag` | Injected whenever non-empty, in **both** stateless and stateful mode (Decision D2, corrected — Apprise documents `tag` identically for both request schemas and filters whatever URLs are loaded for the request either way). Not enum/grammar-validated — passed through verbatim. |
| `Config.URLs` | `urls` | Injected **only in stateless mode** (`ConfigKey` empty); omitted entirely in stateful mode. JSON array of strings, exactly the shape `StatelessNotificationRequest.urls` expects (§2.1) — never a comma-separated string. |
| *(none)* | `template` (Apprise's own) | **Not exposed in v1.** See Decision D1. |

**Template handling — same deliberate deviation from the shared `render.MinimalTemplate`/
`DetailedTemplate` that Pinglet uses, for a stronger reason:** Apprise's primary message field is
named `body`, not `message` — the shared templates would send the wrong field name entirely, not
just extra undocumented fields. This package therefore defines its **own** built-in templates:

- `minimalTemplate`: `{"body": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
- `detailedTemplate`: **identical to `minimalTemplate`** (Decision D4) — there is no Apprise field
  for `notify.Message.Data` to populate, so "detailed" has nothing more to add for this provider.
  Both constants are passed to `render.SelectTemplate` (which requires a minimal and a detailed
  template parameter either way), so selecting `"detailed"` is a documented no-op, not a bug.

### 3.4 `Send` algorithm (`apprise.go`)

1. Trim and validate `BaseURL` non-empty; parse it; reject a `BaseURL` that does not parse, carries
   userinfo, a query, or a fragment (same convention and rationale as Pinglet's `resolveBaseURL`;
   the Wrapper also rejects userinfo/fragment on the outer request at `wrapper.go` L272 as defense
   in depth). Error text: `apprise base URL is not configured` / `apprise base URL is invalid` /
   `apprise base URL must not contain userinfo, a query or a fragment`.
2. Determine mode: `key := strings.TrimSpace(c.cfg.ConfigKey)`.
   - If `key != ""`: stateful mode. Validate `key` against `^[A-Za-z0-9_-]{1,128}$` (matches the
     swagger/README-documented constraint, checked locally so a malformed key fails before any
     network I/O). Error if `len(c.cfg.URLs) > 0`: `apprise: URLs must not be set when ConfigKey is
     set (stateful mode)`.
   - If `key == ""`: stateless mode. Error if `len(c.cfg.URLs) == 0`: `apprise: URLs must be
     non-empty when ConfigKey is not set (stateless mode)`. Trim each URL; error on any empty
     element.
3. Validate `Config.NotifyType`/`Config.Format` (if set) against their enums, case-insensitive
   (mirrors Pinglet's `normalizeEnum` helper, reimplemented locally — not shared code, same as
   every other provider's local validation helpers).
4. Build the target URL: `base := strings.TrimRight(c.cfg.BaseURL, "/")`; stateless → `base +
   "/notify"`; stateful → `base + "/notify/" + url.PathEscape(key)`. Not pre-validated against SSRF
   policy here — `transport.Wrapper` runs the injected `URLValidator`, no bypass.
5. Select template (`render.SelectTemplate(c.cfg.Template, c.cfg.CustomTemplate, minimalTemplate,
   detailedTemplate)`), render (`render.Render(tmplStr, render.TemplateData(msg))`), `json.Unmarshal`
   into `map[string]any` (`invalid JSON payload: %w`).
6. Require a non-empty string `body` in the payload; otherwise `apprise payload must include a
   'body' field`. Validate any template-produced `type`/`format` value against the same enums used
   in step 3 (reject a non-string or out-of-enum value from a custom template).
7. Inject `type`/`format` from `Config` when the key is absent from the rendered payload (template
   value wins either way). Inject `tag` from `Config.Tag` when non-empty and absent from the
   payload, in **both** modes (Decision D2). In stateless mode only, inject `urls` (the trimmed
   `Config.URLs` slice) when absent from the payload. Re-marshal.
8. Headers: `Content-Type: application/json`, `User-Agent: render.DefaultUserAgent`, and — only
   when `BasicAuthUser != "" || BasicAuthPassword != ""` — `Authorization: Basic
   base64(BasicAuthUser + ":" + BasicAuthPassword)`.
9. `c.wrapper.Send(ctx, transport.Request{URL, Headers, Body})`; wrap failure as
   `fmt.Errorf("failed to send apprise notification: %w", err)`.
10. The 2xx response body (`LogResponse`, which can include per-destination `details`) is
    discarded: never logged, never placed in an error. Matches Pinglet's convention of never
    surfacing a success-path response body that could carry provider-side detail unrelated to the
    caller's own request.

### 3.5 Error handling / retry / status behavior (no transport changes)

| Case | Behavior |
|---|---|
| 200 | Success. Per §2.1, Apprise's own semantics mean a 200 implies every requested destination succeeded — no partial-failure carve-out is needed here (contrast Pinglet's Decision D5). |
| 424 | At least one destination failed, or (stateful mode) no destination matched `Tag`. Non-retryable (`transport/retry.go`'s `shouldRetry` does not special-case 424 — confirmed by reading it); surfaced as `provider returned status 424[: hint]`. |
| 429, 5xx, network errors | Retried by `transport.Wrapper` per its `RetryPolicy` (standard retry set). Apprise's documented `Retry-After: 60` on 429 (Nginx-layer, README) is not honored — undocumented-to-the-Wrapper, shared behavior with every other provider. |
| 400, 401, 403, 404, 406, 431 | Non-retryable; surfaced as `provider returned status N[: hint]`. |
| Context cancel/timeout | Propagated through the Wrapper, same as every provider. |
| Error hygiene | `BasicAuthUser`/`BasicAuthPassword` are only ever placed in the `Authorization` request header. Transport failures are reduced to fixed reason strings (`wrapper.go` `sanitizeTransportErrorReason`); HTTP errors carry only a ≤100-char provider hint (`extractProviderErrorHint`, which only reads `description`/`message`/`error`/`error_description` string fields — Apprise's `LogResponse.error` fits this exactly, §2.1). The plan does not rely on the Wrapper alone: verified by the secret-hygiene tests (§5 Phase 1 items 5, 7, 8). |

### 3.6 SSRF / DI seams

No new DI seam. Two independent trust boundaries, both already covered by existing mechanisms:

1. **The outer HTTP destination** (`{BaseURL}/notify[/...]`) — validated by the injected
   `transport.URLValidator` + `ClientFactory`, exactly like every other provider's destination. A
   self-hosted, private-network, or plain-HTTP Apprise server requires the same
   `WithAllowHTTP(true)`/custom `WithURLValidator` a host already supplies for ntfy/Gotify/Pinglet
   — not a gap, just the same documented parity.
2. **The inner `urls` JSON field** (`discord://...`, `mailto://...`, etc.) — these are opaque
   strings from Hermes's point of view. `transport.Wrapper` never parses, resolves, or dials them;
   it only ever sees and validates `{BaseURL}/notify[/...]`. Whatever SSRF exposure exists in what
   the *Apprise server itself* subsequently does with those URLs is entirely that server's
   responsibility, outside this module's boundary — the same trust-boundary reasoning that already
   applies to `providers/webhook`'s arbitrary JSON payload content, just one layer further removed.
   This is called out explicitly in `Config.URLs`'s doc comment (§3.2) so it isn't mistaken for an
   oversight.

`ConfigKey` is path-escaped (`url.PathEscape`) and grammar-checked before being concatenated into
the target URL, so it cannot inject path traversal or an extra path segment (same defensive
pattern as Pinglet's `Namespace`/`Topic` escaping). `BaseURL` is parsed and grammar-checked —
userinfo, a query, and a fragment are rejected (§3.4 step 1) — but, being the caller-supplied root
of the URL rather than a path segment appended to it, is not itself passed through
`url.PathEscape`.
`sanitizeOutboundHeaders` already allowlists `authorization` — confirmed by reading `wrapper.go`
(§2.2) — so no `transport/` change is needed to send Basic Auth.

### 3.7 `register.go`

`notify.Register("apprise", factory)` — lowercase, no underscores (`ARCHITECTURE.md` §3.1/§3.6
convention). Factory: assert `config["transport"].(*transport.Wrapper)` non-nil else `apprise:
config["transport"] must be a non-nil *transport.Wrapper`; build `Config` from
`regconfig.StringField` keys `base_url`, `config_key`, `tag`, `notify_type`, `format`,
`basic_auth_user`, `basic_auth_password`, `template`, `custom_template`, plus
`regconfig.StringSliceField(config, "urls")` for `URLs`; return `New(cfg, w), nil`. No panics;
config validation happens in `Send` (same as every other provider). Doc comment lists every key,
same style as Pinglet's.

### 3.8 `providers/all`

Add `_ "github.com/styxworks/hermes/providers/apprise"` — alphabetically **first**, above
`providers/discord`; bump `wantProviderCount` from 10 to 11 and add `"apprise"` to the `want` list
(also now alphabetically first in that list).

### 3.9 Public API diff

Additive only: package `github.com/styxworks/hermes/providers/apprise` exporting `Config`,
`Client`, `New`, `(*Client).Send`, plus registry key `"apprise"`. No existing exported identifier
changes, no `transport/` change.

---

## 4. Documentation updates (done in the final commit)

- `README.md`: L4–5 provider sentence; new `providers/apprise` table row (alphabetically first):
  `BaseURL` (required, no default host), `ConfigKey` **or** `URLs` (mutually exclusive — stateful
  vs. stateless), `Tag`/`NotifyType`/`Format` (optional), `BasicAuthUser`/`BasicAuthPassword`
  (optional); "Forwards to a self-hosted Apprise API server over `/notify`; does not implement any
  Apprise URL scheme itself — see
  [INTEGRATION.md](./docs/INTEGRATION.md#apprise)."; extend the "Project status" paragraph
  (L224–236: now **three** maintainer-approved exceptions — webpush, Pinglet, and Apprise).
- `ARCHITECTURE.md`: L19–20 provider list only (no per-provider table/section exists, and no L4–5
  edit — see the §2.3 correction above).
- `docs/INTEGRATION.md`: L26–27 sentence (ten → eleven), L43–44 list, a new
  `<a id="apprise"></a>` example section modeled on the existing Pinglet section (L198–226):
  anchor, one-paragraph description emphasizing "forwards to your own Apprise server, does not
  reimplement Apprise," `notify.New("apprise", ...)` config-key list, a short
  `apprise.New(apprise.Config{...})` example showing both a stateless (`URLs`) and a stateful
  (`ConfigKey`) call, and a bullet list of caveats: `BaseURL` has no default (self-hosted only);
  `ConfigKey`/`URLs` are mutually exclusive; `Tag` is sent in both modes whenever non-empty;
  "detailed" == "minimal" for this provider; Apprise's own `template`/substitution feature is not
  exposed; **a stateful config or large `URLs` list that takes longer than the host's
  `ClientFactory` timeout to fan out server-side can look like a client-side timeout to Hermes**,
  and `transport/retry.go`'s `shouldRetry` treats timeouts as retryable — a retry in that situation
  re-runs the *entire* server-side fan-out again, risking duplicate notifications to every
  downstream service, not just a slower retry. Hosts with many-destination configs should raise
  their `ClientFactory` timeout and/or lower `RetryPolicy.MaxAttempts` (both already exist as
  `transport.Wrapper` options — `WithClientFactory`/`WithRetryPolicy` — no new seam needed).
- `message.go` L3–5 exported package doc comment: add Apprise to the provider list.
- `SECURITY.md` L45–51: extend the credentials paragraph with Apprise's optional Basic Auth header.
- `GEMINI.md` L8–9: add Apprise to the provider list (flag in PR).
- `CLAUDE.md` L8–9: add Apprise to the provider list, identical to `GEMINI.md`
  (**requires explicit maintainer approval** before this edit lands).
- Doc comments on every new exported identifier (in the code commits, §3.2).
- Do **not** edit `CHANGELOG.md` (release-please) or `docs-site/docs/` (generated); verify with
  `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)`.

---

## 5. Implementation Plan

**Phase 1 — Red (tests first, `apprise_test.go`, table-driven where possible; reuse the
`capturingRoundTripper`/`newTestWrapper`/`passthroughValidator` scaffold from
`providers/pinglet/pinglet_test.go`):**

1. Config validation: empty `BaseURL`; `BaseURL` with userinfo/query/fragment rejected; both
   `ConfigKey` and `URLs` set rejected; neither `ConfigKey` nor `URLs` set rejected; `ConfigKey`
   grammar table (valid: `"a"`, `"apprise"`, `"a_b-1"`, 128 chars; invalid: empty beyond the
   already-covered case, 129 chars, `"a/b"`, `"a b"`, unicode); empty-string element inside `URLs`
   rejected; bad `NotifyType`/`Format` enums rejected; case-insensitive enums accepted.
2. Request shape: method POST; stateless URL `{BaseURL}/notify`; stateful URL
   `{BaseURL}/notify/{escaped key}`; `BaseURL` trailing-slash normalization; path-escaping of
   `ConfigKey`; headers (`Content-Type`, `User-Agent`, and `Authorization: Basic ...` present only
   when at least one Basic Auth field is set, absent otherwise).
3. Payload: minimal template body exactly `{body,title}` for a non-empty title and `{body}` (no
   `title` key, still valid JSON) for an empty title; `"detailed"` produces byte-identical output to
   `"minimal"`; custom template; missing `body` rejected; numeric/invalid `type` or `format` from a
   custom template rejected; `Config.NotifyType`/`Format` injected when absent and not overriding a
   template-produced value; `Config.Tag` present in both stateless- and stateful-mode payloads
   whenever set, and absent from both when unset; `Config.URLs` present only in stateless-mode
   payloads and absent in every stateful-mode payload.
4. Status behavior with `MaxAttempts > 1` and a stub sleeper/retry policy: 200 succeeds; 429 then
   200 retries and succeeds; 500 retries; 424/400/401/403/404/406/431 fail after exactly one
   attempt with `provider returned status N[: hint]`.
5. Secret hygiene: error strings from a 401, from a transport failure, and from an invalid template
   never contain `BasicAuthUser`/`BasicAuthPassword`.
6. SSRF: a rejecting `URLValidator` surfaces an error and makes no request.
7. Redirect/Authorization: same finding as Pinglet §2.2/§5 item 9 (a cross-host 302/307 with a
   standard-library `http.Client` must not deliver the `Authorization` header to the second host —
   stdlib behavior, scheme-agnostic, already true for Bearer tokens and therefore also true for
   Basic Auth). One dedicated test with two `httptest` hosts and a passthrough validator. Failure
   means escalate to the maintainer (a possible `transport/` change), not silently skip — same
   escalation rule as Pinglet's open item 3.
8. 2xx success-body non-echo: a 2xx `LogResponse` body containing recognizable content returns
   `nil`, and no error from this package ever contains 2xx response-body text.
9. `register_test.go`: factory round trip threads every key (`base_url`, `config_key`, `urls`,
   `tag`, `notify_type`, `format`, `basic_auth_user`, `basic_auth_password`, `template`,
   `custom_template`) into `client.cfg`; missing/nil transport returns an error, not a panic;
   `"apprise"` appears in `RegisteredTypes()`.
10. `providers/all/all_test.go`: count 11 and `"apprise"` in `want` (fails until the import is
    added).

**Phase 2 — Green:** implement `apprise.go`, then `register.go`, then the `providers/all` import.

**Phase 3 — Lint/coverage:** `go build ./...`, `go vet ./...`, `staticcheck ./...`,
`go test ./...`, `scripts/test-coverage.sh` (≥ 85% for `providers/apprise`; target ≥ 90%),
`grep -r "Wikid82/charon" --include=*.go .` empty.

**Phase 4 — Docs:** §4.

---

## 6. Commit Slicing Strategy

Single PR, four ordered commits; each builds and passes tests alone.

1. `feat(apprise): add Apprise-API forwarding Sender with Config, New and Send`
   - Files: `providers/apprise/apprise.go`, `providers/apprise/apprise_test.go`.
   - Depends on: nothing (uses existing `render`, `transport`, `notify`).
   - Gate: build/vet/staticcheck clean; `go test ./providers/apprise/...` passes, coverage ≥ 85%;
     doc comments on all exports; no charon import.
2. `feat(apprise): register "apprise" in the provider registry`
   - Files: `providers/apprise/register.go`, `providers/apprise/register_test.go`.
   - Depends on: 1.
   - Gate: as above; `notify.New("apprise", ...)` round-trip test passes. `providers/all` is not
     yet touched — its test, still expecting 10, stays green because no test binary imports
     `providers/apprise` yet.
3. `feat(all): include apprise in providers/all`
   - Files: `providers/all/all.go`, `providers/all/all_test.go` (count 10 → 11, `want` list,
     alphabetical reordering with `apprise` first).
   - Depends on: 2.
   - Gate: `go test ./...` passes.
4. `docs: document the apprise provider`
   - Files: `README.md`, `ARCHITECTURE.md`, `docs/INTEGRATION.md`, `message.go` (doc comment only),
     `SECURITY.md`, `GEMINI.md`, `CLAUDE.md` (provider list only, in lockstep with `GEMINI.md`,
     pending explicit maintainer approval of that specific edit).
   - Depends on: 3.
   - Gate: docs-site `sync-docs.sh` + `zensical build --strict` succeed; `go build ./...`,
     `go vet ./...`, `go test ./...` still pass (the `message.go` edit is comment-only).

Conventional-commit effect: commits 1–3 are `feat:` and release-triggering (minor); commit 4 is
`docs:` and non-releasable.

---

## 7. Acceptance Criteria (Definition of Done)

1. `go build ./...` succeeds.
2. `go vet ./...` and `staticcheck ./...` clean.
3. `go test ./...` passes; `scripts/test-coverage.sh` ≥ 85% for `providers/apprise`.
4. All new exported identifiers have doc comments; README table/sentence/"Project status"
   paragraph, ARCHITECTURE lists, INTEGRATION.md, `message.go` package doc, `SECURITY.md` and
   `GEMINI.md` updated; `CLAUDE.md` and `GEMINI.md` provider lists identical.
5. No import of `github.com/Wikid82/charon/*` anywhere.
6. `BasicAuthUser`/`BasicAuthPassword` never appear in any error string (verified by the
   secret-hygiene tests, §5 Phase 1 items 5/7/8, not assumed from Wrapper behavior alone); no
   `transport/` change (unless the §5 item 7 redirect test forces an escalation, same contingency
   Pinglet's plan carried); no existing exported signature changed.
7. **Manual smoke (maintainer, not CI):** at least one publish against a real self-hosted Apprise
   API server, covering both a stateless (`URLs`) and a stateful (`ConfigKey`) call, confirming the
   200/424 status split described in §3.5 and that no unknown-field rejection occurs for the exact
   payload shapes this package sends. Record results in the PR description.

---

## 8. Decisions and open items

### Recorded decisions (apply in implementation)

- **D1 Apprise's own `template` substitution field**: not exposed in v1 — naming collision with
  Hermes's `Config.Template`; no compelling reason found during research to break the "thin
  forwarding client" design by adding a second, orthogonal template concept. Additive later via a
  distinctly-named field (e.g. `Substitutions map[string]string`) if the maintainer wants it.
- **D2 `Tag`**: sent whenever non-empty, in **both** stateless and stateful mode (corrected from an
  earlier draft of this spec, which read the README's `/notify` payload-parameter list omitting
  `tag` as evidence it had "no documented effect" there, and so designed `Tag` to be silently
  dropped in stateless mode — present as settled fact in that draft's `Config.Tag` doc comment).
  Direct comparison against `swagger.yaml` showed `StatelessNotificationRequest.tag` carries the
  same substantive description as `PersistentNotificationRequest.tag`, and the `/notify`
  operation's own description lists `tag` as one of the values the payload supplies — the README's
  omission was a documentation gap in the README, not evidence of inert behavior. Sending `Tag`
  unconditionally is the safer default either way: the worst case if a given Apprise deployment
  truly ignores it in stateless mode is an unused field, versus the previous design's worst case of
  silently defeating a caller's tag-based filtering on inline-tagged URLs.
- **D3 `ConfigKey`/`URLs` mutual exclusivity**: configuring both is a validation error, not a
  silent "one wins" rule — avoids an ambiguous half-stateful/half-stateless request shape.
- **D4 `"detailed"` template**: byte-identical output to `"minimal"` for this provider — Apprise's
  schema has no generic extra-data field for `notify.Message.Data` to populate. Documented as a
  deliberate no-op, not a missing feature.
- **D5 `EventType`/`Timestamp`/`Data` auto-mapping**: none of the three are auto-mapped to any
  Apprise field by the built-in templates — same "EventType is host-opaque" reasoning Pinglet
  applied, extended to `Data` because Apprise has no matching field at all. All three remain
  reachable from a `CustomTemplate`.
- **D6 No `Accept` header**: this provider does not set `Accept: application/json` on its request.
  `sanitizeOutboundHeaders` doesn't allowlist `accept` today, and the existing generic
  `extractProviderErrorHint` already handles Apprise's `LogResponse.error` string field whenever
  the server does respond with JSON regardless of the request's `Accept` header; adding one would
  be a `transport/` change for a marginal, unconfirmed benefit. Documented limitation, consistent
  with every other provider not setting `Accept` either.
- **D7 2xx semantics**: no partial-failure carve-out is needed (contrast Pinglet's D5) — per §2.1,
  Apprise's own status-code contract already makes a 200 mean "every destination succeeded" and
  elevates any partial failure to 424, which the existing retry policy already treats as
  non-retryable.
- **D8 403/424**: no typed/sentinel error; plain wrapped error text, consistent with every other
  provider (mirrors Pinglet's D10).
- **D9 Basic Auth header construction**: sent whenever *either* `BasicAuthUser` or
  `BasicAuthPassword` is non-empty, using the other field's zero value for its half of
  `user:password` — this package does not enforce the Apprise server's own "administrator username
  requires a password" precondition; that is the server's own validation to apply or not.
- **D10 `BaseURL` has no default**: unlike `providers/ntfy`/`providers/pinglet`, Apprise API has no
  documented public/hosted instance, so `BaseURL` is required with no fallback constant.
- **D11 Redacting `String()`/`GoString()` on `Config`**: considered and rejected, same reasoning as
  Pinglet's D11 — no other provider's `Config` has one.

### Still needs maintainer confirmation

1. Approve the plan itself (implementation is gated on it; there is no issue to attach approval
   to, so this spec and the PR description are the record).
2. D2 was corrected during supervisor review from "omit `Tag` in stateless mode" to "always send
   `Tag` when non-empty" based on a swagger-description-vs-README-payload-list discrepancy (see
   §8 D2). A live-server check that `Tag` actually filters as expected in a stateless `/notify`
   call (not just that the server accepts the field) is still worth doing before merge — fold this
   into the manual smoke test (item 5 below) rather than treating D2 as fully settled on
   documentation alone.
3. Confirm D4 (`"detailed"` == `"minimal"`, no mapping of `Message.Data`) is acceptable, or whether
   `Data` should instead populate Apprise's own `template` substitution object despite the D1
   naming-collision concern — this would reopen D1 if so.
4. Confirm Basic Auth is the only auth mechanism worth supporting in v1 (it's the only one Apprise
   API documents; flagging in case the maintainer's own deployment uses something else, e.g. a
   reverse-proxy-level auth header this package would need a separate seam for).
5. Manual smoke test against a real self-hosted Apprise API server (§7 item 7) — confirms the
   200/424 split, the absence of any unknown-field rejection for exactly the fields this package
   sends, and (per item 2) that `Tag` actually filters in a stateless call.
6. `CLAUDE.md:8` and `GEMINI.md:8`'s provider lists are already stale today, independent of this
   plan: `webpush` is missing from both (confirmed by direct read), even though `README.md`'s
   "Project status" paragraph and `providers/all` already treat it as shipped. This plan's §4 only
   adds `Apprise` to those two lines, per the "touch only the provider list" convention Pinglet's
   plan set — should the pre-existing `webpush` gap be fixed in the same edit while already
   touching those lines, rather than carrying it forward again?
