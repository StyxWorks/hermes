# QA / Security Report: Notifiarr provider

- **Date**: 2026-12-22
- **Scope**: `git diff 73813e4 52ed321` on `feat/notifiarr-provider`: `providers/notifiarr`, its
  registration in `providers/all`, and the documentation.
- **Reference**: `docs/plans/current_spec.md`.
- **Verdict: PASS. No blocking findings.** Two LOW findings and some notes. No code was changed by
  this pass. Both LOW findings were fixed afterwards (documentation and a doc comment only).
- **Nothing was tested against a live Notifiarr account.** Every result below comes from fake HTTP
  transports and from reading the code. See section 4.

## 1. Gates

All test runs were memory-capped (8 GB, no swap) with a test timeout. No test or probe sent a request
over the network.

| Gate | Result |
|---|---|
| `go build ./...`, `go vet ./...`, `staticcheck ./...` | PASS |
| `gofmt -l .` | PASS (empty) |
| `go test -count=1 ./...` | PASS |
| `go test -race -count=20`, `providers/notifiarr` and `providers/all` | PASS |
| Coverage, touched packages (minimum 85%) | PASS: `providers/notifiarr` 99.1%, root 100%, `providers/all` has no statements |
| `scripts/test-coverage.sh` | PASS: total 96.1%. Lowest package in the module 87.1% (`providers/webpush`) |
| Charon import grep | PASS (no hits) |
| `transport/`, `go.mod`, `go.sum`, `sender.go`, `factory.go` | Unchanged |
| Docs sync and `zensical build --strict` | PASS |
| govulncheck v1.11.0 | PASS: no vulnerabilities |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`) | PASS: no findings |
| Grype 0.124.0 (`dir:.`) and `scan-gate.sh` | PASS: no vulnerabilities |
| CodeQL 2.27.6, local, `security-and-quality` | PASS: no results |
| `check-suppressions.sh` | PASS: no suppressions on file |
| gitleaks (the five branch commits) | 2 hits, both false positives: made-up API keys in `notifiarr_test.go` |
| golangci-lint with `gosec`, the two touched packages | 3 `G101` hits, all false positives: the URL path constant and two made-up test values |
| Trivy | **Not run**: not installed locally. Check the CI job on the PR |

gitleaks and gosec are not part of CI. Semgrep, Grype, govulncheck and CodeQL ran on a `git archive`
copy of HEAD or on the module itself; Semgrep skips test files by default, as in CI.

- **govulncheck** failed to load packages while the system Go (1.26.8) was first on `PATH`. It passed
  with the go1.27.5 toolchain first on `PATH`. This is a local setup matter.
- **CodeQL**: the local database holds all 38 non-test Go files, including both Notifiarr files, and
  the build log has no Go version error. CI was not checked by this pass: read the `autobuild` log on
  the PR run for "requires newer Go version" (see `CLAUDE.md`) before trusting a green result.

### Acceptance criteria (spec section 8)

| Criterion | Result |
|---|---|
| Build, vet, staticcheck clean; `gofmt -l` empty | Met |
| Tests pass; at least 85% per touched package | Met |
| Every new exported identifier has a doc comment | Met (see LOW-2 for one wording) |
| No Charon import; `go.mod`, `go.sum`, `transport/` unchanged | Met |
| `notify.New("notifiarr", ...)` works with `providers/all` | Met |
| Snowflake IDs reach the wire digit for digit | Met |
| No error contains the key's first 8 characters (limits in D5) | Met, within the D5 limits |
| Docs build passes and every Phase 4 file is updated | Met |

The spec asks the maintainer to approve the `CLAUDE.md` and `GEMINI.md` edits. The maintainer
approved them with the plan.

## 2. Security review

### BaseURL and path building

- With the default validator and HTTPS only, loopback, link-local (including `169.254.169.254`),
  RFC 1918, IPv6 ULA, IPv4-mapped loopback and `0.0.0.0` destinations were refused with no request
  made, as were `http`, `ftp` and scheme-less URLs.
- With `WithAllowHTTP(true)`, loopback literals and public `http` addresses are accepted, as that
  option documents. The other private ranges stay refused.
- Userinfo, a query, a fragment, a bare `?` or `#`, opaque and hostless URLs are refused by the
  provider. Encoded `%2F`, `%3F` and `%23` in a base path stay encoded, so none of them moves the key
  out of the path.
- The key pattern admits only letters, digits, `_` and `-`, so the key cannot change the path.
- The channel ID and color are validated before they are written into the JSON.

### Payload

- A title or body full of quotes and braces stayed a string: the built-ins use `toJSON`.
- A template cannot add or override the destination: `ids`, `IDS`, a long-s spelling and duplicate
  `discord` keys all ended with only the configured channel.
