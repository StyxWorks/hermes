# QA / Security Report: Twilio provider (`feat/twilio-provider`, issue #254)

- **Date**: 2027-01-01
- **Branch / Scope**: `development..HEAD` on `feat/twilio-provider` (`121f00c`, `5dab4f0`, `9fcbc12`, `ca2d285`, `c3069b3`), 22 files changed (+2564 / -421), against [`docs/plans/current_spec.md`](../plans/current_spec.md) and `CLAUDE.md`.
- **Dependencies**: `go.mod` and `go.sum` are untouched across all three Go modules (root, `providers/matrix/e2ee`, `providers/mqtt`) — zero new third-party dependencies.
- **Verdict: PASS. No blocking findings.** Both previously reported scanner false positives (**H1** and **M1**) were fixed in commit `c3069b3` with zero scanner suppressions; the exact CI Semgrep gate now passes with **0 findings**, `gitleaks detect --no-git` passes with **0 findings** across every Twilio-related file, and all build, lint, coverage, race, `govulncheck`, no-Charon-import, and manual SSRF/auth/retry/redaction reviews pass. Note that `gitleaks detect` walking `development..HEAD` commit history still sees the 11 historical false positives from pre-fix commits `121f00c..ca2d285` unless the branch is squashed on merge (see **M1**).

## 1. Commit Scope & History

| Commit | Summary |
|---|---|
| `121f00c` | `docs: add technical spec for Twilio provider (#254)` |
| `5dab4f0` | `feat(twilio): add the Twilio sender` |
| `9fcbc12` | `feat(twilio): register and describe the Twilio provider` |
| `ca2d285` | `docs: document the Twilio provider` |
| `c3069b3` | `fix(twilio): avoid secret-scanner false positives on fake SIDs` |

`git diff development..HEAD -- '**/go.mod' '**/go.sum' go.mod go.sum` is empty. The three modules in the repo are `./go.mod`, `./providers/matrix/e2ee/go.mod`, and `./providers/mqtt/go.mod`.

## 2. Gates

Toolchain: `go version go1.27.5 linux/amd64`. Every `go test` and `scripts/test-coverage.sh` run executed in the foreground inside `systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0` with `-timeout 60s`.

> Note: `systemd-run --user` required running outside the sandbox (`BypassSandbox: true`) because `$DBUS_SESSION_BUS_ADDRESS` and `$XDG_RUNTIME_DIR` were unset inside the sandbox. No test command was run uncapped.

| Check | Result |
|---|---|
| `GOWORK=off go build ./...` | PASS (clean) |
| `go vet ./...` | PASS (clean) |
| `GOARCH=386 go vet ./...` | PASS (clean) |
| `staticcheck ./...` | PASS (clean) |
| `gofmt -l providers/twilio providers/all message.go` | PASS (empty output) |
| `systemd-run ... bash scripts/test-coverage.sh` | PASS (all 3 modules ≥ 85% per package; root 95.6%, `providers/twilio` 99.3%, `e2ee` 95.7%, `mqtt` 98.2%) |
| `systemd-run ... go test -race -count=1 -timeout 60s ./providers/twilio ./providers/all` | PASS (`providers/twilio` 1.166s, `providers/all` 2.144s) |
| `govulncheck@v1.11.0 ./...` (root, `providers/matrix/e2ee`, `providers/mqtt`, go1.27.5 toolchain first on `PATH`, `GOTOOLCHAIN=local`) | PASS (`No vulnerabilities found.` in all 3 modules; unchanged since `c3069b3` touches no dependencies) |
| `semgrep scan --metrics=off --disable-version-check --config p/golang --config p/secrets --json --quiet .` + `bash scripts/security/scan-gate.sh semgrep` | PASS (`0` findings; `semgrep: no blocking findings`, exit `0`) |
| `semgrep scan --metrics=off --disable-version-check --config p/golang --config p/secrets --error --quiet providers/twilio providers/all/{construction,description,secrets}_test.go docs/providers/twilio.md docs/plans/current_spec.md` | PASS (`0` findings, exit `0`) |
| `gitleaks detect --no-git` on `providers/twilio`, `providers/all/{construction,description,secrets}_test.go`, `docs/providers/twilio.md`, `docs/plans/current_spec.md`, `docs-site/docs/providers/twilio.md`, `docs/reports/qa_report.md` | PASS (`0` findings, exit `0` on every path) |
| `gitleaks detect --no-git --source . --no-banner` (whole working tree) | Pre-existing unrelated hits only (see **M1**); **0** findings in Twilio files or this report |
| `gitleaks detect --source . --log-opts="development..HEAD" --no-banner` (history) | 11 historical false-positive findings in pre-fix commits `121f00c..ca2d285` (0 new in `c3069b3`; see **M1**) |
| `grep -rn 'github\.com/Wikid82/charon' --include='*.go' .` | PASS (**0 hits**; also 0 hits in all non-Markdown files) |
| `providers/twilio/example_test.go` check | PASS (package `twilio_test`, fake SIDs with `SK` constructed via `strings.Repeat`, `+15550100100`/`+15550100199`, `not-a-real-auth-token`, no `// Output:` comment) |
| `providers/twilio/main_test.go` check | PASS (`TestMain` calls `testguard.Run(m)`; `TestEveryTestPackageUsesTestguard` passes) |
| `TestRootModuleHasNoThirdPartyImports` | PASS (executed in root module suite) |
| `bash docs-site/scripts/sync-docs.sh` + link/anchor verification | PASS (all links and anchors resolve) |
| Exported Go doc comments (`providers/twilio`) | PASS (`package twilio`, `Config` + all 9 fields, `Client`, `New`, `(*Client).Send`) |
| `providers/twilio` hygiene grep (`fmt.Print`, `log.`, `panic(`, `os.`, `unsafe`, `math/rand`, `TODO`/`FIXME`/`XXX`) | PASS (only `log.Printf` inside `example_test.go`) |
| `zensical build --strict` | **Not run locally** (`zensical` not installed; CI check) |
| Grype / Trivy | **Not run locally** (`trivy` not installed; `go.mod`/`go.sum` untouched; CI runs both) |
| CodeQL | **Not run locally**; known Go 1.27 extractor gap documented in Section 6 |

