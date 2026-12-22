# Technical Spec: Apprise provider hardening (#131, #132, #133)

- **Source**: GitHub issues #131, #132, #133. No new provider, no new dependency, no new DI seam.
- **Branch**: `feat/apprise-hardening`.
- **Status**: draft. Needs supervisor review, then maintainer approval (section 7) before
  implementation.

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
`urls` and attachments cannot be set from a template. `template` stays allowed because the current
doc comment offers it.

Alternative: deny only `urls`, `attach`, `attachment`, `attachments`. It breaks fewer templates but
leaves `tags` (which bypasses the `tag` precedence rule) and every future alias open. Not
recommended.

### 3.3 #133: retry only when unsent

#### Exported API addition (`transport/wrapper.go`)

```go
type Request struct {
	// URL, Headers, Body unchanged.

	// RetryOnlyIfUnsent restricts retries for requests that are not safe to
	// repeat. When true, Send retries only if the request was certainly not
	// sent (the connection could not be dialled) or the response was HTTP
	// 429. Any failure that cannot be classified is not retried. RetryPolicy
	// still sets the attempt count and backoff. The zero value keeps the
	// default behaviour: retry network errors, 429 and 5xx.
	RetryOnlyIfUnsent bool
}
```

Additive: `RetryPolicy`, `Sender` and every other provider are unchanged. Only unkeyed
`transport.Request{...}` literals would stop compiling. `providers/apprise` sets the field to
`true`, unconditionally.

#### Classification (unexported, `transport/retry.go`)

With `RetryOnlyIfUnsent` set:

- **Transport error**: retry only if `errors.As` finds a `*net.OpError` whose `Op == "dial"` (the
  first `*net.OpError` in the chain) **and** no request headers were written during the attempt.
  The second condition is tracked per attempt with `net/http/httptrace`
  (`ClientTrace.WroteHeaders` on the request context).
- **Response**: retry only on 429, and only if `resp.Request` is nil or its method is POST.

`shouldRetry` stays as it is for the default path.

| Situation | Retried with opt-in | Reason |
|---|---|---|
| Connection refused, DNS failure, unreachable | Yes | `OpError` `dial`, nothing sent |
| `net.Dialer` timeout | Yes | `OpError` `dial` |
| `http.Client.Timeout` expiring at any stage, dial included | No | `net/http` flattens the cause to text; unclassifiable |
| Caller context cancelled or expired | No | Raw context error |
| 307/308 followed, then dial to the target fails | No | Headers already written to the first server |
| HTTP(S) proxy, any connect failure | No | `net/http` reports `Op == "proxyconnect"`; retries are lost, safely |
| TLS handshake failure or timeout | No | Not a `dial` error. Nothing was sent, but it is rarely transient |
| Reset, EOF, broken pipe, response timeout | No | May have reached the server |
| 429 | Yes | Treated as rejected before processing (assumption, see R2) |
| 5xx including 502, 503, 504; 424; other 4xx | No | A gateway error does not show that fan-out did not start |
| Custom `RoundTripper`/dialer returning other error types | No | Fail closed. This includes a bare `*net.DNSError` not wrapped in an `OpError` |

A custom `RoundTripper` that does not fire `httptrace` hooks is classified by the `OpError` rule
alone, so it must use `Op == "dial"` only for errors raised before sending.

#### Alternative: predicate on `RetryPolicy` (suggested in #133)

For example `RetryPolicy.ShouldRetry func(*http.Response, error) bool`. More flexible, but
`RetryPolicy` belongs to the `Wrapper`, which is usually shared by all providers. Every host would
have to know about the problem, write the classification and build a second wrapper for Apprise,
so the duplicate-delivery risk stays on by default. The request flag lets the provider, which knows
its endpoint is not safe to repeat, set it. A predicate can be added later if a consumer needs one.

#### Caveats to rewrite (`BaseURL` doc comment, `docs/providers/apprise.md`)

- Apprise sends are no longer retried after a timeout or a 5xx, so duplicates from transport
  retries no longer occur.
- A `ClientFactory` timeout long enough for the whole fan-out is **still required**: otherwise
  `Send` returns an error although delivery may succeed, and a caller that re-sends it will
  duplicate notifications.
- Remove the advice to lower `MaxAttempts`.

## 4. Implementation plan

Each item is Red first, then Green, within its commit (section 6).

**#132** (`providers/apprise/apprise_test.go`):

1. `TestPayloadKeyAllowlist`: table over `urls`, `attach`, `attachment`, `attachments`, `tags`, an
   unknown key and `urls: null`, in both modes. Expect the error and zero requests.
2. `TestPayloadAllowedKeys`: all six allowed keys are sent unchanged.
3. `TestConfigTagOverridesTemplateTag` (both modes) and
   `TestTemplateTagPassesWhenConfigTagEmpty`.
4. Error text contains the key and not the value.

**#133, transport** (`transport/wrapper_test.go`):

5. Opt-in: a real refused connection, and a stub `OpError{Op: "dial"}`, use all attempts.
6. Opt-in: 429 then 200 takes two attempts; 429 from a non-POST redirected request takes one.
7. Opt-in: 500, 502, 503, 504, `OpError{Op: "read"}`, `proxyconnect`, a plain error, a client
   timeout and a TLS failure each take one attempt.
8. Opt-in: 307 to a closed port (`httptest`) takes one attempt.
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
- [ ] Apprise makes one request on timeout or 5xx, and still retries dial failures and 429.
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
| 3 | `feat(transport): add Request.RetryOnlyIfUnsent` | `transport/wrapper.go`, `retry.go`, `wrapper_test.go`, `README.md` (retry section) | none | full DoD |
| 4 | `fix(apprise): do not retry requests that may have been delivered (#133)` | `providers/apprise/apprise.go`, `apprise_test.go`, `docs/providers/apprise.md`, `docs/INTEGRATION.md` (Apprise note) | 3 | full DoD |

`fix:` and `feat:` trigger a release; `docs:` does not, so commit 1 ships with the release cut by
commits 2 to 4.

## 7. Open decisions for the maintainer

All but the last change behaviour and need explicit approval.

- **D1**: Allowlist payload keys, erroring on others (recommended), or denylist only `urls` and the
  attach aliases. Either breaks custom templates that render the rejected keys, including stateless
  templates that override `urls`.
- **D2**: `Config.Tag` wins over a template `tag` (recommended), or keep template-wins.
- **D3**: Apprise stops retrying 5xx, timeouts and other ambiguous failures, with no switch to
  restore the old behaviour (recommended).
- **D4**: Approve the exported field `transport.Request.RetryOnlyIfUnsent`.
- **D5**: Release marking: plain `fix:`/`feat:` (recommended, as these are hardening fixes), or
  flag D1 to D3 as breaking.

## 8. Risks

- **R1**: Fewer retries mean some transient failures (proxy connect, 502 before the server was
  reached) now surface to the caller. Accepted in favour of no duplicates.
- **R2**: The claim that a 429 means nothing was delivered is not verified against upstream. A
  proxy or rate limiter normally rejects before processing.
- **R3**: An allowed `template` object substitutes `${NAME}` placeholders in a saved configuration.
  If a configuration puts placeholders in destination URLs, a template author can influence them.
  Not covered here.
- **R4**: The upstream findings reflect master on 2026-12-21. Older or newer servers may differ;
  the allowlist is what protects against new fields.
