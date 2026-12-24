# QA / Security Report: delivery and secrecy fixes (PR A)

- **Date**: 2026-12-24
- **Scope**: `origin/development` (`589ec43`) `..fa942b4` on `feat/provider-descriptions`:
  `transport.Request.Secrets`, per-provider secrets, titles in Discord, Slack and Telegram, email
  line breaks, docs. PR B (spec section 4) is not implemented, on purpose, and was not assessed.
- **Reference**: `docs/plans/current_spec.md` sections 3 and 6.
- **Verdict: PASS. No CRITICAL, HIGH or MEDIUM findings.** One LOW and three informational items.
  No code was changed by this review.
- Not run: Trivy, CodeQL on this branch, and anything against a live service (section 4).

## 1. Findings

| # | Severity | Finding | Remediation |
|---|---|---|---|
| LOW-1 | LOW | **A very large Slack message that was delivered before is now rejected.** The payload keeps `title` and `message` and adds `text` = both, so it grows by the title's length. With a 100,000 byte body and a 50,000 byte title, or a 130,900 byte body and a 200 byte title, `Send` returns `request payload exceeds maximum size`; `origin/development` sends both. This goes against spec 3.2 ("a message delivered today must still be delivered"). Slack shortens text far below these sizes, so real use is unlikely | In `providers/slack`, send `message` alone when the payload with the combined `text` is over `transport.MaxRequestBodyBytes`; or accept it and say so in `docs/providers/slack.md`. Not a merge blocker |
| INFO-1 | INFO | In Discord and Slack the title is now part of the displayed text, so `@everyone` or `<!channel>` in a title can notify people. The body could already do this | None needed. A host that passes untrusted titles should treat them like the body |
| INFO-2 | INFO | A host's own `TemplateRenderer` now receives line breaks, so message lines, including a lone `.`, can reach `Mailer.Send`. A hand-rolled SMTP `Mailer` that does not dot-stuff would be open to injected SMTP commands. The `Mailer` doc comment says so. The built-in template adds no raw line break from the body | Mention it in the release notes and check Charon's mailer (not checked here; `net/smtp` dot-stuffs) |
| INFO-3 | INFO | With the local `go` switching toolchains, `govulncheck` fails to load packages. It passes with the Go 1.27.5 toolchain first on `PATH` and `GOTOOLCHAIN=local`. Local setup only | None in this repository |

## 2. Security review

### Secret redaction

- **Filtering only removes information.** `Request.Secrets` can only drop the excerpt; the status is
  still reported. It is compared with the whole message before the 100 character cut, as written and
  percent-decoded, ignoring case. The older 8 character run check is unchanged.
- **Providers.** All 12 HTTP providers set `Secrets`. `email` sends nothing itself. No new error
  quotes a configured value; `apprise`, `pinglet` and `webpush` no longer do, and the request-build
  error is a fixed string.
- **Cost.** A 1 MiB reply against 302 secrets took at most 110 ms. It runs once, on the final error.
- **Limits** are stated in `SECURITY.md` and the `Send` doc comment, and match the code as read:
  host `Mailer`, `TemplateRenderer` and `Encryptor` errors, `custom_template`, `HTTPClient` errors,
  short secrets inside a word, skipped route words and host names, transformed echoes.
- **No `github.com/Wikid82/charon` import**: zero hits in Go files, `go.mod` and `go.sum`.

### Email HTML

- Each body line is escaped by `html/template` on its own; only the literal `<br>` is markup. A body
  with `</p><script>`, comment markers, entities, quotes and a `<br` split across lines came out
  fully escaped.
- The subject stays one line: a title with `\r\nBcc:` lost the line break. The body keeps only `\n`
  and `\t` of the ASCII control characters.

### SSRF and retry behaviour

- `transport/retry.go`, `transport/validate_default.go`, `go.mod`, `go.sum` and
  `providers/matrix/e2ee` are unchanged. The retry loop in `wrapper.go` is unchanged; its diff is the
  new field, the doc comment, the fixed request-build error and the extra argument to the excerpt.
- Probe on both `origin/development` and this branch (Slack, Discord, Telegram, Gotify, webhook;
  three attempts allowed): identical counts, one request for 200, 400, 401 and 404, three for 429,
  500 and 503. `RetryOnlyIfUnsent` is unchanged in every provider.

### Test strength

27 mutations on a scratch copy, memory-capped, were all caught: removing `Secrets` from each of the
12 providers; disabling the whole-message check, percent-decoding, case folding or the short-value
boundary; wrapping the request-build error; breaking the email `<br>`, line endings, body and title
stripping or escaping; breaking the title cut, the body-kept rule or the `parse_mode` exception; and
breaking the parameter-name and route-word rules of the URL split.

## 3. Gates

Test runs were memory-capped (8 GB, no swap) with `-timeout 60s`. Go 1.27.5.

| Gate | Result |
|---|---|
| Root: `go build`, `go vet`, `go vet -tags=integration`, `staticcheck` 2026.2.2 | PASS |
| e2ee, `GOWORK=off`: `CGO_ENABLED=0 go build`, `go vet` (both), `staticcheck` | PASS |
| `gofmt -l` on tracked Go files | PASS (empty) |
| `scripts/test-coverage.sh`, both modules, `-count=1` | PASS |
| Coverage | root 97.0% total, lowest `providers/webpush` 87.1%, `transport` 98.4%, `email` 98.0%, `secretparts` 100%; e2ee 95.7% |
| `go test -tags=integration ./...`, root | PASS |
| e2ee tests with a temporary `go.work` outside the checkout | PASS |
| Docs: `sync-docs.sh`, `zensical build --strict --clean` | PASS, no issues |
| `scripts/security/check-suppressions.sh` | PASS (0 entries) |
| `govulncheck` 1.11.0 setup as in INFO-3, root and e2ee | PASS, no vulnerabilities |
| Semgrep 1.190.0, `p/golang` and `p/secrets` | PASS, 0 findings |
| Grype 0.124.0 on a clean export of `HEAD` | PASS, no findings at the gate |

## 4. Not run, and caveats

- **Trivy**: not installed locally and its CI image is not present. The `Trivy (filesystem)` job on
  the pull request is the first run for this branch.
- **CodeQL**: not run for this branch. The latest `development` run (`589ec43`) succeeded, and its
  `autobuild` step extracted packages with no `requires newer Go version` error (the only match in
  the log is the workflow's own reminder text). This suggests the gap in `CLAUDE.md` is out of date.
  Confirm the same on the PR run rather than trusting the green mark.
- **Live services**: nothing was sent to any provider. The Discord and Telegram length limits and
  their UTF-16 counting are taken from the spec and code comments, not checked against the services.
- **GitHub Actions**: the workflows themselves were not executed; their commands were run locally.
  The Codecov upload was not run.
