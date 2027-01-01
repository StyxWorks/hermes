# QA / Security Report: Zulip provider (`feat/zulip-provider`, issue #223)

- **Date**: 2027-01-01
- **Branch / Scope**: `development..HEAD` on `feat/zulip-provider` (`6dbc81a`, `91b5057`, `11acc06`, `36205c6`, `b2d6302`), 25 files changed (+2703 / -563), against [`docs/plans/current_spec.md`](../plans/current_spec.md) and `CLAUDE.md`.
- **Dependencies**: `go.mod` and `go.sum` are untouched across all three Go modules (root, `providers/matrix/e2ee`, `providers/mqtt`) — zero new third-party dependencies.
- **Verdict: PASS. No blocking findings.** No Critical, High, or Medium findings; two Low/informational coverage observations and documented external verification gaps (live Zulip server, `zensical` local build, and the known CodeQL Go extractor gap).

## 1. Commit Scope & History

| Commit | Summary |
|---|---|
| `6dbc81a` | `docs: add technical spec for Zulip provider (#223)` |
| `91b5057` | `feat(transport): extract "msg" as a provider error hint` |
| `11acc06` | `feat(zulip): add the Zulip sender` |
| `36205c6` | `feat(zulip): register and describe the Zulip provider` |
| `b2d6302` | `docs: document the Zulip provider` |

`git diff development..HEAD -- go.mod go.sum providers/matrix/e2ee/go.mod providers/mqtt/go.mod` is empty.

## 2. Gates

Toolchain: `go version go1.27.5 linux/amd64`. Every `go test` / `scripts/test-coverage.sh` run ran in the foreground inside `systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0` with `-timeout 60s`.

> Note: `systemd-run --user` required running outside the sandbox (`BypassSandbox: true`) because `$DBUS_SESSION_BUS_ADDRESS` and `$XDG_RUNTIME_DIR` were unset inside the sandbox. No test command was run uncapped.

| Check | Result |
|---|---|
| `GOWORK=off go build ./...` | PASS (clean) |
| `GOWORK=off go vet ./...` | PASS (clean) |
| `GOWORK=off GOARCH=386 go vet ./...` | PASS (clean) |
| `GOWORK=off staticcheck ./...` | PASS (clean) |
| `gofmt -l providers/zulip transport/wrapper.go transport/wrapper_test.go transport/hint_filter_test.go` | PASS (clean) |
| `systemd-run ... bash scripts/test-coverage.sh` | PASS (all 3 modules ≥ 85% per package; root 95.4%, `e2ee` 95.7%, `mqtt` 97.9%) |
| `systemd-run ... env GOWORK=off go test -race -count=1 -timeout 60s ./providers/zulip ./transport ./providers/all` | PASS (`providers/zulip` 1.136s, `transport` 3.984s, `providers/all` 1.820s) |
| `govulncheck@v1.11.0 ./...` (`GOWORK=off`, go1.27.5 bin first on `PATH`, `GOTOOLCHAIN=local`) | PASS (`No vulnerabilities found.`) |
| `gitleaks detect --source . --log-opts="development..HEAD" --no-banner -v` | PASS (`5 commits scanned`, `no leaks found`) |
| `semgrep scan --config p/golang --config p/secrets --error --quiet providers/zulip transport/wrapper.go` | PASS (0 findings) |
| `git grep -n 'github\.com/Wikid82/charon' -- '*.go'` | PASS (**0 hits**; repo-wide hits are prose references in governance/docs only) |
| `providers/zulip/example_test.go` check | PASS (package `zulip_test`, fake credentials `not-a-real-api-key` / `zulip.example.com`, no `// Output:` comment) |
| `providers/zulip/main_test.go` check | PASS (defines `TestMain` calling `testguard.Run(m)`; `TestEveryTestPackageUsesTestguard` passes) |
| `TestRootModuleHasNoThirdPartyImports` | PASS (executed in root module suite) |
| Doc link & anchor verification (`docs/providers/zulip.md`, `docs/INTEGRATION.md`, `SECURITY.md`, `README.md`) | PASS (all referenced files and headings exist) |
| Exported Go doc comments (`providers/zulip`) | PASS (`package zulip`, `Config` + all 8 fields, `Client`, `New`, `(*Client).Send`) |
| `providers/zulip` hygiene grep (`fmt.Print`, `log.`, `panic(`, `os.`, `unsafe`, `math/rand`, `TODO`/`FIXME`/`XXX`) | PASS (only `log.Printf` inside `example_test.go`) |
| `zensical build --strict` | **Not run locally** (`zensical` is not installed; CI check) |
| Grype / Trivy | **Not run locally** (no `go.mod`/`go.sum` changes; CI runs both) |
| CodeQL | **Not run locally**; known extractor gap documented in Section 5 |

Note on `govulncheck`: `/usr/local/go` is `go1.26.2`, so running `govulncheck` directly failed on `go1.27.5` stdlib syntax; it succeeded with `/home/jeremy/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin` prepended to `PATH` and `GOTOOLCHAIN=local` (DB updated `2026-12-16 21:59:06 +0000 UTC`).

## 3. Coverage Table