- The custom-template example in `docs/providers/notifiarr.md` runs and produces the expected payload.

### Redirects, retries and timeouts

| Case | Requests | Result |
|---|---|---|
| 301, 302, 303 | 1 | Refused |
| 307/308 to another host, port or down to `http` | 1 | Refused, nothing sent to the target |
| 307 loop on the same origin | 10 | Stops |
| Unparseable `Location`, or one with a `token` query | 1 | Refused |
| 429 on every attempt (3 configured) | 3 | Error |
| 503, or a transport timeout | 1 | Error, not retried |

`RetryOnlyIfUnsent` is set, so one `Send` cannot be turned into repeated posts by a failing server,
and the attempt count stays bounded by the host's `RetryPolicy`. `Retry-After` is not read. No error
in the redirect cases contained the key. Cancelled and expired contexts still match with `errors.Is`.

### Response handling

Request (256 KiB) and response (1 MiB) caps apply. An oversized response is an error. The rejection
error is a fixed string that quotes nothing from the server. Deeply nested or non-JSON bodies on a 2xx
count as success, as D13 says.

### Key redaction

Returned errors are cut where the key's first 8 characters appear, in any ASCII case. The limits in
D5 are real and were reproduced:

- a response that echoes only a later part of the key is not detected;
- an error matching a context sentinel is not redacted. Through the public seams this was reproduced
  with a response body whose read error both wraps `context.DeadlineExceeded` and quotes the URL, which
  takes a host-supplied transport. The same read error without the sentinel was redacted.

The key is in the URL path, so the host's `URLValidator`, client transport and any TLS-terminating
proxy see it. This is documented. `Config` has no redacting `String` method; its comment says not to
print it.

### Tests

On a scratch copy, 14 deliberate breakages were each caught by a test: retry restriction, redaction,
the ASCII-only case folding, the context exemption, the key, channel and color patterns, the userinfo,
bare `?` and bare `#` checks, the top-level allowlist, `ids` case variants, the required-text check and
the rejection check.

## 3. Findings

No CRITICAL, HIGH or MEDIUM findings. LOW-1 and LOW-2 are fixed in the commit after `52ed321`.

### LOW-1: docs do not say that an `http` BaseURL sends the key unencrypted

With `WithAllowHTTP(true)`, a plain `http` `BaseURL` is accepted and the key crosses the network in
clear text. `docs/providers/notifiarr.md` says which option such a URL needs, but not this.

**Remediation**: add one sentence to "Notes / caveats": over `http` the key is readable by anyone on
the path, so use it only for a test server or a trusted local proxy.

### LOW-2: the `APIKey` comment states the redaction guarantee without its exception

The comment on `Config.APIKey` says returned errors "never contain its first 8 characters". Errors
matching a context sentinel are passed through (D5). The provider page says so; the doc comment, which
is what `go doc` shows, does not.

**Remediation**: add "except in errors matching `context.Canceled` or `context.DeadlineExceeded`" to
that comment, and point to the provider page for the other limits.

### Info

- A 2xx body with `"Result"` (capital R) set to `"error"` counts as success: the field name is matched
  exactly. This follows D13; the live test should show the real spelling.
- The channel pattern accepts 20-digit values above the `uint64` range. The server is left to reject
  them.

## 4. Not verified: needs a real Notifiarr account

Nothing here was run against notifiarr.com. These questions from spec section 9 are all still open:

| Open question | If the assumption is wrong |
|---|---|
| Is a minimal payload accepted and posted? | The built-ins need fixing |
| Which key is needed, what is its format, must the integration be enabled? | D4 and the docs need changing |
| Status and body for a bad key, bad channel or missing field; does a 2xx failure carry `result`? | D13 may miss failures or misreport them |
| Is the success word `"success"`, or `result` absent? | **Delivered messages are reported as errors, and a re-send posts twice. Fix before release** |
| Do channel and ping IDs sent as JSON numbers arrive intact? | The encoding needs changing |
| Does the request work without an `Accept` header? | `transport` would need to allow `Accept` |
| Is the push preview useful without `content`? | Consider setting `content` |
| Does omitting `update` and `event` post a new message each time? | Send `"update": false` |
| Rate limit, 429 behaviour and `Retry-After` | Document them |
| Are over-limit titles, descriptions or fields rejected or cut? | Document it |
| Is the response time within the 10 s default timeout? | Document a longer timeout |
| Can `color` and `ping` be left out? | The built-ins need changing |

A live smoke test is recommended before this reaches a release, above all for the success word. The PR
should say which rows were checked.
