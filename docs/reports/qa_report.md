# QA / Security Report: Matrix encryption seam (PR 1)

- **Date**: 2026-12-23
- **Scope**: `git diff 21adc5d..HEAD` (`0d42d1b`, `68c0368`) on `feat/matrix-encryption`:
  `transport.Wrapper.HTTPClient` and the `matrix` `Encrypt`/`Encryptor` seam.
- **Reference**: `docs/plans/current_spec.md`, sections 4, 9 and 10.
- **Verdict: PASS. No blocking findings.** Three LOW findings and some notes. No code was changed.
- **Nothing was tested against a live homeserver**, and there is no real encryptor yet (PR 2).
  Results come from fake transports, loopback `httptest` servers and reading the code.
- The documentation commit comes after this review and was not reviewed.

## 1. Gates

All test runs were memory-capped (8 GB, no swap) with a test timeout, on a `git archive` copy of
HEAD. No test or probe sent a request off this machine.

| Gate | Result |
|---|---|
| `go build ./...` | PASS |
| `go vet ./...`, `staticcheck ./...`, both also with `-tags=integration` | PASS |
| `gofmt -l .` | PASS (empty) |
| `go test -count=1 ./...`, and again with `-tags=integration` | PASS |
| `go test -race -count=10`: `transport`, `providers/matrix`, `providers/all` | PASS |
| `go test -shuffle=on -count=20`: `transport`, `providers/matrix` | PASS |
| `scripts/test-coverage.sh` | PASS: total 96.7% |
| Coverage, touched packages (minimum 85%) | `transport` 98.1%, `providers/matrix` 98.3% |
| Lowest package in the module | 87.1% (`providers/webpush`) |
| Charon import grep (`*.go`, `go.mod`, `go.sum`) | PASS (no hits) |
| `go.mod`, `go.sum`, `sender.go`, `factory.go` | Unchanged |
| govulncheck (go1.27.5 toolchain first on `PATH`) | PASS: no vulnerabilities |
| Semgrep (`p/golang`, `p/secrets`) | PASS: no findings |
| Grype (`dir:.`) | PASS: no vulnerabilities |
| `check-suppressions.sh` | PASS: no suppressions on file |
| gitleaks (the two commits) | PASS: no leaks |
| golangci-lint with `gosec` only, `providers/matrix` and `transport` | PASS for non-test code. 4 hits in test files, all on made-up fixtures |
| Trivy | **Not run** (not installed) |
| CI, including CodeQL | **Not run**: the commits are not on a remote branch yet |
| Docs build | **Not run**: the documentation is not written yet |

**CodeQL is not covered by this report.** When the pull request runs, check the `autobuild` log for
"requires newer Go version" before counting a green result (see `CLAUDE.md`).

## 2. Security review

### `Wrapper.HTTPClient`

| Area | Result |
|---|---|
| Origin binding | Refused: other host, suffix host, trailing dot, other port, `https` to `http`, userinfo tricks, look-alike Unicode hosts, hand-built `URL` values with `Opaque` or a crafted `Host`. A request is sent only to the bound origin, or to what the validator returns |
| Built-in validator | With HTTPS only, nothing reached the transport for loopback, `localhost`, `169.254.169.254`, RFC 1918, IPv6 ULA and link-local, IPv4-mapped loopback, `0.0.0.0` or plain `http` |
| Redirects | Only `307`/`308` within the origin, checked again on each hop. A loop stops after 10, or at the factory's own `CheckRedirect` limit |
| Retries and amplification | None added. `Send` and `retry.go` are unchanged |
| Header smuggling | `Host`, `Content-Length`, `Transfer-Encoding`, `Trailer`, `Connection`, `Upgrade` and `Accept-Encoding` are removed in any letter case. Checked on the wire over HTTP/1.1, and over HTTP/2 with a probe |
| Response limit | A 200 MiB gzip body (about 400 KB compressed) over HTTP/2 stopped at 1 MiB, with about 2 MiB allocated |
| Request limit | Holds for known and unknown lengths; nothing is sent when it is exceeded |
| Cookies | Not sent to, or stored from, a host the validator moved the request to |
| Factory client | Copied, not modified. 50 concurrent requests passed under `-race` |
| Errors | The guard's own errors quote no URL. `net/http` errors from `client.Do` can, as the doc comment says |

As documented, neither URL validation nor the default client stops DNS rebinding.

### `matrix` encryption seam

- With `Encrypt` true, no tested path sent plain text: nil encryptor, typed-nil function, encryptor
  error, `null`, array, trailing data, extra key, key in another case, plain event content, line
  break in `ciphertext` and an oversized result all sent nothing.
- A repeated `ciphertext` key is harmless: the checked map is re-marshaled and sent, not the
  encryptor's bytes.
- With `Encrypt` false, the event type and body are built as before.
- No error from the seam quotes the encryptor's output. The encryptor's own error is wrapped with
  `%w`, so keeping secrets out of it is the implementation's duty, as the interface says. PR 2 must
  hold to spec section 6.7.
- `EncryptRequest.HomeserverURL` has **not** been validated when the encryptor receives it, and the
  request carries the access token. The field comment says both.
- Examples and fixtures use made-up credentials; the new example is compiled but not run.

### Mutation testing

23 guards were broken one at a time on a scratch copy (capped, `-timeout 60s`): origin check,
redirect guard, header removal, both size limits, cookie handling, factory client copy, the
encrypted-content checks, the plain-text fallback and the registry strictness. 22 made a test fail.
The one that survived is LOW-1.

## 3. Findings

No CRITICAL, HIGH or MEDIUM findings.

### LOW-1: no test fails if request trailers are no longer removed

`transport/client.go`, `out.Trailer = nil`. Deleting the line leaves all tests passing, because
HTTP/1.1 drops trailers on a request with a known length anyway. HTTP/2 does not: a probe with the
line removed delivered `X-Trail` to the server. **The committed code is correct.**

**Remediation**: add a test with an `httptest` server that has `EnableHTTP2` set, send a request with
`Trailer`, and assert that `r.Proto` is HTTP/2 and `r.Trailer` is empty.

### LOW-2: one sentence of the `HTTPClient` doc comment is misleading

"A redirect target is validated first and then refused." reads as if every redirect is refused. It
means a target outside the origin. The line is also not wrapped like the rest.

**Remediation**: "A redirect target outside the origin is validated first and then refused."

### LOW-3: `SECURITY.md` will not describe what PR 1 ships

It describes `Send` only. `HTTPClient` has no retries, header allowlist or error sanitising, and an
`Encryptor` receives the access token and an unvalidated homeserver URL. The spec updates
`SECURITY.md` in PR 2, but both APIs are released with PR 1.

**Remediation**: add these points to `SECURITY.md` in PR 1's documentation commit.

## 4. Notes (no action required)

- The allowlist checks the form of `ciphertext` but not of `sender_key`, `session_id` or
  `device_id`, so a faulty encryptor could put text there. The encryptor is trusted host code.
- In the registry, a misspelt key such as `"encrypted"` is ignored and the message goes out
  unencrypted, as with any unknown key. The strictness covers wrong value types only.
- `HTTPClient` fails a `HEAD` response that carries `Content-Encoding`.
- A `307`/`308` is not followed when the request body has no `GetBody` (a plain stream): `net/http`
  returns the `3xx` response. PR 2 should not rely on redirects for streamed bodies.
- The `Encryptor` doc comment names the `e2ee` module, which does not exist until PR 2.
