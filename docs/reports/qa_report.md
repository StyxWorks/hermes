# QA / Security Report: Matrix encryption module (PR 2)

- **Date**: 2026-12-24
- **Scope**: `git diff feed0d7..HEAD` (`62ea357` to `2822759`) on `feat/matrix-e2ee-module`: CI and
  release support for nested modules, and the new module `providers/matrix/e2ee`.
- **Reference**: `docs/plans/current_spec.md`.
- **Verdict: PASS for the code. No CRITICAL or HIGH findings.** One MEDIUM release finding, which
  should be fixed before the pull request is opened. Two LOW findings. No code was changed.
- **Nothing was tested against a live homeserver.** Results come from the module's fake homeserver,
  probes against it and reading the code, including the parts of mautrix v0.34.0 it calls.
- The module documentation comes after this review and was not reviewed.

## 1. Findings

### MEDIUM-1: a `feat:` commit of the module would also release the root module

`0bffddf` (`feat: encrypt Matrix messages`) changes `providers/matrix/e2ee/` and also
`docs/plans/current_spec.md`. release-please `exclude-paths` leaves a commit out of the root package
only when **all** of its files are under an excluded path. The root package would therefore count this
`feat:`, cut a minor release with no root code change, and list the encryption feature in the root
changelog. Published Go tags cannot be taken back. This breaks the rule in spec section 8.2.

Checked with `git show --name-only` on each commit: it is the only `feat:` commit that touches a file
outside the module. The effect on release-please is from its documented rule; it was not run.

**Remediation:** during the planned rebase, move the `current_spec.md` change out of `0bffddf` into a
`docs:` or `chore:` commit. No `origin/feat/matrix-e2ee-module` ref exists locally, so this needs no
force push.

### LOW-1: one unparsable member event stops every send

The member list is parsed as a whole, with a strict parser. A probe that added a lone UTF-16
surrogate (`"\ud800"`) to one member event made `Encrypt` fail with
`list the room's members failed: no usable answer`. It fails closed: nothing is sent.

Whether a real homeserver ever serves such an event was **not** verified; a server that enforces
canonical JSON should refuse it.

**Remediation:** check this against Synapse. If it can be served, re-encode the members answer
leniently in `keyFilter`, or decode it event by event, with a test.

### LOW-2: a member can exhaust limits that stop every send

The `keys/query` answer is capped at 16 MiB. The 16 KiB per-entry filter runs after that cap, so it
does not help once the whole answer is too large. A probe with an 18 MiB answer, all of it one
member's devices, made `Encrypt` fail with `query keys failed: no usable answer`. It fails closed.

From reading the code, not probed: a few member accounts with many cross-signed devices can pass the
1000 eligible device limit, which also fails the send. About 20 accounts at 500 devices each can fill
the 10000 stored devices, after which new devices get no key until `ResetUser`.

**Remediation:** document these in the module README. `AllowedUsers` already limits the damage,
because users that are not listed are left out of the query. Querying users in batches would be a
later improvement.

## 2. Gates

All test runs were memory-capped (8 GB, no swap) with a timeout, on a copy of HEAD in a scratch
directory. Because the module builds only with a local `go.work` until root `v0.9.0` is released, the
copy used a temporary `replace` to this checkout of the root, with `GOWORK=off`.

| Gate | Result |
|---|---|
| Root: `go build`, `go vet`, `staticcheck`, the last two also with `-tags=integration` | PASS |
| Module: the same, with `CGO_ENABLED=0` for the build | PASS |
| `gofmt -l .` | PASS (empty) |
| `scripts/test-coverage.sh`, both modules | PASS |
| Root coverage | total 96.7%, lowest package 87.1% (`providers/webpush`) |
| Module coverage (minimum 85%) | 95.7% |
| `go test -race -count=5`, module | PASS |
| `go test -race -count=3`: `transport`, `providers/matrix`, `providers/all` | PASS |
| `go test -shuffle=on -count=8`, module | PASS |
| `go test -tags=integration`, module | **Skipped**: no homeserver configured |
| govulncheck v1.11.0, root and module | PASS: no vulnerabilities |
| Semgrep (`p/golang`, `p/secrets`) | PASS: no findings. Its default ignore list skips test files |
| gitleaks (`feed0d7..HEAD`) | PASS: no leaks |
| Grype 0.124.0 (`dir:.`) | PASS: none. Its catalog includes `maunium.net/go/mautrix` v0.34.0 |
| gosec (through golangci-lint) | No real issue in changed code. `codec.go:56` G407 is a false positive: the nonce is nil and GCM makes a random one. Other hits are in tests or in files this change does not touch |
| actionlint, shellcheck, JSON syntax of the release and Renovate configs | PASS |
| Charon import grep (`*.go`, `go.mod`, `go.sum`) | PASS (no hits) |
| Root `go.mod`, `go.sum` | Unchanged |