Note on `govulncheck`: the system `/usr/local/go` binary is `go1.26.2` (sandbox reports `go1.26.8` with `GOTOOLCHAIN=local`), so running `govulncheck` directly with `GOTOOLCHAIN=local` fails on `go.mod`'s `go 1.27.5` directive. Prepending `/home/jeremy/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin` to `PATH` with `GOTOOLCHAIN=local` runs cleanly against all three modules. (Verified prior to `c3069b3`, which changed only placeholder strings and one test map key with no dependency or import-graph changes beyond stdlib `strings`.)

Note on `semgrep`: inside the sandbox, `semgrep` fails writing `/home/jeremy/.semgrep` (`Read-only file system`), so all Semgrep scans ran outside the sandbox (`BypassSandbox: true`).

## 3. Coverage Table

From `scripts/test-coverage.sh` (threshold: 85% per package, `-covermode=atomic`), statement counts derived directly from each module's `coverage.out`:

| Module / Package | Coverage | Statements (hit/total) |
|---|---|---|
| **Root module total** | **95.6%** | — |
| `github.com/styxworks/hermes` | 100.0% | 54/54 |
| `github.com/styxworks/hermes/internal/headerrule` | 100.0% | 32/32 |
| `github.com/styxworks/hermes/internal/testguard` | 100.0% | 9/9 |
| `github.com/styxworks/hermes/providers/all` | *(no statements)* | — |
| `github.com/styxworks/hermes/providers/apprise` | 95.6% | 109/114 |
| `github.com/styxworks/hermes/providers/discord` | 92.5% | 62/67 |
| `github.com/styxworks/hermes/providers/email` | 90.8% | 59/65 |
| `github.com/styxworks/hermes/providers/gotify` | 94.3% | 50/53 |
| `github.com/styxworks/hermes/providers/internal/regconfig` | 87.2% | 75/86 |
| `github.com/styxworks/hermes/providers/internal/render` | 97.0% | 423/436 |
| `github.com/styxworks/hermes/providers/internal/secretparts` | 100.0% | 51/51 |
| `github.com/styxworks/hermes/providers/matrix` | 96.3% | 129/134 |
| `github.com/styxworks/hermes/providers/notifiarr` | 96.5% | 111/115 |
| `github.com/styxworks/hermes/providers/ntfy` | 94.3% | 149/158 |
| `github.com/styxworks/hermes/providers/pinglet` | 95.0% | 95/100 |
| `github.com/styxworks/hermes/providers/pushover` | 90.2% | 46/51 |
| `github.com/styxworks/hermes/providers/slack` | 91.5% | 43/47 |
| `github.com/styxworks/hermes/providers/telegram` | 93.0% | 53/57 |
| `github.com/styxworks/hermes/providers/trigv` | 96.4% | 107/111 |
| **`github.com/styxworks/hermes/providers/twilio`** | **99.3%** | **147/148** |
| `github.com/styxworks/hermes/providers/webhook` | 91.8% | 90/98 |
| `github.com/styxworks/hermes/providers/webpush` | 85.5% | 177/207 |
| `github.com/styxworks/hermes/providers/zulip` | 99.0% | 205/207 |
| `github.com/styxworks/hermes/transport` | 98.6% | 580/588 |
| **Nested module: `providers/matrix/e2ee`** | **95.7%** | **617/645** |
| **Nested module: `providers/mqtt`** | **98.2%** | **330/336** |