From `scripts/test-coverage.sh` (threshold: 85% per package, `-covermode=atomic`):

| Module / Package | Coverage | Statements (hit/total) |
|---|---|---|
| **Root module total** | **95.4%** | — |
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
| `github.com/styxworks/hermes/providers/webhook` | 91.8% | 90/98 |
| `github.com/styxworks/hermes/providers/webpush` | 85.5% | 177/207 |
| **`github.com/styxworks/hermes/providers/zulip`** | **99.0%** | **205/207** |
| **`github.com/styxworks/hermes/transport`** | **98.6%** | **580/588** |
| **Nested module: `providers/matrix/e2ee`** | **95.7%** | — |
| **Nested module: `providers/mqtt`** | **97.9%** | — |

### Uncovered Statements in `providers/zulip` and `transport`

- `providers/zulip/register.go:38-39` (1 statement): error return from `regconfig.CheckFormerKeys(description, config)` — unreachable until Zulip defines `FormerKeys`.
- `providers/zulip/zulip.go:412` (1 statement): `case tmplTopic != "": return tmplTopic` inside `pickChannelTopic` (only reachable when a custom template sets both `"content"` and `"topic"` while `Config.Topic` is empty). See L1 below.
- `transport/wrapper.go:755` (`extractProviderErrorHint`, the sole function changed in commit `91b5057`): **100.0%**.
- Remaining 8 uncovered statements in `transport` are all in untouched functions (`client.go:179-180`, `retry.go:86-87`, `retry.go:117-118`, `validate_default.go:86`, `validate_default.go:239-240`, `wrapper.go:469-473`).

## 4. Security Review

- **SSRF and URL validation (`resolveBaseURL` + `transport.Wrapper`)**:
  - `resolveBaseURL` rejects empty URLs, missing hostnames, non-`http`/`https` schemes, userinfo, queries (including bare `?` via `u.ForceQuery`), and fragments (including bare `#` via `strings.Contains(raw, "#")`). Sub-paths are appended via `u.EscapedPath()` without double-encoding.
  - All outbound requests go through `transport.Wrapper.Send`, which runs `hasDisallowedQueryAuthKey`, the configured `URLValidator` (defaulting to `validateDefaultURL` with context-bounded DNS lookup, HTTPS-only unless `WithAllowHTTP(true)`, and blocking RFC 1918, loopback, link-local, multicast, unspecified, `0.0.0.0/8`, `240.0.0.0/4`, `64:ff9b:1::/48`, NAT64/6to4-embedded private IPv4, and cloud metadata IPs), and rejects userinfo/fragment again after validation.
  - Control characters (`unicode.IsControl`) are rejected in `BotEmail` (along with `:`, preventing Basic Auth delimiter injection), `APIKey`, `Channel`, `Recipients`, `Topic`, and rendered template `"topic"` (when used in channel mode). `BaseURL` relies on `url.Parse` for ASCII control rejection; Unicode C1 controls in paths are percent-encoded by `EscapedPath()`, preventing header injection.
- **Redirect handling (`transport/wrapper.go`)**:
  - `applyRedirectGuard` enforces `defaultMaxRedirects` (10), re-runs `validateDestination` on every hop, refuses method-changing redirects (`301`/`302`/`303`), and refuses cross-origin `307`/`308` redirects (`sameOrigin` checks ASCII case-folded host, scheme, and effective port, permitting only `http:80` → `https:443` upgrades). Cross-origin redirects cannot leak `Authorization: Basic`.
- **Basic Auth, form-urlencoded encoding, and secret redaction**:
  - `Authorization: Basic <base64(bot_email:api_key)>` is built only after validating `BotEmail` has no `:` or control chars and `APIKey` has no control chars. All 4 headers sent (`Content-Type`, `Accept`, `User-Agent`, `Authorization`) are in `sanitizeOutboundHeaders`'s allowlist.
  - `APIKey` is passed in `transport.Request.Secrets` (word-boundary matching even for keys shorter than 8 chars, across raw, percent-decoded, and form-decoded readings). `requestSecrets` additionally tracks the `Authorization` header, its base64-decoded `bot_email:api_key`, and form-body values (because `Content-Type` is `application/x-www-form-urlencoded`).
  - `extractProviderErrorHint` appends `"msg"` last (lowest priority after `description`, `message`, `error`, `error_description`). Secret filtering (`messageHoldsSecret`) runs on the full string before the 100-byte truncation, and `hintRepeatsSecret` checks 8-rune sliding windows against `requestSecrets`. Verified by `TestHintDroppedForPathEchoInEveryField` (covers `"msg"`), `TestResponsesAndSecretRedaction` (401 echoing `APIKey` or full `Authorization` header), and `providers/all/secrets_test.go` (short 4-char `api_key` `"Zk7p"`).
  - Channel names that are not positive base-10 `int64` IDs are JSON-encoded via `json.Marshal`, preventing Zulip from parsing names like `true`, `false`, `null`, `1.5`, or `[a,b]` as JSON literals. Direct message `to` is JSON-encoded from homogeneous `[]int64` or `[]string`.
