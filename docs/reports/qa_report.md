# QA / Security Report: the response status decides the outcome of `Wrapper.Send`

- **Date**: 2026-12-28
- **Scope**: `99f972c..cea6adb` on `feat/status-before-body` (8 commits), documentation included.
  Plan: `docs/plans/current_spec.md`.
- **Verdict: PASS.** This change introduces nothing blocking and no CRITICAL, HIGH or MEDIUM finding.
  The first pass, at `ebe8dd4`, found one LOW item (a test gap) and a documentation wording issue.
  Both are resolved in `908aa89` and `cea6adb`. Only this report was changed by QA.
- Not run: Trivy, GitHub Actions on this branch, cloud scanners and live providers (section 6).

## 1. Blocking findings

None introduced by this change.

## 2. Non-blocking findings

| # | Severity | Finding | Remediation |
|---|---|---|---|
| LOW-1 | LOW (tests), **resolved** in `cea6adb` | At `ebe8dd4` no test noticed if `Send` stopped closing the response body, which would leak connections. The code was correct | Done: `TestWrapperSendClosesEveryBody` checks one close per attempt, after the read, for complete, oversized and failing bodies. Removing the `Close` call now fails it |
| INFO-1 | INFO (docs), **resolved** in `908aa89` | `SECURITY.md` could be read as saying that body read errors are never returned by `Wrapper.HTTPClient` either. It returns the reader's own error | Done: the sentence now names `Send` only, which matches the code |
| INFO-2 | INFO | A retryable status with a stalled body now takes one client timeout per attempt, instead of one in total. With the defaults that is about 30 s plus backoff. Intended, and documented in `docs/INTEGRATION.md` | None. Hosts bound it with `ctx` |
| INFO-3 | INFO | Removing the `ResponseBodyIncomplete` check in `providers/notifiarr/notifiarr.go:144` fails no test, because the body is nil then and `isRejection(nil)` is false. The plan (section 3.5) keeps the check on purpose, to make the decision visible | None |

## 3. Security review

Probes ran on a scratch copy, memory-capped, against loopback servers only.

### Read cap and memory

- At most 1 MiB + 1 byte is read per attempt, pinned by a test. The limit applies after
  decompression: a 64 MiB gzip body allocated about 4 MiB per attempt in total, for a 200 (one
  attempt) and a 503 (three attempts).
- A 200 with a corrupt gzip body is a success with a nil body and the field set.

### Retry and stalls

- Server sends the headers and part of the body, then stalls, with a client timeout and a live `ctx`:

| Status | Default rule | `RetryOnlyIfUnsent` | Result |
|---|---|---|---|
| 200, 202 | 1 request | 1 request | success, nil body, field set |
| 400, 404 | 1 | 1 | `provider returned status N` |
| 429 | 3 | 3 | the same |
| 501, 503 | 3 | 1 | the same |

- The number of attempts never exceeds the retry policy. With the default backoff, a stalled 503 and
  a 300 ms client timeout, `Send` took 1.6 s.
- When `ctx` ends during the stall, `Send` returns at once after one request: success for 200 and 202,
  the cancellation error for the other statuses in the table.

### Redirects and SSRF

- `transport/client.go`, `transport/retry.go` and `transport/validate_default.go` have no diff.
- A 301, 302, 303, 307 or 308 to another origin with an oversized body is still refused after one
  request, and the error does not name the target. A 307 loop stops at 10 requests and is not
  retried. A 3xx the client leaves unfollowed is still an error.
- The default validator still rejects loopback, private, link-local (metadata), IPv6 loopback and
  IPv4-mapped addresses, plain `http` and other schemes.

### Secrets

- A body that echoes a key and then stalls does not reach the `Result` or the error, for any status
  above. Neither do the raw read error, the close error or the context cause (repository tests).
- `gitleaks` on the eight commits: no leaks.

### API and imports

