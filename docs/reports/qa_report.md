# QA / Security Report: MQTT PR B, the `providers/mqtt` module (issue #235)

- **Date**: 2026-12-29
- **Scope**: `origin/development..cc974ba` on `feat/mqtt-module` (`992a370`, `5e4fb63`, `1563fd7`,
  `cc974ba`) and the L1 fix `5ed8dec`, against `docs/plans/current_spec.md` sections 3 to 6.
- **Verdict: PASS. No blocking findings.** No Critical, High or Medium findings; one Low finding,
  now fixed, and notes. Commit B5 (docs) is still to be written.

## 1. Gates

All modules were checked with `GOWORK=off`, on go1.27.5. Test runs were capped (`MemoryMax=8G`,
`MemorySwapMax=0`, test timeout).

| Check | Result |
|---|---|
| `go build`, `go vet`, `GOARCH=386 go vet`, `staticcheck`, `go mod tidy -diff`, `go mod verify`, `gofmt -l` (all three modules) | clean |
| `scripts/test-coverage.sh` | pass, every package at least 85%; `providers/mqtt` 98.2% |
| `providers/mqtt`: `-race -count=3`, `-count=20 -cpu=1,4`, `GOARCH=386 go test` | pass |
| Fuzz `FuzzReadReply`, `FuzzCheckTopic` (20 s each) | pass |
| Root `go test -count=1 ./...` | pass |
| govulncheck v1.11.0 (all three modules) | no vulnerabilities |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`; `providers/mqtt`, `scripts`, `.github`) | 0 findings on `providers/mqtt` after the L1 fix |
| Grype 0.124.0 | no vulnerabilities |
| gitleaks on the 4 commits | no leaks |
| actionlint, shellcheck (the two changed scripts) | clean |
| `github.com/Wikid82/charon` in Go files, `go.mod`, `go.sum` | zero hits |
| Trivy | **not run**: the local snap cannot read `/projects`; CI runs it |
| CodeQL | not run locally, see section 5 |

govulncheck note: `/usr/local/go` is go1.26.2, not a newer Go. It ran with the go1.27.5 toolchain's
own `bin` first on `PATH` and `GOTOOLCHAIN=local`.

## 2. Security review

- **SSRF and dialer:** the dialer is required (nil and typed nil are refused) and is the only dial,
  for all four schemes. The WebSocket library gets a one-shot `RoundTripper` over that connection,
  so it cannot dial, use a proxy or follow a redirect. `NewDialer` checks the resolved address, so
  DNS rebinding does not get past it. A custom dialer owns that check, as documented.
- **TLS and plaintext:** TLS 1.2 minimum, verification always on, `ServerName` from the URL,
  `ca_cert` replaces the roots and is capped at 64 KiB. `mqtt` and `ws` need `AllowPlaintext`.
  Userinfo, query, fragment and IPv6 zones are refused.
- **Never publish twice:** every failure from the `PUBLISH` write on is `delivery unknown` and not
  retried. At most 3 attempts of 10 s each, with backoff that ends with `ctx`. No amplification
  path.
- **Hostile broker:** MQTT replies are read into 4 bytes; nothing is sized from a declared length.
  WebSocket input is capped (8 KiB headers, 64 KiB after the upgrade, 32 messages). `ctx` closes
  the raw connection, so no read or write outlives an attempt.
- **Leaks and redaction:** errors are fixed text; only the two context errors and the
  `ErrAddressNotAllowed` sentinel are wrapped. Library, dialer, DNS and certificate error text is
  never included. Tests check for goroutine and connection leaks and for markers in errors.
- **Internals:** the module uses only the identifiers pinned in `providers/all/nested_api_test.go`.
- **Examples:** `example_test.go` has no `// Output:`, so it never dials; credentials are fake.

### Mutation testing

On scratch copies, capped. 13 of 14 mutations were caught: retry after publish, socket cap, header
cap, subprotocol check, message count, binary check, plaintext refusal, TLS minimum, close on
`ctx`, certificate retry, refused-address retry, Session Present and topic wildcards.

The survivor is removing `SetReadLimit(4096)`. This is expected: only 8 bytes of MQTT replies are
ever read from messages, so the per-message limit is never reached. It is redundant defence, and
the 64 KiB total cap is what bounds input. The existing test comment says the same. Spec 4.1's
"message over the read limit" case therefore cannot pin it.

## 3. Workflow and release changes

- `e2ee-bump.yml`: matrix over both modules with `fail-fast: false` and per-module concurrency.
  Permissions, token handling, `persist-credentials: false` and pins are unchanged, and no
  dependency code runs in the job. Matrix values are static. The e2ee branch name is unchanged.
- `module-bump.sh`: refuses an empty, `.`, unknown or traversing `MODULE`; with `providers/mqtt`
  and `v0.17.0` it reports nothing to do. A real bump (`go get`) was not run.
- `security-scan.yml`, `ci.yml`, `test-coverage.sh`: the mqtt module is scanned, gated, covered
  and required, mirroring e2ee.
- `release-please-config.json`: package added and excluded from the root. No manifest entry, as
  for e2ee. The three `feat(mqtt):` commits touch only `providers/mqtt/`; the `ci:` commit touches
  nothing there. Tag and release behaviour can only be confirmed by the release itself.
- PR rule (spec section 6): merge with a merge commit, title `chore: add the mqtt module`, and no
  body line starting `feat`, `fix`, `deps`, `perf`, `revert` or `BREAKING CHANGE`.

## 4. Findings

### L1 (Low): Semgrep `math-random-used` in `providers/mqtt/mqtt.go`. Fixed in `5ed8dec`

The backoff jitter used `math/rand/v2` (not exploitable). It now uses `crypto/rand`; the limit
passed to `rand.Int` is always positive. Re-verified on `5ed8dec`: Semgrep on `providers/mqtt`
reports 0 findings; build, vet, 386 vet, staticcheck and gofmt are clean; capped `go test -race`
passes with 98.2% coverage. The other results in this report are from `cc974ba`.

## 5. Not verified

- **No real broker was used.** No Mosquitto, EMQX or other broker is installed, and no local image
  exists; nothing was installed. Every scheme is tested against the fake broker only. Acceptance
  criterion 10 (one publish to a real Mosquitto per scheme) is open.
- **CodeQL:** its Go extractor trails `go 1.27`, so a green run proves nothing; check the
  `autobuild` log for `requires newer Go version`. Whether autobuild reaches nested modules is also
  unverified.
- Docs build (acceptance criterion 9) applies after B5.
