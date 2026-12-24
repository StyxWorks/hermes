# Spec: end-to-end encryption for the Matrix provider

## 1. Introduction

Add opt-in end-to-end encryption to `providers/matrix` through a host-supplied encryptor that lives
in its own Go module, so hosts that do not enable it get no new dependencies.

**Why in scope:** the maintainer asked for it ([issue #199](https://github.com/StyxWorks/hermes/issues/199),
follow-up to #15). Branch: `feat/matrix-encryption`, off `development`.

**Agreed direction (not reopened here):** one `matrix` provider; encryption off by default; the
encryptor is a separate module; the host supplies key storage; fail closed, never plain text;
Renovate tracks the new module like the main one; no `github.com/Wikid82/charon/*` imports.

### Out of scope

- Receiving or decrypting messages, `/sync`, key backup, interactive (emoji) verification, media.
- Login and account creation. The host supplies an access token (section 6.6).
- Refreshing access tokens, appservice tokens without a device.
- A recipient allowlist (section 12, decision M7).

## 2. Spike result: viable

Run on 2026-12-23 against a throwaway local Synapse 1.167.1 (no federation, 127.0.0.1 only, since
removed), with `maunium.net/go/mautrix` v0.34.0, `CGO_ENABLED=0`, olm driver `goolm`, made-up
accounts. The sender ran as a new process for each message, with only its state file.

| Claim | Result |
|---|---|
| A send-only client delivers a message a second client decrypts, with no `/sync` loop | Yes, including after restart, with the Megolm session reused |
| All HTTP goes through Hermes URL validation and the host's client | Yes, by giving `mautrix.Client.Client` a guarded `*http.Client`. With plain HTTP disallowed, no request left |
| A new recipient device or member gets keys; a departed member does not get the new session | Yes, by querying members and keys on every send |
| A non-cross-signed bot is seen as unverified | Yes. After cross-signing it was `cross-signed-tofu` |
| Cross-signing without the account password | Yes, for an account with no cross-signing keys (spec v1.11+) |
| A replacement device can be signed with the recovery key alone | Yes |
| A new, empty state with an already used token is detected | Yes: the server already holds device keys |
| A recipient that reset cross-signing is detected by a stored first-seen master key | Yes: `cross-signed-untrusted` |

**Trap found:** `ShareGroupSession` succeeds, and the message is sent, when a recipient got no key
(excluded as untrusted, or no one-time key and no fallback key). The encryptor must check who
actually received the session (section 6.4).

### 2.1 Homeserver calls

All under `/_matrix/client/v3`. `/sync`, filters and `/keys/changes` are not used.

| When | Method and path |
|---|---|
| Every send | `GET /account/whoami` |
| Every send | `GET /rooms/{roomId}/state/m.room.encryption/` |
| Every send | `GET /rooms/{roomId}/state/m.room.history_visibility/` |
| Every send | `GET /rooms/{roomId}/members?not_membership=leave` |
| Every send | `POST /keys/query` (all target members and the sender) |
| Every send (made by the provider) | `PUT /rooms/{roomId}/send/m.room.encrypted/{txnId}` |
| New session, device without an Olm session | `POST /keys/claim` |
| New session | `PUT /sendToDevice/m.room.encrypted/{txnId}` |
| New session, excluded or unreachable devices | `PUT /sendToDevice/m.room_key.withheld/{txnId}` and `.../org.matrix.room_key.withheld/{txnId}` |
| Setup | `POST /keys/query`, `POST /keys/upload`, `POST /keys/device_signing/upload`, `POST /keys/signatures/upload` |
| Setup | `GET` and `PUT /user/{userId}/account_data/{type}` (`m.secret_storage.default_key`, `m.secret_storage.key.*`, `m.cross_signing.*`) |

### 2.2 State that must persist

| Item | Why |
|---|---|
| Bound user ID and device ID | Refuse a token for another device |
| Olm account (pickled) and whether its keys were uploaded | The device identity |
| Olm sessions per recipient identity key (pickle, timestamps) | Reuse without claiming new one-time keys |
| Per room: outbound Megolm session (pickle, created, last used, max age, max messages, count, shared history, shared) and the set of devices that received it | Never reuse a message index; know when to rotate |
| Device signing and identity keys per recipient | Refuse a changed key for a known device ID |
| First-seen cross-signing master key per user | Trust on first use |

Not needed: inbound Megolm sessions, one-time keys (none are uploaded), message indices,
signatures (fetched again on each send), cross-signing private keys (the host keeps the recovery
key). Measured size: 2.6 KB with one recipient device, about 1 KB per further device.

### 2.3 Sizes

The `sendToDevice` body was about 2.2 KB per recipient device. `transport.MaxRequestBodyBytes`
(256 KiB) would cap a room near 115 devices and `MaxResponseBodyBytes` (1 MiB) a `keys/query`
near 600, so the new client takes its own limits.

## 3. Research findings

### 3.1 Specification (v1.20, read 2026-12-23)

- Clients **SHOULD NOT** send room keys to non-cross-signed devices, and messages from such devices
  **SHOULD NOT** be displayed ([MSC4153](https://github.com/matrix-org/matrix-spec-proposals/blob/main/proposals/4153-invisible-crypto.md),
  merged in v1.18). So the bot **must cross-sign its device**. MSC4153 itself names this for bots.
- Element announced enforcement for April 2026; its
  [support page](https://docs.element.io/latest/element-support/device-verification/how-to-verify-devices/)
  now says the date is postponed, with one month's notice. Element Web has an opt-in setting.
- `POST /keys/device_signing/upload` needs no user-interactive authentication when the account has
  no master key yet (v1.11). Replacing keys does.
- Default rotation: `rotation_period_ms` 604800000, `rotation_period_msgs` 100.
- Encryption cannot be turned off once a room has it, so a server reporting an encrypted room as
  unencrypted is misbehaving.

### 3.2 mautrix v0.34.0 (released 2026-12-16)

- `crypto.OlmMachine` needs a concrete `*mautrix.Client`, which needs an `*http.Client`. Reading
  `GET` responses and `errcode` through `transport.Wrapper.Send` is therefore not an option.
- It uses `encoding/json/v2`; it builds with this repo's Go 1.27.5 without experiments.
- `crypto.MemoryStore` has exported maps, so state can be loaded into it and read back.
- Defaults to override: responses up to 512 MiB; `MaxHTTPBackoff` 10 minutes (a `429` can sleep
  that long); `SendKeysMinTrust` unset (sends to every device).
- `UpdateSession` failures are only logged. `HTTPError` carries the `*http.Request`, **including the
  `Authorization` header**, and server-supplied text.
- Breaking changes occur in minor releases (it is `v0.x`).

### 3.3 Existing code

- `transport.Wrapper.Send` does `POST`/`PUT` only and exposes no client. `validateDestination` and
  `applyRedirectGuard` are unexported, so a guarded client must be built inside `transport`.
- `matrix.Client.Send` builds the content, then sends once through the Wrapper with a fixed
  transaction ID. Encryption slots between those two steps.
- A nested module may import this repo's `internal` packages (verified with `internal/testguard`).
  Root `go list ./...` does not see a nested module (verified).
- Release `v0.8.0` (plain Matrix) is already on `main`, so the root changes here ship as `v0.9.0`.
- No workflow runs GoReleaser. No change to `.goreleaser.yaml`.
- The Charon extraction spec does not cover Matrix.

## 4. Root module API additions

### 4.1 `transport`: guarded HTTP client (new file `transport/client.go`)

```go
// HTTPClientLimits bounds the bodies of a client returned by HTTPClient.
type HTTPClientLimits struct {
	// MaxRequestBytes caps a request body. Zero or less means
	// MaxRequestBodyBytes.
	MaxRequestBytes int64
	// MaxResponseBytes caps a response body, after any decompression. Zero or
	// less means MaxResponseBodyBytes.
	MaxResponseBytes int64
}

// HTTPClient returns an *http.Client for code that speaks a provider's API
// itself. ...
func (w *Wrapper) HTTPClient(limits HTTPClientLimits) *http.Client
```

Contract (all goes in the doc comment):

- Built from one call to the Wrapper's `ClientFactory`, on a copy. Its `Timeout`, `Jar`, transport
  and `CheckRedirect` are kept; a nil transport means `http.DefaultTransport`.
- Every request, and every redirect target, passes the same checks as `Send` (query-key rejection,
  `URLValidator`, no userinfo or fragment). The built-in validator's lookup follows the request
  context.
- Same redirect rules as `Send`: only `307`/`308` within the origin.
- A body over its limit fails with a fixed error. A refused request's body is closed.
- No retries, no header allowlist, no error sanitising: `net/http` errors can quote URLs.
- A factory that returns nil yields a client whose every request fails.

No change to `Send`. A `RoundTripper` alone was rejected: it would drop the factory's `Timeout` and
`CheckRedirect`. Re-implementing the guard in the nested module was rejected: two copies of the
SSRF code.

### 4.2 `providers/matrix`: the opt-in seam (new file `providers/matrix/encrypt.go`)

```go
// Encryptor turns the content of a room event into the content of an
// m.room.encrypted event. github.com/styxworks/hermes/providers/matrix/e2ee
// provides one. Implementations must be safe for concurrent use and must not
// put secrets in errors.
type Encryptor interface {
	Encrypt(ctx context.Context, req EncryptRequest) (json.RawMessage, error)
}

// EncryptRequest is one event to encrypt.
type EncryptRequest struct {
	HomeserverURL string
	// AccessToken is secret.
	AccessToken string
	RoomID      string
	EventType   string          // "m.room.message"
	Content     json.RawMessage // the plain event content
}
```

`Config` gains two fields:

```go
	// Encrypt turns on end-to-end encryption. If it is true and the message
	// cannot be encrypted, Send returns an error and sends nothing. It never
	// falls back to plain text.
	Encrypt bool

	// Encryptor does the encryption. Required when Encrypt is true and
	// ignored otherwise.
	Encryptor Encryptor
```

The token travels in the request so the provider's config is the only source of credentials, and
the encryptor can refuse a token that does not match its stored device.

`Send` behaviour:

| Case | Result |
|---|---|
| `Encrypt` false | As today (plain `m.room.message`, also into encrypted rooms) |
| `Encrypt` true, `Encryptor` nil | Error before rendering or any request |
| `Encryptor` returns an error | `failed to encrypt matrix message: %w`; nothing sent |
| Result is not a JSON object with `"algorithm":"m.megolm.v1.aes-sha2"` and a non-empty string `"ciphertext"`, or it has `body` or `formatted_body` | Error; nothing sent |
| Otherwise | `PUT .../send/m.room.encrypted/{txnId}` through the Wrapper. Retries reuse ciphertext and ID |

Unrendered or empty messages fail as today, before encryption.

Registry (`register.go`): optional keys `"encrypt"` (bool) and `"encryptor"` (`matrix.Encryptor`).
Strict, unlike other keys: an `"encrypt"` value that is present and not a bool (for example the
string `"true"`) is a factory error, and so is `"encrypt": true` without a usable encryptor.

Package doc and `docs/providers/matrix.md` change from "not encrypted" to "not encrypted unless
`Encrypt` is set".

## 5. New module

| | |
|---|---|
| Directory | `providers/matrix/e2ee/` |
| Module path | `github.com/styxworks/hermes/providers/matrix/e2ee`, package `e2ee` |
| Tags | `providers/matrix/e2ee/vX.Y.Z`, starting `v0.1.0` |
| `go` directive | Same as root (1.27.5) |
| Requires | `github.com/styxworks/hermes v0.9.0` (first release with section 4), `maunium.net/go/mautrix v0.34.0` |
| `go.work`, `replace` | Neither is committed. Add `go.work` and `go.work.sum` to `.gitignore` for local use |
| Imports of this repo | Only exported `transport` and `providers/matrix` in non-test code. `internal/testguard` in tests only. A non-test `internal` import would let a root refactor break a consumer's build |
| LICENSE | None in the directory: Go includes the root `LICENSE` in the module zip |

### 5.1 Dependencies and licenses (compiled packages in the spike)

| Module | License |
|---|---|
| `maunium.net/go/mautrix`, `go.mau.fi/util` | **MPL-2.0** |
| `github.com/rs/zerolog`, `github.com/tidwall/{gjson,match,pretty,sjson}`, `github.com/mattn/{go-colorable,go-isatty}` | MIT |
| `github.com/petermattis/goid` | Apache-2.0 |
| `filippo.io/edwards25519`, `golang.org/x/{crypto,exp,net,sys,text}` | BSD-3-Clause |

MPL-2.0 is file-level copyleft. Using it as an unmodified dependency keeps Hermes MIT. A host that
ships a binary with it must say where the MPL source is (MPL 3.2); the module README says so. No
mautrix code is copied into this repo.

## 6. `e2ee` technical specification

### 6.1 Exported API

```go
// Store persists the encryption state of one Matrix device. The host
// implements it (a file, a database row). The state is opaque.
type Store interface {
	// Load returns the saved state and its revision; nil, 0, nil if nothing
	// is saved.
	Load(ctx context.Context) (state []byte, revision uint64, err error)

	// Save stores state durably as revision+1, only if the stored revision
	// still equals revision; otherwise it returns ErrConflict. The check and
	// the write must be atomic.
	Save(ctx context.Context, state []byte, revision uint64) error
}

// Config configures an Encryptor.
type Config struct {
	Wrapper   *transport.Wrapper // required
	Store     Store              // required
	PickleKey []byte             // required, at least 32 random bytes; secret
	// OnSkipped, if set, is told about each recipient that was not given the
	// key. It must not block.
	OnSkipped func(context.Context, Skipped)
}

type Skipped struct {
	UserID   string
	DeviceID string // empty when the user has no usable device
	Reason   SkipReason
}

type SkipReason string // "unverified", "identity changed", "no one-time key", "keys unavailable"

func New(cfg Config) (*Encryptor, error)

// Encryptor implements matrix.Encryptor for one Matrix device. Share one
// between all Senders that use that device.
type Encryptor struct{ /* unexported */ }

var _ matrix.Encryptor = (*Encryptor)(nil)

func (e *Encryptor) Encrypt(ctx context.Context, req matrix.EncryptRequest) (json.RawMessage, error)

// Setup uploads the device's keys and cross-signs it. Call it once before the
// first Encrypt. Calling it again is safe.
func (e *Encryptor) Setup(ctx context.Context, req SetupRequest) (SetupResult, error)

// ResetUser forgets what is stored about a user (pinned identity, device keys,
// Olm sessions), so that their current identity is trusted on next use.
func (e *Encryptor) ResetUser(ctx context.Context, userID string) error

type SetupRequest struct {
	HomeserverURL string
	AccessToken   string // secret
	RecoveryKey   string // secret; needed if the account already has cross-signing
}

type SetupResult struct {
	UserID      string
	DeviceID    string
	Fingerprint string // of the device signing key, for manual verification
	// RecoveryKey is set when Setup created one. Secret, and shown only here:
	// save it, even when Setup also returns an error.
	RecoveryKey string
}

var (
	ErrNotSetUp            // Setup has not completed, or the device lost its cross-signature
	ErrRoomNotEncrypted
	ErrNoRecipients        // nobody would be able to read the message
	ErrDeviceMismatch      // state and token belong to different devices, or state was lost
	ErrRecoveryKeyRequired
	ErrConflict            // Store: another writer saved first
)
```

Each error variable has a fixed message prefixed `e2ee:`.

### 6.2 State format and storage

- One JSON document with a version number (`1`). An unknown version is an error.
- Secrets inside it are libolm-format pickles under `PickleKey`. IDs are readable.
- Loaded into a fresh `crypto.MemoryStore` on **every** call and read back. The Encryptor keeps no
  key material between calls, so a failed call leaves nothing half-updated in memory.
- **Persist before send:** the guarded client is wrapped so that, before every non-`GET` request, a
  changed state is saved; a failed save fails the request. A last save happens before `Encrypt`
  returns ciphertext. This also covers the errors mautrix only logs.
- `ErrConflict` restarts the whole call, at most 3 times.
- A `ctx`-aware lock serialises calls on one Encryptor. Across processes, the revision check does:
  the loser never sends its ciphertext.
- **Never restore an old copy of the state** (from a backup, say): it rewinds the ratchets and can
  reuse message keys. Create a new device instead. Documented; it cannot be detected reliably.

### 6.3 Client setup

- `Wrapper.HTTPClient` with 16 MiB request and response limits, one per call.
- `mautrix.Client`: `DefaultHTTPRetries` 2, short `DefaultHTTPBackoff`, `MaxHTTPBackoff` 2s.
- Logging off: discard loggers on the client, the machine **and** the context passed to mautrix, so
  a logger the host put in `ctx` receives nothing.
- `DontStoreOutboundKeys` true. `Destroy` the machine before returning.
- `recover` in every exported method: mautrix panics on some internal failures.

### 6.4 `Encrypt` flow

1. Load state. `whoami`; the user and device must match the state, else `ErrDeviceMismatch`. No
   device ID in the answer is an error. Keys not uploaded: `ErrNotSetUp`.
2. `m.room.encryption`: `M_NOT_FOUND` is `ErrRoomNotEncrypted`; any algorithm but
   `m.megolm.v1.aes-sha2` is an error.
3. History visibility (`M_NOT_FOUND` means `shared`). Targets: joined members, plus invited members
   unless visibility is `joined` (client convention, as in matrix-js-sdk).
4. `keys/query` for targets and self. Use only what this answer returns: users it omits are reported
   "keys unavailable" and left out, not served from stored devices.
5. The own device must be cross-signed by the pinned own master key, else `ErrNotSetUp`.
6. Eligible: every other device with trust at least `TrustStateCrossSignedTOFU`
   (`SendKeysMinTrust` set to the same). More than 1000 devices in the room is an error.
7. Reuse the room's session only if it is not expired and both the eligible devices (user, device,
   identity key) and the shared-history flag equal what is stored with it. Otherwise drop it, share
   a new one, and record the devices that **received** it (`OGSAlreadyShared`). A device that got
   no key therefore causes a new attempt on the next send.
8. **Recipient rule:** at least one device of another user must have received the session, or, when
   the room has no other member, one other device of the sender. Else `ErrNoRecipients`. Report the
   rest through `OnSkipped`.
9. Encrypt, save, return.

### 6.5 `Setup` flow

1. `whoami`; bind user and device to the state.
2. New state: if the server already has keys for this device, `ErrDeviceMismatch` (the token was
   used by another client, or the state was lost). Else create the account, save, upload identity
   keys **without one-time keys**.
3. Device already signed by the account's master key: return.
4. Account has a master key: without `RecoveryKey`, `ErrRecoveryKeyRequired`; with it, read the
   keys from secret storage and sign the device.
5. No master key: if a default secret-storage key already exists, return an error (replacing its
   pointer would orphan that account's secrets; use a dedicated account). Else, in this order:
   create the storage key, upload the three private keys encrypted under it, set it as default,
   publish the public keys, sign the device. Every failure before "publish" can simply be retried;
   from "publish" on, `SetupResult.RecoveryKey` is returned even with an error.

Use the individual mautrix functions, not `GenerateAndUploadCrossSigningKeys`, which drops the
recovery key if a late step fails.

### 6.6 Account and device setup (documented for users)

- Use a **dedicated bot account**, invited and joined to the room.
- Create a **new device** for Hermes and give its token to nothing else:
  `POST /_matrix/client/v3/login` with `m.login.password`. A token copied from Element will not
  work: that device already has keys.
- Run `Setup` once; store the recovery key.
- After state loss: log in a new device, run `Setup` with the recovery key, update the token.

For Charon, the checkbox maps to `encrypt`; ticking it runs `Setup` and shows the recovery key.

### 6.7 Errors

- Never wrap or format a mautrix error: it holds the request with the bearer token. Map to
  `e2ee: <step> failed: M_CODE` (code matching `^M_[A-Z0-9_]{1,64}$`), or `status N`, or a fixed
  reason. Context errors wrap `ctx.Err()`. `Store` errors are wrapped as returned.
- No error holds the token, recovery key, pickle key, state, or server-supplied text.

## 7. Security: what a malicious homeserver can do

| Action | Outcome |
|---|---|
| Report the room as unencrypted | `ErrRoomNotEncrypted`; no plain text |
| Add a device without cross-signing to a user | Excluded |
| Replace a user's cross-signing identity after first contact | Excluded (pinned) |
| Present a false identity at first contact | **Accepted.** Trust on first use |
| **Add a member of its own to the room, or to the member list only** | **It gets the key.** Matrix membership is server-controlled; a bot has no human to notice. See decision M7 |
| Withhold devices or members | Denial of service; reported or `ErrNoRecipients` |
| Huge or slow responses | Capped; bounded by the client timeout and `ctx` |
| Redirect elsewhere | Refused |
| Claim forged one-time keys | Signature check fails; device skipped |

Metadata (sender, room, time, size) stays visible, as for any Matrix client.

SSRF: every request goes through the Wrapper's validator and the host's client. Only the configured
homeserver is contacted: no `.well-known`, no media.

### Known limitations (documented)

- No `/sync`: the bot never answers key requests and cannot repair a broken Olm session
  (`ResetUser` forces new ones). To-device messages sent to the bot stay queued on the server.
- A user who resets their identity gets nothing until `ResetUser`.

## 8. Repository changes

### 8.1 Coverage, CI, hooks, scripts

`go list ./...`, `go build`, `go vet`, `staticcheck` and `govulncheck` at the root **do not cover
the new module today**.

| File | Change |
|---|---|
| `scripts/test-coverage.sh` | Loop over every directory holding a `go.mod` (skip hidden ones), with `GOWORK=off`, same per-package 85% rule; each writes its own `coverage.out`; any failure fails the script. Also fail if `providers/matrix/e2ee` is not among them |
| `.github/workflows/ci.yml` | New job for the module: `CGO_ENABLED=0 go build`, vet, staticcheck, with `GOWORK=off` (the pinned root, what consumers get). A second step creates a temporary `go.work` for both modules and tests again, so a root change that breaks the module fails. Runs on every PR, no path filter. Codecov gets both files; `cache-dependency-path` lists both `go.sum` |
| `security-scan.yml` govulncheck | Scan and gate each module; second SARIF with category `govulncheck-e2ee` |
| `security-scan.yml` Semgrep, Grype, Trivy | No change expected: they scan the tree. **Not verified locally.** Confirm on the first run that mautrix appears in the Grype and Trivy catalogs |
| `codeql.yml` | No change expected: the autobuilder searches for `go.mod` files (its log says "Found 1 go.mod files" today). Confirm it says 2 and has no extraction errors |
| `lefthook.yml`, `scripts/pre-commit-hooks/staticcheck.sh` | Vet and staticcheck both modules |
| `scripts/hermes_dep_update.sh` | Add the module to `GO_MODULES`. (Its closing `go work sync` needs a `go.work`; with none committed, remove or guard it) |

`testguard_coverage_test.go` already walks into the nested directory. The module's `main_test.go`
calls `testguard.Run(m)`.

### 8.2 release-please

```json
"packages": {
  ".": {
    "include-component-in-tag": false,
    "exclude-paths": ["providers/matrix/e2ee"]
  },
  "providers/matrix/e2ee": {
    "component": "providers/matrix/e2ee",
    "include-component-in-tag": true,
    "tag-separator": "/",
    "initial-version": "0.1.0",
    "bump-minor-pre-major": true
  }
}
```

- No manifest entry is added; release-please creates it.
- `exclude-paths` skips a commit for the root only when **all** its files are under the path.
- This repo merges with merge commits, and a `feat:` merge title is a changelog entry of its own
  (see `v0.8.0`). PR 2 touches root files, so **its merge title must be `chore:`**, or it releases
  the root too.
- Not verified without a token. Check the first release PR: tag `providers/matrix/e2ee/v0.1.0`,
  root version unchanged.

### 8.3 Renovate

Local dry run (`renovate` 45.49.13, `--platform=local --dry-run=lookup`, scratch copy with a stub
nested `go.mod`, no token):

- The `gomod` manager matched both `go.mod` files.
- Updates were found for the module's direct, indirect and `go` entries, including
  `github.com/styxworks/hermes` itself.
- A dependency in both modules gets one branch, so one PR.

Not verified there: `baseBranchPatterns`, automerge, commit titles, artifact updates. The rules in
`renovate.json` have no path filter for `gomod`, so they apply unchanged: `development`, automerge
(majors manual), indirect deps tracked, `fix(deps):`.

Consequences: `fix(deps):` on the module releases only the module; a shared dependency releases
both. Each root release produces a PR raising the module's required root version (decision M6).

Change: add `"gomodTidy"` to `postUpdateOptions`, so each module's `go.sum` stays tidy.

A mautrix bump automerges when CI passes, so the tests in section 9 are the gate. mautrix minor
releases with breaking changes will fail CI and wait for a fix.

## 9. Tests

- **transport:** validator called for first request and redirect; blocked URL sends nothing; cross
  origin, `302`, redirect loop (server stops after 50); request and response limits; factory
  `Timeout` and `CheckRedirect` kept; nil factory client.
- **matrix:** fake `Encryptor`; every row of the section 4.2 table; a failing encryptor leaves the
  fake server with zero `PUT`s; registry strictness.
- **e2ee:** an own fake homeserver (`httptest`) for the calls in 2.1, which **answers 500 after 500
  requests** and limits body sizes. Recipients are mautrix `OlmMachine`s against the same fake, so
  tests decrypt what was sent. No testify, no SQLite.
  - Round trip; reuse after reload; rotation on join, leave, new device, visibility change, expiry.
  - Unverified, identity changed, no one-time key, omitted user, `ErrNoRecipients`, `ResetUser`.
  - Every `Setup` branch, including failure after publish returning the recovery key.
  - `Store`: save failure means no `sendToDevice` and no ciphertext; conflict retry is bounded;
    state from another device; unknown version.
  - No error text contains the token, keys or server text.
  - **Field guard:** reflect over the mautrix structs the state codec copies (`OlmAccount`,
    `OlmSession`, `OutboundGroupSession`, `TimeMixin`, `id.Device`, `MemoryStore`) and fail on an
    unknown exported field, so an automerged bump cannot silently drop state.
- **Integration** (`//go:build integration`, module only): skipped unless `HERMES_MATRIX_TEST_URL`
  and test credentials are set, loopback only. The module README gives the `docker run` commands.
  CI does not start a homeserver.
- `example_test.go`: `New`, `Setup`, use with `matrix.New`; compiled, not run; fake credentials.

All test runs use the memory cap from `CLAUDE.md`.

## 10. Commit slicing and PR split

Two PRs, with a root release between them, so the module can require a real version.

### PR 1: root module (this branch)

| # | Commit | Files | Gate |
|---|---|---|---|
| 1 | `docs: plan Matrix encryption` | this file | n/a |
| 2 | `feat: add a guarded HTTP client to the transport` | `transport/client.go`, `client_test.go`, `example_test.go` | Definition of Done |
| 3 | `feat: add an opt-in encryptor to the Matrix provider` | `providers/matrix/{encrypt,matrix,register}.go` and tests | Definition of Done; depends on 1 only |
| 4 | `docs: document the Matrix encryption seam` | `docs/providers/matrix.md`, `README.md`, `docs/INTEGRATION.md`, `ARCHITECTURE.md` | docs site build |
| 5 | `docs: add the QA report` | `docs/reports/qa_report.md` | n/a |

Then promote and release `v0.9.0`.

### PR 2: the module (new branch `feat/matrix-e2ee-module`)

| # | Commit | Scope | Gate |
|---|---|---|---|
| 1 | `ci: cover nested Go modules` | section 8.1; works with one module too | actionlint, shellcheck, script passes (the "e2ee present" check comes in commit 3) |
| 2 | `chore: release and update the nested module separately` | release-please, Renovate, `.gitignore` | JSON valid |
| 3 | `feat: add the Matrix encryption module state` | `go.mod`, `go.sum`, state codec, `Store`, field guard | build, vet, staticcheck, tests, 85% |
| 4 | `feat: encrypt Matrix messages` | `Encryptor.Encrypt`, `ResetUser`, fake homeserver | same |
| 5 | `feat: set up and cross-sign the Matrix device` | `Setup`, `example_test.go`, integration test | same |
| 6 | `docs: document Matrix encryption` | module `README.md`, `docs/providers/matrix.md`, `README.md`, `SECURITY.md`, `ARCHITECTURE.md`, `CONTRIBUTING.md`, `CLAUDE.md` layout note | docs site build |
| 7 | `docs: add the QA report` | `docs/reports/qa_report.md` | n/a |

Commits 3 to 5 touch only `providers/matrix/e2ee/`. Merge title: `chore:` (section 8.2).

Commit 4 cannot be tested end to end without a set-up device: its tests create the cross-signing
state with mautrix directly.

## 11. Acceptance criteria

- [ ] `go build`, `go vet`, `staticcheck` clean in both modules; module builds with `CGO_ENABLED=0`
- [ ] Tests pass, every package at 85% or more, in both modules
- [ ] Doc comments on every new exported identifier
- [ ] No `github.com/Wikid82/charon/*` import
- [ ] Root `go.mod` and `go.sum` unchanged
- [ ] With `Encrypt` false, behaviour is unchanged
- [ ] With `Encrypt` true, no path sends plain text
- [ ] A manual run against a local homeserver: Element shows the message, from a cross-signed
      device, with "exclude insecure devices" on
- [ ] CI shows the module built, tested and scanned

## 12. Decisions for the maintainer

| # | Decision | Recommendation |
|---|---|---|
| M1 | Module location: `providers/matrix/e2ee` (long tag) or a top-level directory | `providers/matrix/e2ee` |
| M2 | Release `v0.9.0` between the PRs, or one PR requiring a pseudo-version | Release between |
| M3 | Non-cross-signed recipient devices: excluded, or an option to include them | Exclude, no option in v1 (adding one later breaks nothing). Users with an unverified device will not read alerts on it |
| M4 | A user's identity changes: pin first seen, or accept any cross-signed | Pin, with `ResetUser` |
| M5 | Some recipients cannot get the key: send anyway and report, or fail | Send and report; fail only when nobody can read. Failing would make hosts retry and post duplicates |
| M6 | Renovate raising the module's root requirement after each root release (releases the module) | Keep the same rules, as asked. To stop the extra releases, give that one dependency `semanticCommitType: chore` |
| M7 | Recipient allowlist against a server injecting members | Not in v1; document the limit. Add `Config.AllowedUsers` if the homeserver is not trusted |
| M8 | A `Login` helper so a host can ask for a password instead of a token | Not in v1; document the `curl` call |
