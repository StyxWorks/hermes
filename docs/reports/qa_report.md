# QA / Security Report: align the server address setting names

- **Date**: 2026-12-24
- **Scope**: `origin/development..f65e07a` on `feat/align-setting-names`: Gotify `url` to
  `base_url`, Matrix `homeserver_url` to `base_url`, rejection of the old keys, the e2ee module pin,
  and `bump-minor-pre-major` in release-please.
- **Reference**: `docs/plans/current_spec.md`.
- **Verdict: PASS. No CRITICAL, HIGH or MEDIUM findings.** No code was changed by this review.
- Trivy was not run (see section 4). Nothing was sent to a live Gotify or Matrix server.

## 1. Findings

No blocking findings. The items below are informational.

| # | Item | Remediation |
|---|---|---|
| INFO-1 | A nonsense IPv6 zone such as `https://[::%25a1é;]` passes `gotify`'s own checks but is rebuilt into a URL that does not parse. It fails closed: `invalid destination URL`, nothing sent. Matrix builds the origin the same way (read in the code, not probed) | None needed |
| INFO-2 | The changelog will carry only the two `BREAKING CHANGE` footers. Spec section 3.4 also lists that an empty fragment (`.../message#`) is now rejected and that a custom `URLValidator` now sees the resolved URL, including `/message` | Optionally mention both in the release notes |
| INFO-3 | `go mod tidy -diff` on the root reports `go.sum` differences. This branch does not change `go.mod` or `go.sum` (both match `origin/development`), and no CI gate runs the command | Handle separately |
| INFO-4 | The CodeQL "known gap" in `CLAUDE.md` and `codeql.yml` looks out of date: see section 4 | Confirm on the PR run, then update both |
| INFO-5 | With the system `go` (1.26.8) switching toolchain automatically, the local `govulncheck` fails to load packages. It passes with Go 1.27.5 first on `PATH`. Local setup only | None in this repository |

## 2. Security review

### Gotify URL building (`messageURL`)

- **SSRF validation still applies to the resolved URL.** `messageURL` only builds a string. The
  `transport.Wrapper` query-key check and `URLValidator` run on the result, and that same string is
  dispatched. `transport/` is unchanged by this branch.
- Probed through `Send` with the default validator, with no request made in any case: plain HTTP,
  loopback, `localhost`, link-local (including `169.254.169.254`), RFC 1918, IPv4-mapped loopback,
  IPv6 ULA, `0.0.0.0`, non-HTTP schemes, userinfo, a backslash host trick, a fragment, scheme-less
  and host-less forms, bad escapes and ports, and `token`, `auth`, `apikey` and `api_key` query keys
  (also upper case, percent-encoded and after `;`).
- **The origin is not altered.** Over a table of scheme, host, path and query combinations and
  300,000 bounded random inputs, every parsable result kept the scheme, host name, port and query of
  the input, had no userinfo or fragment, and ended in a `message` segment. The one exception to
  "parsable" is INFO-1.
- **Redirects** (fake transport): 307 cross-origin, 308 to link-local, 307 to plain HTTP, 301, 302
  and a redirect adding `?token=` were refused after one request. A same-origin 307 loop stopped
  after 10 requests.
- **No URL or token in errors.** A marker placed in the path, query, userinfo and token did not
  appear in any error from these probes, including when the provider's response echoed it back.
  `messageURL` errors are fixed strings and the parse error is not wrapped.
- `?token=` support was not added, as decided.

### Retry behaviour

Unchanged. `Send` builds the same `transport.Request` fields apart from the URL value. Probed:
200, 400 and 401 made one request; 429, 500 and a network error made three, each with the same URL,
method and `X-Gotify-Key`.

### Old keys, Matrix, e2ee

- Both factories reject the old key whenever it is present, with a fixed message holding no value.
- Matrix URL handling is unchanged apart from names and error text.
- The e2ee pin `v0.9.1-0.20261224155056-cc8e8b2a623d` resolves through the module proxy with sums
  matching `go.sum`, and commit `cc8e8b2` is on the pushed branch.
