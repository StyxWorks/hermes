# Spec: the response status decides the outcome of `Wrapper.Send`

Branch: `feat/status-before-body` (off `development`, 99f972c). Awaiting maintainer approval.

## 1. Introduction

`transport.Wrapper.Send` returns a response body problem as its error before it looks at the status.
This plan makes the status decide, and marks an incomplete body on the `Result`. It goes through the
full pipeline because it adds an exported field and changes what every HTTP provider returns.

### 1.1 Decided

- The 1 MiB read cap stays.
- A retryable status is retried whatever happened to the body, under the `RetryOnlyIfUnsent` rules.
- A status of 300 or more is `provider returned status N`, without a hint if the body is incomplete.
- A 2xx returns a `Result` whose new field says that the body is incomplete. A partial body is never
  returned.
- **Notifiarr (maintainer decision): an incomplete 2xx body is treated as sent; `Send` returns nil.**
  This avoids duplicate Discord posts from callers that re-send on error. The cost: a rejection in
  the unread body may be missed.
- `cappedBody` in `transport/client.go` is not changed.

Out of scope: `Wrapper.HTTPClient`, `Retry-After`, new providers.

## 2. Research findings

### 2.1 Root cause

In `transport/wrapper.go`, `Send` (~363-374) calls `readCappedResponseBody`, closes the body, and
returns either error at once. `retryAllowed` and the status check come after, so they never run.
`readCappedResponseBody` (~712) fails for a body over `MaxResponseBodyBytes` and for any read error,
including a client timeout.

### 2.2 Facts the design relies on

- `retryAllowed(ctx, state, resp, nil)` reads only the status and the attempt state, not the body.
- `extractProviderErrorHint(nil)` returns `""`, so a nil body needs no extra branch to drop the hint.
- `transport/client.go` already has `errResponseTooLarge`, with the text `readCappedResponseBody` uses.
- `notifiarr` is the only provider that reads `ResponseBody`. The other 12 calls discard the `Result`.
- `providers/matrix/e2ee` requires the released hermes v0.13.0 and uses `HTTPClient`, not `Send`. It is
  not affected.
- The extraction brief in the Charon repo was not available on this machine and was not consulted.

The design was tried on a scratch copy outside the repository, against local servers and stubs. The
"after" rows in §4 match those runs. Vet and staticcheck were clean. The existing tests that failed
are the ones §6.2 lists as changing, except `TestReadCappedResponseBodyOversize`, which is only
tightened.

## 3. Technical specification

### 3.1 Exported API (additive)

```go
// Result describes a successful dispatch.
type Result struct {
	// StatusCode is the HTTP status code returned by the provider.
	StatusCode int

	// ResponseBody is the whole response body, at most MaxResponseBodyBytes
	// long. It is nil if ResponseBodyIncomplete is true.
	ResponseBody []byte

	// Attempts is how many HTTP requests were made, including retries.
	Attempts int

	// ResponseBodyIncomplete is true if the response body was longer than
	// MaxResponseBodyBytes or could not be read to its end. The status still
	// reports success, but whatever the body said is unknown.
	ResponseBodyIncomplete bool
}
```

- The zero value means "complete". The field goes last.
- An empty body that was read to its end is complete.
- A body cut off in a way HTTP cannot detect (no `Content-Length`, no chunking, connection closed
  cleanly) still counts as complete. Nothing changes there.

`MaxResponseBodyBytes` doc comment:

```go
// MaxResponseBodyBytes is the maximum response payload size Send reads from a
// provider. A longer body is not returned: see Result.ResponseBodyIncomplete.
```

### 3.2 `Send` doc comment

After "A nil error means the final response status was below 300.", add:

```go
// It does not mean that the response body was read: see
// Result.ResponseBodyIncomplete.
```

Replace the paragraph "A response body that cannot be read or closed is reported with a fixed
reason, never the underlying error's text." with:

```go
// The status decides the outcome even if the response body is longer than
// MaxResponseBodyBytes or reading it fails, for example because of a client
// timeout. A retryable status is retried as usual, a final status of 300 or
// more is reported without an excerpt, and a status below 300 is a success with
// Result.ResponseBodyIncomplete set. The exception is a read that fails after
// ctx has ended, described next. An error from closing the body is ignored.
```

In the paragraph that starts "Send stops waiting and retrying once ctx ends", replace the last
sentence ("A response whose body has been read keeps its own result ...") with:

