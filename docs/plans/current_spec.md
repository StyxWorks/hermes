# Technical Spec: redirect safety and cancellable backoff (#137, #138)

- **Source**: GitHub issues #137 and #138. No new provider, dependency, DI seam or exported identifier.
- **Status**: approved by the maintainer on 2026-12-21 with every recommendation in section 7.
- **Base**: #136 is merged into `development` (merge commit `a5bb960`, all checks passed).
- **Commits**: `fix:`, no `BREAKING CHANGE` footer (maintainer's choice); behaviour changes are
  disclosed in commit messages and PR bodies.
- **Previous spec**: Apprise hardening, preserved in git history and PR #136.

## 1. Introduction

| PR | Issue | Gap | Fix |
|---|---|---|---|
| 1 | #137 | `Send` can report success for an undelivered notification | Refuse 301/302/303; treat any final status of 300 or above as failure; never retry a failed redirect |
| 2 | #138 | Backoff ignores `ctx` | Wait on a timer or `ctx.Done()`; return a matchable context error |

## 2. Research findings

Verified against Go 1.27.5 `net/http/client.go`.

### 2.1 Redirects

- `redirectBehavior`: 301, 302 and 303 turn a POST into a GET and drop the body. 307 and 308 keep
  both.
- `Send` fails only on `StatusCode >= 400`, so every 3xx that reaches it is a success. This happens
  when:
  - the caller's `CheckRedirect` returns `http.ErrUseLastResponse`;
  - a 3xx has no `Location` header;
  - the status is one `net/http` never follows (300, 304, 305, 306).
- A 307/308 whose body cannot be replayed is also returned as-is by `net/http`, but **`Send` cannot
  reach that case**: it builds requests from a `bytes.Reader`, so `GetBody` is always set.
- **This is Charon's default path.** `network.NewSafeHTTPClient` returns `ErrUseLastResponse` when
  `MaxRedirects` is 0, and `CHARON_NOTIFY_MAX_REDIRECTS` defaults to 0. So in a default Charon
  install, any 3xx (307/308 included) is reported as delivered today. The method check alone would
  not fix that; the status rule does.
- `CheckRedirect` receives `req.Method` already rewritten to `GET`, and `req.Response` is the 3xx
  that caused the hop.
- A `CheckRedirect` error comes back from `Do` as a `*url.Error` with a non-nil response.
  `*url.Error` satisfies `net.Error`, so `shouldRetry` **retries it**: a rejected redirect would
  re-POST `MaxAttempts` times.
- This affects every `CheckRedirect` failure, not only the method change: a 302 to a target that
  fails validation (`/x?token=a`) was probed at 3 POSTs under the default policy.
- `Client.Do` documents that a non-nil response with a non-nil error occurs only when
  `CheckRedirect` fails, so `resp != nil` identifies exactly these cases. `ErrUseLastResponse`
  returns a nil error and is unaffected.
- An unparseable `Location` returns a **nil** response and is still retried by the default policy
  (not under `RetryOnlyIfUnsent`).
- The guard replaces a nil `CheckRedirect`, which also removes `net/http`'s 10-redirect limit.
  Probed: 3704 POSTs in 300ms on a 307 loop.
- Redirects are followed by `http.Client`, not the `RoundTripper`, so the guard also covers custom
  round trippers. A round tripper that follows redirects itself cannot be detected.
- No provider here needs 301/302 following. Two existing tests (apprise and pinglet
  `TestCrossHostRedirectDoesNotForwardAuthorization`) follow a 302 and must change. Charon's
  pinglet redirect test uses 307.

### 2.2 Backoff

- `waitBeforeRetry` calls `w.sleep`, which `NewWrapper` sets to `time.Sleep`. Tests replace `sleep`
  and `jitterNanos`.
- All providers that use the `Wrapper` wrap its error with `%w`, so `errors.Is` propagates.
- Today a cancelled context yields a sanitised string that matches nothing.

## 3. Technical specification

No exported signature changes. Both changes are behavioural.

### 3.1 PR 1 (#137), `transport/wrapper.go` and `transport/retry.go`

**Guard.** Add an unexported sentinel `errMethodChangingRedirect`. Order inside the closure
installed by `applyRedirectGuard`:

1. `markRedirected(req)` (unchanged).
2. Caller's `CheckRedirect`; its error is returned **unwrapped** (`net/http` compares
   `ErrUseLastResponse` with `==`).
3. Nil checks and `validateDestination` (unchanged).
4. If `req.Response != nil` and its status is 301, 302 or 303, return the sentinel.

Test the status, not `req.Method`: a caller hook can rewrite the method after `net/http` has already
dropped the body. A nil `req.Response` (the direct unit tests) passes. Every hop is checked, so
307 followed by 302 is rejected.

