# QA / Security Report - `providers/pinglet` (GitHub issue #11)

- **Scope**: `providers/pinglet`, `providers/all` wiring, docs updates; commits `774fb6a`..`255c69a` on `feat/pinglet-provider` (`git diff 020785d..HEAD`).
- **Reference**: `docs/plans/current_spec.md`.
- **Verdict: PASS. No blocking findings.** Four non-blocking observations below.

## 1. Gate results

| Gate | Result |
|---|---|
| `go build ./...` | PASS |
| `go vet ./...` | PASS |
| `staticcheck ./...` | PASS |
| `go test -count=1 ./...` | PASS (all 15 packages) |
| `go test -race -count=1 ./...` | PASS (all 15 packages) |
| `scripts/test-coverage.sh` (>= 85%) | PASS, total 94.3% |
| `providers/pinglet` coverage | 98.8% (`Send` 97.9%, all helpers 100%) |
| `providers/all` coverage | no statements (blank-import wiring only); covered by `all_test.go` registry test, passes |
| `gofmt -l .` | PASS (no output) |
| No `github.com/Wikid82/charon` import (grep of `*.go`) | PASS (zero hits; module path is `github.com/styxworks/hermes`) |
| `govulncheck ./...` | PASS, no vulnerabilities found |
| CodeQL | Not run locally. Known extractor gap (go 1.27.0 directive vs bundled extractor): a green CI CodeQL run is not evidence of a clean scan unless the `autobuild` log lacks "requires newer Go version". |

Not run: Semgrep, Grype, Trivy, CodeQL (CI-only tooling, not installed locally).

## 2. Security review

- **SSRF / URL validation**: PASS. Final URL is `base + "/" + PathEscape(ns) + "/" + PathEscape(topic)` and goes through the Wrapper's `URLValidator` (test `TestSSRFValidatorRejection`: validator error means zero requests). Topic is regex-constrained (`^[a-z0-9]([a-z0-9_-]{0,30}[a-z0-9])?$`). Namespace is restricted to RFC 3986 unreserved characters and rejects `.`/`..`; this avoids the transport's double-escaping of `EscapedPath()` and blocks path traversal/`?`/`#`/`%` smuggling. BaseURL rejects userinfo, query, fragment (including a bare `#`), and empty host; the transport independently rejects userinfo/fragments and query-auth keys. Redirects are re-validated by `applyRedirectGuard`.
- **Redirect-header test**: `TestCrossHostRedirectDoesNotForwardAuthorization` now proves something: it asserts the second host is actually hit (exactly once) for both 302 and 307, asserts Authorization is empty there, and includes a same-host control showing the detector does see Authorization when it is forwarded. Caveat: it uses a passthrough validator and the stdlib client's behavior (Go strips Authorization on cross-host redirects). With the real `DefaultURLValidator`, loopback/private redirect targets are blocked outright. A host-supplied `ClientFactory` with a custom `CheckRedirect` that re-adds headers would defeat the stdlib guarantee (already noted in docs).
- **API key handling**: PASS. Key only appears in the `Authorization` header, never in URL, logs, or returned errors (`TestSecretHygiene` covers 401, transport error echoing the key, bad template). Success response bodies (which contain a share link) are discarded (`TestSuccessBodyNotEchoed`). Wrapper's `sanitizeTransportErrorReason` and 100-char hint extraction bound what can surface.
- **Retry/timeout**: PASS. 429 and 5xx retried up to `MaxAttempts` (test: 500 x3 = 3 calls; 429 then 200 succeeds); 400/401/402/403/404/413 make exactly one attempt. Backoff is capped by `MaxDelay` with jitter; attempts are bounded, so no unbounded loop.
- **Template/JSON injection**: PASS (verified with a scratch program outside the repo, since no in-repo test covers it). A title of `a"},"level":"urgent"\n<U+2028>e<emoji>` and a body with newlines, quotes, backslash, `</script>`, and NUL were emitted correctly escaped via `toJSON`, with no key injection; output is re-parsed with `json.Unmarshal` and re-marshaled. Custom templates are host-controlled; their output is validated (must be a JSON object, `message`/`body` required, `priority`/`level` enums checked).
- **Payload size**: PASS. A 300 KiB body fails with `request payload exceeds maximum size` before any request (transport 256 KiB cap). Response bodies are capped by `readCappedResponseBody`.

## 3. Findings (all non-blocking)

1. **LOW - missing in-repo tests for injection and oversize payload.** Behavior is correct (reproduced above), but nothing in `providers/pinglet/pinglet_test.go` pins it. Remediation: add a table test with quote/newline/unicode/`</script>` Title and Body asserting the decoded payload round-trips and has only expected keys, plus a >256 KiB body test asserting zero round trips.
2. **LOW - `detailed` template emits `"data":null`** when `Message.Data` is nil (observed). Pinglet's handling of null `data` is undocumented. Remediation: wrap in `{{if .Data}}` in `detailedTemplate`, or confirm Pinglet accepts null.
3. **LOW - provider error hints are echoed (<=100 chars) into errors.** Same behavior as every other provider and documented in `Test4xxHintHygiene`; a hostile/compatible BaseURL host could echo the key back in a `message` field. Remediation (optional, transport-wide): redact the supplied bearer value from hints.
4. **INFO - namespace restriction is stricter than Pinglet** because of transport double-escaping of the request path. Documented in code and docs; relax only after the transport is fixed.

## 4. Conclusion

All mandatory gates pass with margin (94.3% total, 98.8% for pinglet), no Charon import, no known vulnerabilities, and the security properties reviewed hold. Cleared to merge subject to the author's discretion on the LOW items.
