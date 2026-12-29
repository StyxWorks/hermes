# QA / Security Report: MQTT PR A, the dialer and the direct connection (issue #235)

- **Date**: 2026-12-29
- **Scope**: `origin/development...411892c` on `feat/mqtt-provider` (code commits `52eed14`,
  `056b4ec`, `411892c`), against `docs/plans/current_spec.md` sections 3.1, 3.11 and 6.
- **Verdict: PASS. No blocking findings.** No Critical, High, Medium or Low findings; notes only.
  Commit A4 (docs) is still to be written.

## 1. Gates

Test runs were capped (`MemoryMax=8G`, `MemorySwapMax=0`, test timeout).

| Check | Result |
|---|---|
| `go build`, `go vet`, `staticcheck`, `GOARCH=386 go vet` (root and `providers/matrix/e2ee`), `gofmt -l` | clean |
| `go test -count=1 ./...` | pass |
| `go test -race` on root, `transport`, `providers/all` | pass |
| `scripts/test-coverage.sh` | pass, every package at least 85% (e2ee total 95.7%) |
| Coverage of touched packages | root 100%, `transport` 98.6%, `transport/dialer.go` 100%, `providers/all` has no statements |
| govulncheck v1.11.0 (root and e2ee) | no vulnerabilities |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`) | 0 findings, 0 errors |
| Grype 0.124.0 and gate | no blocking findings |
| Trivy 0.52.2 (`fs`, vuln and secret) and gate | no blocking findings, limited (see section 5) |
| gitleaks on the 8 branch commits | no leaks |
| `github.com/Wikid82/charon` in Go files, `go.mod`, `go.sum` | zero hits |

## 2. Security review of `transport.NewDialer`

Probes and mutations ran on a scratch clone, capped.

- **Refused on real dials:** empty host (TCP and UDP), `localhost`, `LOCALHOST.`, `::ffff:7f00:1`,
  `0.0.0.0`, `::`, `::1%lo`. Short, decimal, hex and octal spellings of loopback did not resolve.
- **Other `Dialer` methods:** `DialTCP` to loopback and `DialUnix` are refused. `DialUDP` with no
  remote address fails with `missing address`, so it gives no unconnected socket. `DialIP` could
  not be exercised without privileges; `ip4`/`ip6` networks are refused by the control function
  (table test).
- **Address forms:** IPv4-mapped, NAT64 and 6to4 forms of loopback, private and metadata
  addresses are refused, as is `fd00:ec2::254`. Unspecified and multicast are refused even with
  an `allow` prefix.
- **DNS rebinding:** the check runs on the resolved address in `ControlContext`, so there is no
  gap between check and connect. No proxy or environment variable is read.
- **`allow`:** copied; zones are dropped before matching.
- **Mutations:** removing the network check, the copy of `allow`, the unmapping, the zone drop,
  the unspecified check, the multicast check, the refusal of unparseable addresses or the private
  address check was caught by the tests in every case (8 of 8).
- **Retries and HTTP path:** `retry.go`, `Wrapper` and `DefaultURLValidator` are unchanged.
- **Secrets:** no credential reaches the dialer. Its dial errors name the destination address
  (standard `net.OpError`), so PR B must not wrap their text, as spec 3.8 already requires.

`ConnectionDirect` is additive and no provider uses it yet. `nested_api_test.go` pins exactly the
list in spec 3.11, and `providers/matrix/e2ee` imports no other internal package than
`testguard` (test only). No existing exported signature changes.

## 3. Findings

| # | Severity | Finding | Remediation |
|---|---|---|---|
| INFO-1 | INFO (pre-existing) | Both the dialer and `DefaultURLValidator` accept `fec0::/10` (deprecated site-local), `198.18.0.0/15` (benchmarking), Teredo, IPv4-compatible `::7f00:1` and IPv4-translated `::ffff:0:7f00:1`. Probed at the check; reachability of any of them depends on unusual host routing, and none was shown to reach a service. Not introduced by this branch, and matches spec 3.1 ("judged like DefaultURLValidator") | Optional, outside this PR: consider adding `fec0::/10` and `198.18.0.0/15` to `privateCIDRs` |
| INFO-2 | INFO (docs) | `NewDialer` also refuses every network but TCP and UDP. Its doc comment says so; the doc comment quoted in spec 3.1 does not | Mention it in the A4 docs |
| INFO-3 | INFO (docs) | `README.md`, `docs/INTEGRATION.md`, `ARCHITECTURE.md` (including the additive-only rule of spec 3.11) and `SECURITY.md` updates are not written | Commit A4 before merge |
| INFO-4 | INFO | The branch is behind `origin/development` by the v0.16.0 release commits. A two-dot diff therefore appears to revert them; the three-dot diff does not, and `git merge-tree` merges cleanly. Gates ran on the branch head, not the merge result | None needed; CI on the PR tests the merge |

## 4. Local tool notes

- `govulncheck` fails to load packages if `/bin/go` (1.26.8) is first on `PATH`; it passed with
  the 1.27.5 toolchain's `bin` directory first.
- `scripts/security/check-suppressions.sh` stops locally with `could not parse .grype.yaml`. The
  branch changes neither the script nor the ignore files; CI runs it.

## 5. Not covered

- **CodeQL was not run.** Its Go extractor has trailed this module's `go` directive (see
  `CLAUDE.md`). A green run counts only after the `autobuild` log is checked for
  `requires newer Go version`.
- **Trivy:** the local version is older than the CI pin and reported no language files scanned, so
  its pass says nothing about Go dependencies. govulncheck and Grype cover them.
- The docs site build (no docs changes yet), GitHub Actions on this branch, upload-based and cloud
  scanners, live endpoints.
