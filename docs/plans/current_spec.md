# Technical Spec: Apprise provider hardening (#131, #132, #133)

- **Source**: GitHub issues #131, #132, #133. No new provider, no new dependency, no new DI seam.
- **Branch**: `feat/apprise-hardening`.
- **Status**: approved by the maintainer on 2026-12-21, with every recommendation in section 7 and no
  `BREAKING CHANGE` footer. The work is treated as a fix (Apprise is new in v0.6.0), so every
  releasing commit uses `fix:`.

## 1. Introduction

Three gaps in `providers/apprise`:

| Issue | Gap | Fix |
|---|---|---|
| #131 | Tag example `"devops and not urgent"` is not Apprise syntax | Correct docs and doc comment |
| #132 | A custom template can render `urls`, `attach` and other keys straight into the request | Allowlist payload keys |
| #133 | Default retries can repeat a server-side fan-out that already ran | Opt-in "retry only if unsent" |

## 2. Research findings

### 2.1 Upstream (`caronc/apprise-api` master, `apprise_api/api/views.py`, `forms.py`, read 2026-12-21)

- Tags: space, `+`, `&` mean AND; comma, `|` mean OR. No NOT, no `and`/`or` keywords. `all` is a
  special tag.
- The JSON notify path reads `body`, `title`, `type`, `format`, `tag`/`tags`, `template`, `urls`
  (stateless only) and the attachment aliases.
- `StatefulNotifyView` never reads `urls`, so the `urls` half of #132 is not exploitable on current
  upstream. Rejecting it is still useful as defence in depth.
- `attach`, `attachment` and `attachments` in a JSON body are accepted on both `/notify` and
  `/notify/{key}` (`_notify_attachments`). URL strings and `{"url": ...}` objects are fetched by
  the server. The previous spec's statement that the JSON path has no attach field was **wrong**.
- Partial or total delivery failure returns 424 (not retried today). 500 comes from asset or config
  errors. The server responds only after delivery finishes.

### 2.2 Existing code

