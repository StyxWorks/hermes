# QA / Security Report: context-aware destination validation (#151) and transport follow-ups

- **Date**: 2026-12-22
- **Scope**: `git diff origin/development...HEAD` on `feat/context-url-validator` (HEAD `640f407`).
  This covers #151 and the stacked `fix/transport-followups` work (PR #153: fixed redirect reason,
  backoff overflow, test script timeout), which had no separate QA pass.
- **Reference**: `docs/plans/current_spec.md`.
- **Verdict: PASS. No blocking findings.** No code was changed by this pass.

## 1. Gates

All `go test` and coverage runs were memory-capped (8 GB, no swap) with a test timeout.

| Gate | Result |
|---|---|
| `gofmt -l .` | PASS (empty) |
| `go build ./...`, `go vet ./...`, `staticcheck ./...` | PASS |
| `go test -count=1 ./...` and with `-race` | PASS |
| `go test -race -count=20 -shuffle=on ./transport/` | PASS |
| `scripts/test-coverage.sh` (minimum 85%) | PASS: total 95.4%, `transport` 96.1%, lowest package 87.1% |
| Docs-site sync and `zensical build --strict` (scratch copy) | PASS |
| Charon import grep (`*.go`, `go.mod`, `go.sum`) | PASS (no hits) |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`, `docs-site` excluded) | PASS: no findings |
| Grype 0.124.0 (`dir:.`, `docs-site/.venv` excluded) | PASS: no vulnerabilities |
| govulncheck v1.11.0, source mode | **No verdict locally** |
| govulncheck v1.11.0, binary mode | PASS, on a scratch binary importing `providers/all` and `transport` |
| Trivy | Not run locally |

- **govulncheck** source mode fails while loading the Go 1.27.5 standard library ("requires go1.27
  or later"). Binary mode is a weaker substitute, so check the CI job on the PR.
- **CI**: every check on PR #153 (head `28af02e`) passes, including govulncheck and Trivy. The #151
  commits have no CI run yet.
- **CodeQL**: the PR #153 run (CodeQL 2.27.7) logs no "requires newer Go version" error and shows
  type extraction for this module's packages, including `transport`. Repeat the log check on the
  #151 PR (see `CLAUDE.md`).

## 2. Review

**SSRF allow/deny: unchanged.**

- `net.LookupIP` is `DefaultResolver.LookupIPAddr` with a background context, keeping only the `IP`
  field. The new code does the same with the caller's context.
- A differential run of the `origin/development` validator against the new one over 230 scheme,
  host and `allowHTTP` combinations (IP literals, mapped and zoned addresses, loopback names,
  unresolvable names) gave identical results and error texts.
- An ended context only turns a would-be lookup into a refusal. It never allows a destination.
- Custom validators are called as before. No exported signature changed.

**Context and redirect errors.**

- With the real Go resolver, both cancellation and a deadline during the lookup return at once,
  match with `errors.Is`, and do not name the host.
- A rejected redirect reports a fixed reason. No redirect probe (HTTP/1.1 and HTTP/2, both retry
  policies) put `Location` text in an error.
- A lookup failure unrelated to the context keeps the validation error.

**Secrets.** Cancellation errors wrap only the standard context sentinel. The change adds no
logging, and the new test fixtures hold placeholders only.

**Backoff arithmetic.** `backoffDelay` matched an arbitrary-precision reference on 2,000,000 random
non-negative policies and attempts 1 to 200. Jitter addition saturates instead of wrapping. Zero
and negative delays do not produce a long wait. The retry count is still bounded by `MaxAttempts`.

**Test script.** The timeout variable is quoted and defaults to 60s.

**Tests.** Sixteen mutants on a scratch copy, fourteen detected. Both survivors are equivalent at
the public surface:

- Returning the lookup error instead of the context error: the `Wrapper` still maps it to the same
  cancellation text.
- Removing `delay > p.MaxDelay` in `backoffDelay`: the first guard already covers every
  non-negative policy.

## 3. Findings

No CRITICAL, HIGH or MEDIUM findings.

### LOW-1: the coverage script gates the total, not each package

`scripts/test-coverage.sh` says it enforces the threshold on every package, but compares only the
total (not introduced here). Every package is above 85% today.
**Remediation**: check each `coverage:` line, or correct the header comment.

### Info

- `Send` with a nil context and a host name now panics with the built-in validator, where it
  returned `net/http: nil Context` before. A nil context breaks the Go `context` contract.
- A caller's `CheckRedirect` that returns the context error after the context has ended now reports
  cancellation. The spec records this; the `Send` doc comment does not.
- #151 is addressed for the built-in validator. Supplied validators still take no context, as
  documented.