```go
// A response whose body was read to its end, or up to the size limit, keeps its
// own result unless a retry was about to wait.
```

The rest of that paragraph stays true. Replace the final paragraph with:

```go
// A context error means that ctx ended, not that the notification was not
// delivered: a success status may already have arrived. A client timeout is not
// reported as a context error.
```

The last sentence holds for every path in `Send`: the others report a context error only after
checking `ctx.Err()`, and format transport errors without wrapping them.

### 3.3 Control flow, per attempt

1. `executeRequest` and its error handling: unchanged.
2. Read the body with `readCappedResponseBody`. Close it and discard the close error (`_ =`).
3. If the read failed for a reason other than `errResponseTooLarge` and `ctx.Err() != nil`, return
   `cancelledError(ctx.Err())`, for every status.
4. If `retryAllowed` and this is not the last attempt: wait and retry, as today. An interrupted wait
   returns the cancellation error, as today.
5. Status 300 or more, including a retryable status on the final attempt: the status error. The body
   is nil if incomplete, so there is no hint.
6. Otherwise return the `Result`, with `ResponseBodyIncomplete` true if the read returned any error.

### 3.4 Helpers

- `readCappedResponseBody` keeps its signature. On failure it returns a nil body and either the raw
  read error or `errResponseTooLarge`. Its comment must say that the raw error can hold any text and
  must not be returned from `Send`.
- `bodyError`, its methods and `newBodyError` are no longer used: remove them.
- `cancelledError` and `sanitizeTransportErrorReason` stay.

### 3.5 Notifiarr

In `providers/notifiarr/notifiarr.go`, check the field explicitly, although `isRejection(nil)` is
already false, so that the decision is visible and does not depend on the body being nil:

```go
	// An incomplete body counts as sent: an error would invite a duplicate post.
	if !result.ResponseBodyIncomplete && isRejection(result.ResponseBody) {
```

`Client.Send` doc comment, replacing the last sentence:

```go
// Send renders msg and posts it to Notifiarr. It retries only a failed
// connection or HTTP 429, because a repeat can post a duplicate message. An
// error from a timeout or a 5xx does not mean the message was not posted.
//
// A 2xx response whose body is too large or cannot be read to its end counts as
// sent, so that a caller does not post a duplicate by sending again. If that
// body reported a rejection, Send does not notice it and returns nil.
```

### 3.6 Trigv

No logic change: it discards the `Result`, so a 2xx with an unreadable body becomes a success. The
last paragraph of the `Client.Send` doc comment becomes wrong. Replace it with:

```go
// An error does not prove that nothing was delivered: ctx can end after Trigv
// accepted the event, and a retry after an ambiguous failure can get a 409.
// Calling Send again can then push twice.
```

## 4. Behaviour before and after

Default retry policy (3 attempts). "Incomplete" is a body over 1 MiB, cut off, or stopped by a client
timeout, with a live `ctx`. "Fails" stands for the old size or `read response body: ...` error.

| Reply | `RetryOnlyIfUnsent` | Before: requests, result | After: requests, result |
|---|---|---|---|
| 200, small or exactly 1 MiB | either | 1, success | unchanged, field false |
| 200, incomplete | either | 1, fails | 1, success, nil body, field true |
| 400, small | either | 1, `status 400: <hint>` | unchanged |
| 400, incomplete | either | 1, fails | 1, `status 400` |
| 429, incomplete | either | 1, fails | 3, `status 429` |
| 503, small | false | 3, `status 503` | unchanged |
| 503, incomplete | false | 1, fails | 3, `status 503` |
| 503, incomplete | true | 1, fails | 1, `status 503` |
| 429 or 503 incomplete, then 200 | false | 1, fails | 2, success |
| Any status, body read in full, close fails | either | 1, `close response body: ...` | as if the close had worked |
| Any status, read fails after `ctx` ended | either | 1, cancellation error | unchanged |
| Over 1 MiB, `ctx` ends without failing the read | either | 1, cancellation error | status decides; cancellation if a retry was about to wait |
| Notifiarr: 200, incomplete | true | 1, fails | 1, nil |

## 5. Compatibility

- Additive API. Only an unkeyed `transport.Result{...}` literal stops compiling.
- Some calls that returned an error now return nil. That is the fix. A direct caller of
  `Wrapper.Send` that interprets `ResponseBody` must check the new field; if it does not, it sees a
  nil body, never a prefix.