- **Retry safety & DoS / amplification bounds**:
  - `Send` sets `transport.Request.RetryOnlyIfUnsent: true`. `retryAllowed` permits retries only when `ctx.Err() == nil`, no redirect was followed (`!state.redirected.Load()`), and either a pre-write dial error occurred (`!state.wrote.Load() && opErr.Op == "dial"`) or HTTP `429` was returned. HTTP `5xx`, post-write drops, and client timeouts are not retried (max 1 attempt on 5xx, bounded by `RetryPolicy.MaxAttempts` default 3 on 429/pre-write dial).
  - `MaxRequestBodyBytes` (256 KiB) and `MaxResponseBodyBytes` (1 MiB) bound outbound and inbound payloads.
  - Built-in `minimal` and `detailed` templates emit only `message` and `title` — `Message.Data`, `EventType`, and `Timestamp` are not leaked by default. Custom templates allowlist only `content`, `message`, `title`, and `topic`; `to` and `type` cannot be overridden.
- **2xx rejection check & `ResponseBodyIncomplete`**:
  - `isRejection` returns `true` only when a complete 2xx JSON object has a non-empty string `"result"` other than `"success"` (case-insensitive). The error is a fixed string (``zulip rejected the notification (result was not "success")``) and never echoes untrusted response text.
  - When `result.ResponseBodyIncomplete` is `true` on a 2xx, `Send` returns `nil` so callers do not retry and duplicate messages.
- **Error quoting**:
  - Every `Config.validate()` failure returns `*notify.SettingError` with a fixed message and never quotes configured values (verified by `TestConfigValidation`, `TestRegister_InvalidConfigRejectedWithoutQuotingValue`, `TestDescriptions_ValuesAreRejected/zulip`, and `TestErrorsDoNotQuoteSettings`).
  - `resolvePayload` quotes the disallowed JSON *key* name (`zulip payload key %q is not allowed`) as specified in `current_spec.md` §3.5, never its value.
- **Documentation accuracy**:
  - `SECURITY.md` documents `Authorization: Basic` credential transmission to `BaseURL` and recommends HTTPS / trusted hosts.
  - `docs/providers/zulip.md` accurately documents the form-body secret redactor trade-off (form values ≥ 8 chars such as longer channel names may cause `"msg"` hints echoing them to be reduced to status-only), `RetryOnlyIfUnsent`, `Retry-After` not honoured, `ResponseBodyIncomplete`, and Zulip 7.0+ for DMs.
  - `docs/INTEGRATION.md` updates Step 4 and `### Response bodies` without adding Zulip to the historical upgrade table.

## 5. Findings

No **CRITICAL**, **HIGH**, or **MEDIUM** findings.

### L1 (Low / informational): Uncovered `tmplTopic` branch in `pickChannelTopic`

- **Location**: [`providers/zulip/zulip.go:412`](../../providers/zulip/zulip.go)
- **Detail**: `pickChannelTopic` is at 83.3% coverage because no test exercises a custom template setting both `"content"` and `"topic"` while `Config.Topic` is empty. All other branches of `pickChannelTopic` and all of `resolvePayload` are covered (package total is 99.0%, 205/207 statements).
- **Remediation**: Optional — add one table row to `TestTopicAndContentResolution` in `providers/zulip/zulip_test.go` with `Config.Topic == ""` and a custom template `{"content": "raw body", "topic": "FromTmpl"}` expecting `topic="FromTmpl"` and `content="raw body"`.

### L2 (Low / informational): Unreachable `CheckFormerKeys` error branch in `register.go`

- **Location**: [`providers/zulip/register.go:38-39`](../../providers/zulip/register.go)
- **Detail**: `regconfig.CheckFormerKeys(description, config)` returns an error only if `description.FormerKeys` is non-empty; Zulip is a new provider with no former keys, so this 1 statement is unreachable until a key is renamed. Matches sibling providers (`providers/apprise`, `providers/discord`).
- **Remediation**: None needed.

## 6. Not Verified

- **Live Zulip server**: Behavior has not been verified against a live Zulip Cloud (`*.zulipchat.com`) or self-hosted Zulip server (versions `< 7.0`, `7.0–13.x`, or `14.0+`). Wire format is derived from Zulip's official REST API docs (`zulip.com/api/send-message`). Noted explicitly in `docs/providers/zulip.md` and `docs/INTEGRATION.md`.
- **Docs site build (`zensical build --strict`)**: `zensical` is not installed locally, so `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` remains a CI check. All relative links and heading anchors touched by this PR were verified manually.
- **CodeQL known gap (`CLAUDE.md`)**: As of 2026-08-21, CodeQL's bundled Go extractor trails the `go 1.27.0` directive in `go.mod`, so extraction fails for every file and the scan finds nothing real while the job still reports green ("0 findings" and "extraction failed" look identical). Confirm real coverage on CI runs by inspecting the `autobuild` step's log (grep for `requires newer Go version`) rather than trusting the pass/fail badge alone until GitHub ships a CodeQL bundle supporting Go 1.27.
- **Grype / Trivy**: Not run locally; `go.mod`/`go.sum` are unchanged and CI runs both scanners.