Run govulncheck locally with the Go 1.27.5 `bin` directory first on `PATH`, or it fails to load the
standard library.

### Not run

- **CodeQL does not count as covering this code.** When the pull request runs, the `autobuild` log
  must show both modules and no "requires newer Go version" (see `CLAUDE.md`).
- Trivy (not installed). CI itself. release-please and a Renovate dry run.
- A negative test of the coverage script's "module not found" check, and `go mod verify` and
  `go mod tidy -diff` for the module: the command was blocked by the session's permission check.
  The first was read in the script.
- Mutation testing.
- The manual run of spec section 10. It is a release gate and this review does not replace it.

## 3. Security review

| Area | Result |
|---|---|
| SSRF | Every request of the module, secret storage included, goes through the client from `Wrapper.HTTPClient`. The key filter wraps its transport and does not replace it. No other HTTP client, no discovery, no media |
| Fail closed | No path sends plain text. Only five string fields leave the encryptor, and the provider checks them again. No failing probe returned content |
| Secret leakage | mautrix errors are never wrapped or formatted. Logging is discarded on the client, the machine and the context. Panic values are dropped. Examples and fixtures use made-up credentials |
| State sealing | AES-256-GCM, random nonce, HKDF-derived keys, version as additional data. A damaged or unknown blob is an error. Rollback of pins is a documented limit |
| Sessions | Never persisted. Dropped when the account in the state changes, on a panic, and per room on any failed call |
| Concurrency | The session cache is used only under the lock, `OnSkipped` runs outside it, `-race` is clean |
| Retries and amplification | 2 retries per request with at most 2 s backoff, at most 3 restarts on `ErrConflict` |
| Identity checks | A changed device key, a changed master key and a self-signing key that the pinned master did not sign all exclude the device. `Setup` writes nothing before the recovery key matches the published identity |

### Later hardening commits (`fac324b`, `010bf14`, `2822759`)

- Probes with one hostile cross-signed member skipped only that member, and the other recipient could
  decrypt: zero, short, malformed and line-broken identity keys, a short self-signing key, a short
  master key, a one-time key with a bad curve point, and a lone surrogate in a device entry.
- Counting identity key claims only among eligible devices holds: ineligible devices stay below the
  trust level mautrix needs to send a key, and the shared set is checked against the eligible set.
- While the room key is shared, every answer goes through the `keys/claim` filter, so a `keys/query`
  made by mautrix at that point would skip the key filter. No such path is reachable: every user
  passed to the share already has a device list in the per-call store.
- A 45 s fuzz run of `blunt`, `filterKeys` and `filterClaim` (inputs capped at 64 KiB) found no panic,
  no length change and no invalid output.

## 4. CI and release configuration

- The nested-module steps are inside the required jobs, so they gate merges. A failure in any module
  stops the loop.
- The "Test nested modules against this root" step was reproduced: `go work init` wrote the workspace
  outside the checkout and the tests passed.
- The govulncheck SARIF path rewrite ran without error, but with no findings, so it was **not**
  exercised on a real result.
- `release-please-config.json`: apart from MEDIUM-1, check the first release PR for the tag
  `providers/matrix/e2ee/v0.1.0` and that the root tag keeps its `vX.Y.Z` form.
- Only `maunium.net/go/mautrix` is held back from automerge and pinned by a test. The module's other
  dependencies follow the normal rules.

## 5. For the documentation commit

- `SECURITY.md` says the library's packages import no third-party modules, and that Hermes ships no
  `Encryptor`. Both need updating.
- Note the MPL-2.0 licence of mautrix and `go.mau.fi/util`, the limits in LOW-2, and that CodeQL does
  not yet cover the code.
