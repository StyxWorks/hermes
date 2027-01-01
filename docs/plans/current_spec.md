# Spec: Twilio provider (issue #254)

This specification covers adding a [Twilio](https://www.twilio.com) Programmable Messaging notification provider (`providers/twilio`) to Hermes, following the maintainer's explicit request to plan and spec [StyxWorks/hermes#254](https://github.com/StyxWorks/hermes/issues/254) (tracked under [issue #116](https://github.com/StyxWorks/hermes/issues/116), "SMS, Voice & Telephony Gateways": high priority). Implementation waits for supervisor review and maintainer sign-off on this plan, including the open design decisions in Section 7.

All work ships in a **single PR** from branch `feat/twilio-provider` (branched off `development` at `43a6bc2`, which includes the Zulip provider and `v0.18.0`) into `development`, sliced into ordered, independently buildable, bisectable commits (Section 5).

## 1. Introduction

`providers/twilio` adds a `notify.Sender` implementation in the root Go module (`github.com/styxworks/hermes/providers/twilio`) that sends SMS (and WhatsApp-prefixed) notifications via Twilio's Programmable Messaging REST API (`POST <base_url>/2010-04-01/Accounts/{AccountSID}/Messages.json`).

It uses only the Go standard library and Hermes's own packages (`notify`, `transport`, `providers/internal/regconfig`, `providers/internal/render`) — **zero third-party dependencies** and **zero imports of `github.com/Wikid82/charon/*`**. Because it has no external dependencies, it lives in the root module and is included in `providers/all`.

### 1.1 Decisions at a glance

Recommended defaults (open trade-offs for maintainer confirmation are detailed in Section 7):

| Topic | Recommendation | Alternative (not chosen) |
|---|---|---|
| Module placement | Root module `providers/twilio` + included in `providers/all` | Nested module (unnecessary: zero third-party deps) |
| Category | Reuse existing `notify.CategorySMS` (zero root API changes) | Add new category (unnecessary) |
| DI seam | Existing `*transport.Wrapper` (`ClientFactory` + `URLValidator`) | New seam (unnecessary) |
| Authentication | `AccountSID` + `AuthToken` + optional `APIKeySID` (reuses `AuthToken` for the API Key Secret) | `AuthToken`-only, or separate paired `APIKeySecret` (conflicts with `TestDescriptions_ValuesAreAccepted`) |
| Regional `BaseURL` | Optional `BaseURL` (default `https://api.twilio.com`), validated by `regconfig.CheckAPIBaseURL` | Hardcoded `https://api.twilio.com`, or `*.twilio.com` host allowlist |
| Sender identity | `ExactlyOne: [["from", "messaging_service_sid"]]` | Single overloaded string field |
| Recipient `To` | Single `To string` (1 `Client` = 1 recipient; atomic billing & retry) | `To []string` sequential fan-out (partial-failure duplicate-billing risk) |
| WhatsApp support | Allow `whatsapp:+<E.164>` and enforce matching prefix when `From` is set | SMS-only in v1 (reject `whatsapp:`) |
| Body length | Reject offline when combined `Body` exceeds 1,600 UTF-16 code units (no silent truncation) | Truncate via `render.MessageWithTitle(..., 1600)` like `discord`/`telegram` |
| Templates | `minimal` and `detailed` identical (omit `Message.Data`); `custom` allowlists `body`, `message`, `title` | Fold `Message.Data` into SMS body, or allow routing keys in templates |
| `transport` changes | None (`"message"` is already checked by `extractProviderErrorHint`) | Extend `transport` for `Retry-After` (separate cross-cutting feature) |
| Retry safety | `RetryOnlyIfUnsent: true` (no `Idempotency-Key` support on `Messages.json`) | Retry on 5xx/timeouts (risks duplicate billable SMS) |
| 2xx rejection check | Reject complete 2xx JSON with `status` `"failed"`/`"undelivered"` or non-zero `error_code`; incomplete body returns `nil` | Ignore 2xx response body unconditionally |
| `Secret` flag | `auth_token` only (`account_sid` is `Destination: true`, `api_key_sid` is `Advanced: true`) | Mark `account_sid` / `api_key_sid` as `Secret: true` |

## 2. Research findings

### 2.1 Twilio Programmable Messaging REST API

Verified against official Twilio documentation (`twilio.com`):

- **Endpoint & method**:
  - `POST https://api.twilio.com/2010-04-01/Accounts/{AccountSid}/Messages.json`
  - Regional data-residency endpoints follow `https://api.<edge>.<region>.twilio.com` (e.g. `https://api.dublin.ie1.twilio.com`, `https://api.sydney.au1.twilio.com`). Legacy `api.ie1.twilio.com` and `api.au1.twilio.com` are retired. Regional endpoints require region-specific credentials.
- **Authentication**: HTTP Basic Auth (`Authorization: Basic <base64(username:password)>`) using either:
  - `AccountSid` (`AC` + 32 hex chars = 34 chars) as username and `AuthToken` as password (standard), or
  - `APIKeySid` (`SK` + 32 hex chars = 34 chars) as username and `APIKeySecret` as password (Twilio's recommended least-privilege alternative; the URL path still contains `AccountSid`).
- **Request encoding**: `application/x-www-form-urlencoded` (not JSON). Parameters:
  - `To`: **single** recipient per `POST` request — E.164 phone number (e.g. `+15550100199`) or channel-prefixed (e.g. `whatsapp:+15550100199`).
  - Sender — **exactly one** of:
    - `From`: Twilio phone number (E.164), short code (3–7 digits), alphanumeric sender ID (max 11 chars: ASCII letters `A-Z`/`a-z`, digits `0-9`, space, `+`, `-`, `_`, `&`, and `.`, containing at least one ASCII letter; `.` is not supported in all countries, and alphanumeric sender IDs are not supported in US/CA or WhatsApp), or channel-prefixed (e.g. `whatsapp:+15550100100`).
    - `MessagingServiceSid`: Twilio Messaging Service SID (`MG` + 32 hex chars = 34 chars).
  - `Body`: message text, max **1,600 characters** (Twilio error `21617` if exceeded). Billing/segmentation is 160 chars/segment for GSM-7 and 70 chars/segment for UCS-2 when non-GSM characters or emoji are present (non-BMP emoji take 2 UCS-2 / UTF-16 code units).
- **Responses**:
  - Success: HTTP `201 Created` (2xx), JSON containing `sid` (`SM...`/`MM...`), `status` (`queued`, `accepted`, `sending`, `sent`, `delivered`, `failed`, `undelivered`, etc.), `error_code` (nullable int), and `error_message` (nullable string).
  - Errors: HTTP `4xx`/`5xx`, JSON `{"code": 21211, "message": "...", "more_info": "...", "status": 400}`.
  - Key error codes: `20429` (HTTP `429`, concurrency/rate limit exceeded, accompanied by `Retry-After` and `Twilio-Concurrent-Requests` headers), `21211` (invalid `To`), `21614` (`To` not SMS-capable mobile), `21617` (`Body` > 1,600 chars).
- **Rate limits & retry safety**:
  - `POST /Messages.json` does **not** accept an `Idempotency-Key` header (`Idempotency-Key` is only on newer Twilio APIs; `I-Twilio-Idempotency-Token` is outbound on Twilio webhooks, not inbound on `Messages.json`).
  - Retrying on HTTP `5xx`, timeouts, or dropped connections after headers are written can send **duplicate billable SMS messages**.
  - HTTP `429` (`20429`) is safe to retry. Twilio enforces concurrency and MPS limits per account/sender type.
- **Prior art**:
  - Shoutrrr: `twilio://<AccountSID>:<AuthToken>@<FromNumber>/<To1>/<To2>/?title=<Title>` (also supports `?apikey=SK...` reusing the password slot for the API Key Secret, and `MG...` in `<FromNumber>`).
  - Apprise: `twilio://{AccountSID}:{AuthToken}@{FromPhoneNo}/{PhoneNo1}/{PhoneNo2}/` (plus `?method=call` voice call, out of scope here).
  - `nikoksr/notify`: `twilio.New(accountSID, authToken, from)` + `AddReceivers(to...)`.
  - Hermes configures providers via structured `Config` structs and `notify.New(name, map[string]any)` rather than URL schemes.

### 2.2 Hermes codebase conventions & seams

Inspected at commit `43a6bc2`: root package (`description.go`, `message.go`, `factory.go`, `sender.go`, `setting_error.go`, `dependencies_test.go`, `testguard_coverage_test.go`, `go.mod`), `transport/` (`wrapper.go`, `hint_filter.go`, `retry.go`), `providers/internal/` (`regconfig/*`, `render/*`, `secretparts/*`), `providers/all/*` (all test files and `testdata/settings.golden`), `providers/zulip/*`, `providers/pushover/*`, `providers/telegram/*`, `providers/trigv/*`, `providers/notifiarr/*`, `providers/apprise/*`, `providers/discord/*`, `providers/email/*`, and docs (`docs/providers/index.md`, `docs/providers/zulip.md`, `docs-site/zensical.toml`, `docs/INTEGRATION.md`, `ARCHITECTURE.md`, `SECURITY.md`, `README.md`).

- **Category already exists**: `description.go` already defines `notify.CategorySMS` (`"sms"`). No changes to `description.go` or any root exported type are needed.
- **Transport seam (`*transport.Wrapper`)**:
  - `extractProviderErrorHint` in `transport/wrapper.go` already checks `[]string{"description", "message", "error", "error_description", "msg"}`. Twilio's `"message"` field is #2 in priority — **zero changes to `transport/` are required**.
  - `transport.Request.RetryOnlyIfUnsent: true` (already used by `providers/apprise`, `providers/notifiarr`, and `providers/zulip`) restricts retries strictly to pre-write dial failures (`*net.OpError` with `Op == "dial"` before headers are written) and HTTP `429`, never after a followed redirect or ambiguous failure (`5xx`, timeout, read error).
  - `transport.Wrapper` does **not** honour `Retry-After` or `Twilio-Concurrent-Requests` headers.
  - `transport.MaxRequestBodyBytes` is 256 KiB; `transport.MaxResponseBodyBytes` is 1 MiB.
  - **Built-in secret redaction (`transport/hint_filter.go`, `minSecretRun = 8`)**:
    - `requestSecrets` extracts every URL path segment (covering the 34-char `AccountSID` in `/2010-04-01/Accounts/{AccountSID}/Messages.json`, and also `2010-04-01`, `Accounts`, `Messages.json`).
    - `requestSecrets` decodes `Authorization: Basic` and records `authorization` (the full header value, which contains the base64 credential as a substring) and `string(decoded)` (the decoded `username:password` string, covering `AccountSID` / `APIKeySID` and `AuthToken` on runs of 8+ characters) — it does not append the base64 credential as a separate slice element.
    - When `Content-Type` is `application/x-www-form-urlencoded`, `addFormValues` extracts every form value (`To`, `From` / `MessagingServiceSID`, `Body`) as written and as decoded whitespace-separated words (8+ characters). `decodeForm` replaces `+` with space before percent-decoding, so `%2B15550100199` decodes back to `+15550100199` for matching.
    - Passing `Request.Secrets: []string{cfg.authToken}` additionally catches `AuthToken` values shorter than 8 characters on word boundaries.
    - Side effect (desirable for SMS privacy): a Twilio error message echoing an E.164 phone number (e.g. `"+15550100199"`, 12 chars), `MessagingServiceSID` (34 chars), or an 8+ char word from `Body` is reduced to status-only (`provider returned status 400`). Note that `"Accounts"` (8 chars), `"2010-04-01"` (10 chars), and `"Messages.json"` (13 chars) are also URL path segments, so an error mentioning those exact substrings would likewise be reduced to status-only (`"Account"` is 7 chars and remains visible).
- **Shared internal helpers (`providers/internal/*`)**:
  - `regconfig`: `TransportSetting()`, `TemplateSettings(false)`, `CheckFormerKeys`, `CheckTypes`, `StringField`, `Invalid`, `CheckAPIBaseURL`. Note `TemplateSettings(false)` is the right choice (matching `providers/trigv/describe.go`) because Twilio custom templates cannot set any routing key (`to`, `from`, `messaging_service_sid`).
  - `render`: `SelectTemplate`, `TemplateData`, `Render`, `MessageWithTitle`, `DefaultUserAgent`.
  - All are already pinned in `providers/all/nested_api_test.go` except `CheckAPIBaseURL` and `MessageWithTitle` (Twilio is in the root module, so this is fine).
- **Existing `providers/all` invariants**:
  - `all_test.go`: `wantProviderCount` is currently `15` (will become `16`), with sorted `want` slice.
  - `source_test.go`: `TestFactoriesReadTheDescribedKeys` requires a single `notify.Register("twilio", func(config map[string]any) (notify.Sender, error) { ... })` literal calling `regconfig.CheckFormerKeys(description, config)` and `regconfig.CheckTypes(description, config)` once each and reading every described key (no more, no fewer). `TestEveryRegisteringPackageIsImported` requires `providers/all/all.go` to blank-import every package that calls `notify.Register` (dictating Commit Slicing: `register.go` lands in the same commit as `providers/all/*`).
  - `description_test.go`:
    - `snakeCase` maps exported `Config` field names to registry keys (`AccountSID` -> `account_sid`, `APIKeySID` -> `api_key_sid`, `MessagingServiceSID` -> `messaging_service_sid`, `AuthToken` -> `auth_token`, `BaseURL` -> `base_url`, `From` -> `from`, `To` -> `to`, `Template` -> `template`, `CustomTemplate` -> `custom_template`).
    - Every non-`HostProvided` `InputString` / `InputURL` setting requires a non-empty `Example` accepted by `notify.New` and `Send`.
    - `TestDescriptions_ValuesAreAccepted` builds each `ExactlyOne` minimal variant and adds **every** other non-grouped setting's `Example`, `Default`, and `Choices` one at a time — all must succeed. **This directly constrains Section 3.2's API Key design** (an optional `api_key_sid` cannot require a separate `api_key_secret` to be set simultaneously without failing this test and exceeding `notify.Description`'s metadata).
    - `TestDescriptions_ValuesAreRejected` verifies missing `Required` settings, none/both of an `ExactlyOne` group (expecting `SettingError.Key == group[0]`, i.e. `"from"`), and wrong Go types return `*notify.SettingError` without quoting `"Mk1"`.
  - `construction_test.go`: `apiBaseCases("twilio")` tests the exact error strings emitted by `regconfig.CheckAPIBaseURL("twilio", c.BaseURL)`. Every validation rule must run in both `notify.New` and `(*Client).Send`.
  - `content_test.go`: `TestEveryProviderDeliversTitleAndBody` replies `200 {}` and can reuse the existing `formToJSON` helper to inspect the `"Body"` form field.
  - `secrets_test.go`: tests echoed URL/headers/body, transport/validator errors, template errors, invalid secret values, and unrelated 400 excerpts (`"invalid_payload"`, `"no_service"`, `"chat not found"`, `"invalid api version"`).
  - `golden_test.go`: locks `providers/all/testdata/settings.golden`.
  - `dependencies_test.go`: forbids third-party imports in the root module.
  - `testguard_coverage_test.go`: requires `TestMain` calling `testguard.Run(m)` in every test directory.
  - Note on `ARCHITECTURE.md` §3.9 ("do not guess a service's key formats"): Twilio's official documentation defines fixed SID formats (`AC`/`SK`/`MG` + 32 hex chars), E.164, short codes, and alphanumeric sender IDs. `AuthToken` (and API Key Secret) length and alphabet are **not** constrained beyond non-empty and no control characters, matching §3.9 and allowing short fake tokens in `providers/all/secrets_test.go` / `construction_test.go`.
  - `go.mod` specifies `go 1.27.5`.

### 2.3 Not verified

- Wire behavior has **not** been verified against a live Twilio account, regional data-residency endpoint, or WhatsApp sender; it is derived from Twilio's official Programmable Messaging REST API documentation. `docs/providers/twilio.md` and `docs/INTEGRATION.md` will state this explicitly, matching `docs/providers/zulip.md` and `docs/providers/trigv.md`.

## 3. Technical specification

### 3.1 No changes to `transport`, `providers/internal`, or root exported API

- `transport/wrapper.go` already extracts `"message"` and supports `RetryOnlyIfUnsent`, Basic Auth redaction, and form-body redaction.
- `description.go` already defines `notify.CategorySMS`.
- `providers/internal/regconfig` and `providers/internal/render` already provide every required helper.
- Only the root package doc comment in `message.go` is updated (adding `Twilio` to the provider list).

### 3.2 Package `providers/twilio` — exported API surface

Package path: `github.com/styxworks/hermes/providers/twilio` (package name `twilio`).

```go
// Package twilio implements notify.Sender for Twilio
// (https://www.twilio.com) Programmable Messaging via the
// POST /2010-04-01/Accounts/{AccountSID}/Messages.json REST API.
package twilio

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
func New(cfg Config, w *transport.Wrapper) *Client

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
func (c *Client) Send(ctx context.Context, msg notify.Message) error
```

No new DI seam is introduced. No existing exported identifier is changed.

### 3.3 Provider description (`providers/twilio/describe.go`)

- `Name`: `"twilio"`
- `DisplayName`: `"Twilio"`
- `Categories`: `[]notify.Category{notify.CategorySMS}`
- `Connection`: `notify.ConnectionHTTP`
- `SelfHosted`: `false`
- `ExactlyOne`: `[][]string{{"from", "messaging_service_sid"}}`
- `Settings` (in form order):
  1. `regconfig.TransportSetting()` (`transport`, `InputObject`, `Required`, `HostProvided`)
  2. `account_sid` (`InputString`, `Required`, `Destination`, `Example: "AC00000000000000000000000000000000"`)
  3. `auth_token` (`InputString`, `Required`, `Secret`, `Example: "not-a-real-auth-token"`)
  4. `api_key_sid` (`InputString`, `Advanced`, `Example: "SK" + strings.Repeat("0", 32)`)
  5. `from` (`InputString`, `Destination`, `Example: "+15550100100"`)
  6. `messaging_service_sid` (`InputString`, `Destination`, `Example: "MG00000000000000000000000000000000"`)
  7. `to` (`InputString`, `Required`, `Destination`, `Example: "+15550100199"`)
  8. `base_url` (`InputURL`, `Destination`, `Advanced`, `Default: "https://api.twilio.com"`, `Example: "https://twilio.example.com"`)
  9. `regconfig.TemplateSettings(false)...` (`template`, `custom_template`, both `Advanced`, `Destination: false`)

Notes on flags and fake values:
- All-zero fake SIDs and NANPA reserved fictitious `555-0100..0199` numbers are used in `Example` values and `example_test.go` so secret scanners (`gitleaks`, `semgrep`) do not flag high-entropy Twilio SIDs or real phone numbers; fake `SK` SIDs are built with `strings.Repeat` because Semgrep and Gitleaks flag literal 34-char `SK...` strings regardless of entropy.
- `account_sid` is `Destination: true` because changing it changes the URL path (which account receives the request and credentials).
- `api_key_sid` is not `Secret: true` or `Destination: true` (it is an identifier, not a secret, and does not change the URL or target account; it is still covered by `Authorization: Basic` 8-char run redaction).
- `TemplateSettings(false)` marks `template`/`custom_template` non-`Destination` because custom templates cannot alter routing fields.

### 3.4 Registry wiring (`providers/twilio/register.go`)

Matches `providers/zulip/register.go` identically:
1. `notify.RegisterDescription(description)`
2. `notify.Register("twilio", func(config map[string]any) (notify.Sender, error) { ... })`
3. Check `config["transport"].(*transport.Wrapper)` non-nil -> `regconfig.Invalid("twilio", "transport", ...)`.
4. Call `regconfig.CheckFormerKeys(description, config)` exactly once.
5. Call `regconfig.CheckTypes(description, config)` exactly once.
6. Read every key via `regconfig.StringField(config, "<key>")`.
7. Call `cfg.validate()`; return `New(cfg, w), nil`.

### 3.5 Offline validation rules (`resolveConfig` / `validate`)

Called by both the registry factory and `(*Client).Send`. Every error is a `*notify.SettingError` (`regconfig.Invalid("twilio", key, errors.New(msg))`) with a fixed message that **never quotes configured input**. Surrounding whitespace is trimmed on `AccountSID`, `AuthToken`, `APIKeySID`, `From`, `MessagingServiceSID`, `To`, and `BaseURL`.

Constants and compiled patterns:
- `defaultBaseURL = "https://api.twilio.com"`
- `apiVersionPath = "/2010-04-01/Accounts/"`
- `messagesSuffix = "/Messages.json"`
- `maxBodyUnits = 1600`
- `accountSIDPattern = regexp.MustCompile("^AC[0-9a-fA-F]{32}$")`
- `apiKeySIDPattern = regexp.MustCompile("^SK[0-9a-fA-F]{32}$")`
- `messagingServiceSIDPattern = regexp.MustCompile("^MG[0-9a-fA-F]{32}$")`
- `e164Pattern = regexp.MustCompile("^\\+[1-9][0-9]{6,14}$")`
- `shortCodePattern = regexp.MustCompile("^[0-9]{3,7}$")`
- `alphanumericSenderPattern = regexp.MustCompile("^[A-Za-z0-9 +_&.-]{1,11}$")` (paired with a `hasASCIILetter` helper because Go RE2 has no lookahead, so digits/symbols/spaces-only values like `"+123456"` or `"---"` remain rejected)
- `whatsappPrefix = "whatsapp:"`

Validation order and exact messages:

| Key | Condition | Error message |
|---|---|---|
| `transport` (factory only) | missing, wrong type, or `nil` | `twilio: config["transport"] must be a non-nil *transport.Wrapper` |
| `base_url` | `regconfig.CheckAPIBaseURL("twilio", c.BaseURL)` fails | `twilio dispatch URL validation failed: invalid hostname` / `twilio base URL must use http or https` / `twilio base URL must not contain userinfo, a query or a fragment` |
| `account_sid` | empty after trim | `twilio account SID is not configured` |
| `account_sid` | does not match `accountSIDPattern` | `twilio account SID must be "AC" followed by 32 hex characters` |
| `auth_token` | empty after trim | `twilio auth token is not configured` |
| `auth_token` | contains Unicode control char (`unicode.IsControl`) | `twilio auth token must not contain control characters` |
| `api_key_sid` | non-empty and does not match `apiKeySIDPattern` | `twilio API key SID must be "SK" followed by 32 hex characters` |
| `from` | both `from` and `messaging_service_sid` empty | `twilio: either from or messaging_service_sid must be configured` |
| `from` | both `from` and `messaging_service_sid` non-empty | `twilio: messaging_service_sid must not be set when from is set` |
| `from` | non-empty and contains control char | `twilio from must not contain control characters` |
| `from` | non-empty and not valid E.164, `whatsapp:<E.164>`, 3–7 digit short code, or alphanumeric sender ID (1–11 ASCII letters/digits/space/`+`/`_`/`&`/`.`/`-`, ≥1 ASCII letter) | `twilio from must be an E.164 number, whatsapp: E.164 number, short code, or alphanumeric sender ID` |
| `messaging_service_sid` | non-empty (and `from` empty) and does not match `messagingServiceSIDPattern` | `twilio messaging service SID must be "MG" followed by 32 hex characters` |
| `to` | empty after trim | `twilio to is not configured` |
| `to` | contains control char | `twilio to must not contain control characters` |
| `to` | not valid E.164 or `whatsapp:<E.164>` | `twilio to must be an E.164 number or whatsapp: E.164 number` |
| `to` | `from` is set and `strings.HasPrefix(from, whatsappPrefix) != strings.HasPrefix(to, whatsappPrefix)` | `twilio to and from must both use or both omit the "whatsapp:" prefix` |

Notes:
- `AccountSID` is validated strictly before URL interpolation so it can never inject path segments, `?`, `#`, or percent escapes.
- `resolveBaseURL` calls `regconfig.CheckAPIBaseURL("twilio", raw)`, then executes `raw = strings.TrimSpace(raw)` before checking `raw == ""` and before calling `url.Parse(raw)`. If `raw == ""`, it returns `defaultBaseURL`; otherwise it builds `url.URL{Scheme: u.Scheme, Host: u.Host}.String() + strings.TrimRight(u.EscapedPath(), "/")` (preserving percent-escaped proxy sub-paths without double-encoding).
- Target URL: `base + apiVersionPath + accountSID + messagesSuffix`.
- Checking `from != "" && messagingServiceSID != ""` before `messagingServiceSID` format validation ensures `ExactlyOne` errors always report `Key: "from"` (matching `TestDescriptions_ValuesAreRejected`).
- `MessagingServiceSID` is accepted with either plain E.164 or `whatsapp:<E.164>` `To` because a Messaging Service pool may contain either sender type.
- `AuthToken` has no length or character-set restriction beyond non-empty and no control characters.
- `e164Pattern` uses `{6,14}` (7–15 digits after `+`) as a deliberate typo guard covering active national numbering plans and Twilio magic test numbers (e.g. `+15005550006`) while rejecting obviously truncated inputs like `+123` (note that ITU-T E.164 sets a 15-digit maximum without a universal 7-digit floor).

### 3.6 Template & payload resolution

Built-in templates (deliberately identical so `Message.Data`, `Message.EventType`, and `Message.Timestamp` are never sent over SMS by default):

```go
const (
	minimalTemplate  = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
	detailedTemplate = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
)
```

Allowlisted top-level JSON keys for rendered payloads: `body`, `message`, `title` (sorted list `"body, message, title"`).

Resolution rules:
1. Render via `render.SelectTemplate` + `render.Render(tmplStr, render.TemplateData(msg))`. Template parse/execution errors return unchanged (bounded by `render.MaxTemplateSize` / `render.MaxOutputSize` / `render.ExecTimeout`).
2. Unmarshal into `map[string]any`. Non-JSON returns `invalid JSON payload: %w`; JSON `null` returns `twilio payload must be a JSON object`.
3. Reject any key not in `{"body", "message", "title"}` (checked in sorted key order) with `twilio payload key %q is not allowed (allowed: body, message, title)`.
4. For each present key: JSON `null` counts as unset; any non-string value returns `twilio payload %q must be a string`.
5. Check presence:
   - Both `"body"` and `"message"` set -> `twilio payload must not set both "body" and "message"`.
   - Neither `"body"` nor `"message"` set -> `twilio payload must include a 'body' or 'message' field`.
6. Normalize whitespace-only `"title"` to `""` (no leading `"\n"`).
7. Compose final `body`:
   - If `"body"` was set: use it verbatim without prepending `"title"`.
   - If `"message"` was set: `render.MessageWithTitle(text, effectiveTitle, 0).(string)` — `"title\nmessage"` when both non-empty, `"title"` when `message` is empty, `"message"` when `title` is empty.
8. If `strings.TrimSpace(body) == ""`, return `twilio message body is empty` (no request sent).
9. Compute `utf16Len(body)` using `unicode/utf16.RuneLen` across `for _, r := range body`. (Go replaces invalid UTF-8 bytes with `utf8.RuneError`, whose `RuneLen` is `1`, so every iteration returns `1` or `2` with no dead branch.) If `utf16Len(body) > 1600`, return `twilio message body exceeds 1600 UTF-16 code units` (no silent truncation, no request sent).

### 3.7 Wire request, Basic Auth, secret redaction, and retry safety

- **Method**: `POST` (default when `transport.Request.Method` is empty).
- **URL**: `<resolvedBaseURL>/2010-04-01/Accounts/<AccountSID>/Messages.json`.
- **Headers**:
  - `"Content-Type": "application/x-www-form-urlencoded"`
  - `"Accept": "application/json"`
  - `"User-Agent": render.DefaultUserAgent` (`"notify-transport/1.0"`)
  - `"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(authUser + ":" + cfg.authToken))` where `authUser` is `cfg.apiKeySID` if non-empty, otherwise `cfg.accountSID`.
- **Form body** (`url.Values.Encode()`):
  - `To`: `cfg.to`
  - `From`: `cfg.from` (only when `cfg.from != ""`)
  - `MessagingServiceSid`: `cfg.messagingServiceSID` (only when `cfg.messagingServiceSID != ""`)
  - `Body`: `body`
  - Max encoded size for 1,600 UTF-16 units (even all 4-byte UTF-8 percent-encoded) is ~19 KiB, well within `transport.MaxRequestBodyBytes` (256 KiB).
  - Note: `+` in E.164 numbers encodes as `%2B`, and `:` in `whatsapp:` encodes as `%3A`; Twilio decodes standard `application/x-www-form-urlencoded`.
- **Secrets**: `Secrets: []string{cfg.authToken}` (plus built-in `transport` redaction for `Authorization: Basic`, URL path `AccountSID`, and form values ≥ 8 chars).
- **RetryOnlyIfUnsent**: `true`. Retries only pre-write dial failures and HTTP `429` (`20429`), up to `RetryPolicy.MaxAttempts` (default 3, 200 ms base delay capped at 2 s plus jitter). Never retries `5xx`, timeouts, read errors, or after a followed redirect. `Retry-After` and `Twilio-Concurrent-Requests` are **not** honoured.
- **Transport error wrapping**: `fmt.Errorf("failed to send twilio notification: %w", err)`.

### 3.8 Response check (2xx)

```go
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
```

- If `!result.ResponseBodyIncomplete && isRejection(result.ResponseBody)`, return `errors.New("twilio rejected the notification (message failed or error_code was set)")`. Never echo `error_message` or any response body text (it may quote recipient phone numbers).
- If `result.ResponseBodyIncomplete == true`, return `nil` (treat as accepted so callers do not retry and send a duplicate billable SMS; note a rejection could be missed).
- Non-object JSON, empty body, `{}`, `{"status":"queued","error_code":null}`, `{"status":"accepted"}`, `{"status":"sent"}`, `{"status":"delivered"}`, `{"error_code":0}`, `{"error_code":""}`, `{"error_code":"0"}`, `{"error_code":"foo"}`, `{"error_code":false}`, and `{"sid":"SM..."}` all return `nil` (only a non-zero integer or numeric string parsed via `strconv.Atoi` triggers the `error_code` rejection).
- Twilio documents `error_code` as a nullable integer and advises against relying on `error_code`/`error_message` for core programmatic control flow; this check is a conservative best-effort guard on terminal failure fields only.
- `status: "queued"` means Twilio accepted the message for asynchronous delivery; it does not confirm handset receipt (`StatusCallback` is out of scope).

### 3.9 Out of scope

Explicitly **not** included in v1 (do not add without a separate explicit request):
- MMS (`MediaUrl`)
- Voice calls (Twilio Calls API / Apprise `?method=call`)
- Delivery-receipt webhooks (`StatusCallback`)
- Scheduled messages (`SendAt`, `ScheduleType`, `"canceled"` handling)
- Twilio Content API templates (`ContentSid`, `ContentVariables`)
- Twilio Verify API
- Client-side rate limiting / concurrency throttling / `Twilio-Concurrent-Requests` tracking
- Honouring `Retry-After` headers in `transport.Wrapper`
- Shoutrrr or Apprise URL scheme parsing (`twilio://...`)
- Multiple recipients (`To []string`) in a single `Client` (pending Section 7 #1)
- Alphanumeric Sender ID country eligibility checks (e.g. US/CA restrictions) — left to Twilio
- `README.md` "Popular services" link update (pending Section 7 #8)

## 4. Implementation plan

Strict TDD (Red/Green) per commit. Every test command runs in the foreground inside `systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 ...` with `-timeout 60s`.

### 4.1 `providers/twilio` package (Commit 2)

- `providers/twilio/main_test.go`: `TestMain` calling `testguard.Run(m)`.
- `providers/twilio/twilio_test.go` (written first, failing before `twilio.go`):
  - Table-driven offline validation covering every row in Section 3.5 (valid & invalid `AccountSID` including wrong prefix `SK`/`MG`, short, non-hex, uppercase hex accepted; `AuthToken` empty/control chars/short token accepted; `APIKeySID` optional/valid/invalid including `AC`/`MG`; `From` E.164, `whatsapp:+...`, 3–7 digit short codes accepted and 2-digit / 8+-digit without `+`/letter rejected, alphanumeric sender IDs 1–11 chars with at least one ASCII letter including `+`, `-`, `_`, `&`, and `.` accepted while digits/symbols/spaces-only values like `"+123456"` / `"---"`, >11 chars, and disallowed punctuation like `!`, `@`, `:`, `/` are rejected; `MessagingServiceSID` valid/invalid; `ExactlyOne` none/both; `To` E.164/`whatsapp:+...`, mismatching prefix with `From`, matching prefix with `From`, `MessagingServiceSID` with both SMS and WhatsApp `To`; `BaseURL` empty default, whitespace-only `"   "` defaulting to `https://api.twilio.com`, padded `" https://twilio.example.test/ "` trimmed with trailing slash stripped, regional `api.dublin.ie1.twilio.com`, proxy percent-escaped sub-path without double-encoding, invalid scheme/userinfo/query/fragment). Verify `*notify.SettingError`, exact `Key`, exact message, and no quoted `"Mk1"` marker.
  - Wire format assertions (capturing `RoundTripper`): `POST` method, exact path `/2010-04-01/Accounts/<AccountSID>/Messages.json`, `Content-Type: application/x-www-form-urlencoded`, `Accept: application/json`, `User-Agent: notify-transport/1.0`, `Authorization: Basic` decoded equals `AccountSID:AuthToken` or `APIKeySID:AuthToken`, form fields (`To`, `From` XOR `MessagingServiceSid`, `Body`), `+` and `whatsapp:` properly encoded.
  - Templates & body rules: `minimal` and `detailed` identical and omit `Message.Data`; title+body, title-only, body-only, whitespace-only title; custom template `"body"` verbatim without title, `"message"`+`"title"`, null values treated as unset, non-string rejected, unknown/routing keys rejected in sorted order (`to`, `from`, `messaging_service_sid`, `media_url`, `status_callback`), both `"body"` and `"message"` rejected, neither rejected, blank body rejected, 1,600 ASCII chars accepted, 1,601 ASCII chars rejected, 800 emoji (1,600 UTF-16 units) accepted, 801 emoji (1,602 UTF-16 units) rejected, combined title+body pushing over 1,600 rejected with no silent truncation.
  - Retry safety: HTTP `500`, `502`, `503` not retried (1 attempt); HTTP `429` retried (up to `MaxAttempts`); pre-write dial error (`*net.OpError{Op: "dial"}`) retried; context cancellation respected.
  - Response handling: `201 {"sid":"SM...","status":"queued","error_code":null}`, `200 {}`, empty body, non-JSON, `error_code: 0`/`"0"`/`""`/`"foo"`/`false` all succeed; `201` with `status: "failed"`, `"FAILED"`, `"undelivered"`, `error_code: 30007`, `error_code: "30007"` fail with fixed message (no echoed `error_message`); incomplete 2xx body (`ResponseBodyIncomplete: true`, e.g. oversized response capped with bounded fake reader) returns `nil`.
  - Error hints & secret redaction: 400 `{"code":21211,"message":"invalid_payload"}` surfaces hint; 400 echoing `AuthToken` (including short token `< 8` chars) or `To` phone number (`+15550100199`) or `AccountSID` / `APIKeySID` / `MessagingServiceSID` withholds excerpt.
  - Fake servers/readers that repeat must terminate on their own (per `CLAUDE.md` memory-cap rules).
- `providers/twilio/twilio.go`: implementation matching Section 3.
- `providers/twilio/example_test.go`: package `twilio_test`, two examples (`Example()` with `From`, `Example_messagingServiceAndAPIKey()` with `MessagingServiceSID` + `APIKeySID`), obviously fake credentials (`AC0000...`, `SK0000...`, `MG0000...`, `+15550100100`/`+15550100199`, `not-a-real-auth-token`), no `// Output:` comment so compiled but never run.

### 4.2 Registration, descriptions, and `providers/all` conformance (Commit 3)

- `providers/twilio/describe.go` and `providers/twilio/register.go` per Sections 3.3 and 3.4.
- `providers/twilio/register_test.go`: round-trip via `notify.New("twilio", ...)` (both `from` and `messaging_service_sid` modes, and `api_key_sid` mode), missing/nil/wrong-type `transport`, wrong Go types for every setting, unknown extra key ignored, `notify.Describe("twilio")` metadata check, `ExactlyOne` errors.
- `message.go`: add `Twilio` to the package doc comment list of providers.
- `providers/all/all.go`: add blank import `_ "github.com/styxworks/hermes/providers/twilio"`.
- `providers/all/all_test.go`: bump `wantProviderCount` `15 -> 16`, add `"twilio"` to sorted `want`.
- `providers/all/construction_test.go`:
  - `usableConfigs`: `"twilio"` with `account_sid: "AC00000000000000000000000000000001"`, `auth_token: "FAKE"`, `from: "+15550100100"`, `to: "+15550100199"`.
  - `constructionCases`: all validation rules from Section 3.5 (with `"Mk1"` markers) plus `apiBaseCases("twilio")`. For the invalid-format `messaging_service_sid` case, set `from: nil` in the override map so `ExactlyOne` does not fire first with `Key: "from"`.
  - `TestUsableSettingsStillSend`: e.g. `"whatsapp pair"` (`from: "whatsapp:+15550100100"`, `to: "whatsapp:+15550100199"`), `"alphanumeric sender"` (`from: "HermesOps"`), `"messaging service with whatsapp"` (`from: nil`, `messaging_service_sid: "MG00000000000000000000000000000003"`, `to: "whatsapp:+15550100199"`), `"api key auth"` (`api_key_sid: "SK" + strings.Repeat("0", 31) + "2"`).
- `providers/all/content_test.go`: add `"twilio"` to `TestEveryProviderDeliversTitleAndBody` using `formToJSON` and `shown: both("Body")`.
- `providers/all/description_test.go`:
  - `wiringFixtures`: distinct valid values for every key (`account_sid: "AC00000000000000000000000000000001"`, `auth_token: "fixture-auth-token"`, `api_key_sid: "SK" + strings.Repeat("0", 31) + "2"`, `from: "+15550100100"`, `messaging_service_sid: "MG00000000000000000000000000000003"`, `to: "+15550100199"`, `base_url: "https://twilio.example.test"`).
  - `TestDescriptions_Flags`: `"twilio": {secret: []string{"auth_token"}, destination: []string{"account_sid", "base_url", "from", "messaging_service_sid", "to"}}`.
- `providers/all/secrets_test.go`:
  - `"twilio"`: `account_sid` (`AC...01`), `auth_token: "Tw7p"`, `from: "+15550100100"`, `to: "+15550100199"`, `secrets: []string{"auth_token"}`, `invalid: map[string][]any{"auth_token": badKeys}`.
  - `"twilio api key"`: `account_sid` (`AC...01`), `api_key_sid` (`SK...02`), `auth_token: "Tk9q"`, `messaging_service_sid` (`MG...03`), `to: "+15550100199"`, `secrets: []string{"auth_token"}`, `invalid: map[string][]any{"auth_token": badKeys}`.
- `providers/all/testdata/settings.golden`: regenerate via `systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./providers/all -run TestSettingNamesAreStable -update`.

### 4.3 Documentation & docs site (Commit 4)

- Create `docs/providers/twilio.md` (following `docs/providers/zulip.md` structure):
  - Overview + not-verified-live note
  - `## Config`
  - `## Usage` (SMS with `From`, `MessagingServiceSID` + `APIKeySID`, WhatsApp, regional `BaseURL`, registry form)
  - `## Payload and message rules` (form encoding, sender formats including 3–7 digit short codes and alphanumeric sender IDs allowing `+`, `-`, `_`, `&`, `.` with `.` noted as not supported in all countries, `whatsapp:` prefix matching, GSM-7/UCS-2 segmentation note including GSM-7 extension chars `^`, `{`, `}`, `\`, `[`, `~`, `]`, `|`, `€` consuming 2 septets toward 160/153-septet segments and Twilio's ≤ 320-char deliverability/cost recommendation, 1,600 UTF-16 code-unit limit with no silent truncation, title handling)
  - `## Custom templates` (`minimal`/`detailed` identical, allowlist `body`/`message`/`title`, rejects `to`/`from`/`messaging_service_sid`/`media_url`/`status_callback`)
  - `## Response check` (required anchor `#response-check`; `201 Created`, `status: "queued"` vs handset delivery, 2xx rejection rules including numeric-string `error_code` parsing and Twilio's caveat that `error_code` is a nullable integer and `error_code`/`error_message` should not drive core programmatic control flow, `ResponseBodyIncomplete` returning `nil`)
  - `## Retries, errors, and rate limits` (`RetryOnlyIfUnsent: true`, no `Idempotency-Key`, `Retry-After` / `Twilio-Concurrent-Requests` not honoured, `20429`, `"message"` error hints + form-body redaction of phone numbers / `MG...` / `Body` words ≥ 8 chars + URL-path redaction of `AC...`, `Accounts`, `2010-04-01`, `Messages.json`, context cancellation)
  - `## Build-time errors` (every fixed `*notify.SettingError` string)
  - `## Notes / caveats` (billable SMS & duplicate risk, regional `api.<edge>.<region>.twilio.com` endpoints & retired legacy `api.ie1`/`api.au1`, `BaseURL` HTTPS/SSRF warning, alphanumeric sender ID country limits, `AccountSID`/`APIKeySID` `Secret: false` rationale, `StatusCallback` out of scope, not verified live)
- Update `docs/providers/index.md` (add alphabetical `Twilio` row after `Trigv`).
- Update `docs-site/zensical.toml` (add `"providers/twilio.md"` after `"providers/trigv.md"`).
- Update `docs/INTEGRATION.md`:
  - Add `**Twilio**` bullet in Step 4 (noting `RetryOnlyIfUnsent`, no `Idempotency-Key`, `Retry-After` not honoured, billable duplicate risk, `APIKeySID` recommendation, and not verified live).
  - Under `### Response bodies`, add `[Twilio](providers/twilio.md#response-check)` alongside Notifiarr and Zulip (do not alter the historical upgrade section).
- Update `ARCHITECTURE.md` (add `twilio` to the `providers/*` list).
- Update `SECURITY.md` (add Twilio to `**Credentials in providers**`: `Authorization: Basic` with `AccountSID` or `APIKeySID` + `AuthToken` sent to `BaseURL`, `AccountSID` in the URL path, `AuthToken` in `Request.Secrets`, form-body redaction covering E.164 `To`/`From`, `MessagingServiceSID`, and `Body` words ≥ 8 chars).
- Do not hand-edit `docs-site/docs/`; regenerate with `bash docs-site/scripts/sync-docs.sh` and verify with `(cd docs-site && zensical build --strict)` if `zensical` is installed locally (otherwise flag for CI verification).

## 5. Commit slicing strategy

All commits land in one PR on `feat/twilio-provider` (after the orchestrator commits this spec as Commit 1 on the branch). Because `providers/all/source_test.go` fails if any package calls `notify.Register` without being blank-imported by `providers/all/all.go`, `register.go` and `describe.go` are placed together with the `providers/all/*` wiring in Commit 3 — every single commit is independently buildable and passes all tests. Because `transport/` requires no changes, this PR needs one fewer code commit than Zulip.

| # | Commit message | Scope & files | Depends on | Validation gate |
|---|---|---|---|---|
| 1 | `docs: add technical spec for Twilio provider (#254)` | `docs/plans/current_spec.md` (drafted; pending commit on `feat/twilio-provider`) | — | Spec reviewed by `supervisor` and approved by maintainer |
| 2 | `feat(twilio): add the Twilio sender` | Implement `Config`, `Client`, `New`, `Send`, offline validation, form encoding, Basic Auth (AccountSID or APIKeySID), 1,600 UTF-16 limit, `RetryOnlyIfUnsent: true`, 2xx rejection check, unit tests, `TestMain` (`testguard.Run`), and `example_test.go`. Files: `providers/twilio/twilio.go`, `providers/twilio/twilio_test.go`, `providers/twilio/main_test.go`, `providers/twilio/example_test.go`. | 1 | `go build ./...`, `go vet ./...`, `GOARCH=386 go vet ./...`, `staticcheck ./...`, capped `bash scripts/test-coverage.sh` (all packages ≥ 85%; `source_test.go` passes because `register.go` is not yet added) |
| 3 | `feat(twilio): register and describe the Twilio provider` | Add `notify.Register` + `notify.RegisterDescription`, update root package doc, wire every `providers/all` conformance test and regenerate golden file. Files: `providers/twilio/describe.go`, `providers/twilio/register.go`, `providers/twilio/register_test.go`, `message.go`, `providers/all/all.go`, `providers/all/all_test.go`, `providers/all/construction_test.go`, `providers/all/content_test.go`, `providers/all/description_test.go`, `providers/all/secrets_test.go`, `providers/all/testdata/settings.golden`. | 2 | `go build ./...`, `go vet ./...`, `GOARCH=386 go vet ./...`, `staticcheck ./...`, capped `bash scripts/test-coverage.sh` (all packages ≥ 85%, including `providers/all`, `dependencies_test.go`, and `testguard_coverage_test.go`) |
| 4 | `docs: document the Twilio provider` | Provider doc (including `## Response check`), index row, Zensical nav entry, `docs/INTEGRATION.md`, `ARCHITECTURE.md`, `SECURITY.md`. Files: `docs/providers/twilio.md`, `docs/providers/index.md`, `docs-site/zensical.toml`, `docs/INTEGRATION.md`, `ARCHITECTURE.md`, `SECURITY.md`. | 3 | `bash docs-site/scripts/sync-docs.sh` (plus `(cd docs-site && zensical build --strict)` if installed) + capped `go test -timeout 60s ./...` |
| 5 | `docs: add QA and security report for Twilio provider` | `docs/reports/qa_report.md` (produced by `qa-security`; explicitly verify `gitleaks`/`semgrep` against the all-zero fake SIDs and `555-01xx` numbers) | 4 | Full QA/security pass (lint, race, coverage, `govulncheck`, `gitleaks`, `semgrep`, no Charon import) |

Note: `go.mod` and `go.sum` remain untouched across the entire module (and nested modules `providers/matrix/e2ee`, `providers/mqtt`).

## 6. Acceptance criteria (Definition of Done)

Mapped to `CLAUDE.md` Definition of Done:

1. `go build ./...` succeeds at every commit (no nested module changes needed).
2. `go vet ./...`, `GOARCH=386 go vet ./...`, and `staticcheck ./...` are clean at every commit; `gofmt -l` produces no output.
3. Memory-capped `bash scripts/test-coverage.sh` passes at every commit with **≥ 85% coverage per package** (including `providers/twilio` and `providers/all`); `go test -race -count=1 -timeout 60s ./providers/twilio ./providers/all` passes.
4. Every new/changed exported identifier (`twilio.Config`, `twilio.Client`, `twilio.New`, `(*twilio.Client).Send`, and all 9 `Config` fields) has clear Go doc comments.
5. Zero imports of `github.com/Wikid82/charon/*` anywhere in the module; zero third-party imports in the root module (`TestRootModuleHasNoThirdPartyImports` passes).
6. `providers/twilio/example_test.go` ships in Commit 2 (package `twilio_test`), uses obviously fake all-zero SIDs / NANPA `555-01xx` numbers / fake tokens, never touches the network (no `// Output:`), and compiles cleanly under `go test`.
7. `providers/twilio/main_test.go` defines `TestMain` calling `testguard.Run(m)` (`TestEveryTestPackageUsesTestguard` passes).
8. `providers/all` conformance suite passes cleanly with `wantProviderCount = 16`, updated `testdata/settings.golden`, and no unintended changes to existing providers or `transport`.
9. Security checks pass: no secrets/values quoted in `*notify.SettingError` or 2xx rejection errors, `RetryOnlyIfUnsent: true` enforced, `gitleaks`/`semgrep`/`govulncheck` clean (including verifying `gitleaks`/`semgrep` do not flag the all-zero fake SIDs or `555-01xx` numbers).
10. `bash docs-site/scripts/sync-docs.sh` succeeds with valid links and `#response-check` anchor (and `zensical build --strict` verified locally if available or in CI).
11. Final PR summary and docs note explicitly that wire behavior has not been verified against a live Twilio account.

## 7. Open design decisions for maintainer confirmation

Please confirm or override these recommendations before implementation begins:

1. **Recipient cardinality — `To string` vs `To []string`**:
   - **Recommended:** `To string` (one `Client` per recipient). Atomic billing and retry semantics; zero partial-failure ambiguity when recipient #1 succeeds and #2 fails; matches `telegram`, `pushover`, `matrix`, `notifiarr`, `trigv`, `pinglet`, and `webpush`. Hosts fan out with `[]notify.Sender`.
   - **Alternative:** `To []string` with sequential fan-out inside `Send` (matches Shoutrrr, Apprise, and `nikoksr/notify`, but introduces partial-failure duplicate billing on caller retry, fail-fast vs continue-all semantics, and list-size bounds). Changing `To` from `string` to `[]string` later would be a breaking public API change.
2. **API Key authentication shape — optional `APIKeySID` reusing `AuthToken` vs alternatives**:
   - **Recommended:** `AccountSID` + `AuthToken` + optional `APIKeySID` (when `APIKeySID` is set, `AuthToken` holds the API Key Secret; matches Shoutrrr's `?apikey=SK...` and works cleanly with `TestDescriptions_ValuesAreAccepted` and `notify.Description`).
   - **Alternative A:** `AccountSID` + `AuthToken` only in v1 (simpler surface, no overloaded `AuthToken` name, but forces users to supply their master Account Auth Token instead of a least-privilege revocable API Key).
   - **Alternative B:** Separate paired `APIKeySID` + `APIKeySecret` fields (clearest naming, but requires changing `providers/all/description_test.go` and leaves `notify.Description` unable to express paired-optional / either-or auth groups to generic hosts).
3. **Regional `BaseURL` validation — open `http`/`https` vs `*.twilio.com` allowlist**:
   - **Recommended:** Optional `BaseURL` validated with `regconfig.CheckAPIBaseURL` (matches `pushover`, `telegram`, `trigv`, `notifiarr`, and `pinglet`; supports regional `api.<edge>.<region>.twilio.com`, proxies, and `httptest.Server`, while `transport.Wrapper`'s `URLValidator` enforces SSRF policy and `Destination: true` flags credential routing).
   - **Alternative:** Restrict `BaseURL` to `https://api.twilio.com` and `https://api.<edge>.<region>.twilio.com` (stronger defense-in-depth against misconfigured `URLValidator`, but breaks proxies, `httptest.Server` tests, and `apiBaseCases`).
4. **1,600 UTF-16 code-unit `Body` limit — reject offline vs truncate**:
   - **Recommended:** Reject offline with no silent truncation when the composed `Body` exceeds 1,600 UTF-16 code units (avoids dropping the end of an alert and avoids wasting a billable API call on Twilio error `21617`).
   - **Alternative:** Call `render.MessageWithTitle(text, title, 1600)` like `discord`/`telegram` (trims `Body` when `Title` pushes it over 1,600, and lets `Body` alone > 1,600 pass through to Twilio `21617`).
5. **`Secret` flag for `AccountSID` and `APIKeySID`**:
   - **Recommended:** `Secret: false` on both (`AccountSID` is `Destination: true`; `APIKeySID` is `Advanced: true`), since Twilio treats SIDs as identifiers rather than secrets (`AuthToken` is `Secret: true`). `transport` still redacts both via URL-path and Basic Auth 8-char run matching.
   - **Alternative:** Mark `AccountSID` and/or `APIKeySID` as `Secret: true` so host UIs mask and seal them at rest.
6. **WhatsApp channel prefix in v1**:
   - **Recommended:** Accept lowercase `whatsapp:+<E.164>` and require `From` and `To` to match prefixes when `From` is set (allow either with `MessagingServiceSID`).
   - **Alternative:** Restrict v1 to plain E.164 SMS only and add WhatsApp later.
7. **2xx rejection check (`status` / `error_code`)**:
   - **Recommended:** Reject complete 2xx JSON responses with `status` `"failed"`/`"undelivered"` or non-zero `error_code` (fixed message, never echoes `error_message`); treat incomplete 2xx bodies as accepted (`nil`) to prevent duplicate billing. Matches `notifiarr` and `zulip`.
   - **Alternative:** Treat every 2xx status as success regardless of response body.
8. **`README.md` Popular services & live smoke test**:
   - Confirm whether `README.md`'s curated 8-service "Popular services" line should stay unchanged (matching Zulip) or add Twilio.
   - Confirm whether a manual smoke test against a live Twilio account (or Twilio test credentials/magic numbers) is desired before merge.
