# QA / Security Report: blocked address gaps in the built-in URL check

- **Date**: 2026-12-24
- **Scope**: `origin/development..7670f2a` on `fix/blocked-address-gaps` (1 commit, 0 behind):
  `transport/validate_default.go`, its new test file, `SECURITY.md` and `README.md`.
- **Verdict: PASS. Nothing blocking.** No CRITICAL, HIGH or MEDIUM finding, and no bypass of the new
  rules found. Two LOW items and two informational ones. No code was changed by this review.
- Not run: GitHub Actions itself (and so no SARIF or Codecov upload), and anything against a live
  service. Some scanners differ slightly from CI (section 4).

## 1. Findings

| # | Severity | Finding | Remediation |
|---|---|---|---|
| LOW-1 | LOW | On a network whose DNS64 uses the local-use prefix `64:ff9b:1::/48`, an IPv4-only public host resolves to its public A record plus a synthesized address in that prefix. One disallowed address rejects the whole name, so the default validator refuses every such host. Reproduced with a stubbed resolver. This follows from the approved block, but no document says so | Add a sentence to `SECURITY.md`: such hosts need their own `WithURLValidator` |
| LOW-2 | LOW | Two boundaries are untested. Widening `64:ff9b:1::/48` to `64:ff9b::/47`, or the NAT64 `/96` to `/80`, leaves the `transport` tests passing | Add `{"just past NAT64 /96", "64:ff9b::1:a9fe:a9fe"}` to `allowedAddresses`. Checked on a scratch copy: it passes as is and fails under both changes |
| INFO-1 | INFO | With the cgo resolver, `https://168.063.129.016` is accepted: leading zeros are read as octal, so it means `168.51.129.14`. The dialer connects to that same address, so it is not a way to reach `168.63.129.16` | None |
| INFO-2 | INFO (predates this branch) | Other special-purpose ranges are still allowed, for example `198.18.0.0/15`. `SECURITY.md` says the list is not complete. The rest of the previous report's MEDIUM-1 is closed here, or left open by decision (`100.64.0.0/10`) | None needed |

## 2. Security review

### Bypass attempts

- **Spellings**: 101 host forms of the blocked addresses, with and without a port, over `https` and
  `http`, with `allowHTTP` on and off, sent through `Wrapper.Send` with the real `net/http` dialer and
  both the Go and cgo resolvers. The forms included decimal, hex, octal and short IPv4, trailing dot,
  full-width digits, ideographic dots, percent escapes, userinfo tricks, IPv4-mapped, NAT64, 6to4 and
  local-use forms, upper case and expanded IPv6, and zones. The dialer hook aborts before `connect`,
  so nothing was sent. No blocked address was ever dialled.
- **Resolved versus literal**: both paths apply the same check. One blocked address among several
  still rejects the name.
- **`allowHTTP`**: loopback inside NAT64 or 6to4 is rejected. `localhost` and real loopback literals
  still work.
- **Redirects**: `307`, `308` and `302` to each kind of blocked target made one request only. A
  same-host redirect whose name then resolves to a blocked address was refused, in both `Send` and
  `Wrapper.HTTPClient`. Stub servers stopped on their own.

### Nothing else newly rejected

About 23.7 million addresses (samples across IPv4 and their NAT64 and 6to4 forms, bit flips at the
prefix edges, random IPv6) were compared with `origin/development` and with a separate model of the
design. All matched. Newly rejected: the three cloud addresses (also mapped, NAT64 and 6to4), NAT64
and 6to4 addresses carrying a blocked IPv4, and `64:ff9b:1::/48`. Nothing is newly allowed. NAT64
and 6to4 forms of public addresses, and of the rest of `100.64.0.0/10`, still work.

### Documentation

The statements in `SECURITY.md`, `README.md` and the `DefaultURLValidator` doc comment match the
code, including what is not recognized (other NAT64 prefixes, `::/96`, Teredo). The README link to
`SECURITY.md#scope` is rewritten correctly for the docs site, which builds with `--strict`.

### Retry and API

- `retry.go`, `wrapper.go`, `client.go`, `client_executor.go`, `go.mod` and `go.sum` have no diff.
- `go doc -all` of every non-internal package of the root module differs from `origin/development`
  only in the `DefaultURLValidator` comment.
- **No `github.com/Wikid82/charon` import**: zero hits in Go files, `go.mod` and `go.sum`.

## 3. Test strength

15 mutations on a scratch copy, memory-capped: 12 caught. Two survivors are LOW-2. The third
(dropping the early return for an embedded address and falling through to the same checks) behaves
identically, so no test can catch it. No mutation removed a bound.

## 4. Gates

Test runs were memory-capped (8 GB, no swap) with `-timeout 60s`. Go 1.27.5.

| Gate | Result |
|---|---|
| `go build`, `go vet`, `staticcheck`, `gofmt` | clean |
| Nested `e2ee` module: build, vet (also `-tags=integration`), staticcheck with `GOWORK=off` | clean |
| `scripts/test-coverage.sh` (uncached) | pass. `transport` 98.5%, root total 94.8%, `e2ee` 95.7%, lowest `webpush` 85.5% (unchanged) |
| `go test -tags=integration ./...` | pass |
| `e2ee` tests against this root (temporary `go.work`) | pass |
| `go test -race ./transport/...` (extra) | pass |
| `check-suppressions.sh` | 0 entries |
| govulncheck v1.11.0, root and `e2ee` | no vulnerabilities |
| Semgrep 1.190.0, `p/golang` and `p/secrets`, and its gate | 0 findings |
| Grype 0.124.0 and its gate | no blocking findings |
| Trivy 0.77.0 (pinned image, signature verified), and its gate | no vulnerabilities or secrets |
| CodeQL, `go`, `security-and-quality` | 0 results over 67 files, including `validate_default.go`; no extraction error |
| gitleaks (not a CI gate) | 6 hits in test fixtures, the same six on `origin/development`; none in the new commit |
| Docs site: `sync-docs.sh`, `zensical build --strict` | pass |

Differences from CI: Semgrep ran from the local binary, not the pinned image. The local cosign needed
`--new-bundle-format=true` to read Trivy's signature. CodeQL ran locally (CLI 2.27.6, `go-queries`
1.6.9) on the root module, which may not match the bundle CI uses; the CI extractor gap described in
`CLAUDE.md` still applies to the run on GitHub, so check its `autobuild` log before counting it.