- `providers/apprise/apprise.go` `Client.Send` unmarshals the rendered template into
  `map[string]any`, checks `body`/`type`/`format`, then adds `type`, `format`, `tag` and `urls`
  **only when absent**. Therefore a template-rendered value wins:
  - stateless mode: a rendered `urls` **replaces** `Config.URLs` (not mentioned in #132);
  - both modes: a rendered `tag` overrides `Config.Tag` and can widen the audience (e.g. `"all"`).
- `providers/apprise/register.go` only maps config keys to `Config`. It depends on neither
  behaviour. `register_test.go` uses `{"body": "x"}`.
- Existing apprise tests render no key outside `body`/`title`/`type` in a successful send
  (`{"foo": "bar"}` in `TestCustomTemplateEnumRejections` expects the "missing body" error, so the
  body check must stay ahead of the key check).
- `TestStatusBehaviorRetries` asserts that apprise retries a persistent 500 three times. #133
  changes that assertion.
- `transport/retry.go` `shouldRetry` retries any `net.Error`, any error whose text contains
  "timeout" or "connection", 429 and all 5xx.

## 3. Technical specification

### 3.1 #131: tag syntax

Replace the example in the `Config.Tag` doc comment (`providers/apprise/apprise.go`) and in the
config table of `docs/providers/apprise.md`. Proposed wording:

> Tag is an Apprise tag expression. A space (or `+`, `&`) means AND and a comma (or `|`) means OR:
> `"devops urgent"` matches destinations with both tags, `"devops, qa"` matches either. There is no
> NOT operator and no `and`/`or` keyword. `all` is a special tag.

A search outside `docs/plans/` found no other copy of the bad example. `docs-site/docs/` is
generated and is not hand-edited.

### 3.2 #132: payload key allowlist

In `Client.Send`, after the existing `body`, `type` and `format` checks and **before** any default
is injected, in **both** modes:

- Allowed top-level keys: `body`, `title`, `type`, `format`, `tag`, `template`.
- Any other key is an error. Nothing is stripped and no request is made.
- The check is on key presence, so `"urls": null` is rejected. Matching is exact and
  case-sensitive.
- The error names the first offending key in sorted order, never its value:
  `apprise payload key "attach" is not allowed (allowed: body, title, type, format, tag, template)`.

This covers `urls`, all three attach aliases, `tags` and any field upstream adds later. The
provider still injects `urls` itself from `Config.URLs` in stateless mode, after the check.

**`tag` precedence** (decision D2): a non-empty `Config.Tag` is always set, overwriting a rendered
`tag`. With `Config.Tag` empty, a rendered `tag` passes through, including `"all"`.

`CustomTemplate` doc comment must state the allowlist, the `Config.Tag` precedence, and that
`urls` and attachments cannot be set from a template. It must also say that when `Config.Tag` is
empty, the template author chooses the audience.

`template` stays allowed because the `CustomTemplate` doc comment offers it (maintainer decision,
D1). Two existing statements say the feature is "not exposed" and are stale next to the allowlist:
the `Config.Template` doc comment (`apprise.go`, about lines 135-139) and the caveat bullet in
`docs/providers/apprise.md`. Commit 2 corrects both: the package never sets `template` itself, but
a custom template may render it.

Commit 2 also updates the `tag` precedence wording everywhere it appears: the `Config.Tag` doc
comment, the `Tag` table row, the "`Tag` is sent in both modes" bullet and the `CustomTemplate`
table row, each saying that with `Config.Tag` empty the template author chooses the audience.

Alternative: deny only `urls`, `attach`, `attachment`, `attachments`. It breaks fewer templates but
leaves `tags` (which bypasses the `tag` precedence rule) and every future alias open. Not
recommended.

### 3.3 #133: retry only when unsent

#### Exported API addition (`transport/wrapper.go`)

```go
type Request struct {
	// URL, Headers, Body unchanged.

	// RetryOnlyIfUnsent restricts retries for requests that are not safe to
	// repeat. When true, the Wrapper does not re-send after an ambiguous
	// failure: it retries only if the connection could not be dialled or the
	// response was HTTP 429, and never once a redirect has been followed.
	// Any failure that cannot be classified is not retried. RetryPolicy
	// still sets the attempt count and backoff. The zero value keeps the
	// default behaviour: retry network errors, 429 and 5xx.
	//
	// Classification assumes that the ClientFactory's transport does not
	// retry requests or follow redirects itself, and that it reports a *net.OpError with Op
	// "dial" only before any byte of the request is sent.
	RetryOnlyIfUnsent bool
}
```

Additive: `RetryPolicy`, `Sender` and every other provider are unchanged. Only unkeyed
`transport.Request{...}` literals would stop compiling. `providers/apprise` sets the field to
`true`, unconditionally.

The guarantee is limited to the Wrapper: it no longer re-sends after an ambiguous failure. It is
not a promise of single delivery (the transport, a proxy or the caller may still repeat a
request).

#### Classification (unexported, `transport/retry.go`)

With `RetryOnlyIfUnsent` set, nothing is retried if `ctx.Err() != nil` or if a redirect was
followed during the attempt. Otherwise:

- **Transport error**: retry only if `errors.As` finds a `*net.OpError` whose `Op == "dial"` (the
  first `*net.OpError` in the chain) **and** no request headers were written during the attempt
  (`net/http/httptrace`, `ClientTrace.WroteHeaders`).
- **Response**: retry only on 429.

Both facts are per-attempt `atomic.Bool` flags carried in the request context, never stored on the
`Client` or the `Wrapper` (both may be shared between concurrent sends):

- **wrote**: set by the `WroteHeaders` hook.
- **redirected**: set by the `CheckRedirect` that `applyRedirectGuard` installs, on entry, before
  any other check. It reads the flag from `req.Context()`, which `net/http` carries over to
  redirect requests. This does not depend on the transport firing `httptrace` hooks, so a custom
  `RoundTripper` stays fail-closed across POST-307 and POST-302-GET chains.

`shouldRetry` stays as it is for the default path.

| Situation | Retried with opt-in | Reason |
|---|---|---|
| Connection refused, DNS failure, unreachable | Yes | `OpError` `dial`, nothing sent |
| `net.Dialer` timeout | Yes | `OpError` `dial` |
| `http.Client.Timeout` expiring at any stage, dial included | No | `net/http` flattens the cause to text; unclassifiable |
| Caller context cancelled or expired | No | `ctx.Err() != nil` check |
| Any followed redirect (301, 302, 303, 307, 308), whatever fails next, including 429 | No | The first server received the request |
| HTTP(S) proxy, any connect failure | No | `net/http` reports `Op == "proxyconnect"`; retries are lost, safely |
| SOCKS proxy, any connect failure | No | `net/http` reports `Op` `"proxyconnect"` (unreachable proxy) or `"socks connect"` (handshake); same trade-off |
| TLS handshake failure or timeout | No | Not a `dial` error. Nothing was sent, but it is rarely transient |
| Reset, EOF, broken pipe, response timeout | No | May have reached the server |
| 429 without a redirect | Yes | Comes from a proxy or rate limiter in front of the server (see R2) |
| 5xx including 502, 503, 504; 424; other 4xx | No | A gateway error does not show that fan-out did not start |
| Custom `RoundTripper`/dialer returning other error types | No | Fail closed. This includes a bare `*net.DNSError` not wrapped in an `OpError` |

A custom `RoundTripper` that does not fire `httptrace` hooks is classified by the `OpError` and
redirect rules, hence the assumption documented on the field.

#### Alternative: predicate on `RetryPolicy` (suggested in #133)

For example `RetryPolicy.ShouldRetry func(*http.Response, error) bool`. More flexible, but
`RetryPolicy` belongs to the `Wrapper`, which is usually shared by all providers. Every host would
have to know about the problem, write the classification and build a second wrapper for Apprise,
so the duplicate-delivery risk stays on by default. The request flag lets the provider, which knows
its endpoint is not safe to repeat, set it. A predicate can be added later if a consumer needs one.

#### Caveats to rewrite (`BaseURL` doc comment, `docs/providers/apprise.md`)

- The Wrapper no longer re-sends an Apprise request after an ambiguous failure (timeout, 5xx and
  so on).
- A `ClientFactory` timeout long enough for the whole fan-out is **still required**: otherwise
  `Send` returns an error although delivery may succeed, and a caller that re-sends it will
  duplicate notifications.
- Remove the advice to lower `MaxAttempts`.

## 4. Implementation plan

Each item is Red first, then Green, within its commit (section 6).

**#132** (`providers/apprise/apprise_test.go`):

1. `TestPayloadKeyAllowlist`: table over `urls`, `attach`, `attachment`, `attachments`, `tags`, an
   unknown key, `URLS`, `Body` (alongside a valid `body`) and `urls: null`, in both modes. Expect the error and zero requests.
2. `TestPayloadAllowedKeys`: all six allowed keys are sent unchanged.
3. `TestConfigTagOverridesTemplateTag` (both modes) and
   `TestTemplateTagPassesWhenConfigTagEmpty`.
4. Error text contains the key and not the value.

**#133, transport** (`transport/wrapper_test.go`):

5. Opt-in: a real refused connection, and a stub `OpError{Op: "dial"}`, use all attempts.
6. Opt-in: 429 then 200 takes two attempts. Two tests with a `RoundTripper` stub that fires no
   `httptrace` hooks: 307 then a dial `OpError` takes one attempt; 302 then 429 takes one
   attempt.
7. Opt-in: 500, 502, 503, 504, `OpError{Op: "read"}`, `proxyconnect`, a plain error, a client
   timeout and a TLS failure each take one attempt.
8. Opt-in: 307 to a closed port (`httptest`) takes one attempt. A dial error with a cancelled
   context takes one attempt. Concurrent sends on one `Wrapper` are clean under `-race` (the
   factory returns a new client per call, because `applyRedirectGuard` already mutates the client
   it is given; that existing behaviour is out of scope).
9. Zero value: existing tests pass unchanged (500 and timeouts still retry).

**#133, apprise**:

10. Change `TestStatusBehaviorRetries`: persistent 500 takes one call; 429 then 200 still takes
    two.
11. Add: a dial error is retried through `Client.Send`; a response timeout is not.

**Hardening**: `go build ./...`, `go vet ./...`, `staticcheck ./...`,
`scripts/test-coverage.sh`, and
`bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)`.

## 5. Acceptance criteria

- [ ] No `"and not"` tag example remains outside `docs/plans/`.
- [ ] In both modes, a rendered key outside the allowlist fails `Send` with no request made.
- [ ] A non-empty `Config.Tag` cannot be overridden by a template.
- [ ] Apprise makes one request on timeout or 5xx, and still retries dial failures and 429,
      but nothing after a followed redirect.
- [ ] Other providers' retry behaviour is unchanged.
- [ ] Build, vet, staticcheck and tests pass; coverage is at least 85% in `transport` and
      `providers/apprise`; new exported identifiers have doc comments; no Charon import
      (`github.com/Wikid82/charon` or `github.com/StyxWorks/charon`).

## 6. Commit slicing strategy

One PR, each commit building and passing on its own.

| # | Commit | Files | Depends on | Gate |
|---|---|---|---|---|
| 1 | `docs: correct Apprise tag expression syntax (#131)` | `providers/apprise/apprise.go` (comment), `docs/providers/apprise.md` | none | build, vet, docs-site build |
| 2 | `fix(apprise): reject unexpected payload keys (#132)` | `providers/apprise/apprise.go`, `apprise_test.go`, `docs/providers/apprise.md` | none | full DoD |
| 3 | `fix(transport): add Request.RetryOnlyIfUnsent` | `transport/wrapper.go`, `retry.go`, `wrapper_test.go`, `README.md` (retry section) | none | full DoD, `go test -race ./transport/...` |
| 4 | `fix(apprise): do not retry requests that may have been delivered (#133)` | `providers/apprise/apprise.go`, `apprise_test.go`, `docs/providers/apprise.md`, `docs/INTEGRATION.md` (Apprise note) | 3 | full DoD |

`fix:` triggers a release (expected: 0.6.1); `docs:` does not, so commit 1 ships with the release cut by
commits 2 to 4.

The messages of commits 2 and 4, and the PR body, must state each behaviour change:

- Commit 2: rendered keys outside the allowlist (including a stateless `urls` override) now fail
  `Send`; a non-empty `Config.Tag` now overrides a template `tag`.
- Commit 4: Apprise no longer retries timeouts, 5xx, other ambiguous transport errors, or anything
  after a redirect.

## 7. Maintainer decisions (all recommendations approved)

All but the last change behaviour and need explicit approval.

- **D1**: Allowlist payload keys, erroring on others (recommended), or denylist only `urls` and the
  attach aliases. Either breaks custom templates that render the rejected keys, including stateless
  templates that override `urls`. Also: keep `template` allowed? Recommended yes, as the doc
  comment already offers it (see R3); removing it breaks templates that use it.
- **D2**: `Config.Tag` wins over a template `tag` (recommended), or keep template-wins.
- **D3**: Apprise stops retrying 5xx, timeouts and other ambiguous failures, with no switch to
  restore the old behaviour (recommended).
- **D4**: Approve the exported field `transport.Request.RetryOnlyIfUnsent`.
- **D5**: Add a `BREAKING CHANGE:` footer for D1 to D3? `release-please-config.json` sets neither
  `bump-minor-pre-major` nor `bump-patch-for-minor-pre-major`, and the manifest is at `0.6.0`. Under
  release-please's default, `fix:`/`feat:` without the footer release `0.7.0`, while the footer
  releases **`1.0.0`**. Recommended: no footer, with the behaviour changes spelled out in the commit
  messages. To mark them breaking without declaring 1.0, first set `bump-minor-pre-major: true`
  (a separate `chore:` change).

## 8. Risks

- **R1**: Fewer retries mean some transient failures (proxy connect, 502 before the server was
  reached) now surface to the caller. Accepted in favour of no duplicates.
- **R2**: Upstream apprise-api defines a 429 status but never uses it, so a 429 comes from a proxy
  or limiter in front of the server, which rejects before forwarding. Retrying is justified. A
  component that returned 429 after forwarding would cause a duplicate.
- **R3**: An allowed `template` object substitutes `${NAME}` placeholders in a saved configuration.
  If a configuration puts placeholders in destination URLs, a template author can influence them.
  Not covered here.
- **R4**: The upstream findings reflect master on 2026-12-21. Older or newer servers may differ;
  the allowlist is what protects against new fields.