**Send, error branch.** Before `retryAllowed`: **every `CheckRedirect` failure is final.** If
`doErr != nil && resp != nil`, return at once with no retry under either policy. This covers the
sentinel, URL validation, the caller's hook and the redirect limit. Do not read the body (already
closed).

- Sentinel (`errors.Is(doErr, errMethodChangingRedirect)`):
  `provider returned status 302: redirect would change the request method and was not followed`.
- Any other: the existing `outbound request failed: <sanitised reason>` text, unchanged.

Never include the `Location` value, which may carry secrets.

**Known exception.** An unparseable `Location` has a nil `resp` and keeps today's retries. Matching
it would mean parsing `net/http` error text; not worth it.

**Send, status check.** `resp.StatusCode >= http.StatusBadRequest` becomes
`>= http.StatusMultipleChoices`, keeping the existing message and provider hint. 3xx is already not
retried by `shouldRetry` or the `RetryOnlyIfUnsent` rule.

**Contract to document** (on `Send`): redirects are followed only for 307 and 308; a nil error means
the final response status was below 300.

**`WithMaxRedirects` doc comment**: 301, 302 and 303 are never followed, whatever the limit.

**Edge cases**

| Case | Result |
|---|---|
| 301/302/303, default client | Error, one attempt, target never contacted |
| 301/302/303, caller hook returns `ErrUseLastResponse` | `provider returned status 30x`, one attempt |
| 307/308, hook returns `ErrUseLastResponse` | Same (today: success) |
| 307/308, followed to 2xx | Success (unchanged) |
| 3xx without `Location`, or 300/304/305/306 | Error, one attempt |
| Hop fails URL validation or caller policy (any 3xx status) | Error, one attempt |
| Unparseable `Location` | Error; still retried by default (known exception) |

**Behaviour changes to disclose**

- 301/302/303 are no longer followed. An endpoint that processes the POST and then answers 302 or
  303 (post/redirect/get; Google Apps Script web apps are, to my knowledge, one example, not
  verified) now reports failure although it delivered. It is not retried, so no duplicate results
  from this.
- Any 3xx is now an error, including under a client that disables redirects. `http` to `https`
  redirects from a mistyped base URL will start surfacing as errors.
- `Result.StatusCode` is now always below 300.
- A redirect rejected by URL validation or by the caller's `CheckRedirect` is no longer retried,
  including when the validation failure was transient (for example a DNS lookup).

### 3.2 PR 1, separately droppable commits

**Redirect limit** (decision 4, recommended yes). In the guard, when `originalCheckRedirect == nil`,
return an error once `len(via) >= 10`, as `net/http`'s default does. Being a `CheckRedirect`
failure, it is not retried. A caller-supplied hook keeps full control of its own limit.

**Behaviour changes to disclose** (if these commits stay): a client with a nil `CheckRedirect` stops
after 10 redirects; the factory's client is no longer modified.

**#135** (decision 5, recommended bundle). Shallow-copy the factory's client (`c := *client`),
install the guard on the copy and use the copy for the send, so the factory's value is never
written. This also keeps the nil check above reliable for shared clients. `applyRedirectGuard`
keeps its current form; the copy is made in `Send`, after a nil check.

**Added to PR 1 at the maintainer's request** (`88aec2d`): redirects are followed only within the
original origin (same host name, with the same scheme and port, or `http` to `https` on the default
ports). Others are refused and not retried.

### 3.3 PR 2 (#138), `transport/wrapper.go`

```go
// waitBeforeRetry blocks for the backoff delay that follows attempt, or until
// ctx ends. It returns ctx.Err() if the context has ended.
func (w *Wrapper) waitBeforeRetry(ctx context.Context, attempt int) error
```

- Return `ctx.Err()` immediately if already done.
- Delay and jitter computation unchanged.
- **Seam**: keep `sleep func(time.Duration)`, but `NewWrapper` leaves it nil. If set (tests), call it,
  then return `ctx.Err()`. If nil (production), `time.NewTimer` with `defer timer.Stop()` and a
  `select` on `ctx.Done()` and `timer.C`; return `ctx.Err()` after either case, since both can be
  ready together. Existing `sleep` assignments keep working.
- **Error**: `fmt.Errorf("outbound request cancelled: %w", ctx.Err())`. `errors.Is` then matches
  `context.Canceled` or `context.DeadlineExceeded`. Wrapping these standard sentinels leaks nothing;
  do not wrap `context.Cause`, which is caller-controlled text, or the transport error.
