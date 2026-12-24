# QA / Security Report: Matrix provider and `PUT` requests

- **Date**: 2026-12-23
- **Scope**: `git diff development...HEAD` (`7dcd4c7..d0a1520`) on `feat/matrix-provider`, draft PR
  #200: `providers/matrix`, its registration in `providers/all`, and `transport.Request.Method`.
- **Reference**: `docs/plans/current_spec.md`.
- **Verdict: PASS. No blocking findings.** One LOW finding and some notes. No code was changed by
  this pass.
- **Nothing was tested against a live homeserver.** Results come from fake transports, loopback
  `httptest` servers and reading the code. See section 4.
- The documentation commit comes after this review and was not reviewed.

## 1. Gates

All test runs were memory-capped (8 GB, no swap) with a test timeout, on a `git archive` copy of
HEAD. No test or probe sent a notification off this machine.

| Gate | Result |
|---|---|
| `go build ./...` | PASS |
| `go vet ./...`, `staticcheck ./...`, both also with `-tags=integration` | PASS |
| `gofmt -l .` | PASS (empty) |
| `go test -count=1 ./...`, and again with `-tags=integration` | PASS |
| `go test -race`: `providers/matrix` and `providers/all` (20 runs), `transport` (5 runs) | PASS |
| `scripts/test-coverage.sh` | PASS: total 96.6% |
| Coverage, touched packages (minimum 85%) | `providers/matrix` 98.7%, `transport` 97.9%, `providers/all` has no statements |
| Lowest package in the module | 87.1% (`providers/webpush`) |
| Charon import grep | PASS (no hits) |
| `go.mod`, `go.sum`, `sender.go`, `factory.go` | Unchanged |
| govulncheck (go1.27.5 toolchain first on `PATH`) | PASS: no vulnerabilities |
| Semgrep (`p/golang`, `p/secrets`) | PASS: no findings |
| Grype (`dir:.`) | PASS: no vulnerabilities |
| `check-suppressions.sh` | PASS: no suppressions on file |
| gitleaks (the six branch commits) | PASS: no leaks |
| golangci-lint with `gosec` only, `providers/matrix` and `transport` | PASS: no issues |
| Trivy | **Not run locally** (not installed). The CI job on the PR passed |
| Docs build | **Not run**: the documentation is not written yet |

CI on PR #200 at `d0a1520` passed, including CodeQL, govulncheck, Semgrep, Grype, Trivy and
`codecov/patch`.