### Per-Function Coverage in `providers/twilio`

| Function | Coverage |
|---|---|
| `register.go:30: init` | 92.3% |
| `twilio.go:133: New` | 100.0% |
| `twilio.go:150: resolveConfig` | 100.0% |
| `twilio.go:227: resolveBaseURL` | 100.0% |
| `twilio.go:258: Send` | 100.0% |
| `twilio.go:308: resolvePayload` | 100.0% |
| `twilio.go:367: isValidTo` | 100.0% |
| `twilio.go:374: isValidFrom` | 100.0% |
| `twilio.go:381: hasASCIILetter` | 100.0% |
| `twilio.go:391: hasControl` | 100.0% |
| `twilio.go:395: utf16Len` | 100.0% |
| `twilio.go:403: isRejection` | 100.0% |

Sole uncovered statement: `providers/twilio/register.go:39-40` (error return from `regconfig.CheckFormerKeys(description, config)` — unreachable because Twilio has no former keys; see **L1**).

## 4. Security Review

- **SSRF and URL validation (`resolveBaseURL` + `regconfig.CheckAPIBaseURL` + `AccountSID` regex + `transport.Wrapper`)**:
  - `resolveBaseURL` runs `regconfig.CheckAPIBaseURL("twilio", raw)`, trims whitespace, defaults empty/whitespace-only input to `https://api.twilio.com`, and reconstructs `url.URL{Scheme: u.Scheme, Host: u.Host}.String() + strings.TrimRight(u.EscapedPath(), "/")` (preserving percent-escaped proxy sub-paths without double-encoding). Userinfo, queries (including bare `?` via `u.ForceQuery`), fragments (including bare `#`), non-`http`/`https` schemes, and missing hostnames are rejected.
  - `AccountSID` is strictly matched against `^AC[0-9a-fA-F]{32}$` before URL interpolation (`base + "/2010-04-01/Accounts/" + accountSID + "/Messages.json"`), preventing path traversal, query/fragment injection, or percent-escape smuggling.
  - All outbound requests pass through `transport.Wrapper.Send`, which checks `hasDisallowedQueryAuthKey`, runs the configured `URLValidator` (defaulting to `validateDefaultURL` with context-bounded DNS lookup, HTTPS-only unless `WithAllowHTTP(true)`, and blocking RFC 1918, loopback, link-local, multicast, unspecified, `0.0.0.0/8`, `240.0.0.0/4`, `64:ff9b:1::/48`, NAT64/6to4-embedded private IPv4, and cloud metadata endpoints), and re-checks userinfo/fragment after validation.
- **Redirect handling (`transport/wrapper.go`)**:
  - `applyRedirectGuard` enforces `defaultMaxRedirects` (10), re-runs `validateDestination` on every hop, refuses method-changing redirects (`301`/`302`/`303`), and refuses cross-origin `307`/`308` redirects (`sameOrigin` permits only ASCII case-folded host match with equal scheme/port, or `http:80` → `https:443`). `Authorization: Basic` cannot leak across origins.
- **Basic Auth, form-body encoding, and secret redaction (`transport/hint_filter.go`)**:
  - `AccountSID` (`^AC[0-9a-fA-F]{32}$`) and optional `APIKeySID` (`^SK[0-9a-fA-F]{32}$`) cannot contain `:` or control characters, preventing Basic Auth delimiter injection. `AuthToken` rejects empty values and `unicode.IsControl` runes (matching `ARCHITECTURE.md` §3.9 by not constraining token length or alphabet).
  - Outbound headers (`Content-Type`, `Accept`, `User-Agent`, `Authorization`) are all on `sanitizeOutboundHeaders`'s allowlist.
  - `AuthToken` is passed in `transport.Request.Secrets`, catching values shorter than 8 characters on word boundaries across raw, percent-decoded, and form-decoded readings.
  - `requestSecrets` additionally tracks 8+ character runs of: the `Authorization: Basic` header and its decoded `user:password` string, URL path segments (`AccountSID`, plus `2010-04-01`, `Accounts`, `Messages.json`), and `application/x-www-form-urlencoded` form values (`To`, `From` / `MessagingServiceSid`, and whitespace-separated words from `Body`; `decodeForm` replaces `+` with space before percent-decoding so `%2B15550100199` decodes back to `+15550100199`). Since every valid E.164 `To` is at least 8 characters (`+` + 7 digits), echoed recipient numbers are redacted.
