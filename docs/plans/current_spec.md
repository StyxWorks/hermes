# Spec: Matrix provider (`providers/matrix`)

## 1. Introduction

Add a `notify.Sender` that sends a message to a Matrix room through the Client-Server API of a
homeserver, and the one transport change it needs: `PUT` requests.

**Why in scope:** the maintainer explicitly asked for this provider. That satisfies the "do not
implement without maintainer sign-off" note in [issue #15](https://github.com/StyxWorks/hermes/issues/15).
It is listed in [issue #116](https://github.com/StyxWorks/hermes/issues/116). Branch:
`feat/matrix-provider`, off `development`.

**Second goal:** use this PR to show in real CI that the per-package coverage gate
(`scripts/test-coverage.sh`, commit `7dcd4c7`) catches an untested package that the total hides.
Section 7 orders the commits for that.

### Out of scope

- End-to-end encryption. The provider does not detect encrypted rooms and always sends an
  unencrypted `m.room.message`. A homeserver can accept it, so the text is then readable by the
  server even though the room is encrypted. Plain Matrix ships in this PR; encryption is tracked in
  [issue #199](https://github.com/StyxWorks/hermes/issues/199) and gets its own spec. Planned
  direction, so that nothing here blocks it: the same `matrix` provider with encryption as an
  opt-in, through a host-supplied encryptor from a separate Go module, failing closed. No seam for
  it is designed or implemented in this PR.
- Room aliases (`#name:server`): resolving one needs `GET /_matrix/client/v3/directory/room/{roomAlias}`.
- Server discovery (`/.well-known/matrix/client`), login, token refresh, joining rooms, media,
  mentions, threads, replies.
- Honouring `Retry-After` in the transport (section 9).

## 2. Research findings

### 2.1 Matrix Client-Server API

Checked against <https://spec.matrix.org/latest/client-server-api/> and
<https://spec.matrix.org/latest/appendices/> on 2026-12-23.

| Topic | Finding | Consequence |
|---|---|---|
| Send | `PUT /_matrix/client/v3/rooms/{roomId}/send/{eventType}/{txnId}`. The body is the event content. `200` returns `{"event_id": ...}` | Needs `PUT` in `transport` |
| Auth | `Authorization: Bearer <token>`. The query-string form is no longer supported (v1.20) | `Authorization` is already allowlisted |
| Transaction ID | Makes the request idempotent: same ID and same path is a retransmission. Scoped to a device and endpoint, not to the access token. Should be new for each new request | Generate once per `Send`; retries reuse the URL |
| Room ID | `!opaque_id` or `!opaque_id:domain`; at most 255 bytes; opaque and case-sensitive. Room versions from v1.16 have **no** `:domain` | Require only the `!` prefix and length; never require `:` |
| Alias | `#alias:domain`. The send endpoint takes a room ID | Reject aliases |
| `m.text` / `m.notice` | Both need `msgtype` and `body`; optional `format: "org.matrix.custom.html"` with `formatted_body` (each requires the other). `body` should hold the plain-text version | Section 4.3 |
| `m.notice` | For automated clients, **but** the default push rule `.m.rule.suppress_notices` gives it no notification | Default to `m.text` |
| Mentions | `m.mentions` states who is mentioned. v1.17 removed the body-matching push rules; older servers may still apply them when `m.mentions` is absent | Always send `"m.mentions": {}`, so alert text holding `@room` cannot ping the room |
| HTML | Clients sanitise; senders should not emit unsafe HTML or HTML that is not needed | Escape title and body; no HTML when there is no title |
| Errors | JSON `{"errcode": "M_...", "error": "..."}` | The Wrapper's hint reads `error`; `errcode` is not surfaced |
| Rate limit | A rate-limited request gets `429`, `M_LIMIT_EXCEEDED`, `Retry-After` (`retry_after_ms` is deprecated). The spec marks the send endpoint as not rate-limited, but implementations such as Synapse do limit sends | Retried with the Wrapper's own backoff; `Retry-After` is ignored |
| Size | A complete event is at most 65536 bytes | Not enforced locally; the server rejects it |

### 2.2 Existing code

- `transport.Wrapper.Send` (`transport/wrapper.go`) hardcodes `http.MethodPost`. Retry, redirect
  guard, header allowlist and hint filter do not otherwise depend on the method.
- `redirectBehavior` in Go 1.27.5 `net/http`: `301`/`302`/`303` turn any method but `GET`/`HEAD`
  into `GET` and drop the body; `307`/`308` keep method and body. The Wrapper's guard refuses the
  first group by **status code**, so `PUT` is covered without change.
- `net/http`'s `isReplayable` does not include `PUT`, and `Idempotency-Key` is not an allowlisted
  header, so the standard transport does not silently re-send it. `RetryOnlyIfUnsent`'s assumption
  holds.
- `providers/pinglet` is the closest pattern (base URL plus path segments, Bearer token, config
  validation before rendering). `telegram` shows the `message`-field fallback. `ntfy` documents
  that `detailed` sends what `minimal` sends.
- `gotify` and `ntfy` have no private-network or plain-HTTP option of their own. Hosts use
  `transport.WithAllowHTTP` and `transport.WithURLValidator`. Matrix does the same.
- `webhook.RenderPreview` previews the template output (not the final Matrix content).
- The transport doc comment: a path holding a character that must be escaped is re-encoded as a
  whole, losing `%2F`. The provider must therefore build a fully escaped URL.
- The Charon extraction spec was not found at `/projects/Charon/docs/plans/`. Matrix does not come
  from Charon.

## 3. Decisions

| # | Decision | Reason |
|---|---|---|
| D1 | Add `Method` to `transport.Request`; accept only `""`, `"POST"`, `"PUT"` | Smallest additive change. `POST` to the send endpoint is not in the spec, so homeserver-specific `POST` behaviour is not relied on |
| D2 | `PUT` with a fresh `crypto/rand.Text()` transaction ID per `Send` | Unique across restarts and across processes sharing a device, without state |
| D3 | Default retry policy (not `RetryOnlyIfUnsent`) | The transaction ID makes network-error, `429` and `5xx` retries safe |
| D4 | Default `msgtype` is `m.text`; `m.notice` is opt-in | An alert that does not notify is a silent failure |
| D5 | Shared built-in templates; the provider composes `body` and `formatted_body` in Go | Keeps the `minimal`/`detailed`/`custom` convention, and keeps HTML escaping out of user templates by default. Matrix has no title field, so the title must be merged in |
| D6 | Room ID only | Aliases need `GET` and an extra round trip |
| D7 | No success-body check | Every sibling treats a status below 300 as success |
| D8 | No truncation | Silent data loss is worse than the server's `413 M_TOO_LARGE` |

## 4. Technical specification

### 4.1 Files

| File | Change | Commit |
|---|---|---|
| `transport/wrapper.go` | `Request.Method`, validation, use it in the request | 1 |
| `transport/retry.go` | Comment on `errMethodChangingRedirect`: "POST" becomes "request" | 1 |
| `transport/wrapper_test.go` (or new `transport/method_test.go`) | Method tests | 1 |
| `providers/matrix/matrix.go`, `register.go` | New | 2 |
| `providers/all/all.go`, `all_test.go` | Blank import; `wantProviderCount` 12 to 13; add `"matrix"` | 2 |
| `providers/matrix/main_test.go`, `matrix_test.go` | New, deliberately thin | 3 |
| `providers/matrix/matrix_test.go`, `register_test.go`, `example_test.go` | Complete tests | 4 |
| `providers/all/error_hint_test.go` | Add a `matrix` case | 4 |
| Documentation (section 6) | | 5 |

No change to `sender.go`, `factory.go`, `go.mod` or `go.sum`. No new DI seam: the only dependency
is the existing `*transport.Wrapper`.

### 4.2 Transport: public API addition

```go
type Request struct {
	// ...existing fields unchanged...

	// Method is the HTTP method: "POST" or "PUT", matched exactly. Empty
	// means "POST". Send returns an error for any other value and sends
	// nothing. Retries repeat the same method, URL and Body, so a caller
	// that needs a repeated PUT to be idempotent must make the URL identify
	// the operation.
	Method string
}
```

- Append the field after `RetryOnlyIfUnsent`. Keyed literals are unaffected. Unkeyed
  `transport.Request{...}` literals stop compiling, as with any added field (none in this module;
  `RetryOnlyIfUnsent` set the precedent).
- Check it first in `Send`, before the size check, URL validation and `ClientFactory`. Error:
  `unsupported request method` (fixed text, the value is not quoted).
- Also update the `Request.URL` comment ("the destination to POST Body to" becomes "to send Body
  to").

Effect on existing behaviour:

| Area | Effect |
|---|---|
| Existing callers | None: the zero value is `POST` |
| Redirects | `307`/`308` keep `PUT`, body and `Authorization` within the origin (body replays through `GetBody`). `301`/`302`/`303` are refused by status, with the same error text. Cross-origin is refused. A host `CheckRedirect` that rewrites `req.Method` on `307`/`308` is not guarded, as for `POST` today |
| Retries | Same rules for both methods. The URL, and so the transaction ID, is built before the loop |
| `RetryOnlyIfUnsent` | Unchanged and method-independent |
| Header sanitizing | Unchanged; no header is added to the allowlist |
| Error hints | Unchanged. Every path segment of 8 or more characters counts as a secret, including the fixed segment `m.room.message`. So a Matrix error that shares a run of 8 characters with the room ID (often the server name) or names the event type is withheld, leaving the status only |

Why not `GET`, `PATCH` or `DELETE`: nothing needs them, and the Wrapper is a notification dispatch
primitive, not a general HTTP client. The set can grow without a break.

### 4.3 Matrix provider

```go
// Package matrix implements notify.Sender for Matrix (https://matrix.org)
// rooms through the Client-Server API. Messages are not end-to-end
// encrypted, including in encrypted rooms.
package matrix

// Config configures a Matrix Sender.
type Config struct {
	// HomeserverURL is the base URL of the homeserver's Client-Server API,
	// e.g. https://matrix.example.org, optionally with a sub-path. It is not
	// the server name: no .well-known discovery is done. Userinfo, a query
	// and a fragment are rejected. Required.
	HomeserverURL string

	// RoomID is the room to send to, e.g. "!abc123:example.org" or, in newer
	// room versions, "!abc123". Room aliases ("#name:server") are not
	// supported. The token's user must already have joined the room.
	// Required.
	RoomID string

	// AccessToken is the access token of the sending user, sent as
	// "Authorization: Bearer <token>". It is not refreshed. Required.
	// Secret: do not print a Config.
	AccessToken string

	// MsgType is "m.text" (default) or "m.notice". Matrix's default push
	// rules do not notify for "m.notice".
	MsgType string

	// Template selects the payload: "minimal" (default), "detailed", or
	// "custom" (uses CustomTemplate). "detailed" sends the same content as
	// "minimal", so Message.Data is not shown.
	Template string

	// CustomTemplate is a Go text/template string, used when Template is
	// "custom". It must render a JSON object with a string "message" (or
	// "body"). It may set "title" and "formatted_body" (HTML, sent as
	// written). Only a string "title" is used; any other type is ignored.
	// Other keys are dropped.
	//
	// If "body" is present, it is used instead of "message". When
	// "formatted_body" is set, "title" is not sent: include it in both
	// "message" and "formatted_body".
	//
	// The html function escapes for HTML only: inside a JSON string, a
	// backslash or line break in a value breaks or changes the JSON. Build
	// formatted_body from html values and pass the whole string to toJSON:
	//
	//	"formatted_body": {{toJSON (printf "<i>%s</i>" (html .Message))}}
	//
	// Line breaks in a value are not turned into <br>.
	CustomTemplate string
}

// Client dispatches notify.Message values to a Matrix room.
type Client struct { /* cfg, wrapper */ }

var _ notify.Sender = (*Client)(nil)

// New constructs a Matrix Client. w performs the actual dispatch.
func New(cfg Config, w *transport.Wrapper) *Client

// Send renders msg and sends it to the room as one m.room.message event.
// Retries within one call reuse its transaction ID, so the homeserver does
// not post it twice. A second call to Send uses a new one.
func (c *Client) Send(ctx context.Context, msg notify.Message) error
```

That is the whole exported surface of the package.

#### `Send` flow

1. Trim `HomeserverURL`, `RoomID`, `AccessToken`, `MsgType`; validate in the order of the error
   table. Nothing is sent on failure.
2. Render with `render.SelectTemplate(..., render.MinimalTemplate, render.DetailedTemplate)` and
   `render.TemplateData(msg)`; unmarshal into `map[string]any`.
3. Build the content (below).
4. URL: `<base>/_matrix/client/v3/rooms/<url.PathEscape(roomID)>/send/m.room.message/<crand.Text()>`,
   where `<base>` is the homeserver URL with its **escaped** path and no trailing slash.
   `url.PathEscape` sends `!` as `%21` and `/` as `%2F`, and leaves `:`.
5. `wrapper.Send` with `Method: http.MethodPut`, headers `Content-Type: application/json`,
   `User-Agent: render.DefaultUserAgent`, `Authorization: Bearer <token>`.
   Wrap a failure as `failed to send webhook: %w` (as most siblings do).

#### Content rules

`text` is the value of `body` if that key is present, else `message`; the chosen key must hold a
string. `title` is the string value of `title`, else empty. `formatted_body` counts only when it is
a non-empty string; absent, `null` and `""` mean none; any other type is an error. `esc` is
`html.EscapeString` after turning `\r\n` into `\n`, then `\n` into `<br>`.

| Case | `body` | `formatted_body` (with `format: "org.matrix.custom.html"`) |
|---|---|---|
| `formatted_body` given | `text` (empty is the error `matrix message is empty`); `title` ignored | as rendered |
| `title` and `text` | `title` + `"\n"` + `text` | `<strong>` esc(title) `</strong><br>` esc(text) |
| `title` only | `title` | `<strong>` esc(title) `</strong>` |
| `text` only | `text` | omitted, with `format` |
| neither | error | |

Every event also has `msgtype` and `"m.mentions": {}`. With `Message{Title: "t", Body: "a<b"}`:

```json
{"msgtype":"m.text","body":"t\na<b","format":"org.matrix.custom.html","formatted_body":"<strong>t</strong><br>a&lt;b","m.mentions":{}}
```

(`encoding/json` also writes `<`, `>` and `&` as `\u003c` and so on. Tests compare decoded values.)

#### Errors

No message quotes a configured value.

| Condition | Error text |
|---|---|
| Empty `HomeserverURL` | `matrix homeserver URL is not configured` |
| Empty `RoomID` | `matrix room ID is not configured` |
| Empty `AccessToken` | `matrix access token is not configured` |
| No `!` prefix, only `!`, or over 255 bytes | `matrix room ID must start with "!" and be at most 255 bytes; room aliases are not supported` |
| `MsgType` not empty, `m.text` or `m.notice` | `matrix message type must be "m.text" or "m.notice"` |
| URL unparseable or without host | `matrix homeserver URL is invalid` (parse error not wrapped) |
| Userinfo, query or fragment, including a bare `?` or `#` | `matrix homeserver URL must not contain userinfo, a query or a fragment` |
| Template failure | the `render.Render` error, unchanged |
| Output not a JSON object | `invalid JSON payload: %w` |
| No `body`/`message`, or not a string | `matrix payload must include a string "message" or "body"` |
| `formatted_body` of a wrong type | `matrix payload "formatted_body" must be a string` |
| Nothing to show | `matrix message is empty` |
| Wrapper failure | `failed to send webhook: %w` |

The scheme (`https`, or `http` with `WithAllowHTTP`) is left to the `URLValidator`. The token never
appears in a URL or body; the Wrapper's hint filter withholds an error excerpt that echoes it.
Context cancellation still matches `errors.Is` through `%w`.

#### SSRF and self-hosted homeservers

All checks are the Wrapper's. The built-in validator rejects private addresses, so a homeserver on
a LAN needs a host-supplied `transport.WithURLValidator` (and `ClientFactory`). Plain HTTP needs
`transport.WithAllowHTTP(true)` and sends the token in clear. The provider adds no override.

### 4.4 Registry factory

`register.go`, shaped like `providers/gotify/register.go`. A missing, nil or wrong-typed
`"transport"` returns `matrix: config["transport"] must be a non-nil *transport.Wrapper`. Other keys
are read with `regconfig.StringField` and validated by `Send`.

| Key | Field | Required |
|---|---|---|
| `transport` | (`*transport.Wrapper`) | Yes |
| `homeserver_url` | `HomeserverURL` | Yes |
| `room_id` | `RoomID` | Yes |
| `access_token` | `AccessToken` | Yes |
| `msg_type` | `MsgType` | No |
| `template` | `Template` | No |
| `custom_template` | `CustomTemplate` | No |

## 5. Implementation plan

Strict Red/Green applies to the transport (commit 1). **The provider is a temporary, maintainer
requested exception:** its thin and full tests are written after the code, so that CI can be seen
failing. The exception ends with this PR.

No test uses the network beyond `httptest` on loopback. Every fake server answers from a fixed
status list and cannot redirect or retry forever. Run all tests capped (section 8).

### 5.1 Commit 1 tests (`transport`, red first)

| Test | Asserts |
|---|---|
| Accepted methods | `""` and `"POST"` arrive as `POST`, `"PUT"` as `PUT`, body and allowed headers intact |
| Rejected methods | `GET`, `HEAD`, `PATCH`, `DELETE`, `put`, `Post`, `" PUT"`: exact error; validator, client factory and server never called |
| `PUT` retries | `503`, `429`, `200`: three `PUT`s with identical path and body; `Attempts` 3 |
| `PUT` retry after a connection failure | The round tripper returns an error on the first attempt and `200` on the second: two `PUT`s with identical path and body; `Attempts` 2 |
| `PUT` with `RetryOnlyIfUnsent` | `503` sent once; `429` then `200` succeeds |
| `PUT` `307`/`308` | Target receives `PUT` with the body (extend `TestWrapperSendFollowsBodyPreservingRedirect` over both methods) |
| `PUT` `301`/`302`/`303` | Refused with the existing text; target never hit |
| `PUT` cross-origin `307` | Refused; other server never hit |

### 5.2 Commit 3: the thin test

- `main_test.go`: `TestMain` calling `testguard.Run(m)` on its own tab-indented line.
- `matrix_test.go`, package `matrix`: one test. `New(Config{}, nil).Send(...)` returns an error
  containing `homeserver URL is not configured`. It returns before the nil wrapper is used.

Expected coverage: the `init` call, `New` and the first guard, roughly 3 to 15 percent.

### 5.3 Commit 4: complete tests

`matrix_test.go` (keeps the thin test as one case), using a `capturingRoundTripper`, a passthrough
`URLValidator` and millisecond or zero backoff, as `providers/pinglet` does:

| Test | Asserts |
|---|---|
| Config validation | Every row of the error table up to the homeserver URL; zero requests. Aliases, no `!`, lone `!`, 256 bytes rejected; 255 bytes and a domain-less ID accepted; `m.emote`, `M.TEXT` rejected; distinctive bad values not echoed |
| Request shape | `PUT`; exact escaped path up to the transaction ID; sub-path base with and without trailing slash; base path needing escaping; room ID with `/`, `?`, `#`; headers |
| Content | Each row of the content table; default and `m.notice`; escaping of `<`, `>`, `&`, quotes, `<script>`, `\n` and `\r\n`; `m.mentions` is `{}` with `@room` in the body; no `time`, `event`, `data` or `title` keys |
| Templates | `detailed` equals `minimal`; custom `formatted_body` using `html`; `body` wins over `message`; unknown keys dropped; missing and non-string message; wrong-typed `formatted_body`; parse error; non-JSON output; zero requests on each error |
| Transaction ID | `429` then `200` uses one URL; two `Send` calls differ |
| Failures | `401`, `403`, `429` exhausted: wrapped error; a response echoing the token does not put it in the error; cancelled context matches `context.Canceled` |
| End to end | `httptest` fake homeserver on loopback with the real default validator and `WithAllowHTTP(true)`: one `PUT`, decoded path holds the room ID |

`register_test.go`: every key reaches `Config`; missing, nil and wrong-typed transport return an
error and a nil Sender; `"matrix"` is in `RegisteredTypes()`.

`example_test.go`, package `matrix_test`: `Example()` with `https://matrix.example.org`,
`!not-a-real-room:example.org` and `not-a-real-token`; no `// Output:` comment.

`providers/all/error_hint_test.go`: a `matrix` entry; the echoed path is withheld, giving
`failed to send webhook: provider returned status 404`.

## 6. Documentation (commit 5)

| File | Change |
|---|---|
| `docs/providers/matrix.md` | New, shaped like `gotify.md`: config table, typed and registry examples, a custom template with `formatted_body`, caveats below |
| `docs/providers/index.md` | Row between Gotify and Notifiarr |
| `docs-site/zensical.toml` | `"providers/matrix.md",` after Gotify |
| `docs/INTEGRATION.md` | "Redirects": "keep the `POST` and its body" and "processes the `POST`" become method-neutral (`POST` or `PUT`); a short Matrix callout |
| `README.md` | Transport section: `Request.Method` accepts `POST` (default) and `PUT` |
| `ARCHITECTURE.md` | Provider list in section 1 |
| `SECURITY.md` | "Credentials in providers": Matrix sends its token in `Authorization: Bearer` |
| `message.go` | Add Matrix to the package comment |
| `docs/reports/qa_report.md` | From `qa-security` |
| `CLAUDE.md`, `GEMINI.md` | Add Matrix to the provider list in "Big Picture" (one line each; approved by the maintainer) |

Not edited: `docs-site/docs/` (generated), `CHANGELOG.md` (release automation), README "Popular
services" (the maintainer decided not to add Matrix).

Caveats the provider page must state: the provider does not encrypt yet, so text is plaintext even
in encrypted rooms (link [issue #199](https://github.com/StyxWorks/hermes/issues/199)); room ID only,
and where to find it; the bot must have joined; use a dedicated bot account (a user is not notified
of their own messages); tokens are not refreshed and some homeservers issue short-lived ones;
`m.notice` is silent by default; private-network and plain-HTTP setup; `429` handling and short
backoff; a new `Send` can duplicate a message whose first call failed ambiguously; event size limit
(the text is carried twice when there is a title); custom `formatted_body` is not escaped for you;
HTML collapses runs of spaces; many server errors show as a status only, including those that name
the room ID, the server or the event type `m.room.message`; send rate limits come from the
implementation (for example Synapse).

**Issue tracking:** issue #15 stays **open** until encryption (#199) lands, and the Matrix checkbox
in issue #116 stays unchecked. Put `Refs #15` in the body of commit 5's message (and in the squash
commit body if squashing); use no closing keyword.

## 7. Commit slicing strategy

One PR from `feat/matrix-provider` into `development`. After commit 1 passes its local gate and
commit 2 meets its own, push commits 0 to 2 together and open the PR **as a draft**. Then push one
commit at a time, waiting for each CI run to finish before the next push. Mark the PR ready after
commit 4 (marking it ready starts no new run).

| # | Commit | Expected CI |
|---|---|---|
| 0 | `docs: plan the Matrix provider` (this file) | no CI run |
| 1 | `feat: allow PUT requests in transport.Wrapper` | no CI run; local gate only |
| 2 | `feat: add Matrix provider` | **fail at the coverage script only** |
| 3 | `chore: add a thin Matrix test` | **fail at the coverage script only** |
| 4 | `chore: test the Matrix provider` | pass |
| 5 | `docs: document the Matrix provider` | pass |

`supervisor` reviews the implementation and `qa-security` runs after commit 4; fixes they ask for
are further commits, after the CI evidence has been collected.

### Why nothing fails earlier than intended

CI steps in order: checkout, set up Go, build, vet, install staticcheck, staticcheck, test with
coverage, Codecov upload, integration tests. A failed step skips the rest.

**Commit 1** (local gate only). `Method` is additive and defaults to `POST`, so every provider and
integration test behaves as before. All new transport statements are tested; `transport` is at
97.9% today.

**Commit 2** (no `_test.go` in `providers/matrix`):

- Build: the package compiles and `providers/all` imports it.
- Vet and staticcheck: a package without tests is fine, provided no unexported identifier is unused
  (nothing may be added only for later tests), error strings start lower-case and the package has
  its comment.
- `go test ./...` inside the script (`set -e` would stop before the gate on any failure):
  `providers/all` expects 13 names including `matrix`; `error_hint_test.go` builds only Telegram,
  Discord and Slack; `testguard_coverage_test.go` looks only at directories holding `_test.go`
  files; the root examples import `providers/all` but their output does not list providers; the
  registry name is unique, so `init` does not panic; no test requires `example_test.go`.
- Coverage: a test-less package is in the profile with zero hits (confirmed on a scratch copy of
  this repo with a dummy package: go 1.27.5, `0.00%`, total 96.4%, exit 1). Tests in
  `providers/all` do not count for it, because the script does not use `-coverpkg`. Every other
  package is at 87.1% or more.
- Expected line:
  `FAIL: github.com/styxworks/hermes/providers/matrix coverage 0.00% is below the minimum 85%.`
- Codecov upload and integration tests are skipped.

**Commit 3** (thin test): build, vet and staticcheck as before. The root testguard test now sees the
directory and finds `testguard.Run(m)`. The one test passes. The gate fails for `providers/matrix`
with a figure above 0 and far below 85.

CodeQL and the security scan run on the PR in parallel and are not expected to fail. A superseded
run of theirs shows as cancelled, which is not a failure.

After each run, confirm the reason rather than the colour: `gh run view <id> --log-failed` must show
only "Test with coverage" failing, with exactly one `FAIL:` line, naming `providers/matrix`. Run the
capped script locally first and expect the same. Record the run URLs in the PR body.

### Total coverage arithmetic

Measured at `7dcd4c7`: 1655 of 1715 statements covered (96.50%). Commit 1 adds about 6 covered
statements (1661 of 1721). The provider is estimated at 70 statements (range 55 to 100).

| Stage | Matrix statements | Total |
|---|---|---|
| 2 | 70, none covered | 1661 / 1791 = 92.7% |
| 2, high estimate | 100, none covered | 1661 / 1821 = 91.2% |
| 3 | 70, about 5 covered | 1666 / 1791 = 93.0% |

The total stays at 85% or more up to 233 provider statements; if the local run before the first
push shows less, do not pad or trim code to move it, but stop and report to the maintainer.

### Exception to the Definition of Done, and merging

Commits 2 and 3 **intentionally break the per-commit Definition of Done**, at the maintainer's
request: coverage below 85%, no `example_test.go` with the new provider, and so not clean bisect
points. They still build, vet and pass `go test`. Record this in the PR body.

**Recommendation: squash merge**, so `development` stays bisectable. Title
`feat: add Matrix provider and PUT requests in the transport`, with `Refs #15` in the squash
commit body (the repository's default squash body is blank, so it must be typed).

**Squash merging is currently disabled in this repository** (only merge commits are allowed), so the
maintainer must enable it for this merge. If not, use a merge commit and bisect with
`git bisect --first-parent`. Do not rewrite the pushed history without the maintainer's approval.

### Per-commit files, dependencies and gates

| # | Files | Depends on | Local gate before pushing |
|---|---|---|---|
| 1 | `transport/*` | 0 approved | All of section 8 passes |
| 2 | `providers/matrix/matrix.go`, `register.go`, `providers/all/all.go`, `all_test.go` | 1 | Build, vet, staticcheck, `go test` pass; script fails with the line above |
| 3 | `providers/matrix/main_test.go`, `matrix_test.go` | 2 | Same; figure above 0 |
| 4 | `providers/matrix/*_test.go`, `providers/all/error_hint_test.go` | 3 | All of section 8 passes |
| 5 | Section 6 | 4 | Section 8, including the docs build |

## 8. Validation gates and acceptance criteria

```bash
go build ./...
go vet ./...
staticcheck ./...
gofmt -l .
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 120s -tags=integration ./...
git grep -n 'github.com/Wikid82/charon' -- '*.go' go.mod
bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)
```

Run everything in the foreground. Never run tests uncapped; if `systemd-run --user` is unavailable,
stop and report it.

Accepted when:

- [ ] At the branch head: build, vet, staticcheck clean; `gofmt -l` prints nothing; all tests pass;
      every package is at 85% or more.
- [ ] CI runs for commits 2 and 3 failed only at the coverage script, naming `providers/matrix`;
      commits 4 and 5 passed. Run URLs are in the PR.
- [ ] Every new exported identifier has a doc comment.
- [ ] The Charon grep prints nothing; `go.mod` and `go.sum` are unchanged.
- [ ] `notify.New("matrix", ...)` works with `providers/all` imported.
- [ ] Retries of one `Send` reuse the transaction ID; no error contains the access token.
- [ ] The docs build passes and section 6 is done.

## 9. Decisions and open points

### Decided by the maintainer (spec approved)

- Plain (unencrypted) Matrix ships in this PR; encryption is #199. Issue #15 stays open until then.
- The default `msgtype` is `m.text`.
- Matrix is not added to README "Popular services".
- The one-line provider-list edits to `CLAUDE.md` and `GEMINI.md` are approved.

### Still open

- Squash merge is recommended (section 7); the maintainer will decide the repository setting.

### Unverified without a live homeserver

A send to Synapse (and ideally one other server): the composed message renders as expected; a
push notification arrives for `m.text`; a `307` or sub-path proxy setup is not needed; a domain-less
room ID works; what error text a wrong token or unjoined room produces. None blocks implementation;
the PR should say which were checked.

### Possible follow-ups (not in this PR)

- Honour `Retry-After` in the transport. Implementations such as Synapse rate-limit message sends,
  and the default 200 ms to 400 ms backoff will often not outlast a `429`.
- A caller-supplied idempotency key, so that a host's own re-send does not duplicate. It needs a
  public API design (`Message` or per-call).
- Surface `errcode` in errors.
