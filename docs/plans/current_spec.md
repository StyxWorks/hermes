# Spec: DNS lookup in URL validation observes the context (issue #151)

## 1. Introduction

`URLValidator` takes no `context.Context`, so a slow lookup during validation can keep `Send` blocked
after the context has ended. This is a follow-up to the cancellable backoff in #152.

**Recommendation:** fix the built-in validator internally, document the limitation for custom
validators, and add no exported API. The delay is bounded by the validator or the system resolver,
and no consumer has asked for a context-aware validator. That does not justify a second seam.

## 2. Research findings

- `transport/validate_default.go` calls `net.LookupIP`, which is
  `net.DefaultResolver.LookupIPAddr(context.Background(), host)`. `LookupIPAddr` with a real context
  returns as soon as that context ends. The standard library handles the abandoned lookup.
- `validateDestination` is called from `Send` (initial URL) and from the redirect guard's
  `CheckRedirect`, where `req.Context()` is available. `client.Do` calls `CheckRedirect`
  synchronously, so a cancelled context does not interrupt a validator running there.
- DNS at dial time already observes cancellation: `http.Transport` dials under a detached context,
  but `Do` returns when the request context ends. A custom `DialContext` receives a context too.
  Charon's `safeDialer` passes it on.
- Charon (`backend/internal/services/notify_client_adapter.go`) supplies its own validator, so the
  built-in fix does not change it. Its validator uses `context.Background()` with 3s lookup timeouts
  (`security.ValidateExternalURL`, then `requirePrivateHTTPHost` for plain HTTP), so the delay there
  is about 6s at most per validated URL.
- `validateDestination` discards the validator's error text, so nothing from a validator reaches the
  caller.

## 3. Options

| Option | Verdict |
|---|---|
| (a) Built-in validator uses `LookupIPAddr(ctx, ...)` through an unexported path | **Recommended.** Fixes the default, no API change. |
| (b) `ContextURLValidator` type and `WithContextURLValidator` | Deferred. It is permanent API, and helps Charon only if Charon also threads a context through `ValidateExternalURL`. |
| (c) Run any validator in a goroutine and abandon it on `ctx.Done()` | Rejected. The validator could still run after `Send` returns, which breaks hosts that use request-scoped state. A panic in it would crash the process instead of reaching the caller's `recover`. Abandoned calls can pile up without limit when DNS is slow. |
| (d) Documentation only | Acceptable fallback. It leaves a cheap fix to the default undone. |

If (b) is wanted later: `type ContextURLValidator func(ctx context.Context, rawURL string, allowHTTP bool) (string, error)`
plus `WithContextURLValidator`, where the last of the two validator options applied wins and a nil
value leaves the default. It is additive on top of this change.

## 4. Technical specification

No exported signature, type or option changes.

### `transport/validate_default.go`

```go
// lookupIPAddr resolves a host name. It reads net.DefaultResolver at call time, so a host that
// replaces that resolver validates with the one it dials with. It is a variable for tests.
var lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

// validateDefaultURL is DefaultURLValidator with a context that bounds the DNS lookup.
func validateDefaultURL(ctx context.Context, rawURL string, allowHTTP bool) (string, error)
```

- `DefaultURLValidator(rawURL, allowHTTP)` returns `validateDefaultURL(context.Background(), ...)`.
  Its behaviour does not change.
- Do not bind the method value (`net.DefaultResolver.LookupIPAddr`): that captures the resolver at
  package init.
- Only for hostnames (after the IP-literal branch): if `ctx.Err() != nil`, return it without looking
  up, so a fast resolver cannot race an ended context.
- If the lookup fails and `errors.Is(lookupErr, ctx.Err())`, return `ctx.Err()` itself, not the
  `*net.DNSError`, which names the host. Every other lookup error keeps today's message, including
  when the context ends just after a genuine failure.
- Keep the `len(addrs) == 0` rejection, and pass only each `.IP` to `isAllowedIP` (drop `Zone`), as
  `net.LookupIP` does today.

### `transport/wrapper.go`

- Add `useDefaultValidator bool` to `Wrapper`. `NewWrapper` sets it when no non-nil validator was
  supplied, and still sets `urlValidator = DefaultURLValidator` (existing tests read that field).
  A `Wrapper` with a nil validator and the flag unset still reports `no URL validator configured`.
- `validateDestination(ctx context.Context, rawURL string)`: call `validateDefaultURL(ctx, ...)` when
  the flag is set, else `w.urlValidator(...)`. When the flag is set, `ctx.Err() != nil` and the error
  matches it with `errors.Is`, return `cancelledError(ctx.Err())`. Otherwise keep
  `destination URL validation failed`.
- `Send` passes `ctx`. The redirect guard passes `req.Context()`.
- In `Send`'s `resp != nil` branch (refused redirect), before the other cases: if `ctx.Err() != nil`
  and `errors.Is(doErr, ctx.Err())`, return `cancelledError(ctx.Err())`. `doErr` quotes `Location`,
  so it must not be wrapped.

### Behaviour and errors

- Interrupted lookup, initial URL or redirect: `outbound request cancelled: context canceled` (or
  `... context deadline exceeded`), matching with `errors.Is`. No request is retried.