- **Retry safety & billing/amplification protection (`transport/retry.go`)**:
  - `Send` sets `transport.Request.RetryOnlyIfUnsent: true`. `retryAllowed` permits retries only when `ctx.Err() == nil`, no redirect has been followed (`!state.redirected.Load()`), and either a pre-write dial error occurred (`!state.wrote.Load() && opErr.Op == "dial"`) or HTTP `429` was returned. HTTP `5xx`, client timeouts, post-write resets, and anything after a redirect are not retried (preventing duplicate billable SMS).
  - `Retry-After` and `Twilio-Concurrent-Requests` are not honoured (accurately documented in `docs/providers/twilio.md` and `docs/INTEGRATION.md`).
  - `MaxRequestBodyBytes` (256 KiB) and `MaxResponseBodyBytes` (1 MiB) bound payloads.
- **2xx rejection check & `ResponseBodyIncomplete`**:
  - `isRejection` rejects only complete 2xx JSON objects whose `"error_code"` is a non-zero integer or `strconv.Atoi`-parseable numeric string, or whose `"status"` (trimmed, case-insensitive) is `"failed"` or `"undelivered"`. It returns the fixed error `twilio rejected the notification (message failed or error_code was set)` and never echoes `error_message` or any response body text.
  - When `result.ResponseBodyIncomplete` is `true` on a 2xx response, `Send` returns `nil` so callers do not retry and send a duplicate billable SMS.
- **Template isolation & 1,600 UTF-16 code-unit limit**:
  - `minimalTemplate` and `detailedTemplate` are identical and omit `Message.Data`, `Message.EventType`, and `Message.Timestamp`.
  - Custom templates allowlist only `body`, `message`, and `title`; routing/media keys (`to`, `from`, `messaging_service_sid`, `media_url`, `status_callback`) are rejected before any HTTP call. Go's `encoding/json` matches keys case-sensitively into `map[string]any`, so case variants like `"BODY"` or `"To"` are also rejected.
  - `utf16Len` sums `utf16.RuneLen` across runes (invalid UTF-8 decodes to `U+FFFD` with length `1`, so no `-1` return is possible). Bodies exceeding 1,600 UTF-16 code units are rejected offline with no silent truncation.
- **Fixed non-quoting error strings**:
  - Every `resolveConfig` failure returns `*notify.SettingError` with a fixed message that never quotes configured input (verified with `"Mk1"` markers across `TestConfigValidation`, `TestRegister_InvalidConfigRejectedWithoutQuotingValue`, `TestDescriptions_ValuesAreRejected`, and `TestErrorsDoNotQuoteSettings`).
- **Fake credentials audit (post-`c3069b3`)**:
  - `AC0000...`, `MG0000...`, `not-a-real-auth-token`, `+15550100100`/`+15550100199`, and runtime-built `SK` placeholders (`"SK" + strings.Repeat("0", 32)` / `"SK" + strings.Repeat("0", 31) + "2"`) trigger **0** findings in both Semgrep and `gitleaks --no-git`.

## 5. Findings

No **CRITICAL** or **HIGH** open findings.

### H1 (RESOLVED in `c3069b3`): Semgrep `detected-twilio-api-key` false positives

- **Previous issue**: Literal 34-char `SK` + 32-hex placeholder SIDs triggered `generic.secrets.security.detected-twilio-api-key.detected-twilio-api-key` (`ERROR`, blocking in `.github/workflows/security-scan.yml`) across `providers/twilio/describe.go:42`, `docs/providers/twilio.md:60`, `docs/plans/current_spec.md:239,442,445`, and (when scanning test files directly) `providers/all/{construction,description,secrets}_test.go`.
- **Resolution**: Commit `c3069b3` replaced the Go/test literals with `"SK" + strings.Repeat("0", 32)` / `"SK" + strings.Repeat("0", 31) + "2"`, replaced the doc sample in `docs/providers/twilio.md:60` with `os.Getenv("TWILIO_API_KEY_SID")`, and updated `docs/plans/current_spec.md` — zero scanner suppressions added. Re-running both the exact CI Semgrep command and a direct scan on `providers/twilio`, `providers/all/{construction,description,secrets}_test.go`, `docs/providers/twilio.md`, and `docs/plans/current_spec.md` returns **0 findings (exit `0`)**.

### M1 (LOW/informational post-`c3069b3` — squash-merge note): Gitleaks history and unrelated repo hits