- The released `providers/matrix/e2ee/v0.1.0` library code compiles against this root.
- The token now goes to `<path>/message` on the same origin as before.

### Test strength

12 mutations on a scratch clone were all caught: removing each of the userinfo, fragment, scheme and
host checks; quoting the input in an error; dropping `/message`; using the unescaped path; trimming
one slash only; dropping the query; concatenating the origin; and disabling each old-key rejection.

## 3. Gates

Test runs were memory-capped (8 GB, no swap) with `-timeout 60s`.

| Gate | Result |
|---|---|
| Root: `go build`, `go vet`, `go vet -tags=integration`, `staticcheck` | PASS |
| e2ee, `GOWORK=off`: `CGO_ENABLED=0 go build`, `go vet` (both), `staticcheck` | PASS |
| `gofmt -l` on tracked Go files | PASS (empty) |
| `scripts/test-coverage.sh`, both modules | PASS |
| Coverage | root 96.8% total, lowest `providers/webpush` 87.1%, `gotify` 100%, `matrix` 98.3%; e2ee 95.7% |
| `go test -tags=integration ./...`, root | PASS |
| e2ee tests, `GOWORK=off` | PASS |
| e2ee tests with a temporary `go.work` outside the checkout | PASS; confirmed it used this checkout |
| e2ee homeserver integration test | **Skipped**: no homeserver configured |
| `-race -shuffle=on -count=3`: `gotify`, `matrix`, `providers/all`, `transport` | PASS |
| `-race`, e2ee (extra, not in CI) | PASS in batches of 8 tests (101 tests). The whole package in one run exceeds 60s under `-race` |
| `go mod verify` both modules, `go mod tidy -diff` e2ee | PASS |
| Docs: `sync-docs.sh` and `zensical build --strict` (scratch clone) | PASS |
| `release-please-config.json` parses | PASS |
| Charon import grep (Go files, `go.mod`, `go.sum`) | PASS (no hits) |
| Old names | Only rejection code, its tests, rename notes, generated changelogs, plan and reports, and the `HomeserverURL` request fields the spec keeps |

## 4. Scanners

| Scanner | Result |
|---|---|
| `govulncheck` v1.11.0, root and e2ee | PASS: no vulnerabilities (see INFO-5) |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`) and its CI gate | PASS: 0 findings. The default ignore list skips test files |
| Grype 0.124.0 (`dir:.`) and its CI gate | PASS: no blocking findings |
| `check-suppressions.sh` | PASS: 0 entries |
| gitleaks (`origin/development..HEAD`) | PASS: no leaks |
| actionlint | PASS |
| CodeQL, local CLI 2.27.6, `security-and-quality`, root module, and the findings gate | PASS: 0 results. The database contains the changed `gotify` and `matrix` files |
| **Trivy** | **Not run**: not installed and no local image |

CodeQL: the latest CI run on `development` (run 51618080695, CLI 2.27.7) logged extraction of the
`gotify` files. The only `requires newer Go version` text in its log is the workflow's own reminder.
That run is not of this branch, so check the `autobuild` log of the PR run too.

Also not reproduced locally: SARIF uploads, the cosign verification of scanner downloads, the Codecov
upload, and release-please itself (the 0.10.0 result is from reading its config and documented rule).

## 5. Before and after merging

1. Three commits (`4b6b8fc`, `ffc17fd`, `f65e07a`) are not pushed yet.
2. Merge with a merge commit, never squash or rebase: the e2ee pin names commit `cc8e8b2`.
3. Title the feature PR `chore:`, as in spec section 6. Checked per commit: neither `!` commit
   touches the e2ee module, and the only commit that does is `chore:` and touches nothing else.
4. The release PR should propose 0.10.0 for the root and nothing for e2ee.
5. After the tag, move the e2ee pin to `v0.10.0`.