- The only exported API change is the field `transport.Result.ResponseBodyIncomplete`. The rest of
  the `go doc` difference is comments.
- **No `github.com/Wikid82/charon` import**: zero hits in Go files, `go.mod` and `go.sum`. `go.mod`
  and `go.sum` are unchanged.
- The commit message of `2b30c6e` discloses the behaviour changes for callers.

## 4. Documentation (`5caf1db`, `908aa89`)

Each changed claim in `README.md`, `docs/INTEGRATION.md`, `docs/providers/notifiarr.md`,
`docs/providers/trigv.md` and `SECURITY.md` was compared with the code, and the outcome tables with
the probes above. All are correct, with INFO-1 resolved. In particular:

- Only Notifiarr reads the body of a success. The other providers discard the `Result`.
- A client timeout does not match `context.DeadlineExceeded`. A context error from `Send` is returned
  only after `ctx` has ended.
- `response payload exceeds maximum size` still comes from `Wrapper.HTTPClient` bodies only.
- No other page still describes the old behaviour. The new section links resolve in the built site.

## 5. Test strength

22 mutations of `wrapper.go` and `notifiarr.go` on a scratch copy of `cea6adb`, memory-capped: 21
caught. The other one is INFO-3, which does not change behaviour. The caught ones include the read
cap, the 300 boundary, the cancellation check, partial bodies, the retry rule, a returned read error,
and a body that is not closed or is closed before it is read.

The `transport`, `notifiarr` and `trigv` tests passed 20 times shuffled at `ebe8dd4`, and the new
test 20 times at `cea6adb`.

## 6. Gates

Test runs were memory-capped (8 GB, no swap) with a test timeout. Go 1.27.5.

| Gate | Result |
|---|---|
| `gofmt`, `go build`, `go vet` (also `-tags=integration`), `staticcheck` 2026.2.2 | clean |
| `go test ./...` | pass |
| `go test -race` on `transport`, `notifiarr`, `trigv` | pass |
| `scripts/test-coverage.sh` (uncached) | pass. `transport` 98.4%, `notifiarr` 96.5%, `trigv` 96.4%, root total 94.9%, `e2ee` 95.7%, lowest `webpush` 85.5% |
| Nested `e2ee` module: build (`CGO_ENABLED=0`), vet (also integration), staticcheck, `GOWORK=off` | clean |
| `e2ee` tests against this root (temporary `go.work`) | pass |
| `go test -tags=integration ./...` | pass |
| `GOARCH=386 go vet`, both modules, with and without `-tags=integration` | clean |
| `check-suppressions.sh` | pass |
| `govulncheck` v1.11.0, root and `e2ee` | no vulnerabilities |
| Semgrep 1.190.0, `p/golang` and `p/secrets`, and its gate | 0 findings, 159 files |
| Grype 0.124.0 and its gate | 0 matches |
| CodeQL 2.27.6 local, `go`, security-and-quality, and its gate | 0 results. 80 of 203 Go files extracted, the changed sources included; no `requires newer Go version` in the log |
| `sync-docs.sh`, `zensical build --strict` | pass |

`gofmt`, vet, staticcheck, the root 32-bit vet, `go test ./...`, `-race` on `transport`, coverage,
Semgrep, `gitleaks` and the docs build were run at `cea6adb`. The other gates were run at `ebe8dd4`;
the two commits since then change only `SECURITY.md` and `transport/wrapper_test.go`. The scanners ran
on clean clones of the branch.

**Not run or not verified**

- **Trivy**: not installed locally, and its image was not pulled.
- CI itself on this branch, so no SARIF or Codecov upload. The known CodeQL extractor gap was checked
  for the local run only: check the `autobuild` log of the CI run too.
- Semgrep ran from the local binary, not the pinned image.
- Cloud scanners (Aikido, Semgrep platform): they would upload repository code.
- Live Notifiarr and Trigv behaviour.
