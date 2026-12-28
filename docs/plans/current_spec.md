# Spec: the response status decides the outcome of `Wrapper.Send`

Branch: `feat/status-before-body` (off `development`, 99f972c). Approved by the maintainer.

## 1. Introduction

`transport.Wrapper.Send` returns a response body problem as its error before it looks at the status.
This plan makes the status decide, and marks an incomplete body on the `Result`. It goes through the
full pipeline because it adds an exported field and changes what every HTTP provider returns.

### 1.1 Decided

- The 1 MiB read cap stays.
- A retryable status is retried whatever happened to the body, under the `RetryOnlyIfUnsent` rules.
- A status of 300 or more is `provider returned status N`, without a hint if the body is incomplete.
- A status below 300 returns a `Result` whose new field says that the body is incomplete. A partial
  body is never returned.
- **Notifiarr (maintainer decision): an incomplete 2xx body is treated as sent; `Send` returns nil.**
  This avoids duplicate Discord posts from callers that re-send on error. The cost: a rejection in
  the unread body may be missed.
- **`ctx` ends while the body is being read:** below 300, the status decides: a nil error and a
  `Result` with the field set and a nil body. For every other status, retryable ones included, `Send`
  keeps the cancellation error. Reason: `docs/INTEGRATION.md` suggests a 10 s `ctx`, equal to the
  default client timeout, so a stalled reply to an accepted send would otherwise still normally be an
  error and invite a duplicate.
- **`ctx` has ended, but the body was only too large and no read failed:** the status decides.
- **Release level:** `feat(transport):`, a minor release.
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
// Result.ResponseBodyIncomplete. Send can return it although ctx has ended.
```

In the paragraph about the excerpt (~231), replace "The excerpt is left out in two cases. Both
comparisons ignore case and read the text as written and percent-decoded." with:

```go
// The excerpt is left out if the response body is incomplete, and in the two
// cases below. Both comparisons ignore case and read the text as written and
// percent-decoded.
```

Replace the paragraph "A response body that cannot be read or closed is reported with a fixed
reason, never the underlying error's text." with:

```go
// The status decides the outcome even if the response body is longer than
// MaxResponseBodyBytes or reading it fails, for example because of a client
// timeout. A retryable status is retried as usual, a final status of 300 or
// more is reported without an excerpt, and a status below 300 is a success with
// Result.ResponseBodyIncomplete set, even if ctx ended during the read. The
// exception is a status of 300 or more whose body cannot be read after ctx has
// ended, described next. The underlying read error is never returned, and an
// error from closing the body is ignored.
```

Replace the paragraph that starts "Send stops waiting and retrying once ctx ends" with:

```go
// Send stops waiting and retrying once ctx ends. After ctx has ended, a wait that
// is interrupted, an attempt that gets no response, or a failure to read the body
// of a response with a status of 300 or more returns an error that errors.Is
// matches to context.Canceled or context.DeadlineExceeded. A refused redirect
// keeps its own error, except that when ctx has ended before the built-in
// validator can resolve the target's host name, Send reports the cancellation
// instead. A response with a status below 300 is a success. Any other response
// whose body was read to its end, or up to the size limit, keeps its status error
// unless a retry was about to wait.
```

Replace the final paragraph with:

```go
// A context error means that ctx ended, not that the notification was not
// delivered: the provider may have accepted a request whose response did not
// arrive in time. A client timeout is not reported as a context error.
```

"A context error means that ctx ended" holds for every path in `Send`: all report a context error
only after checking `ctx.Err()`, and transport errors are formatted without being wrapped. The old
wording "a success status may already have arrived" would be wrong: once `Send` has a status below
300, it never returns a context error.

### 3.3 Control flow, per attempt

1. `executeRequest` and its error handling: unchanged.
2. Read the body with `readCappedResponseBody`. Close it and discard the close error (`_ =`).
3. If the status is 300 or more, the read failed for a reason other than `errResponseTooLarge`, and
   `ctx.Err() != nil`, return `cancelledError(ctx.Err())`. This comes before the retry check and
   applies to the final attempt and to `RetryOnlyIfUnsent` too.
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
// A 2xx response whose body is too large or cannot be read to its end, even
// because ctx ended, counts as sent, so that a caller does not post a duplicate
// by sending again. If that body reported a rejection, Send does not notice it
// and returns nil.
```

