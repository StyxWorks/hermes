# QA / Security Report: provider descriptions and construction checks (PR B)

- **Date**: 2026-12-24
- **Scope**: `origin/development..fd199ff` on `feat/describe-providers` (7 commits, 0 behind):
  provider descriptions, `SettingError`, settings checked at construction, the dependency test and
  docs. `fd199ff` had not been seen by the supervisor and is covered here.
- **Reference**: `docs/plans/current_spec.md` sections 4, 5, 6 and 8.
- **Verdict: PASS. No CRITICAL or HIGH findings, nothing blocking.** One MEDIUM that predates this
  branch, one LOW, and two informational items. No code was changed by this review.
- Not run: Trivy, CodeQL and GitHub Actions on this branch, and anything against a live service
  (section 4).

## 1. Findings

| # | Severity | Finding | Remediation |
|---|---|---|---|
| MEDIUM-1 | MEDIUM (predates this branch, not blocking) | `DefaultURLValidator` accepts some special-purpose addresses, among them `100.64.0.0/10` (which holds the `100.100.100.200` cloud metadata address and Tailscale), `192.0.0.192` (another metadata address), `198.18.0.0/15`, `64:ff9b::a9fe:a9fe` and `2002:a9fe:a9fe::1`. Reproduced: the validator allows each, and each of the 10 providers that take any host tries to send to `100.64.0.1`. `SECURITY.md` says the list is not complete | Add the ranges to `privateCIDRs` in `transport/validate_default.go`, or name them in `SECURITY.md`. Blocking `100.64.0.0/10` would stop self-hosted servers reached over Tailscale, so it is the maintainer's decision. Not filed by this review |
| LOW-1 | LOW | Coverage margin is thin: `providers/webpush` 85.5% (87.1% in the PR A report) and `providers/webhook` 86.4%, against a floor of 85%. Several new rejection branches are tested only from `providers/all`, which per-package coverage does not count | Add rejection tables for `Config.validate` in those two packages |
| INFO-1 | INFO | For a URL such as `https://:443`, the `webhook`, `webpush`, `telegram` and `pushover` errors say "must use http or https" although the scheme is right; the host name is what is missing | Optional: a separate "is invalid" message |
| INFO-2 | INFO | The local `govulncheck` fails to load packages unless the Go 1.27.5 toolchain is first on `PATH` with `GOTOOLCHAIN=local`. Local setup only | None in this repository |

## 2. Security review

### Descriptions

- The 13 descriptions were read against the table in spec 4.3 and the construction code. Every
  credential, and every URL that is itself a credential, is `Secret`; every server address,
  recipient, room, channel and topic is `Destination`, as are templates where a custom template can
  set a routing key (`apprise`, `discord`, `ntfy`, `pushover`, `slack`, `telegram`).
- `gotify` `base_url` keeps a query and is not `Secret`. `transport` refuses `token`, `auth`,
  `apikey` and `api_key` query parameters, so a Gotify token in the address cannot be sent.
- `Describe` and `RegisterDescription` deep-copy every slice.

### Errors never echo a value

A probe made 1,944 `New` calls (each non-object setting of every provider, with 27 malformed or
wrong-typed shapes holding a marker), then `Send` on each sender that built, with a transport that
never reaches the network. No error, at any level of its chain, held the marker. Every `New` failure
was a `*SettingError` naming its provider. The marker was never placed in a URL host name: errors of
the default validator name the host, as before.

### URL checks, SSRF and retry

- Every URL setting now needs `http` or `https` and a host name. Userinfo is rejected at
  construction by all but `discord`, `ntfy` and `webpush`, where `transport` still refuses it at
  send, as before.
- `transport/` has **no diff**, so validation, redirects and retry are unchanged. The providers'
  `transport.Request` values differ only in how `pushover` and `telegram` compute the URL, and the
  `telegram` token in that URL is now trimmed, matching the one in `Secrets`.
- 220 sends through the 10 providers that take any host, to loopback, RFC 1918, link-local,
  unspecified, unique local and IPv4-mapped literals, were all refused with no request made, with
  and without `WithAllowHTTP` (loopback left out when allowed). `discord` and `slack` refuse such a
  URL at construction. See MEDIUM-1 for the ranges not covered.

### `fd199ff`

Correct. The `Hostname()` checks reject a port-only host in every URL setting. The `ttl` range check
holds at both ends for `float64` and `int64`, on 64-bit and 32-bit. The `BREAKING CHANGE` footer of
`f1e3368` already names both, so the commit's `chore:` type loses nothing from the changelog.

### Other

- **No `github.com/Wikid82/charon` import**: zero hits in Go files, `go.mod` and `go.sum`.
- No exported signature was removed or changed. `go.mod`, `go.sum` and `providers/matrix/e2ee` are
  unchanged.
- All 13 providers have an `example_test.go`.

### Test strength

12 mutations on a scratch copy, memory-capped, were all caught: an unflagged `Secret` and
`Destination`; a skipped `CheckTypes`; each host name check reverted (provider and shared); the
`ttl` range check and the `webhook` userinfo check removed; a dropped former key; an untrimmed
`telegram` token; an undescribed config key; a plain error from a factory; and an error echoing a
value. A third-party import added to the root package fails `dependencies_test.go`. No mutation
removed a bound.

## 3. Gates

Test runs were memory-capped (8 GB, no swap) with `-timeout 60s`. Go 1.27.5.

| Gate | Result |
|---|---|
| Root: `go build`, `go vet`, `go vet -tags=integration`, `staticcheck` 2026.2.2 | PASS |
| e2ee, `GOWORK=off`: `CGO_ENABLED=0 go build`, `go vet` (both), `staticcheck` | PASS |
| `gofmt -l` on tracked Go files | PASS (empty) |
| `scripts/test-coverage.sh`, both modules | PASS |
| Coverage | root 94.8% total, lowest `providers/webpush` 85.5%; e2ee 95.7% |
| Root tests, `-count=1 -race -shuffle=on` | PASS |
| `go test -tags=integration ./...`, root | PASS |
| e2ee tests with a temporary `go.work` outside the checkout | PASS |
| `GOARCH=386`: build, and tests of every package except `providers/internal/render` | PASS |
| Docs: `sync-docs.sh`, `zensical build --strict` | PASS, no issues |
| `scripts/security/check-suppressions.sh` | PASS (0 entries) |
| `govulncheck` 1.11.0 (set up as in INFO-2), root and e2ee | PASS, no vulnerabilities |
| Semgrep 1.190.0, `p/golang` and `p/secrets`, clean export of `HEAD` | PASS, 0 findings |
| Grype 0.124.0, clean export of `HEAD` | PASS, no findings at the gate |

`providers/internal/render` does not compile its tests on 32-bit (`funcs_test.go:211`). This predates
the branch and is already filed.

## 4. Not run, and caveats

- **Trivy**: not installed locally. The `Trivy (filesystem)` job on the pull request is its first run
  for this branch.
- **CodeQL**: not run for this branch, which is not pushed. The latest `development` run succeeded
  and its `autobuild` step extracted the Hermes packages with no `requires newer Go version` error.
  Check the same on the PR run rather than trusting the green mark.
- **GitHub Actions**: the workflows were not executed; their commands were run locally. The Codecov
  upload was not run.
- **Charon**: the host changes of spec section 5 were not checked against Charon's code. Its two
  follow-ups (`classifyProviderTestFailure` and `checkNtfyTopic`) are needed with the version bump.
- **Live services**: nothing was sent to any provider.
