# QA / Security Report: redirect handling (#137, #135, redirect limit)

- **Date**: 2026-12-21
- **Scope**: `git diff origin/development...HEAD` on `feat/redirect-method-guard` (HEAD `c51c50d`):
  `transport/{wrapper,retry}.go`, tests (`transport`, `providers/apprise`, `providers/pinglet`) and
  docs. #138 is out of scope.
- **Reference**: `docs/plans/current_spec.md`, PR 1.
- **Verdict: PASS. No blocking findings.** No code was changed by this pass.

## 1. Gates

All test runs were memory-capped (8 GB, no swap) with a 60s test timeout.

| Gate | Result |
|---|---|
| `gofmt -l .` | PASS (empty) |
| `go build ./...`, `go vet ./...`, `staticcheck ./...` | PASS |
| `go test -count=1 ./...` and with `-race` | PASS |
| `scripts/test-coverage.sh` (minimum 85%) | PASS: total 95.0%, `transport` 94.4%, `apprise` 99.0%, `pinglet` 98.8% |
| Docs-site sync and `zensical build --strict` | PASS |
| Charon import grep (`*.go`, `go.mod`, `go.sum`) | PASS (no hits) |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`, `docs-site` excluded) | PASS: no findings |
| Grype (`dir:.`, `docs-site/.venv` excluded) | PASS: no vulnerabilities |
| govulncheck v1.11.0, source mode | **No verdict locally** |
| govulncheck v1.11.0, binary mode | PASS, on a scratch binary importing `providers/all` and `transport` |
| Trivy | Not run locally |
| CodeQL | Not run (GitHub Actions only) |

- **govulncheck** source mode fails while loading the Go 1.27.5 standard library ("requires go1.27
  or later"). Binary mode is a weaker substitute, so check the CI job on the PR.
- **CodeQL**: a green run is not evidence of a clean scan. Check the `autobuild` log for "requires
  newer Go version" (see `CLAUDE.md`).
- **Base**: `origin/development` is 4 commits ahead (`c9dace9`; `go.mod`, `go.sum`,
  `renovate.json`). A trial merge is conflict-free, and build, vet and tests pass on the merged tree.

## 2. Review of the change

**Redirect behaviour** matches the spec. 301, 302 and 303 are refused on every hop, judged by the
status that caused the hop. Any final status of 300 or above is an error. Every `CheckRedirect`
failure ends after one attempt. Each target is still re-validated, and `validateDestination` and
`DefaultURLValidator` are unchanged. A client with a nil `CheckRedirect` stops at 10 requests. The
factory's client is no longer written to.

**Secrets.** The new error strings are fixed text plus a status code. `Location` is not included.
The change adds no logging.

**Tests.** Five mutants on a scratch copy were all detected: status check back to `>= 400`,
redirect limit removed, 302 allowed, only the method-change error treated as final, and the client
copy removed (detected by `-race`).

## 3. Findings

No CRITICAL or HIGH findings.

One pre-existing item is left out of this public report and was passed to the maintainer.

### LOW-1: a rejected redirect reports a misleading reason

Destination rejection, a caller hook error and the redirect limit all read `outbound request
failed: ...` with a reason picked by substring match on the underlying error, which quotes
`Location`. Reproduced: a rejected target containing `/tls` reports `tls handshake failed`, one
containing `timeout` reports `request timed out`; others report `connection failed`. Nothing leaks.
**Remediation**: return a fixed "redirect was not followed" text for the `resp != nil` branch.

### Info

- An unparseable `Location` is still retried (reproduced: 3 requests). This is the spec's
  documented exception.
- A 3xx error now includes the provider's JSON error hint (up to 100 characters), as 4xx already
  did. It is server-controlled text.
- `docs/reports/qa_report.md` is the only file left uncommitted by this pass.