- The errors `response payload exceeds maximum size`, `read response body: ...` and
  `close response body: ...` no longer come from `Send`. The first still comes from
  `Wrapper.HTTPClient` bodies.
- A client timeout while reading a body no longer matches `context.DeadlineExceeded`.
- More requests are sent for retryable statuses with a bad body, as for a small body today. If a
  server sends 5xx headers and then stalls, `Send` can take up to one client timeout per attempt plus
  backoff, instead of one client timeout. `ctx` still bounds it.
- Memory: at most 1 MiB + 1 byte is read per attempt, as today.

## 6. Tests

Fake servers handle at most 10 requests and stop on their own. A stalling handler waits for the
request context or a short timer (5 s at most). Endless-looking bodies are bounded readers. No new
test directory, so no new `TestMain`.

### 6.1 New tests in `transport/wrapper_test.go`

Pins, green before the fix (commit 2):

- **Exact cap:** a 200 with exactly `MaxResponseBodyBytes` returns the whole body.
- **Read cap:** a stub body offering 4 MiB counts the bytes read; `Send` reads at most
  `MaxResponseBodyBytes+1`. Assert only the count.
- **Cancellation during the body read:** extend `TestWrapperSendReportsCancellationDuringBodyRead`
  to 200, 400, 429 and 503, with and without `RetryOnlyIfUnsent`. One request each. `bodyStub` gains
  a status parameter.

Red first (commit 3):

- **Status table**, through `httptest` servers: every row of §4 for small, oversized and cut-off
  bodies, asserting the request count, exact error, `Attempts`, nil body and the new field. Cut off
  means a declared `Content-Length` longer than what is sent, a flush, then
  `panic(http.ErrAbortHandler)`. It includes oversized 429 (retried) and oversized 503 (not retried)
  with `RetryOnlyIfUnsent`.
- **No hint:** an incomplete 400 body that starts with a complete `{"message":"..."}` object gives
  exactly `provider returned status 400`.
- **Recovery:** a 503 with an oversized or cut-off body, then a small 200: success, `Attempts` 2,
  complete body, field false. The field must not carry over from the first attempt.
- **Client timeout during the body read:** a real client `Timeout` and a server that flushes headers
  and stalls. 200: success with the field set. 400: status error that does not match
  `context.DeadlineExceeded`. 503: three requests, then the status error.
- **Close error after a full read:** 200 gives success, body present, field false. 400 keeps its hint.
- **Oversized body, `ctx` ended by the stub during the read, reads still succeeding:** 200 is a
  success with the field set; 400 is the status error; 503 with attempts left is the cancellation.

### 6.2 Existing tests that change (commit 3)

| Test | Change |
|---|---|
| `TestWrapperResponseBodyCap` (`transport/wrapper_test.go`) | Oversized 200 is a success with a nil body and the field set. May be folded into the status table. |
| `TestReadCappedResponseBodyReadError` | Expects a nil body and the reader's own error. |
| `TestReadCappedResponseBodyOversize` | Passes as is; tighten to `errors.Is(err, errResponseTooLarge)` and a nil body. |
| `TestReadCappedResponseBodySuccess` | None. |
| `TestWrapperSendKeepsBodyReadErrorWithLiveContext` | Rename to say that the status decides; expects success with the field set. |
| `TestResponseBodyErrorsUseFixedReason` (`transport/hint_filter_test.go`) | Rename. All four 404 cases give exactly `provider returned status 404`, wrap nothing, and never show the underlying text. Keep it: it is the secrecy test. |
| `TestErrorsNeverContainKey` (`providers/notifiarr`) | "echoing body-read error" expects `failed to send notifiarr notification: provider returned status 404`. |
| `TestAcceptedResponseWithBodyReadFailure` (`providers/trigv`) | A 202 with a failing body is a success after one request. |

`TestWrapperSendKeepsReceivedResultAfterCancel` and the other context tests pass unchanged.

### 6.3 Notifiarr (commit 3, red first)

`TestIncompleteBodyCountsAsSent`: a 200 whose body delivers all of `{"result":"error"}` and then
fails, and a 200 whose oversized body starts with the same object. Both return nil after one request.
`TestFailingResult` stays as is and shows that a complete rejection is still reported.

## 7. Documentation

`docs-site/docs/` is generated and ignored by git: do not edit it. `ARCHITECTURE.md` needs no change
(it mentions only "size caps"). `CHANGELOG.md` is written by release-please.

