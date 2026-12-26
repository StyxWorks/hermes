# QA / Security Report: Trigv provider

- **Date**: 2026-12-26
- **Scope**: `f14af5e..3580984` on `feat/trigv-provider` (3 commits): `transport` allows `Accept`
  (`5678a8a`), the `providers/trigv` sender (`92d9217`), registration, description and
  `providers/all` (`3580984`). Plan: `docs/plans/current_spec.md`.
- **Verdict: PASS. Nothing blocking.** No CRITICAL, HIGH or MEDIUM finding. Two LOW items, both
  already recorded in the plan as known limitations, and some informational ones. Only this report
  was changed.
- Documentation (commit 4) is written after this review and is not covered.
- Not run: Trivy (not installed), GitHub Actions on this branch (so no SARIF or Codecov upload) and
  anything against the real Trigv service (section 5).

## 1. Blocking findings

None.

## 2. Non-blocking findings

| # | Severity | Finding | Remediation |
|---|---|---|---|
| LOW-1 | LOW | `Retry-After` is ignored. Against a fake 429 or 503 asking for 60 s, `Send` made 3 requests in under 1 s and failed. Bounded, but the retries are wasted and may count towards Trigv's 60 per minute (not documented either way) | Accepted by the plan (section 3.7). State it in the commit 4 docs. Honouring `Retry-After` would be a separate transport change |
| LOW-2 | LOW | `Send` can fail for a delivered push, and calling it again uses a new idempotency key, so it pushes twice. Reproduced: a client timeout after the 202 headers gives `read response body: request timed out` after one attempt. A 409 (not retried) after an ambiguous attempt has the same effect | Accepted by the plan; the `Send` doc comment says so. State it in the commit 4 docs |
| INFO-1 | INFO | An API key with CR, LF or NUL inside it passes `validate` and `Send` fails with `outbound request failed: connection failed`. Nothing reaches the server and the key is not shown, but the message does not point at the key | Optional: reject such characters in `validate` with a `SettingError`, as some providers do. The plan chose not to check the key format |
| INFO-2 | INFO | No repository test shows that a followed same-origin 307/308 keeps `Accept`. It does (section 3) | Optional: add one case to `transport/wrapper_test.go` |
| INFO-3 | INFO (outside this branch) | CI CodeQL now extracts the Go code: run `51941125227` on `development` used CodeQL 2.27.7, scanned 77 of 196 Go files and logged no `requires newer Go version`. The "known gap" text in `CLAUDE.md` and `codeql.yml` looks outdated. This branch has not been scanned by CI yet | Maintainer: check the run for the PR, then update the note |
| INFO-4 | INFO (local machine) | `.claude/worktrees/test-memory-guard` is a leftover worktree that local path-based scanners also read. The system Go is 1.26.8, and `govulncheck` fails to load packages unless the 1.27.5 toolchain is first on `PATH` | Maintainer: remove the worktree when it is no longer needed |

## 3. Security review

Probes ran on a scratch copy, memory-capped, against fake or loopback servers only.

### SSRF and URL validation

- With the default validator, `base_url` set to loopback, private, link-local, unique local,
  IPv4-mapped, `0.0.0.0`, the `100.100.100.200` metadata address, `localhost` or any `http` URL:
  rejected, no request made (15 forms).
- `base_url` with userinfo, query, fragment (empty ones too), no host or another scheme is rejected
  offline, and the error holds no value.

### Redirects and the `Accept` header

- 301, 302 and 303: one request, refused. This covers the HTML redirect Trigv can answer with when
  `Accept` is missing.
- Same-origin 307 and 308: followed with the same method, body (so the same idempotency key),
  `Accept` and `Authorization`. An endless loop stopped at 10 requests and was not retried.
- Cross-origin 302, 307 and 308: not followed, `Authorization` not sent (repository test).
- The only transport change is `accept` in the allowlist, plus its doc comment. No default is added.
  A direct `Wrapper.Send` caller's `Accept` is now sent; the commit message says so. All ten names
  in the `README.md` list match the code.

### Secrets

- The key goes only in `Authorization: Bearer` and in `Request.Secrets`. It is in no URL, and the
  provider logs nothing.
- Not found in errors for: 4xx bodies echoing the whole key or parts of it, transport errors,
  validator rejection, a failed body read, or unusable keys.
- Trigv's expected messages ("Channel not found.", length limits) still reach the caller. The limits
  of redaction in `SECURITY.md` apply.
- Examples and tests use fake keys. `gitleaks` on the three commits: no leaks.

### Retry, timeout and duplicate pushes

- At most 3 requests per `Send` by default for 429 and 5xx; 409 and other 4xx get one.
- A timeout before the response headers was retried 3 times with the same key. After the headers it
  was not retried (LOW-2).
- A template cannot set the idempotency key or the channel.

### Template handling

- Built-ins encode every value with `toJSON`. Rendering keeps the shared size, step and time limits.
- A bounded 45 s fuzz (about 155,000 executions) of template, title and body found no payload
  without the configured channel, a fresh 26-character key and a non-blank string title, or with
  `message` left in it. No panic.

### Other

- **No `github.com/Wikid82/charon` import**: zero hits in Go files, `go.mod` and `go.sum`.
- No change to `go.mod` or `go.sum`, and no existing exported signature changed.

## 4. Test strength

17 mutations of `trigv.go` and the allowlist on a scratch copy, memory-capped: all caught. None
removed a redirect, retry, size or time limit. Trigv tests also passed 20 times shuffled.

## 5. Gates

Test runs were memory-capped (8 GB, no swap) with a test timeout. Go 1.27.5.

| Gate | Result |
|---|---|
| `go build`, `go vet` (also `-tags=integration`), `staticcheck` 2026.2.2, `gofmt` | clean |
| Nested `e2ee` module: build (`CGO_ENABLED=0`), vet (also integration), staticcheck, `GOWORK=off` | clean |
| `GOARCH=386 go vet`, both modules, with and without `-tags=integration` | clean |
| `scripts/test-coverage.sh` (uncached) | pass. `providers/trigv` 96.4%, `transport` 98.5%, root total 94.9%, `e2ee` 95.7%, lowest `webpush` 85.5% |
| `go test -tags=integration ./...` | pass |
| `e2ee` tests against this root (temporary `go.work`) | pass |
| `go test -race` on `transport`, `providers/trigv`, `providers/all` (extra) | pass |
| `check-suppressions.sh` | 0 entries |
| `govulncheck` v1.11.0, root and `e2ee` | no vulnerabilities (with the 1.27.5 toolchain on `PATH`, INFO-4) |
| Semgrep 1.190.0, `p/golang` and `p/secrets`, and its gate | 0 findings, 157 files |
| Grype 0.124.0 and its gate | pass. 6 Medium/Low, all `pip` in the untracked `docs-site/.venv` |
| CodeQL 2.27.6 local, `go`, security-and-quality, and its gate | 0 results, `trigv` sources included |
| `actionlint` (extra) | clean |
| Docs site `sync-docs.sh`, `zensical build --strict` (scratch copy) | pass |

**Not run or not verified**

- **Trivy**: not installed locally.
- CI itself on this branch. Semgrep ran from the local binary, not the pinned image.
- Cloud scanners (Aikido, Semgrep platform): they would upload repository code.
- Live Trigv behaviour: the success path, JSON errors with `Accept`, how the 120, 255 and 1000
  limits are counted, and idempotency handling. The plan's section 7 recommends a live test before
  release.