### 3.6 Trigv

No logic change: it discards the `Result`, so a 2xx with an unreadable body becomes a success, also
when `ctx` ended during the read. The last paragraph of the `Client.Send` doc comment becomes wrong.
Replace it with:

```go
// An error does not prove that nothing was delivered. For example, the request
// can time out, or ctx can end, before Trigv's response arrives, and a retry
// after an ambiguous failure can get a 409. Calling Send again can then push
// twice.
```

## 4. Behaviour before and after

Default retry policy (3 attempts). "Incomplete" is a body over 1 MiB, cut off, or stopped by a client
timeout; `ctx` is live unless the row says otherwise. "Fails" stands for the old size or
`read response body: ...` error.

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
| 429 incomplete, then 200 | either | 1, fails | 2, success |
| 503 incomplete, then 200 | false | 1, fails | 2, success |
| 307 followed, then 429 incomplete | true | 2 (one attempt), fails | 2 (one attempt), `status 429` |
| Any status, body read in full, close fails | either | 1, `close response body: ...` | as if the close had worked |
| 200, read fails after `ctx` ended | either | 1, cancellation error | 1, success, nil body, field true |
| 400, 429 or 503, read fails after `ctx` ended | either | 1, cancellation error | unchanged |
| 200 or 400, over 1 MiB, `ctx` ended, no read failed | either | 1, cancellation error | 1, success with the field true, or `status 400` |
| 503, over 1 MiB, `ctx` ended, no read failed, attempts left | false | 1, cancellation error | unchanged |
| Notifiarr: 200, incomplete, with `ctx` live or ended | true | 1, fails or cancellation error | 1, nil |

## 5. Compatibility

- Additive API. Only an unkeyed `transport.Result{...}` literal stops compiling.
- Some calls that returned an error now return nil. That is the fix. It includes a status below 300
  whose body read is interrupted by the end of `ctx`: `Send` can return nil after `ctx` ended, for
  every HTTP provider. Code that needs to know whether `ctx` ended must check `ctx.Err()`.
- A direct caller of `Wrapper.Send` that interprets `ResponseBody` must check the new field; if it
  does not, it sees a nil body, never a prefix.
- The errors `response payload exceeds maximum size`, `read response body: ...` and
  `close response body: ...` no longer come from `Send`. The first still comes from
  `Wrapper.HTTPClient` bodies.
- A client timeout while reading a body no longer matches `context.DeadlineExceeded`. A context error
  from `Send` now always means that `ctx` ended.
- More requests are sent for retryable statuses with a bad body, as for a small body today. If a
  server sends 5xx headers and then stalls, `Send` can take up to one client timeout per attempt plus
  backoff, instead of one client timeout. `ctx` still bounds it.
- Memory: at most 1 MiB + 1 byte is read per attempt, as today.

## 6. Tests

Fake servers handle at most 10 requests and stop on their own. A stalling handler waits for the
request context or a short timer (5 s at most). Endless-looking bodies are bounded readers. No new
test directory, so no new `TestMain`.

### 6.1 New tests in `transport/wrapper_test.go`

**Commit 2, pins:** they pass before the fix.

- **Exact cap:** a 200 with exactly `MaxResponseBodyBytes` returns the whole body.
- **Read cap:** a stub body offering 4 MiB counts the bytes read; `Send` reads at most
  `MaxResponseBodyBytes+1`. Assert only the count.
- **Cancellation during the body read:** a new test for 400, 429 and 503 only, each with a cancelled
  `ctx` and a `ctx` deadline (both with a cause that must not appear in the error), with and without
  `RetryOnlyIfUnsent`, and with one and three attempts. The single attempt matters: with attempts
  left, the interrupted wait would hide a missing check. One request, and the cancellation error.
  `bodyStub` gains a status parameter. The existing 200 test keeps its assertions until commit 3.

**Commit 3, red first**, unless marked *(pin)*: those already pass and must keep passing.