| File | Change |
|---|---|
| `README.md` (~194) | After the caps: the status decides the outcome; a 2xx with a larger or unreadable body is a success with `Result.ResponseBodyIncomplete` set. |
| `docs/INTEGRATION.md`, new `### Response bodies` next to `### Redirects` | The rules of §3.3, and an **Upgrading** note with the points of §5 that a host can notice. |
| `docs/INTEGRATION.md`, Cancellation (~313) | Replace the bullet "A match does not always mean your `ctx` ended": from `transport.Wrapper.Send` it now does, but a `Mailer` or an `Encryptor` can return such an error for its own reasons. Adjust "a response that has been read" (~318) to the wording of §3.2. |
| `docs/providers/notifiarr.md` | Response check: a too large or unreadable 2xx body counts as sent, why, and that a rejection may be missed. Errors and the key (~143): drop the fixed reason for unreadable bodies; such a response reports only its status. |
| `docs/providers/trigv.md` (~128-155) | Replace the "while the response body is read" row: a success status returns nil, 429 and 5xx are retried, any other status is reported without its message. In "Errors after delivery", replace the body-read cause with a `ctx` that ended after acceptance; keep the 409 cause and the warning about calling `Send` again. |
| `SECURITY.md` (~101) | The generic reason applies to requests that fail in transit. An unreadable response body is not reported at all; only the status is. |

## 8. Commit Slicing Strategy

One PR. The prefix for the change is **`fix(transport):`**: it corrects a bug, and the additive field
serves the fix. `3f152fd fix(transport): add Request.RetryOnlyIfUnsent` is the precedent. It triggers
a patch release; `feat:` would trigger a minor one.

Every commit passes the full gate:

```bash
go build ./... && go vet ./... && staticcheck ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
```

| # | Commit | Files | Depends on | Extra gate |
|---|---|---|---|---|
| 1 | `docs: plan ...` | `docs/plans/current_spec.md` | - | Spec only |
| 2 | `test(transport): pin the response read cap and cancellation during a body read` | `transport/wrapper_test.go` | 1 | Passes with no change to non-test code |
| 3 | `fix(transport): let the response status decide when the body is incomplete` | `transport/wrapper.go`, `transport/wrapper_test.go`, `transport/hint_filter_test.go`, `providers/notifiarr/notifiarr.go`, `providers/notifiarr/notifiarr_test.go`, `providers/trigv/trigv.go`, `providers/trigv/trigv_test.go` | 2 | §6 tests seen failing first; commit 2's pins pass unmodified; also `go test -race ./transport` in the capped scope |
| 4 | `docs: describe how incomplete response bodies are handled` | the files in §7 | 3 | `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` |
| 5 | `docs:` QA report, by `qa-security` | `docs/reports/qa_report.md` | 4 | All gates |

Commit 3 is not split: the transport change alone breaks a test in each provider, and the Notifiarr
test can be red only before that change. In the test phase the new field is added first, unset, so
that the tests compile and fail for the right reason.

Commands run in the foreground. Mutation checks are done only on a scratch copy, in the capped scope.

## 9. Acceptance criteria

- §4 holds and every row is tested.
- No partial body reaches a `Result`, a hint or an error.
- The read cap is unchanged and pinned; `transport/client.go` has no diff.
- Doc comments match §3. No other exported identifier changes.
- The Definition of Done in `CLAUDE.md` holds: build, vet, staticcheck, tests, at least 85% coverage
  per package, no Charon import.

## 10. Open decisions for the maintainer

Notifiarr is decided (§1.1). The plan implements the recommendation in each case below.

1. **`ctx` ends while a 2xx body is being read.** Recommended: keep the cancellation error, as
   documented today. A caller that bounds sends with a `ctx` deadline can therefore still get an
   error for an accepted send, while a client timeout at the same point is a success. The alternative
   is success with the field set, for 2xx only, which closes that duplicate risk but changes the
   documented cancellation contract.
2. **`ctx` has ended but the body was only too large, with no failed read.** Recommended: the status
   decides, because `ctx` did not interrupt anything, as for a body read in full. The alternative is
   today's cancellation error, which would report an accepted 2xx as failed for no reason.
3. **Release level.** Recommended: `fix(transport):`, a patch release. Choose `feat(transport):` if a
   new exported field should always mean a minor release.