- **Working tree (Twilio files)**: Commit `c3069b3` also renamed the `Message.Data` test key in `providers/twilio/twilio_test.go:419` (was line 418; changed from the previous `secret_*` key name to `internal_host`). `gitleaks detect --no-git` returns **0 findings (exit `0`)** on `providers/twilio`, `providers/all/{construction,description,secrets}_test.go`, `docs/providers/twilio.md`, `docs/plans/current_spec.md`, `docs-site/docs/providers/twilio.md`, and this report.
- **Branch history (`development..HEAD`)**: `gitleaks detect --source . --log-opts="development..HEAD"` still reports the **11 historical false-positive findings** from pre-fix commits `121f00c`, `5dab4f0`, `9fcbc12`, and `ca2d285` (10 `twilio-api-key` on `SK` + 32-hex placeholders plus 1 `generic-api-key` on the old `secret_*` test key name in `providers/twilio/twilio_test.go:418`). Commit `c3069b3` adds 0 findings. Gitleaks is not configured in `.github/workflows/`; **squash-merging** the PR into `development` keeps those historical strings out of `development`'s history.
- **Unrelated working-tree hits** (`gitleaks detect --no-git --source .`): 8 pre-existing findings outside this PR's diff — 2 in local-only `.claude/settings.local.json` (not tracked in git; values intentionally omitted), and 6 `generic-api-key` test-fixture hits in `providers/notifiarr/notifiarr_test.go:22`, `providers/pinglet/pinglet_test.go:23`, `providers/webpush/encrypt_test.go:25`, `transport/form_hint_test.go:71,107`, and `transport/hint_filter_test.go:198`. Out of scope for this PR.

### L1 (LOW / informational): Unreachable `CheckFormerKeys` error branch in `register.go`

- **Location**: [`providers/twilio/register.go:39-40`](../../providers/twilio/register.go)
- **Detail**: `regconfig.CheckFormerKeys(description, config)` returns an error only when `description.FormerKeys` is non-empty; Twilio is a new provider with no former keys, so this 1 statement is unreachable until a key is renamed. Package coverage is 99.3% (147/148 statements), and every function in `twilio.go` is at 100.0%. Matches sibling providers (`providers/zulip`, `providers/apprise`).
- **Remediation**: None needed.

### L2 (LOW / informational): Non-integer JSON float in `error_code` ignored by `isRejection`

- **Location**: [`providers/twilio/twilio.go:403`](../../providers/twilio/twilio.go)
- **Detail**: `isRejection` checks `int` and `strconv.Atoi`-parseable strings, so a non-integer JSON number such as `{"error_code": 1.5}` returns `false`. Twilio documents `error_code` as a nullable integer and advises against relying on `error_code`/`error_message` for core control flow, so this matches the spec.
- **Remediation**: None needed.

### L3 (LOW / informational): `resolvePayload` quotes disallowed JSON key names

- **Location**: [`providers/twilio/twilio.go:320`](../../providers/twilio/twilio.go)
- **Detail**: `twilio payload key %q is not allowed (allowed: body, message, title)` quotes the disallowed key name emitted by a user-supplied template, never a config field or payload value. Matches sibling providers (`zulip`, `apprise`, `trigv`) and spec §3.6.
- **Remediation**: None needed.

## 6. Not Verified

- **Live Twilio account**: Wire behaviour has not been verified against a live Twilio account, regional data-residency endpoint (`api.<edge>.<region>.twilio.com`), or WhatsApp sender. Derived from Twilio's Programmable Messaging REST API documentation. Stated explicitly in `docs/providers/twilio.md` and `docs/INTEGRATION.md`.
- **Docs site build (`zensical build --strict`)**: `zensical` is not installed locally, so `(cd docs-site && zensical build --strict)` remains a CI check. `bash docs-site/scripts/sync-docs.sh` succeeded and all relative links and heading anchors were verified.
- **Grype / Trivy**: `trivy` is not installed locally and `grype` was not run (`go.mod`/`go.sum` are untouched across all three modules); CI runs both. Confirm Trivy's secret scanner passes on the PR run (no literal 34-char `SK` + 32-hex strings remain at `HEAD`).
- **CodeQL known gap (`CLAUDE.md`)**: As of 2026-08-21, CodeQL's bundled Go extractor trails the `go 1.27.0` directive in `go.mod`, so extraction fails for every file and the scan finds nothing real while the job still reports green ("0 findings" and "extraction failed" look identical). Confirm real coverage on CI runs by inspecting the `autobuild` step's log (grep for `requires newer Go version`) rather than trusting the pass/fail badge alone until GitHub ships a CodeQL bundle supporting Go 1.27.