- **Status table**, through `httptest` servers: the §4 rows for small *(pin)*, oversized and cut-off
  bodies, asserting the request count, exact error, `Attempts`, nil body and the new field. Cut off
  means a declared `Content-Length` longer than what is sent, a flush, then
  `panic(http.ErrAbortHandler)`. It includes oversized 429 (retried) and oversized 503 (not retried)
  with `RetryOnlyIfUnsent`.
- **No hint:** an incomplete 400 body that starts with a complete `{"message":"..."}` object gives
  exactly `provider returned status 400`.
- **Recovery:** an incomplete 503 then a small 200, and an incomplete 429 then a small 200 (the 429
  also with `RetryOnlyIfUnsent`): success, `Attempts` 2, complete body, field false. The field must
  not carry over from the first attempt.
- **Redirect:** a 307 to the same origin, then an incomplete 429, with `RetryOnlyIfUnsent`: two
  requests, no retry, exactly `provider returned status 429`.
- **Client timeout during the body read:** a real client `Timeout` and a server that flushes headers
  and stalls. 200: success with the field set. 400: status error that does not match
  `context.DeadlineExceeded`. 503: three requests, then the status error.
- **`ctx` ends during a stalled 200 body:** a server that flushes headers and stalls; `ctx` is
  cancelled, and separately reaches its deadline. Each with and without `RetryOnlyIfUnsent`: nil
  error, one request, nil body, field set. End `ctx` from the client side, on the first read of the
  body (wrap the response body in the test's transport). Cancelling when the server has flushed is
  racy: `ctx` can end before the client has the headers, which is still an error. The deadline case
  has the same race, so give it a comfortable margin, or keep the deterministic stub of the test
  that §6.2 rewrites.
- **Close error after a full read:** 200 gives success, body present, field false. 400 keeps its hint.
  503 then 200: success, `Attempts` 2. 503 persisting: three requests, hint kept.
- **Oversized body, `ctx` ended by the stub during the read, reads still succeeding:** 200 is a
  success with the field set; 400 is the status error; 503 with attempts left is the cancellation
  *(pin)*.

### 6.2 Existing tests that change (commit 3)

| Test | Change |
|---|---|
| `TestWrapperResponseBodyCap` (`transport/wrapper_test.go`) | Oversized 200 is a success with a nil body and the field set. May be folded into the status table. |
| `TestReadCappedResponseBodyReadError` | Expects a nil body and the reader's own error. |
| `TestReadCappedResponseBodyOversize` | Passes as is; tighten to `errors.Is(err, errResponseTooLarge)` and a nil body. |
| `TestReadCappedResponseBodySuccess` | None. |
| `TestWrapperSendReportsCancellationDuringBodyRead` | It uses a 200, so both cases (cancel and deadline, with a cause) now succeed with the field set and a nil body. Rename to say that a success status outlives `ctx`. Commit 2's pin keeps the cancellation and secrecy checks for the other statuses. |
| `TestWrapperSendKeepsBodyReadErrorWithLiveContext` | Rename to say that the status decides; expects success with the field set. |
| `TestResponseBodyErrorsUseFixedReason` (`transport/hint_filter_test.go`) | Rename. All four 404 cases give exactly `provider returned status 404`, wrap nothing, and never show the underlying text. Keep it: it is the secrecy test. |
| `TestErrorsNeverContainKey` (`providers/notifiarr`) | "echoing body-read error" expects `failed to send notifiarr notification: provider returned status 404`. |
| `TestAcceptedResponseWithBodyReadFailure` (`providers/trigv`) | A 202 with a failing body is a success after one request. |

`TestWrapperSendKeepsReceivedResultAfterCancel` and the other context tests, `TestContext` in
`providers/notifiarr` included, pass unchanged. No other provider test changes.

### 6.3 Notifiarr (commit 3, red first)

`TestIncompleteBodyCountsAsSent`: a 200 whose body delivers all of `{"result":"error"}` and then
fails with a live `ctx`, fails after `ctx` was cancelled, fails after the `ctx` deadline, or goes on
past the size limit. Each returns nil after one request.
`TestFailingResult` stays as is and shows that a complete rejection is still reported.

## 7. Documentation

`docs-site/docs/` is generated and ignored by git: do not edit it. `ARCHITECTURE.md` needs no change
(it mentions only "size caps"). `CHANGELOG.md` is written by release-please.

| File | Change |
|---|---|
| `README.md` (~184-194) | After the caps: the status decides the outcome; a success status with a larger or unreadable body is a success with `Result.ResponseBodyIncomplete` set. In the context bullet, say that a success status that has arrived is still a success after `ctx` ends, so `errors.Is` does not match every time. |
| `docs/INTEGRATION.md`, new `### Response bodies` next to `### Redirects` | The rules of §3.3, and an **Upgrading** note with the points of §5 that a host can notice. |
| `docs/INTEGRATION.md`, Cancellation (~310-320) | Add that a success status whose body is interrupted by the end of `ctx` is a success. Keep "does not mean the notification was not delivered", for a response that never arrived. Replace "A match does not always mean your `ctx` ended": from `transport.Wrapper.Send` it now does, but a `Mailer` or an `Encryptor` can return such an error for its own reasons. Limit "to read its body after `ctx` has ended" to a status of 300 or more, and adjust "a response that has been read" to §3.2. |
| `docs/providers/notifiarr.md` | Response check: a too large or unreadable 2xx body counts as sent, also when `ctx` ended during the read; why, and that a rejection may be missed. Errors and the key (~143): drop the fixed reason for unreadable bodies; the underlying read error is never shown. |
| `docs/providers/trigv.md` (~128-155) | Replace the "while the response body is read" row: a success status returns nil, even if `ctx` ended; with a live `ctx`, 429 and 5xx are retried and any other status is reported without its message. "Context ends" row: except once a success status has arrived. "Errors after delivery": give the causes as examples: the request timing out, or `ctx` ending, before the response arrives, and a retry after an ambiguous failure that gets 409. Keep the warning about calling `Send` again. |
| `SECURITY.md` (~101) | The generic reason applies to requests that fail in transit. The underlying error from reading a response body is never returned: `Send` reports the status, or, for a status of 300 or more, the cancellation if `ctx` ended. |

## 8. Commit Slicing Strategy

One PR. The prefix for the change is **`feat(transport):`**, which triggers a minor release (§1.1). No
breaking-change footer.

Every commit passes the full gate:

```bash
go build ./... && go vet ./... && staticcheck ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
```

| # | Commit | Files | Depends on | Extra gate |
|---|---|---|---|---|
| 1 | `docs: plan ...` (3432f46, and a follow-up with this revision) | `docs/plans/current_spec.md` | - | Spec only |
| 2 | `test(transport): pin the response read cap and cancellation during a body read` | `transport/wrapper_test.go` | 1 | Passes with no change to non-test code |
| 3 | `feat(transport): let the response status decide when the body is incomplete` | `transport/wrapper.go`, `transport/wrapper_test.go`, `transport/hint_filter_test.go`, `providers/notifiarr/notifiarr.go`, `providers/notifiarr/notifiarr_test.go`, `providers/trigv/trigv.go`, `providers/trigv/trigv_test.go` | 2 | §6 tests not marked *(pin)* seen failing first; commit 2's pins pass unmodified; also `go test -race ./transport` in the capped scope |
| 4 | `docs: describe how incomplete response bodies are handled` | the files in §7 | 3 | `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` |
| 5 | `docs:` QA report, by `qa-security` | `docs/reports/qa_report.md` | 4 | All gates |

Commit 3 is not split: the transport change alone breaks a test in each provider, and the Notifiarr
test can be red only before that change. In the test phase the new field is added first, unset, so
that the tests compile and fail for the right reason.

The body of commit 3 must disclose:

- Some calls that returned an error now return nil, including a success status whose body read was
  interrupted by the end of `ctx`.
- A client timeout during a body read no longer matches `context.DeadlineExceeded`.
- Unkeyed `transport.Result` literals stop compiling.

Commands run in the foreground. Mutation checks are done only on a scratch copy, in the capped scope.

## 9. Acceptance criteria

- §4 holds and every row is tested.
- No partial body reaches a `Result`, a hint or an error.
- The read cap is unchanged and pinned; `transport/client.go` has no diff.
- Doc comments match §3. No other exported identifier changes.
- The Definition of Done in `CLAUDE.md` holds: build, vet, staticcheck, tests, at least 85% coverage
  per package, no Charon import.
