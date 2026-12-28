# QA / Security Report: status 101 is handled without reading the body

- **Date**: 2026-12-28
- **Scope**: `2c3cf65..9418528` on `fix/response-handling` (3 commits):
  - `2020560`: `transport.Wrapper.Send` reports status 101 without reading the body.
  - `12d3090`: the client from `Wrapper.HTTPClient` returns an empty body for status 101.
  - `9418528`: documentation.
- **Verdict: PASS. Nothing blocking.** Two informational items. Only this report was changed by QA.
- Not run: CodeQL, Trivy, GitHub Actions on this branch, cloud scanners and live providers (section 6).

## 1. The change

The body of a `101 Switching Protocols` reply is the raw connection, and neither the context nor the
client timeout interrupts reading it. `Send` used to wait for the server and report success. It now
closes the body unread and returns `provider returned status 101`, without a retry. The client from
`Wrapper.HTTPClient` now closes it and returns the status with an empty body.

**Affected module:** `providers/matrix/e2ee` pins hermes v0.13.0, which does not have this fix. It
gets the fix only with a version bump of hermes: in its own `go.mod`, or in the host's, because a Go
build uses the highest version required.

## 2. Findings

None blocking.

| # | Severity | Finding | Remediation |
|---|---|---|---|
| INFO-1 | INFO | `providers/matrix/e2ee/go.mod` still requires hermes v0.13.0 (see section 1) | Bump it once a release with the fix is out |
| INFO-2 | INFO (docs) | The "Upgrading" list in `docs/INTEGRATION.md` gives the change for `Send`, but not that a client from `Wrapper.HTTPClient` now returns an empty body for a 101. The `HTTPClient` doc comment does say so | Optional: add it to the list |

## 3. Verification

Checked on a scratch copy, over loopback connections with a server that ends by itself, before and
after the change:

- `Send` returns the status error without waiting, with a `ctx` deadline and with a client timeout.
  It makes one request, or two when the 101 follows a redirect or a retried 503.
- The client from `HTTPClient` returns without waiting, with status 101 and an empty body. A 101
  marked with an unsupported `Content-Encoding` still fails, as documented.
- Other replies behave as before: a 200 after an informational response, a 200 whose body stalls, and
  a server that sends no final status.
- The check comes before the body is read, so no part of the body reaches a result or an error.
- URL validation, redirect rules, the retry policy and the 1 MiB read cap are unchanged.

**Each commit on its own:** all three build, pass vet (also `-tags=integration`) and staticcheck, and
pass `go test ./...`.

**Test strength:** 7 mutations on a scratch copy (check removed, body not closed, success returned,
retry added, body not replaced), all caught. The new tests also passed 20 times shuffled.

## 4. Documentation and doc comments

The changed text in `README.md`, `docs/INTEGRATION.md`, `docs/providers/trigv.md` and the doc comments
of `Send` and `HTTPClient` matches the code.

## 5. API and imports

- No exported identifier or signature changed. The `go doc` difference is comments only.
- **No `github.com/Wikid82/charon` import**: zero hits in Go files, `go.mod` and `go.sum`. `go.mod`
  and `go.sum` are unchanged.

## 6. Gates

All run at `9418528`. Test runs were memory-capped (8 GB, no swap) with a test timeout. Go 1.27.5.

| Gate | Result |
|---|---|
| `gofmt`, `go build`, `go vet` (also `-tags=integration`), `staticcheck` 2026.2.2 | clean |
| `go test ./...` | pass |
| `go test -race` on `transport` | pass |
| `go test -tags=integration ./...` | pass |
| `scripts/test-coverage.sh` (uncached) | pass. `transport` 98.4%, root total 94.9%, `e2ee` 95.7%, lowest `webpush` 85.5% |
| `e2ee` with `GOWORK=off`: build (`CGO_ENABLED=0`), vet (also integration), staticcheck, tests | pass |
| `e2ee` tests against this root (temporary `go.work`) | pass |
| `GOARCH=386 go vet`, both modules, with and without `-tags=integration` | clean |
| `check-suppressions.sh` | pass |
| `govulncheck` v1.11.0, root and `e2ee` | no vulnerabilities |
| Semgrep 1.190.0, `p/golang` and `p/secrets`, and its gate | 0 findings, 159 files |
| Grype 0.124.0 and its gate | 0 matches |
| `gitleaks` on the three commits | no leaks |
| `sync-docs.sh`, `zensical build --strict` | pass |

The scanners ran on a clean clone of the branch.

**Not run or not verified**

- **CodeQL**: not run for this change.
- **Trivy**: not installed locally.
- CI on this branch, so no SARIF or Codecov upload. Semgrep ran from the local binary, not the pinned
  image.
- Cloud scanners (Aikido, Semgrep platform): they would upload repository code.
- Live providers.