- **Where it is returned**: when a wait is interrupted, and in the `doErr` branch whenever
  `ctx.Err() != nil` (after PR 1's `resp != nil` check, before the retry decision), so cancellation
  during the last attempt, or under `RetryOnlyIfUnsent`, matches the same way.
- A response already received keeps its own result: 2xx stays success once the body has been read,
  and a non-retried failure status stays `provider returned status N`.
- `http.Client.Timeout` does not set `ctx.Err()` and behaves as before. A timeout while reading the
  body already matches `context.DeadlineExceeded`, so do **not** document a match as meaning the
  caller's context ended.
- **Documentation requirement**: the `Send` doc comment and `docs/INTEGRATION.md` must say that a
  context error does not mean the notification was not delivered.

**Behaviour changes to disclose**

- Errors caused by the context ending read `outbound request cancelled: ...`.
- `errors.Is` now matches `context.Canceled` and `context.DeadlineExceeded` for them.
- When a backoff is interrupted, the retryable status (429, 5xx) or transport reason is replaced by
  the context error.
- `Send` returns as soon as the context ends, without the remaining attempts.

## 4. PR slicing

| | PR 1 | PR 2 |
|---|---|---|
| Title | `fix(transport): stop reporting redirected sends as delivered` | `fix(transport): stop retry backoff when the context ends` |
| Branch | `feat/redirect-method-guard` (exists) | `feat/backoff-context` (create later) |
| Branched from | `feat/apprise-hardening` (now merged) | tip of PR 1's branch |
| PR base | `development` | `development` |
| Closes | #137 (and #135 if commit 5 stays) | #138 |

- **Order**: PR 1, then PR 2, each merged without squashing.
- **#136** is merged, so PR 1's dependency is met and its branch needs no rebase. Run `git fetch`
  before creating `feat/backoff-context` or opening a PR.
- **Dependency of PR 2 on PR 1**: not logical, only textual. Both edit the `doErr` branch in
  `transport/wrapper.go`; stacking removes the conflict. If #138 is wanted first, it can be branched
  from `origin/development`, with a small conflict left for PR 1.
- **Open PR 1 against `development` now; open PR 2 after PR 1 merges.** `ci.yml`, `codeql.yml` and
  `security-scan.yml` run `pull_request` only for bases `main`/`development` (CodeQL also
  `nightly`), so a PR based on a feature branch gets no checks. Opening early against `development`
  also works for PR 2 but shows PR 1's commits until it merges.
- If a predecessor is squashed or rebased after all, run
  `git rebase --onto origin/development <old-predecessor-tip> <branch>` before opening.
- `docs/reports/qa_report.md` is rewritten by each PR; sequential merging avoids a conflict.
- **Closing issues**: a PR merged into `development` does not auto-close (the default branch is
  `main`). Put `Fixes #137` / `Fixes #138` in the commit message and rely on it reaching `main`, or
  close by hand, as was done for #131 to #133.
- **This spec** covers both issues. It travels in PR 1 (`dc20a02` plus a follow-up commit for this
  revision) and reaches PR 2 through the stack. PR 2 does not rewrite it unless its design changes.

## 5. Implementation plan and commit slicing

Each commit builds and passes tests. Red tests are written and seen failing first, then committed
with their fix so history stays bisectable.

### PR 1

| # | Commit | Files | Gate |
|---|---|---|---|
| 1 | `docs: plan redirect and backoff cancellation fixes (#137, #138)` (`dc20a02`) and its revision | this file | none |
| 2 | `fix(transport): treat 3xx responses as delivery failures` | `transport/wrapper.go`, `wrapper_test.go` | DoD |
| 3 | `fix(transport): refuse redirects that drop the request body` (`Fixes #137`) | `transport/wrapper.go`, `retry.go`, tests, apprise and pinglet tests | DoD |
| 4 | `fix(transport): restore the default redirect limit` (droppable) | `transport/wrapper.go`, `wrapper_test.go` | DoD |
| 5 | `fix(transport): do not modify the ClientFactory's client` (`Fixes #135`, droppable) | `transport/wrapper.go`, `wrapper_test.go` | DoD, `go test -race` |
| 6 | `docs: document redirect handling` | `README.md`, `SECURITY.md`, `docs/INTEGRATION.md` | docs-site strict build, run locally |
| 7 | `docs: add QA report for redirect handling` | `docs/reports/qa_report.md` | QA |

`docs.yml` runs only on pushes to `main`, so no PR check builds the docs site; run
`bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` locally (both PRs).
Dropping commit 4 or 5 also drops its mention in the docs and PR body.

Red tests (`transport/wrapper_test.go`):

1. Hook returning `ErrUseLastResponse` with 302 and with 307: error containing the status, one attempt.
2. 3xx without `Location`, and 304: error.
3. Real server, 301/302/303 to a 200 handler, three attempts allowed: error naming the method change,
   first handler hit once, target never hit, `Location` absent from the message. Under both policies.
4. 307 then 302: rejected, one attempt.
5. Caller hook that sets `req.Method = POST` on a 302: still rejected.
6. `MaxAttempts: 3`, 302 and 307 to a target the validator rejects (`/x?token=a`): one request,
   under both policies.
7. `MaxAttempts: 3`, 302 and 307 with a caller hook that returns an error: one request, under both
   policies.
8. Controls (green already): 307 and 308 deliver method and body to the target;
   `ErrUseLastResponse` is covered by test 1.

In 6 and 7 the default-policy cases are Red; `RetryOnlyIfUnsent` already makes one attempt.

Droppable commits: (4) a 307 loop with a nil `CheckRedirect` and `MaxAttempts: 3` makes exactly 10
requests (the handler stops redirecting after, say, 50 so a Red run terminates); (5) a factory
returning one shared client, concurrent sends under `-race`, `CheckRedirect` still nil afterwards.

Existing tests:

- apprise and pinglet cross-host tests: loop over 307 (and 308); add a 302 case asserting an error
  and zero hits on the second host; fix the comments.
- `TestRetryOnlyIfUnsentNeverRetriesAfterRedirect` "302 then 429": use 308, or the 429 stub is never
  reached and the case stops testing anything.
- The two `TestWrapperSendRejectsRedirectTarget...` tests still pass (validation runs first).

### PR 2

| # | Commit | Files | Gate |
|---|---|---|---|
| 1 | `fix(transport): stop retry backoff when the context ends (#138)` (`Fixes #138`) | `transport/wrapper.go`, `wrapper_test.go` | DoD, `go test -race` |
| 2 | `docs: document cancellation behaviour` | `README.md`, `docs/INTEGRATION.md` | docs-site strict build |
| 3 | `docs: add QA report for cancellable backoff` | `docs/reports/qa_report.md` | QA |

Red tests use hour-long delays, set `w.sleep = nil` explicitly (the real timer path; except test 4)
and cancel from a seam or stub, never from a second goroutine on a timer. Each has a test-level
guard so a regression fails instead of hanging.

1. After a 503, `jitterNanos` calls `cancel()`: `errors.Is(err, context.Canceled)`, one request.
2. `jitterNanos` blocks on `<-ctx.Done()` of a short-deadline context:
   `errors.Is(err, context.DeadlineExceeded)`, one request.
3. A stub `RoundTripper` cancels and returns an error, with `MaxAttempts: 1` and under
   `RetryOnlyIfUnsent`: `errors.Is` matches.
4. `sleep` seam calls `cancel()`: no further request.
5. Context cancelled before `Send`, stub returns `req.Context().Err()`: the stub is called exactly
   once and `errors.Is` matches.
6. Controls (green already): a stub that cancels and returns 400 still reports status 400;
   uncancelled retries behave as before.

Existing tests: `TestWaitBeforeRetryBasic`, `ClampedToMax` and `Defaults` gain a `context` argument.
`sleep` assignments are unchanged.

## 6. Acceptance criteria (each PR)

- `go build ./...`, `go vet ./...`, `staticcheck ./...` clean.
- `go test ./...` passes; `transport` and touched providers at 85% or more
  (`scripts/test-coverage.sh`); `go test -race ./transport/...` clean.
- Doc comments updated; no exported signature change; no Charon import.
- Docs-site strict build passes locally.
- PR 1: no 3xx yields a nil error; a method-changing redirect with a parseable `Location` is sent exactly once and its target is
  never contacted; no `CheckRedirect` failure is retried (an unparseable `Location` is not one, and
  stays retried).
- PR 2: `Send` returns promptly when the context ends, and `errors.Is` matches the context error.
- PR body lists that PR's behaviour changes from section 3.

**Risks**

- PR 1 can turn previously "successful" sends into errors. Most were lost messages; post/redirect/get
  endpoints are the exception.
- Charon should read the release note before bumping: its default client now yields errors on 3xx.

## 7. Open decisions (maintainer)

| # | Decision | Recommendation |
|---|---|---|
| 1 | Treat every 3xx as failure, beyond #137's wording | Yes; without it Charon's default stays broken |
| 2 | Allow 303 (or 302) for post/redirect/get endpoints | No; delivery cannot be confirmed |
| 3 | Return the context error for cancellation during an attempt, beyond #138's wording | Yes, for consistency |
| 4 | Restore the 10-redirect limit in PR 1 (commit 4) | Yes; a redirect loop floods the endpoint |
| 5 | Bundle #135 into PR 1 (commit 5) | Yes; same lines, small, and it keeps the limit's nil check reliable |

Decisions 4 and 5 are separate commits and can each be dropped without affecting the #137 fix. If
#135 is dropped, the limit still holds on a shared client only through the chain of nested wrappers.
