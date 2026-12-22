# Technical Spec: redirect safety and cancellable backoff (#137, #138)

- **Source**: GitHub issues #137 and #138. No new provider, dependency, DI seam or exported identifier.
- **Status**: draft, awaiting supervisor review and maintainer approval (section 7).
- **Commits**: `fix:`, no `BREAKING CHANGE` footer (maintainer's choice); behaviour changes are
  disclosed in commit messages and PR bodies.
- **Previous spec**: Apprise hardening, preserved in git history and PR #136.

## 1. Introduction

| PR | Issue | Gap | Fix |
|---|---|---|---|
| 1 | #137 | `Send` can report success for an undelivered notification | Refuse 301/302/303; treat any final status of 300 or above as failure |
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

**Send, error branch.** Before `retryAllowed`: if `errors.Is(doErr, errMethodChangingRedirect)`,
return at once with no retry under either policy. Message:
`provider returned status 302: redirect would change the request method and was not followed`
(omit the status clause if `resp` is nil). Never include the `Location` value, which may carry
secrets, and do not pass this error through `sanitizeTransportErrorReason`.

**Send, status check.** `resp.StatusCode >= http.StatusBadRequest` becomes
`>= http.StatusMultipleChoices`, keeping the existing message and provider hint. 3xx is already not
retried by `shouldRetry` or the `RetryOnlyIfUnsent` rule.

**Contract to document** (on `Send`): redirects are followed only for 307 and 308; a nil error means
the final response status was below 300.

**Edge cases**

| Case | Result |
|---|---|
| 301/302/303, default client | Error, one attempt, target never contacted |
| 301/302/303, caller hook returns `ErrUseLastResponse` | `provider returned status 30x`, one attempt |
| 307/308, hook returns `ErrUseLastResponse` | Same (today: success) |
| 307/308, followed to 2xx | Success (unchanged) |
| 3xx without `Location`, or 300/304/305/306 | Error, one attempt |
| Hop fails URL validation or caller policy | Unchanged, including today's retries |

**Behaviour changes to disclose**

- 301/302/303 are no longer followed. An endpoint that processes the POST and then answers 302 or
  303 (post/redirect/get; Google Apps Script web apps are, to my knowledge, one example, not
  verified) now reports failure although it delivered. It is not retried, so no duplicate results
  from this.
- Any 3xx is now an error, including under a client that disables redirects. `http` to `https`
  redirects from a mistyped base URL will start surfacing as errors.
- `Result.StatusCode` is now always below 300.

### 3.2 PR 2 (#138), `transport/wrapper.go`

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
  `ctx.Err() != nil` (after PR 1's redirect check, before the retry decision), so cancellation
  during the last attempt, or under `RetryOnlyIfUnsent`, matches the same way.
- A response already received keeps its own result: 2xx stays success, a non-retried failure status
  stays `provider returned status N`.
- A retryable status whose backoff is cancelled returns the context error; the status text is lost.
- `http.Client.Timeout` does not set `ctx.Err()` and behaves as before.

## 4. PR slicing

| | PR 1 | PR 2 |
|---|---|---|
| Title | `fix(transport): stop reporting redirected sends as delivered` | `fix(transport): stop retry backoff when the context ends` |
| Branch | `feat/redirect-method-guard` (exists) | `feat/backoff-context` (create later) |
| Branched from | `feat/apprise-hardening` (#136) | tip of PR 1's branch |
| PR base | `development` | `development` |
| Closes | #137 | #138 |

- **Order**: #136, then PR 1, then PR 2, each merged without squashing.
- **Dependency on #136**: PR 1 builds on its `markRedirected`/`attemptState` code and edits the same
  `Send` loop.
- **Dependency of PR 2 on PR 1**: not logical, only textual. Both edit the `doErr` branch in
  `transport/wrapper.go`; stacking removes the conflict. If #138 is wanted first, it can be branched
  from `development` after #136, with a small conflict left for PR 1.
- **Open each PR after its predecessor merges, against `development`.** `ci.yml`, `codeql.yml` and
  `security-scan.yml` run `pull_request` only for bases `main`/`development` (CodeQL also
  `nightly`), so a PR based on a feature branch gets no checks. Opening early against `development`
  also works but shows the predecessor's commits until it merges.
- If a predecessor is squashed or rebased after all, run
  `git rebase --onto origin/development <old-predecessor-tip> <branch>` before opening.
- `docs/reports/qa_report.md` is rewritten by each PR; sequential merging avoids a conflict.
- **This spec** covers both issues. It is committed once, as PR 1's first commit, and reaches PR 2
  through the stack. PR 2 does not rewrite it unless its design changes.

## 5. Implementation plan and commit slicing

Each commit builds and passes tests. Red tests are written and seen failing first, then committed
with their fix so history stays bisectable.

### PR 1

| # | Commit | Files | Gate |
|---|---|---|---|
| 1 | `docs: plan redirect guard and cancellable backoff (#137, #138)` | this file | none |
| 2 | `fix(transport): treat 3xx responses as delivery failures` | `transport/wrapper.go`, `wrapper_test.go` | DoD |
| 3 | `fix(transport): refuse redirects that drop the request body (#137)` | `transport/wrapper.go`, `retry.go`, tests, apprise and pinglet tests | DoD |
| 4 | `docs: document redirect handling` | `README.md`, `SECURITY.md`, `docs/INTEGRATION.md` | docs-site strict build |
| 5 | `docs: add QA report for redirect handling` | `docs/reports/qa_report.md` | QA |

Red tests (`transport/wrapper_test.go`):

1. Hook returning `ErrUseLastResponse` with 302 and with 307: error containing the status, one attempt.
2. 3xx without `Location`, and 304: error.
3. Real server, 301/302/303 to a 200 handler, three attempts allowed: error naming the method change,
   first handler hit once, target never hit, `Location` absent from the message. Under both policies.
4. 307 then 302: rejected, one attempt.
5. Caller hook that sets `req.Method = POST` on a 302: still rejected.
6. Controls (green already): 307 and 308 deliver method and body to the target.

Existing tests:

- apprise and pinglet cross-host tests: loop over 307 (and 308); add a 302 case asserting an error
  and zero hits on the second host; fix the comments.
- `TestRetryOnlyIfUnsentNeverRetriesAfterRedirect` "302 then 429": use 308, or the 429 stub is never
  reached and the case stops testing anything.
- The two `TestWrapperSendRejectsRedirectTarget...` tests still pass (validation runs first).

### PR 2

| # | Commit | Files | Gate |
|---|---|---|---|
| 1 | `fix(transport): stop retry backoff when the context ends (#138)` | `transport/wrapper.go`, `wrapper_test.go` | DoD, `go test -race` |
| 2 | `docs: document cancellation behaviour` | `README.md`, `docs/INTEGRATION.md` | docs-site strict build |
| 3 | `docs: add QA report for cancellable backoff` | `docs/reports/qa_report.md` | QA |

Red tests (use the real timer, `sleep` nil, hour-long delays, and a test-level timeout guard so a
regression fails instead of hanging):

1. Cancel during backoff after a 503: returns promptly, `errors.Is(err, context.Canceled)`, one request.
2. Deadline expiring during backoff: `errors.Is(err, context.DeadlineExceeded)`.
3. Cancel during a transport call, on the last attempt and under `RetryOnlyIfUnsent`: `errors.Is` matches.
4. Context cancelled during the `sleep` seam: no further request.
5. Controls (green already): cancelled context with a 400 still reports status 400; uncancelled
   retries behave as before.

Existing tests: `TestWaitBeforeRetryBasic`, `ClampedToMax` and `Defaults` gain a `context` argument.
`sleep` assignments are unchanged.

## 6. Acceptance criteria (each PR)

- `go build ./...`, `go vet ./...`, `staticcheck ./...` clean.
- `go test ./...` passes; `transport` and touched providers at 85% or more
  (`scripts/test-coverage.sh`); `go test -race ./transport/...` clean.
- Doc comments updated; no exported signature change; no Charon import.
- PR 1: no 3xx yields a nil error; a method-changing redirect is sent exactly once and its target is
  never contacted.
- PR 2: `Send` returns promptly when the context ends, and `errors.Is` matches the context error.
- PR body lists the behaviour changes from section 3.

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
| 4 | Bundle #135 into PR 1 | Worthwhile, not required (below) |
| 5 | File the unbounded-redirect finding (below) | Yes |

**#135** (shared `*http.Client` mutated): same function, and the fix is a shallow copy plus one
`-race` test. Bundling it as its own `fix:` commit in PR 1 avoids a third round of edits to those
lines and stops the new check being stacked repeatedly on a shared client. Keeping it out keeps
PR 1 to one behaviour change. It is **not** in the plan above.

**Unbounded redirects (new, found by reading code, not reproduced).** With a client whose
`CheckRedirect` is nil (including the default one), the guard replaces `net/http`'s default policy,
so the 10-redirect limit is lost. A 307 loop runs until `Client.Timeout` or the context ends, and is
then retried. Not in scope; it sits in the same function and could travel with #135.
