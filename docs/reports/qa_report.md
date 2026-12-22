# QA / Security Report: cancellable retry backoff (#138)

- **Date**: 2026-12-22
- **Scope**: `git diff origin/development...HEAD` on `feat/backoff-context` (HEAD `112e2e1`):
  `transport/wrapper.go`, `transport/wrapper_test.go`, `README.md`, `docs/INTEGRATION.md`.
- **Reference**: `docs/plans/current_spec.md`, section 3.3 and section 5, PR 2.
- **Verdict: PASS. No blocking findings.** No code was changed by this pass.

## 1. Gates

All `go test` and coverage runs were memory-capped (8 GB, no swap) with a test timeout.

| Gate | Result |
|---|---|
| `gofmt -l .` | PASS (empty) |
| `go build ./...`, `go vet ./...`, `staticcheck ./...` | PASS |
| `go test -count=1 ./...` and with `-race` | PASS |
| `go test -race -count=20 ./transport/` | PASS |
| `scripts/test-coverage.sh` (minimum 85%) | PASS: total 95.1%, `transport` 95.1% |
| Docs-site sync and `zensical build --strict` | PASS |
| Charon import grep (`*.go`, `go.mod`, `go.sum`) | PASS (no hits) |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`, `docs-site` excluded) | PASS: no findings |
| Grype (`dir:.`, `docs-site/.venv` excluded) | PASS: no vulnerabilities |
| govulncheck v1.11.0, source mode | **No verdict locally** |
| govulncheck v1.11.0, binary mode | PASS, on a scratch binary importing `providers/all` and `transport` |
| Trivy | Not run locally |
| CodeQL | Not run (GitHub Actions only) |

- **govulncheck** source mode fails while loading the Go 1.27.5 standard library ("requires go1.27
  or later"), also when the tool is built with Go 1.27.5. Binary mode is a weaker substitute, so
  check the CI job on the PR.
- **CodeQL**: a green run is not evidence of a clean scan. Check the `autobuild` log for "requires
  newer Go version" (see `CLAUDE.md`).
- **Base**: `origin/development` is ahead by the 0.6.2 release commits (`CHANGELOG.md`,
  `SECURITY.md`, the release manifest). A trial merge is conflict-free, and build, vet and tests
  pass on the merged tree.

## 2. Review of the change

**Spec.** The implementation matches section 3.3, and the commits match section 5. No exported
signature changed. `TestWaitBeforeRetry*` pass a context, as planned.

**Review fix (`112e2e1`), verified.** Cancellation during a response body read now returns
`outbound request cancelled: context canceled`, not the caller's context cause. The `Send` comment
and `docs/INTEGRATION.md` agree with the behaviour.

**Cancellation**, probed against real HTTP/1.1 and HTTP/2 servers, under both retry policies, while
waiting for headers, reading the body and backing off:

- `Send` returned when the context was cancelled (after 50 ms, with hour-long backoff delays).
- `errors.Is` matched `context.Canceled` in every case.
- Neither the context cause nor a token in the URL path appeared in the error.
- A client timeout during the body read matches `context.DeadlineExceeded` with a live context, and
  one while waiting for headers does not, as documented.

**Timer.** The timer is stopped on return, and the context is checked again after either `select`
case. 500 sends cancelled in backoff left no extra goroutines.

**Providers.** Every provider that uses the `Wrapper` wraps its error with `%w` (by inspection), so
`errors.Is` works through them.

**Secrets.** `cancelledError` wraps only `ctx.Err()`. The change adds no logging.

**Tests.** Ten mutants on a scratch copy, nine detected. The survivor is LOW-1.

## 3. Findings

No CRITICAL, HIGH or MEDIUM findings in the change. One LOW observation about code outside this
change was reported to the maintainer directly.

### LOW-1: no test guards against a context cause on the transport-error path

Replacing `cancelledError(ctxErr)` with `cancelledError(context.Cause(ctx))` in the `doErr` branch
passes the `transport` tests. The body-read path is covered. The current code is correct.
**Status**: closed after this pass by a `context.WithCancelCause` case in
`TestWrapperSendReportsCancellationDuringAttempt`, which fails under that change.

### LOW-2: URL validation does not observe the context

`URLValidator` takes no context, and `DefaultURLValidator` resolves names with `net.LookupIP`, so a
slow DNS lookup can hold `Send` after the context has ended (by inspection; not introduced here).
**Status**: open, tracked in #151.

### Info

- No code was changed by this pass.