**CodeQL coverage is real for this run.** The `autobuild` log of run 51469720991 extracts
`providers/matrix/matrix.go` and `register.go` with go1.27.5, has no "requires newer Go version"
error (the only match for that text is the job summary's own note), and reports 0 findings.

### Acceptance criteria (spec section 8)

| Criterion | Result |
|---|---|
| Build, vet, staticcheck clean; `gofmt -l` empty; tests pass; each package at 85% or more | Met |
| CI runs for commits 2 and 3 failed only at the coverage script | Not checked by this pass |
| Every new exported identifier has a doc comment | Met |
| No Charon import; `go.mod` and `go.sum` unchanged | Met |
| `notify.New("matrix", ...)` works with `providers/all` | Met |
| Retries of one `Send` reuse the transaction ID; no error contains the access token | Met (the hint filter's documented limits apply) |
| Docs build and spec section 6 | Pending the documentation commit |

## 2. Security review

### SSRF and URL building

- With the default validator and HTTPS only, no request was made for loopback, `localhost`,
  link-local (including `169.254.169.254`), RFC 1918, IPv6 ULA and link-local, IPv4-mapped loopback
  and metadata, `0.0.0.0` or multicast, or for `http`, `ftp`, `file` and scheme-less URLs.
- With `WithAllowHTTP(true)`, `localhost`, loopback literals (also over `https`) and public `http`
  addresses are accepted, as that option documents. The other private ranges stay refused.
- Userinfo, a query, a fragment and opaque or hostless URLs are refused by the provider.
- A room ID cannot leave its path segment: `/`, `?`, `#`, CR/LF, NUL and `../` are percent-encoded.
  A room ID starts with `!`, so it is never a dot segment.

### Redirects with `PUT`

Tested through the provider with the built-in validator against loopback servers.

| Case | Requests | Result |
|---|---|---|
| 301, 302, 303, same or other origin | 1 | Refused; the other server is never reached |
| 307, 308 on the same origin | 2 | Followed as `PUT` with body and `Authorization` |
| 307, 308 to another origin | 1 | Refused; the other server is never reached |
| 307 to `169.254.169.254` | 1 | Refused |
| 307 loop | 10 | Stops |
| Unparseable `Location` holding the token | 1 | Refused; the error does not quote it |
| Nine 307s then 503, repeated | 30 | Error |

The last row is the worst case for one `Send` with the default client: `MaxAttempts` times 10
requests to the configured origin. It is bounded and behaves the same for `POST` today.

### Method validation

Only `""`, `POST` and `PUT` are accepted, matched exactly, before the size check, URL validation and
the `ClientFactory`. No provider takes the method from configuration.

### Retries, timeouts and the transaction ID

- The URL is built once per `Send`, so `429`, `5xx` and network-error retries repeat the same
  transaction ID, method and body.
- 100 concurrent `Send` calls on one `Client` used 100 different IDs (`crypto/rand.Text`).
- A client timeout on every attempt gave 3 requests and then an error. A context deadline stopped
  after 1 request and matched `context.DeadlineExceeded`.
- `net/http` does not treat `PUT` as replayable, so `RetryOnlyIfUnsent` keeps its meaning.

### Secret leakage

- No error held the token, the room ID or the request path for: a response echoing the token (plain,
  percent-encoded, with `Bearer`), the room ID or the path; DNS, connection, refused, TLS and
  arbitrary round-tripper errors; client timeout and cancellation.
- A token holding CR/LF, NUL or DEL sends nothing and injects no header.
- The hint filter's limits are unchanged: values under 8 characters are not protected, so a very
  short room ID could show if a server echoed it without the `%21` form.
- `Config` and `Client` have no redacting `String` method, as with the other providers. The
  `AccessToken` comment says not to print a `Config`.
- Tests and the example use obviously fake values. The example has no `// Output:`, so it does not
  run.

### Input handling

- Built-in templates use `toJSON`. A title or body holding `{{.Data}}` or JSON fragments stayed text
  and could not add `m.mentions` or `msgtype`.
- Title and body are HTML-escaped in `formatted_body`. A template cannot set `msgtype`,
  `m.mentions` or `format`. `m.mentions` is always `{}`.
- Invalid UTF-8 is replaced and NUL is escaped; neither breaks the JSON.
- A custom `formatted_body` is sent as written, by design. The form in the `CustomTemplate` doc
  comment is tested against newlines, backslashes, quotes and `<script>`.
- A 1 MiB body is refused by the template limit before anything is sent.

### Tests

On a scratch copy, 10 deliberate breakages were each caught: no room ID escaping, a constant
transaction ID, `POST` instead of `PUT`, no `m.mentions`, unescaped title, unescaped body, userinfo
accepted, no room ID length bound, any method accepted, and the method ignored.

## 3. Findings

No CRITICAL, HIGH or MEDIUM findings.

### LOW-1: `%2F` in a homeserver sub-path can be sent as `/`

`https://matrix.example.org/a%2Fb/é` is requested as `/a/b/%C3%A9/_matrix/...`. When the path also
holds a character that must be escaped, `u.EscapedPath()` in `resolveBaseURL` re-encodes the whole
path and loses `%2F`. Each case works on its own, which is what the tests cover. The request stays on
the configured origin and needs a very unusual homeserver URL, so this is a correctness edge, not a
security issue. `transport.Request.URL` documents the same limit.

**Remediation**: say in the `HomeserverURL` comment or the provider page that a sub-path holding
`%2F` must be written fully escaped. No code change is needed.

### Info

- A message with no title and about 43,700 or more `<`, `>` or `&` characters is refused locally
  (`request payload exceeds maximum size`): `json.Marshal` writes each as six bytes. 43,000 is sent
  and 44,000 is not. By the spec's 65536-byte event limit a homeserver might have accepted it. Such
  a message is unlikely; no change is recommended.
- With `detailed`, a `Data` value that cannot be marshalled (such as `NaN`) fails the send with
  `invalid JSON payload`, although Matrix does not show `Data`. `minimal` sends it. This comes from
  the shared template and is not new in this branch.
- `Retry-After` is ignored, so the default 200 ms to 400 ms backoff may not outlast a homeserver's
  rate limit and the alert is then lost with an error. A later `Send` uses a new transaction ID and
  can duplicate a message whose first call failed ambiguously. Both are recorded in spec section 9.

### For the documentation commit

The security-relevant caveats in spec section 6 should all be kept, in particular: messages are
plaintext even in encrypted rooms; plain HTTP sends the token in clear; a custom `formatted_body` is
not escaped for the caller. Add that `WithAllowHTTP(true)` also allows loopback destinations.

## 4. Not verified: needs a real homeserver

The open items in spec section 9 remain: rendering, push notification for `m.text`, a domain-less
room ID, and the error text for a wrong token or an unjoined room. The PR should say which were
checked.
