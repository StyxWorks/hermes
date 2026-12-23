# QA / Security Report: escape destination URL paths only once (#166)

- **Date**: 2026-12-22
- **Scope**: `git diff origin/development..HEAD` on `fix/transport-path-escaping` (HEAD `459f642`):
  `buildSafeRequestURL` and the `Request.URL` comment in `transport/wrapper.go`, its tests, pinglet
  comments, `docs/INTEGRATION.md`, `docs/providers/pinglet.md` and the spec.
- **Reference**: `docs/plans/current_spec.md`.
- **Verdict: PASS. No blocking findings.** One LOW finding and two notes. No code was changed by
  this pass.

## 1. Gates

All test runs were memory-capped (8 GB, no swap) with a test timeout. Builds, tests and scanners ran
on a `git archive` copy of HEAD, except gitleaks, which read the repository's history.

| Gate | Result |
|---|---|
| `gofmt -l .` | PASS (empty) |
| `go build ./...`, `go vet ./...`, `staticcheck ./...` | PASS |
| `go test -count=1 ./...`, and with `-race` | PASS |
| `go test -race -count=20 -shuffle=on`, `transport` and `providers/pinglet` | PASS |
| `scripts/test-coverage.sh` (minimum 85%) | PASS: total 95.8%, `transport` 96.9%, pinglet 98.8%, lowest package 87.1%; `buildSafeRequestURL` 100% |
| Docs-site sync and `zensical build --strict` | PASS |
| Charon import grep (`*.go`, `go.mod`, `go.sum`) | PASS (no hits) |
| `go.mod` / `go.sum` | Unchanged |
| govulncheck v1.11.0 (source mode, go1.27.5) | PASS: no vulnerabilities |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`) | PASS: no findings |
| Grype 0.124.0 (`dir:.`) | PASS: no vulnerabilities |
| gitleaks (the three branch commits) | PASS: no leaks |
| CodeQL 2.27.6, local, `security-and-quality` | PASS: no results |
| Trivy | **Not run**: not installed locally. Check the CI job on the PR |

**CodeQL**: the local database holds all 36 non-test Go files, including `transport/wrapper.go`, and
the build log has no Go version error. This does not stand in for CI: check the `autobuild` log on the
PR run for "requires newer Go version" (see `CLAUDE.md`).

## 2. Security review

**No way was found for the request to differ from the approved URL in scheme, host or decoded path.**

### Configured and Web Push URLs

A 40 second fuzz (about 1.7 million runs) compared the new and old `buildSafeRequestURL` on arbitrary
accepted URLs. It held that:

- scheme, host and query are the same as before;
- the path on the wire is what `net/url` gives the parsed URL, and decodes back to its `Path`;
- it starts with `/` and holds no space, control or non-ASCII byte, so it cannot break the request
  line;
- it is never longer than before, and no URL that built a request before fails to build one now.

So the decoded path sent now matches the one a validator sees after parsing the URL, which was not so
before.

For an untrusted Web Push endpoint, `%2e%2e`, `%2F` and `%0D%0A` now arrive as written instead of
double-escaped. A receiving server may decode them. The host is still limited by the `URLValidator`,
and a literal `/x/../y` was already sent as is.

### Redirects

Probes over HTTP/1.1 and HTTP/2 sent 307 targets with encoded slashes and dots, spaces, backslashes,
`//host`, bad escapes, fragments and a `token` query. Wherever a send succeeded, the URLs the validator
saw matched the request URIs received. Cross-origin, unparseable, fragment and `token` targets were
refused. `applyRedirectGuard`, retry and error sanitising are unchanged.

### Tests

The new tests fail against the old `wrapper.go` (13 rows and the redirect test). Removing the
`RawPath` copy, or the empty-path default, is also detected.

## 3. Findings

No CRITICAL, HIGH or MEDIUM findings.

### LOW-1: docs do not tell validator authors to check the parsed path

A custom `URLValidator` that enforces path rules by searching the raw string (for `..`, say) does not
match `%2e%2e`. That used to arrive as the inert `%252e%252e`; it now arrives as written. The spec
(section 4) says to check the parsed URL, but `docs/INTEGRATION.md` does not. Hosts with no path rules,
including those using `DefaultURLValidator`, are not affected.

**Remediation**: add one sentence to "Destination paths": a `URLValidator` with path rules should
parse the URL and check the decoded path, not the raw string.

### Info

- **Other newly visible encodings.** Spec section 4 names `%2F` and `%2e%2e` as things a server may now
  refuse. The same applies to `%5C` (including a literal `\`), `%00` and other encoded control bytes,
  which used to arrive as `%255C`, `%2500` and so on. It needs such a URL and a receiver that
  accepted the doubled form. No change needed beyond the existing upgrade note.
- **Not from this change** (spec section 9): a literal space in a query is still sent unescaped, and
  a `token` query key is still rejected, including on Web Push endpoints.
