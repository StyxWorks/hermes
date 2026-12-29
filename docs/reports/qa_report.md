# QA / Security Report: custom request headers for the webhook provider (issue #308)

- **Date**: 2026-12-29
- **Scope**: `origin/development..6e0c5a0` on `feat/webhook-custom-headers` (4 commits), against
  `docs/plans/current_spec.md`.
- **Verdict: PASS. No blocking findings.** No Critical, High or Medium findings. Commit 3 of the
  plan (user docs and `SECURITY.md`) is still to be written and should land in the same PR.

## 1. Gates

Test runs were capped (`MemoryMax=8G`, `MemorySwapMax=0`, test timeout).

| Check | Result |
|---|---|
| `go build`, `go vet`, `staticcheck` (root and `providers/matrix/e2ee`), `gofmt -l` | clean |
| `go test ./...` | pass |
| `go test -race` on `transport`, `providers/webhook`, `internal/headerrule`, `providers/all` | pass |
| `scripts/test-coverage.sh` | pass, every package at least 85%, total 95.7% |
| Coverage of touched packages | `headerrule` 100%, `transport` 98.5%, `providers/webhook` 92.8% |
| govulncheck v1.11.0 (root and e2ee) | no vulnerabilities |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`) and gate | 0 findings |
| Grype 0.124.0 and gate | no blocking findings |
| Trivy 0.52.2 (`fs`, vuln and secret, High and Critical) | exit 0, limited (see section 5) |
| gitleaks on the 4 commits | no leaks |
| `github.com/Wikid82/charon` in Go files, `go.mod`, `go.sum` | zero hits |

The installed `govulncheck` failed to load packages ("requires go1.27 or later") with the default
`PATH`. A scratch build of the CI pin, run with the go1.27.5 toolchain first on `PATH` and
`GOTOOLCHAIN=local`, ran cleanly.

## 2. Security review

Probes ran on a scratch copy against loopback servers that end on their own.

- **Header injection:** every byte value 0 to 255 was placed in a header value and in a name.
  Control bytes in names and values are rejected, and no extra header reached the server (a `\n`
  starts a new line, which is checked by the same rules, as the plan says).
- **Deny list:** framing, hop-by-hop, encoding and cloud metadata names are rejected ignoring case,
  both by `notify.New`/`Send` and by `transport.Wrapper.Send`, before the URL validator or client
  factory is used. `Host` cannot be overridden.
- **Redirects:** with `PUT` and a custom key, 301, 302, 303 and cross-origin 307 and 308 were
  refused after one request; the other origin received nothing. A same-origin 307 loop stopped at
  10 requests and was not retried.
- **Retries:** `transport/retry.go` is unchanged. A `PUT` answered with 503 was sent 3 times
  (`MaxAttempts`) with the same method, header and body. Headers are capped at 32 and 8 KiB, so
  they add little to any amplification.
- **Credential leakage:** build-time and send errors do not quote header names or values. Transport
  and redirect errors are fixed strings. Echoed whole values, short Bearer and Basic credentials,
  cookie values and percent-encoded forms withheld the provider excerpt (exceptions: LOW-1).
- **SSRF:** `transport/validate_default.go` is unchanged. With custom headers set, private,
  link-local, IPv6 loopback, `https` loopback and `file:` destinations were still refused.
- **Allowlist:** `Request.Headers` and `sanitizeOutboundHeaders` are unchanged, so other providers
  send nothing new.
- **Examples and tests:** `Example_headers` is compiled only and uses fake credentials.

## 3. Findings

| # | Severity | Finding | Remediation |
|---|---|---|---|
| LOW-1 | LOW | A part shorter than 8 characters inside a structured value can be shown if a server echoes it alone. Reproduced with `X-Auth: Token abc def` (echo `abc`), `Authorization: Token token="q7Zq7"` (echo `q7Zq7`) and `X-Api-Key: "quoted1"` (echo `quoted1`). This needs an unusually short credential, and matches the documented limit on transformed or split secrets | State in the `SECURITY.md` text of commit 3 that only the forms listed in the `Send` doc comment are matched for short parts. No code change needed |
| INFO-1 | INFO (docs) | `docs/providers/webhook.md`, `README.md`, `docs/INTEGRATION.md`, `SECURITY.md` and `ARCHITECTURE.md` are not yet updated. The upgrade note must cover the unkeyed-literal break, the newly read `headers` and `method` keys, and masking the multiline secret | Write commit 3 before merge |
| INFO-2 | INFO | Names such as `X-HTTP-Method-Override` are allowed, so a configuration can ask a server to treat the request as another method. The configurer also chooses the URL, so this adds little | None needed |

## 4. Not repeated

The supervisor's mutation run was not repeated, as instructed. Its two findings are addressed by
`6e0c5a0`, which has tests.

## 5. Not covered

- **CodeQL was not run.** Its Go extractor has trailed this module's `go` directive (see
  `CLAUDE.md`). A green run counts only after the `autobuild` log is checked for
  `requires newer Go version`.
- **Trivy:** the local version is older than the CI pin and reported no language files scanned, so
  its pass says nothing about Go dependencies. govulncheck and Grype cover them.
- **`scripts/security/check-suppressions.sh`** did not run: it needs mikefarah `yq`, and the local
  `yq` is a different program. The branch does not change the ignore files.
- GitHub Actions on this branch, cloud scanners and live endpoints.