- With an already ended context, only rejections made before the lookup keep their own error:
  scheme, userinfo, missing host name and IP literal (and the `Wrapper`'s query-key check). A
  hostname that would have been rejected as unresolvable or private reports cancellation, because
  it is never looked up. The same applies on redirects: a hop that would have been refused for that
  reason reports cancellation.
- With the context alive, every rejection keeps its current error.
- `req.Context()` in `CheckRedirect` does not carry `Client.Timeout`, so the client timeout does not
  bound the redirect lookup. Only the context passed to `Send` does.
- A caller's `CheckRedirect` that returns the context's error after the context ended now reports
  cancellation. This is consistent with the `Send` contract.
- Custom validators behave exactly as before.
- `WithURLValidator(DefaultURLValidator)`, and a custom validator that wraps it, do not observe the
  context. Function values cannot be compared, so this is documented.
- `LookupIPAddr` fires `httptrace` DNS hooks carried by the context, so a caller's `ClientTrace` now
  also sees the validation lookup.

### Doc comments

- `Send`: the built-in validator's lookup stops when ctx ends. A validator supplied with
  `WithURLValidator` is not interrupted, so `Send` waits for it to return.
- `Send`, replacing "A refused redirect keeps its own error": "A refused redirect keeps its own
  error, except that when ctx has ended before the built-in validator can resolve the target's host
  name, Send reports the cancellation instead."
- `URLValidator`: it receives no context, so implementations should bound their own lookups with a
  timeout.
- `DefaultURLValidator` and `WithURLValidator`: passing `DefaultURLValidator` explicitly loses
  context awareness. Omit the option to keep it.

## 5. Implementation plan

### Phase 1: failing tests

The tests replace `lookupIPAddr` with a fake that signals entry and then blocks until its context
ends (with a safety timeout) and returns `ctx.Err()`, restored through `t.Cleanup`. No real DNS and
no `t.Parallel`.

1. `Send`, default validator, cancel during the lookup: returns promptly,
   `errors.Is(err, context.Canceled)`, exact error text, client never called.
2. The same with a deadline: `context.DeadlineExceeded`.
3. `context.WithCancelCause` with a secret cause: the cause and the host name are not in the text.
4. 307 to a same-origin hostname URL, cancel during the second lookup: cancellation error,
   `Location` query secret absent, one request. Put the secret in `sig=`: `token`, `auth`, `apikey`
   and `api_key` are rejected before the validator runs.
5. Lookup fails with the context alive: `destination URL validation failed`.
6. Context already cancelled and a private IP literal: still `destination URL validation failed`.
   Context already cancelled and a hostname: cancellation error, and the resolver is not called. Also
   on a redirect: a fake transport cancels, then returns a 307 to a same-origin hostname.
7. Custom validator that cancels the context and returns an error: unchanged error.
8. `NewWrapper(WithURLValidator(nil))` uses the context-aware path.
9. Resolver swap: without faking `lookupIPAddr`, set `net.DefaultResolver` to a `PreferGo` resolver
   whose `Dial` records the call and fails (restore in `t.Cleanup`), validate a `.invalid` host name,
   and assert that `Dial` was called.

Test 4 needs a name that stays in origin: use `http://localhost:<port>` with `WithAllowHTTP(true)`
and a fake resolver that answers `127.0.0.1` first and blocks second.

### Phase 2: implementation

As in section 4.

### Phase 3: hardening

Build, vet, staticcheck, coverage script, and `-race` on `transport`, each test run inside
`systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0` with `-timeout`.

### Phase 4: documentation

Doc comments above, plus one sentence in the validator section of `docs/INTEGRATION.md` and
`README.md`. No `SECURITY.md` change: the SSRF checks are the same.

## 6. Commit slicing strategy

PR #153 (open) edits the same refused-redirect branch and the `Send` doc comment in
`transport/wrapper.go`, and appends to `transport/wrapper_test.go`. Conflicts are expected. Land #153
first, then bring `development` into `feat/context-url-validator` before implementing. After #153 the
fallback message in that branch is `outbound request failed: redirect was not followed`; the new
context check goes above it.

| # | Commit | Files | Depends on | Gate |
|---|---|---|---|---|
| 1 | `docs: add spec for context-aware default validation` | `docs/plans/current_spec.md` | none | n/a |
| 2 | `fix(transport): stop the default validator's DNS lookup when the context ends` | `transport/validate_default.go`, `transport/wrapper.go`, their tests, doc comments | 1, #153 | full Definition of Done |
| 3 | `docs: note how URL validators relate to cancellation` | `README.md`, `docs/INTEGRATION.md` | 2 | docs site strict build |

The type is `fix:` (patch release): `Send` fails to honour its context, and no API is added. `feat:`
would bump the minor version and announce a capability that does not exist. The branch name's `feat/`
prefix does not affect release-please; the squash or PR title must be `fix:`.

## 7. Acceptance criteria

- `go build ./...`, `go vet ./...`, `staticcheck ./...` clean.
- `go test ./...` passes with coverage at or above 85% per package.
- No exported API change. No `github.com/Wikid82/charon/*` import.
- A cancelled or expired context interrupts the built-in lookup on the initial URL and on redirects.
- Doc comments state the custom-validator limitation.

## 8. Open decisions

1. Close #151 with this PR (recommended), or keep it open for option (b). Closing it should record
   that custom validators still take no context, so `Send` waits for them.
2. If Charon wants cancellable validation, that is a separate request for option (b) together with a
   change to `ValidateExternalURL`.
3. Option (d) instead, if even the internal change is not wanted.
