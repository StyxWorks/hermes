# QA / Security Report — `providers/apprise`

- **Scope**: `providers/apprise` (new package), `providers/all` wiring. Branch
  `feat/apprise-provider`, 4 commits ahead of `development`
  (`85800f7` docs spec, `aa1d15e`/`3d6a6b2`/`789d0da` feat implementation).
  `git diff development...HEAD` touches exactly: `docs/plans/current_spec.md`,
  `providers/all/all.go`, `providers/all/all_test.go`,
  `providers/apprise/{apprise.go,apprise_test.go,register.go,register_test.go}`.
  No `transport/` changes — confirmed by the diff itself, consistent with spec §3.9.
- **Reference**: `docs/plans/current_spec.md`. A `supervisor` implementation review
  already ran and approved with zero blocking findings; this report is the
  independent lint/coverage/security gate plus security-specific behavioral review,
  not a repeat of that code review.
- **Verdict: PASS. No blocking findings. Clear to proceed to the docs-only commit.**

## 1. Gate results

| # | Gate | Result |
|---|---|---|
| 1 | `go build ./...` | PASS |
| 2 | `go vet ./...` | PASS |
| 3 | `staticcheck ./...` | PASS (no output) |
| 4 | `go test -count=1 ./...` | PASS — all 16 packages |
| — | `go test -race -count=1 ./...` | PASS — all 16 packages (not in the requested list; run anyway since it was cheap and the provider does its own goroutine-adjacent work via `render.Render`'s exec-timeout goroutine) |
| 5 | `bash scripts/test-coverage.sh` (≥85%) | PASS — total **94.8%** |
| 5a | `providers/apprise` package coverage | **98.9%** (`Send` 98.4%, `New`/`resolveBaseURL`/`normalizeEnum`/`hasNonEmptyStringField`/`checkPayloadEnum` all 100%) — exceeds the spec's ≥90% target |
| 6 | `grep -rn "Wikid82/charon" --include=*.go .` | PASS — **zero hits** (grep exit 1 = no match) |
| 7 | `gofmt -l .` | PASS — empty output, whole repo |
| 8 | `govulncheck ./...` | **Could not produce a verdict** — see "Tooling note" below. Not a code finding. |
| 9a | Semgrep (`p/golang` + `p/secrets`, via the exact image pinned in `security-scan.yml`, run locally with Docker) | PASS — 79 rules run on 101 files, **0 findings** |
| 9b | Grype (`dir:.` scan, local binary) | PASS — **0 matches** of any severity |
| 9c | Trivy (`fs --scanners vuln,secret`, local binary) | PASS — 0 language-specific files flagged, no secrets table emitted (0 findings); JSON/SARIF `--output` writes failed silently under this environment's snap confinement (file never materialized outside the snap sandbox) but the table-format run to stdout completed cleanly and is consistent with Grype/Semgrep's results |
| — | CodeQL | Not run locally (GitHub-Actions-only). Per `CLAUDE.md`'s documented gap, a green CodeQL job is not itself evidence of a clean scan for this repo until the `autobuild` step log is checked for "requires newer Go version" (go1.27.0 directive vs. the bundled extractor). Not evaluated as part of this report; flagging per instructions, not re-litigating it. |

**Tooling note — govulncheck (local environment, not a code finding):**
`govulncheck@v1.11.0` is installed and on `PATH`, and was run per the gate instructions, but it failed to load packages:

```
/home/jeremy/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/src/internal/poll/splice_linux.go:237:21: use of promoted field splicePipeFields.rfd in struct literal of type splicePipe requires go1.27 or later
/home/jeremy/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/src/math/rand/v2/rand.go:213:18: generic method requires go1.27 or later
```

This is the *bundled stdlib source* (not this repo's code) failing to parse under whatever
`go/types`-based analysis `govulncheck`'s `golang.org/x/tools/go/packages` loader uses
internally — the installed Go toolchain itself is `go1.27.5` (matches `go.mod`'s `go 1.27.5`
directive) and `go build`/`go vet`/`go test` all succeed normally, so this is specifically a
case of a third-party analysis tool's bundled syntax/type-checking support trailing the
`go1.27` language surface — structurally the same category of gap `CLAUDE.md` already documents
for CodeQL's Go extractor, just manifesting in a second tool. **This is not a vulnerability
finding and not introduced by this PR** — it is an environment/toolchain compatibility gap that
predates and is unrelated to the `apprise` provider's code. Worth flagging to the maintainer:
CI's `govulncheck` job (`.github/workflows/security-scan.yml`) pins the identical
`GOVULNCHECK_VERSION: v1.11.0` and uses `actions/setup-go` with `go-version-file: go.mod`
(same `go 1.27.5`), so there is a real possibility the CI job hits the same failure — in which
case its `Scan (SARIF)` step itself fails (the workflow treats a non-zero scan exit as a failed
job, not a silent "0 findings" the way CodeQL's extraction gap does), so a red govulncheck job
would at least be visibly red rather than falsely green. Recommend the maintainer check the
actual CI run for this branch rather than assume parity with this local result either way.

## 2. Security-specific behavioral review

**SSRF boundary — PASS.** Read `Send` end to end (`apprise.go:171-276`): the only value ever
handed to `wrapper.Send` as `transport.Request.URL` is `target`, built at `apprise.go:211-214`
as `base + "/notify"` or `base + "/notify/" + url.PathEscape(key)`, where `base` comes only from
`resolveBaseURL(c.cfg.BaseURL)`. `Config.URLs` is never concatenated into any URL — it is only
ever assigned into the JSON payload map (`payload["urls"] = urls`, `apprise.go:250`), which
becomes request *body*, not request URL. `Config.Tag` and `Config.ConfigKey` get the same
treatment: `Tag` goes into the JSON body only; `ConfigKey` is grammar-checked against
`^[A-Za-z0-9_-]{1,128}$` *and* `url.PathEscape`'d before being appended as a path segment, so it
cannot inject an extra path segment, `..` traversal, or a scheme/host override. `resolveBaseURL`
itself never calls the injected `URLValidator` — that only happens once, inside
`transport.Wrapper.Send` → `validateDestination` → `w.urlValidator(rawURL, w.allowHTTP)`
(`wrapper.go:172,262`) — confirmed by `TestSSRFValidatorRejection`, which wires a
rejecting validator and asserts zero HTTP calls. No bypass found.

**Credential hygiene — PASS, and stronger than "tests happen to pass."** `BasicAuthUser`/
`BasicAuthPassword` are read in exactly one place in `apprise.go` (`:263-266`), to build the
`Authorization: Basic ...` header value, and nowhere else. Critically, `render.TemplateData`
(`providers/internal/render/render.go:83-92`) builds the template-execution data map from
`notify.Message` alone — `Config` (and therefore the two secret fields) is never passed into
`render.Render` at all. This means a malformed `CustomTemplate` cannot echo a secret back via a
parse or exec error (`text/template` error messages only ever quote the *template source text*
or describe missing/unevaluable fields in the data map — the secrets are structurally absent
from that data map, not just "not referenced by the built-in templates"). I specifically checked
the path `TestSecretHygiene` doesn't exercise: a `CustomTemplate` that tries to dereference the
secret directly (e.g. `{{.BasicAuthUser}}`) — this produces `text/template`'s generic "can't
evaluate field BasicAuthUser in type map[string]interface {}" error, never the credential value,
because the field genuinely isn't in the map. I also checked the transport-failure and 4xx-hint
paths: `sanitizeTransportErrorReason` (`wrapper.go:360-381`) reduces any network error to one of
six fixed strings (never echoes the original error text, which is where a crafted error message
like the test's `"dial failed for Basic ..."` would otherwise leak from); `extractProviderErrorHint`
(`wrapper.go:387-410`) only reads the **response** body's `description`/`message`/`error`/
`error_description` string keys, capped at 100 chars — it has no access to the request's
`Authorization` header at all, so even a maximally adversarial Apprise server cannot make this
path leak the credential it was itself sent (it would have to already know the credential to echo
it, at which point there's nothing left to leak). No path found, tested or otherwise, where
either secret field reaches a log, panic, or returned error string.

**`sanitizeOutboundHeaders` allowlists `authorization` — CONFIRMED.** `wrapper.go:336-347`'s
`allowed` map includes `"authorization": {}`. Correctness-with-a-security-angle check passes:
the Basic Auth header this provider sets is not silently stripped before send, so auth against a
server with `APPRISE_AUTH_REQUIRED=yes` will not silently fail. `TestAuthorizationHeaderPresence`
and `TestRequestShapeStateless`/`Stateful` both assert the header's presence/absence and exact
value end-to-end through the real `sanitizeOutboundHeaders` call (these tests go through
`transport.Wrapper.Send`, not a mock of it, so this is exercised for real, not assumed).

**Retry/status mapping — PASS, no new amplification risk.** `transport/retry.go`'s `shouldRetry`
only retries network errors, HTTP 429, and HTTP ≥500. Every status this provider's spec (§3.5)
documents — 400, 401, 403, 404, 406, 424, 431 — falls outside that set, and
`TestStatusBehaviorNonRetryable` confirms exactly one attempt for all of
`{400,401,403,404,406,424,431}` including 424 specifically (Apprise's own partial-failure
signal, which per the spec's research is closer to terminal than transient). `429`/`5xx`/network
errors retry per the host's `RetryPolicy.MaxAttempts`, which is finite and shared, unmodified
transport behavior — no apprise-specific widening of the retryable set. The one duplicate-send
risk that exists (a slow server-side fan-out timing out client-side and triggering a retry that
re-runs the *entire* fan-out) is exactly the risk already disclosed in `Config.BaseURL`'s doc
comment (`apprise.go:58-71`) and spec §3.2/§3.5 — I did not find anything beyond that already-
disclosed caveat. In particular: `Config.URLs` and `ConfigKey` do not change the retry *set* at
all (they only affect payload shape/target path), so there's no new amplification vector from the
stateless/stateful distinction itself.

**No `github.com/Wikid82/charon` import** — confirmed (gate #6), zero hits, blocking rule satisfied.

## 3. Findings

**None, blocking or otherwise, beyond the tooling note in §1.** This is a smaller and cleaner
surface than most prior providers reviewed in this repo (`providers/pinglet`'s prior QA report,
for comparison, carried four non-blocking LOW/INFO items); `providers/apprise` has no equivalent
open item — its test suite already covers injection/enum/empty-element/path-escaping cases inline
(`TestConfigKeyGrammar`, `TestURLsEmptyElementRejected`, `TestCustomTemplateEnumRejections`) that
`providers/pinglet` had to flag as a LOW gap to add later.

## 4. Conclusion

All mandatory gates pass with margin (94.8% total / 98.9% for `providers/apprise`), the
no-Charon-import rule holds, locally-runnable security scanners (Semgrep, Grype, Trivy) all
report zero findings, and every security property called out in the task — SSRF-validator
non-bypass, credential non-echo, `Authorization` header allowlisting, and retry/amplification
behavior — was independently traced through the actual code paths, not just assumed from the
existing test names. `govulncheck` could not be made to produce a verdict in this local
environment for toolchain-compatibility reasons unrelated to this provider's code (see §1); this
is reported transparently rather than either treated as a pass or allowed to silently block.
**Cleared to proceed to the `docs:` commit that closes out this feature.**
