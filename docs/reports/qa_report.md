# QA / Security Report: Apprise provider hardening (#131, #132, #133)

- **Date**: 2026-12-21
- **Scope**: `git diff development...HEAD` on `feat/apprise-hardening` (HEAD `f04d06b`):
  `providers/apprise`, `transport/{wrapper,retry}.go`, tests and docs.
- **Reference**: `docs/plans/current_spec.md`.
- **Verdict: PASS. No blocking findings.** No code was changed by this pass.

## 1. Gates

| Gate | Result |
|---|---|
| `gofmt -l .` | PASS (empty) |
| `go build ./...`, `go vet ./...`, `staticcheck ./...` | PASS |
| `go test -count=1 ./...` and `go test -race -count=1 ./...` | PASS |
| `scripts/test-coverage.sh` (minimum 85%) | PASS: total 94.9%, `providers/apprise` 99.0%, `transport` 94.1% |
| Docs-site sync and `zensical build --strict` | PASS |
| Charon import grep (`Wikid82`, `StyxWorks`, `styxworks`) | PASS (no hits) |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`) | PASS: 0 findings |
| Grype 0.124.0 (`dir:.`) | PASS with `docs-site/.venv` excluded. Without the exclusion it lists Medium/Low advisories for the local, untracked venv's `pip` |
| Trivy 0.77.0 (CI-pinned image, `fs`, vuln and secret) | PASS: 0 vulnerabilities |
| govulncheck v1.11.0, source mode | **No verdict locally** (see below) |
| govulncheck v1.11.0, binary mode | PASS: no vulnerabilities, on a scratch binary importing `providers/all` and `transport` |
| CodeQL | Not run (GitHub Actions only) |

**govulncheck.** Source mode fails while loading the Go 1.27.5 standard library ("requires go1.27
or later"), also when rebuilt with that toolchain and with a newer `golang.org/x/tools`. The cause
was not identified. The CI `govulncheck` job succeeded on the latest `development` push, so this
looks local. Binary mode is a weaker substitute. Check the CI job on the PR.

**CodeQL.** A green run is not evidence of a clean scan here. Check the `autobuild` log for
"requires newer Go version" (see `CLAUDE.md`).

## 2. Review of the change

Checked with a throwaway module outside the repository, against local test servers.

**Retry with `RetryOnlyIfUnsent`** (server hits, opt-in versus default):

| Case | Opt-in | Default |
|---|---|---|
| Handler aborts after receiving the request (HTTP/1.1, HTTP/2) | 1 | 3 |
| `Client.Timeout`, `ResponseHeaderTimeout` | 1 | 3 |
| 502 | 1 | 3 |
| 429 | 3 | 3 |
| 301, 302, 303, 307, 308 to a closed port | 1 | 3 |

An abort on a reused pooled connection was not replayed. Attempts stay bounded by
`RetryPolicy.MaxAttempts`; the opt-in only narrows what is retried, so it adds no amplification
path. The default path is unchanged. The per-attempt flags are atomics held in the request
context, and the race run is clean.

**SSRF and URL validation.** `validateDestination`, `DefaultURLValidator` and `resolveBaseURL` are
not changed. The redirect guard only gains `markRedirected`, ahead of the existing checks; redirect
targets are still re-validated.

**Payload allowlist.** `urls`, `Attach`, `tags` and a unicode-escaped `urls` key were each rejected
with zero requests made. The check runs on the decoded map and the map is re-marshalled, so the
server receives only the keys that were checked. The error names the key, not its value. A
configured `Tag` and the configured `URLs` overwrite anything rendered.

**Secrets.** The change adds no logging and no error that carries a URL, token or credential.

## 3. Findings

No CRITICAL, HIGH or MEDIUM findings.

### LOW-1 (pre-existing): a 301/302/303 is reported as success without the POST being delivered

With the default client, `POST /` answered by 302 is followed as `GET /x`; a 200 there makes
`Send` return nil. Reproduced. The body is not re-sent, so a misconfigured or redirecting Apprise
endpoint can silently drop notifications. Not introduced by this branch.
**Remediation**: in `applyRedirectGuard`, return an error when `req.Method != via[0].Method`. File
as a separate issue.

### LOW-2 (pre-existing): backoff ignores context cancellation

`waitBeforeRetry` calls `time.Sleep`, so a cancelled `Send` returns only after the delay.
Found by reading the code. **Remediation**: wait on a timer and `ctx.Done()`.

### Info

- The `RetryOnlyIfUnsent` doc comment assumes the transport does not retry requests. Go's HTTP/2
  transport can replay a request the server refused as unprocessed (`GOAWAY`, `REFUSED_STREAM`).
  That is safe by protocol; not reproduced here. The wording could say so.
- An allowed `template` object can fill `${NAME}` placeholders in a saved configuration (risk R3 in
  the spec, accepted).
- The shared-client race in `applyRedirectGuard` is filed as #135 and was not assessed.
