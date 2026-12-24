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
- **Creating or resetting cross-signing keys.** The account must already have them (section 6.6).
  Creating them can come later as a separate, additive method.
- Login and account creation. The host supplies an access token.
- Refreshing access tokens, appservice tokens without a device.

## 2. Spike result: viable

Run on 2026-12-23 against a throwaway local Synapse 1.167.1 (no federation, 127.0.0.1 only, since
removed), with `maunium.net/go/mautrix` v0.34.0, `CGO_ENABLED=0`, olm driver `goolm`, made-up
accounts. The sender ran as a new process for each message, with only its state file.

| Claim | Result |
|---|---|
| A send-only client delivers a message a second client decrypts, with no `/sync` loop | Yes, including after restart. (The spike also reused the Megolm session across restarts; this design deliberately does not, section 6.2) |
| All HTTP goes through Hermes URL validation and the host's client | Yes, by giving `mautrix.Client.Client` a guarded `*http.Client`. With plain HTTP disallowed, no request left |
| A new recipient device or member gets keys; a departed member does not get the new session | Yes, by querying members and keys on every send |
| A non-cross-signed bot is seen as unverified | Yes. After cross-signing it was `cross-signed-tofu` |
| A new device can be signed with the recovery key alone | Yes, **with cross-signing created by mautrix.** Cross-signing created by Element was not tested |
| A new, empty state with an already used token is detected | Yes: the server already holds device keys |
| A recipient that reset cross-signing is detected by a stored first-seen master key | Yes: `cross-signed-untrusted` |

The spike also created cross-signing keys without the account password (spec v1.11+). Version 1
does not use that.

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
| Setup | `GET /account/whoami`, `POST /keys/query`, `POST /keys/upload`, `POST /keys/signatures/upload` |
| Setup with a recovery key | `GET /user/{userId}/account_data/{type}` (`m.secret_storage.default_key`, `m.secret_storage.key.*`, `m.cross_signing.*`) |

### 2.2 State

Persisted through the host's `Store`:

| Item | Why |
|---|---|
| Bound user ID and device ID | Refuse a token for another device |
| Olm account (pickled) and whether its keys were uploaded | The device identity |
| Device signing and identity keys per recipient | Refuse a changed key for a known device ID |
| First-seen cross-signing master key per other user | Trust on first use |
| The bot's own master key, taken from secret storage | Never trust the server's word for our own identity |

Kept in memory only, never persisted: Olm sessions, outbound Megolm sessions, which devices
received each. Not needed at all: inbound Megolm sessions, one-time keys (none are uploaded),
signatures (fetched again on each send), cross-signing private keys.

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
  now says the date is postponed, with one month's notice. Element Web can opt in with "exclude
  insecure devices", which is a **Labs flag** (seen in the Element rehearsal), not the "only send to
  verified users" setting.
- Default rotation: `rotation_period_ms` 604800000, `rotation_period_msgs` 100.
- Encryption cannot be turned off once a room has it, so a server reporting an encrypted room as
  unencrypted is misbehaving.

### 3.2 mautrix v0.34.0 (released 2026-12-16)

- `crypto.OlmMachine` needs a concrete `*mautrix.Client`, which needs an `*http.Client`. Reading
  `GET` responses and `errcode` through `transport.Wrapper.Send` is therefore not an option.
- It uses `encoding/json/v2`; it builds with this repo's Go 1.27.5 without experiments.
- `crypto.MemoryStore` has exported maps, so state and sessions can be put in and read back.
- Defaults to override: responses up to 512 MiB; `MaxHTTPBackoff` 10 minutes (a `429` can sleep
  that long); `SendKeysMinTrust` unset (sends to every device).
- A device whose identity or signing key changed is kept with its **old** keys and marked
  `TrustStateDeviceKeyMismatch`, but `ResolveTrustContext` ignores that mark and can still return
  cross-signed TOFU.
- The first-seen master key is kept (`First`), but every key in a `master_keys` entry is stored.
- `HTTPError` carries the `*http.Request`, **including the `Authorization` header**, and
  server-supplied text.
- Breaking changes occur in minor releases (it is `v0.x`).

### 3.3 Existing code

- `transport.Wrapper.Send` does `POST`/`PUT` only and exposes no client. It sends to the URL the
  validator **returned**, with `Host` overwritten (`buildSafeRequestURL`). `validateDestination` and
  `applyRedirectGuard` are unexported, so a guarded client must be built inside `transport`.
- `matrix.Client.Send` builds the content (which always has `"m.mentions": {}`), then sends once
  through the Wrapper with a fixed transaction ID. Encryption slots between those two steps.
  mautrix leaves mentions inside the ciphertext unless `PlaintextMentions` is set.
- A nested module may import this repo's `internal` packages (verified with `internal/testguard`).
  Root `go list ./...` does not see a nested module (verified).
- Release `v0.8.0` (plain Matrix) is already on `main`, so the root changes here ship as `v0.9.0`.
- Required checks on `development`: `Build, Vet, Lint, Test`, `govulncheck`, `Grype`, `Semgrep`,
  `Trivy (filesystem)`, `Suppressions documented`, `CodeQL analysis (go)`.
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
	// MaxResponseBytes caps a response body as the client receives it, after
	// decompression. Zero or less means MaxResponseBodyBytes.
	MaxResponseBytes int64
}

// HTTPClient returns an *http.Client, bound to the origin of baseURL, for
// code that speaks a provider's API itself. ...
func (w *Wrapper) HTTPClient(baseURL string, limits HTTPClientLimits) (*http.Client, error)
```

Contract (all goes in the doc comment):

- `baseURL` must be an `http` or `https` URL with a host and no userinfo, query or fragment; its
  path is not used. The validator is not asked about it here. An error is also returned if the
  `ClientFactory` returns nil.
- Built from one call to the factory, on a copy. Its `Timeout`, `Jar`, transport and
  `CheckRedirect` are kept; a nil transport means `http.DefaultTransport`.
- A request outside the origin of `baseURL` is refused before the validator is asked. "Origin" is
  the same rule as for redirects (`sameOrigin`).
- Each request, and each redirect target, gets the checks of `Send` (query-key rejection,
  `URLValidator`, no userinfo or fragment). The request is **cloned** and sent to the URL the
  validator **returned**, with `Host` set from it, overriding any `Host` the caller set. The
  caller's request is not modified. A relative redirect resolves against the URL as requested, and
  the result is checked and rewritten again.
- Same redirect rules as `Send`: only `307`/`308` within the origin, whatever the request method. A
  redirect target outside the origin is validated first and then refused. The validator may be asked
  twice about each redirect target.
- The headers `Host`, `Content-Length`, `Transfer-Encoding`, `Trailer`, `Connection`, `Upgrade` and
  `Accept-Encoding` are removed in any letter case, and the caller's `TransferEncoding` and `Trailer`
  fields are cleared: they could change how the request is framed or routed.
- Without `Accept-Encoding` the transport decompresses transparently, so the response limit applies
  to the decompressed bytes. A response still marked with a `Content-Encoding` other than `identity`
  fails.
- If the validator returns a URL of another origin, or the caller set another `Host`, `Cookie`
  headers are removed from the request and `Set-Cookie` from the response.
- `CloseIdleConnections` is forwarded to the factory's transport.
- The request body, of known or unknown length, is read up to the limit before anything is sent; a
  longer one fails and sends nothing. A refused request's body is closed.
- No retries, no header allowlist, no error sanitising: `net/http` errors can quote URLs.
- **Wrap the returned client's `Transport`; never replace it**, as the checks live there. A wrapper
  must forward `CloseIdleConnections`, **the `e2ee` `keys/query` filter (section 6.3) included**.
  Keep the client's `CheckRedirect` too.
- As for `Send`, the factory's client must check IP addresses at dial time: URL validation alone
  does not stop DNS rebinding.

No change to `Send`. A bare `RoundTripper` was rejected: it would drop the factory's `Timeout` and
`CheckRedirect`. Re-implementing the guard in the nested module was rejected: two copies of the
SSRF code.

### 4.2 `providers/matrix`: the opt-in seam (new file `providers/matrix/encrypt.go`)

```go
// Encryptor turns the content of an m.room.message event into the content of
// an m.room.encrypted event. Hermes does not ship an implementation yet: one is
// planned as a separate module, github.com/styxworks/hermes/providers/matrix/e2ee
// (issue 199). Implementations must be safe for concurrent use and must not put
// secrets in errors.
type Encryptor interface {
	Encrypt(ctx context.Context, req EncryptRequest) (json.RawMessage, error)
}

// EncryptRequest is one message to encrypt.
type EncryptRequest struct {
	// HomeserverURL is the base URL, without a trailing slash. Only its form
	// has been checked, NOT by the URLValidator: reach it only through
	// (*transport.Wrapper).HTTPClient or an equivalent guard.
	HomeserverURL string
	// AccessToken is secret.
	AccessToken string
	// RoomID is the validated room ID.
	RoomID  string
	Content json.RawMessage // the plain event content
}
```

`HomeserverURL` is the output of `resolveBaseURL` and `RoomID` the trimmed, validated value, so the
encryptor and the `PUT` use the same ones.

`Config` gains two fields, kept separate so a host can configure an encryptor and switch it off:

```go
	// Encrypt turns on end-to-end encryption. If it is true and the message
	// cannot be encrypted, Send returns an error and sends nothing. It never
	// falls back to plain text.
	Encrypt bool

	// Encryptor does the encryption. Required when Encrypt is true and
	// ignored otherwise.
	Encryptor Encryptor
```

`Send` behaviour:

| Case | Result |
|---|---|
| `Encrypt` false | As today (plain `m.room.message`, also into encrypted rooms) |
| `Encrypt` true, `Encryptor` nil, or holding a nil pointer, map, slice, channel, function or unsafe pointer | Error before rendering or any request |
| `Encryptor` returns an error | `failed to encrypt matrix message: %w`; nothing sent |
| Result fails the check below | Error; nothing sent |
| Otherwise | `PUT .../send/m.room.encrypted/{txnId}` through the Wrapper. Retries reuse ciphertext and ID |

The result check is an **allowlist**: decode into a map; the only keys allowed are `algorithm`,
`ciphertext`, `sender_key`, `session_id` and `device_id`, each a string; `algorithm` is
`m.megolm.v1.aes-sha2`; `ciphertext` is not empty and is unpadded standard base64 (strict, no line
breaks), so plain text echoed back is refused. The **re-marshaled map** is what is sent, so the
bytes sent are the ones checked. (A denylist would miss the next plaintext field.)

Unrendered or empty messages fail as today, before encryption.

Registry (`register.go`): optional keys `"encrypt"` (bool) and `"encryptor"` (`matrix.Encryptor`).
Strict, unlike other keys. Factory errors: `"encrypt"` present and not a bool, including `nil` and
the string `"true"`; `"encryptor"` present as `nil`, a nil value of any of the kinds above, or a
value that is not an `Encryptor`; `"encrypt": true` without an encryptor.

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
mautrix code is copied into this repo. The README also says that a consumer whose build selects a
newer mautrix than the module requires is running an **untested** combination.

## 6. `e2ee` technical specification

### 6.1 Exported API

```go
// Store persists the encryption state of one Matrix device. The host
// implements it (a file, a database row). The state is opaque and encrypted.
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
	// OnSkipped is told about each recipient that was not given the key.
	// Required, so that partial delivery is never silent. It is called after
	// the Encryptor's lock is released and before Encrypt returns, so it may
	// call ResetUser. It must not block.
	OnSkipped func(context.Context, Skipped)
	// AllowedUsers, if not empty, limits the keys to these user IDs and the
	// bot's own devices.
	AllowedUsers []string
}

type Skipped struct {
	UserID   string
	DeviceID string // empty when the reason is about the user
	Reason   SkipReason
}

// SkipReason says why a recipient got no key.
type SkipReason string

const (
	SkipUnverified       SkipReason = "unverified"         // device not cross-signed
	SkipIdentityChanged  SkipReason = "identity changed"   // user's master key differs from the first seen
	SkipDeviceKeyChanged SkipReason = "device key changed" // known device ID, new keys
	SkipNoRoomKey        SkipReason = "no room key"        // no one-time or fallback key
	SkipKeysUnavailable  SkipReason = "keys unavailable"   // user omitted by the server, or has no device
	SkipNotAllowed       SkipReason = "not allowed"        // member not in AllowedUsers
	SkipDuplicateKey     SkipReason = "duplicate key"      // another device claims the same identity key
	SkipTooManyDevices   SkipReason = "too many devices"   // new device beyond what is stored
)

func New(cfg Config) (*Encryptor, error)

// Encryptor implements matrix.Encryptor for one Matrix device. Create one per
// process and share it between all Senders that use that device.
type Encryptor struct{ /* unexported */ }

var _ matrix.Encryptor = (*Encryptor)(nil)

func (e *Encryptor) Encrypt(ctx context.Context, req matrix.EncryptRequest) (json.RawMessage, error)

// Setup uploads the device's keys and cross-signs the device with the
// account's existing self-signing key. Call it before the first Encrypt.
// Calling it again is safe.
func (e *Encryptor) Setup(ctx context.Context, req SetupRequest) error

// ResetUser forgets what is stored about a user (pinned identity, device keys,
// Olm sessions), so that their current identity is trusted on next use. For
// the bot's own user ID, Setup must then run again with the recovery key.
func (e *Encryptor) ResetUser(ctx context.Context, userID string) error

type SetupRequest struct {
	HomeserverURL string
	AccessToken   string // secret
	// RecoveryKey is the account's secret-storage recovery key. Secret.
	// Required on the first Setup; not stored.
	RecoveryKey string
}

var (
	ErrNotSetUp            // Setup has not completed, or our identity or cross-signature changed
	ErrRoomNotEncrypted
	ErrNoRecipients        // no other user would be able to read the message
	ErrDeviceMismatch      // state and token belong to different devices, or state was lost
	ErrCrossSigningMissing // no cross-signing keys published and held in secret storage
	ErrRecoveryKeyRequired
	ErrRecoveryKeyMismatch // wrong key, or secret storage holds another master key than published
	ErrConflict            // Store: another writer saved first
)
```

Each error variable has a fixed message prefixed `e2ee:`. `Setup` returns only an error: it creates
no key, and the device ID is already known to the caller. A later method that creates
cross-signing would be separate and additive.

### 6.2 State, sessions and storage

**Persisted** (section 2.2):

- One JSON document with a version number, sealed as a whole with AES-256-GCM (standard library),
  under a key derived from `PickleKey` with HKDF-SHA256, a random nonce per save, and the format
  version as additional data. A blob that does not open, or has an unknown version, is an error.
  The account is also a libolm-format pickle inside it. Sealing stops anyone who can write to the
  host's storage from swapping in their own pins.
- Loaded into a fresh `crypto.MemoryStore` on every call. Saved only when the plain document
  changed. `e2ee` itself calls `Save`, between mautrix calls and never inside an HTTP round trip,
  so mautrix cannot wrap or retry a `Store` error.
- Pins and device keys are saved **right after `keys/query`**, even if the call then fails. Only
  users that were queried are saved; the bot's own pin is written only by `Setup`.

**Sessions are never persisted.** Olm sessions, outbound Megolm sessions and their delivered sets
live in the `Encryptor`, and are handed to the per-call `MemoryStore` by reference. So:

- An `Encryptor` never resumes a session that existed before it, and a restored or rolled-back
  state blob cannot reuse a Megolm index or a consumed Olm chain: none is in it. No revision
  comparison is needed for this.
- Sessions are never copied back or rewound. A failed call drops the room's Megolm session.
- The session cache belongs to one account: its identity key, user ID and device ID. When the
  loaded state's account differs (the `Store` contents were replaced), **all** sessions, delivered
  and unreachable sets are discarded before anything else is done with them.
- Olm sessions remember the (user, device) they were made for, and end when another device
  presents their identity key: mautrix finds them by that key alone, and nothing proves a device
  holds it.
- What is stored is bounded: 500 devices per user, 10000 devices and 5000 users in all. A new device
  beyond that gets no key (`SkipTooManyDevices`); `ResetUser` frees a user's places.
- Processes sharing one `Store` each have their own sessions.
- A restored blob still rolls **pins** back (section 7), and the account's keys stay the same.

**Cost.** Each `Encryptor` claims one one-time key from every recipient device when it first sends
to it, makes a new Megolm session per room, and sends about 2.2 KB per device. For a long-running
host this happens at start and at rotation. **Short-lived hosts** (a CLI run, cron, serverless, or
an `Encryptor` built per message) pay it **on every send**: recipients store a new session each
time, homeservers may rate limit, and a device that stays offline can run out of one-time keys, after
which its fallback key is used, or, without one, it is skipped. One-time keys are shared by everyone
who writes to that device, so **a short-lived host also drains keys that other senders need**.
Documented; Charon should keep one `Encryptor` per process.

A `ctx`-aware lock serialises calls on one Encryptor. Across processes, the revision check protects
the persisted state.

### 6.3 Client setup

- `Wrapper.HTTPClient(req.HomeserverURL, ...)` with 16 MiB request and response limits, one per
  call. Its `Transport` is **wrapped** (never replaced) with a filter on `keys/query` responses: it
  drops entries for users that were not asked for, and any `master_keys` or `self_signing_keys`
  entry that does not hold exactly one key (mautrix would store all of them, in random order).
  It also drops any `master_keys`, `self_signing_keys` or `user_signing_keys` entry whose `usage`
  is not exactly the single usage of that field, because mautrix stores a key under the usages its
  entry lists, not under the field it arrived in. Each device and cross-signing entry is also
  decoded on its own, as mautrix will, and only a bad one is dropped (its device stays reported), so
  that one member cannot block every send. The `keys/claim` answer made while the room key is shared
  is filtered the same way: a device whose one-time keys do not decode is dropped from it and reported
  `SkipNoRoomKey`. In both answers an entry over 16 KiB is dropped too, and JSON nested more than
  9000 deep is blunted first, so that one deep entry cannot make the whole answer unparsable. Every
  other successful answer is blunted too (member events and room settings), and a member event
  without a string `membership` fails the send, so that no member is left out silently.
  Surviving entries are **kept as the raw JSON received**, never re-encoded from structs, so their
  signatures still verify. A user without a pin whose entry was dropped has no usable identity and
  is skipped. For a pinned user, a dropped `master_keys` entry leaves the pinned key in force
  (devices stay eligible if the self-signing key is signed by it); a dropped `self_signing_keys`
  entry gets their devices skipped.
- `mautrix.Client`: `DefaultHTTPRetries` 2, short `DefaultHTTPBackoff`, `MaxHTTPBackoff` 2s.
- Logging off: `zerolog.New(io.Discard)` on the client, the machine **and** the context passed to
  mautrix. Not `zerolog.Nop().WithContext`, which does not attach a disabled logger to a context
  without one, so the host's `zerolog.DefaultContextLogger` would receive the output.
- `DontStoreOutboundKeys` true; `PlaintextMentions` and `MSC4392Relations` unset. `Destroy` the
  machine before returning.
- `recover` in every exported method, because mautrix panics on some internal failures. The
  resulting error is fixed text: **never the panic value**, which may hold state.

### 6.4 `Encrypt` flow

1. Load state. No uploaded account or no own pin: `ErrNotSetUp`, with no request.
2. `whoami`: user and device must match the state, else `ErrDeviceMismatch`. No device ID in the
   answer is an error.
3. `m.room.encryption`: `M_NOT_FOUND` is `ErrRoomNotEncrypted`; any algorithm but
   `m.megolm.v1.aes-sha2` is an error.
4. History visibility (`M_NOT_FOUND` means `shared`). Targets: joined members, plus invited members
   unless visibility is `joined` (client convention, as in matrix-js-sdk). With `AllowedUsers`, the
   other members are dropped here and reported `SkipNotAllowed`.
5. `keys/query` for targets and self. Use only what this answer returns: users it omits are
   reported `SkipKeysUnavailable`, not served from stored devices. Save pins and device keys.
6. The published own master key must equal the pinned one, and our device must be signed by a
   self-signing key that it signed; else `ErrNotSetUp`. (Checked explicitly, or mautrix would
   trust a new master key on first use.)
7. For every other device (of the devices that would otherwise be eligible, all that claim the
   same identity key are skipped, `SkipDuplicateKey`, and removed before sharing; the bot's own key
   counts as one claim; devices that are ineligible for another reason make no claim, so they
   cannot cost anyone the key; a copied signing key fails its own self-signature):
   - mautrix marked it `TrustStateDeviceKeyMismatch`: report `SkipDeviceKeyChanged` and remove it
     from the per-call store before sharing (mautrix would otherwise resolve it as trusted).
     `Device.Trust` is **never persisted**; the stored old keys keep the mismatch detectable.
   - else trust below `TrustStateCrossSignedTOFU` (`SendKeysMinTrust` set to the same): report
     `SkipUnverified` or `SkipIdentityChanged`.
   - else eligible. More than 1000 eligible devices is an error.
8. Reuse the room's session only if it is not expired, the room's rotation settings have not been
   lowered since it was made, the shared-history flag is unchanged, and the
   eligible devices (user, device, identity key) equal the stored **delivered plus unreachable**
   sets, and, **only if the unreachable set is not empty**, the retry time has not passed. Otherwise drop it, share a new one, and record who
   **received** it (`OGSAlreadyShared`); the rest are unreachable, with a retry time one hour
   ahead. So a device that permanently has no key costs one extra rotation per hour, not one per
   send. It is reported on every send.
9. **Recipient rule:** at least one device of **another** user must hold the session, else
   `ErrNoRecipients` and the session is dropped. The bot's own devices never count; a room with
   only the bot fails.
10. Encrypt and return.

Own cross-signed devices are given the key, as Matrix clients do, so the owner of the bot account
can read the room; their trust rests on the master key from secret storage.

`ErrConflict` from a save restarts the whole call, at most 3 times.

Skips are collected during the call and passed to `OnSkipped` after the lock is released (also when
the call ends in `ErrNoRecipients`), once, from the last attempt. Concurrent `Encrypt` calls call it
concurrently.

### 6.5 `Setup` flow

It writes two things to the server, the device's identity keys and one signature. It never writes
account data or cross-signing keys, so it cannot damage the account.

1. `whoami`. The state, if not empty, must be for this user and device (`ErrDeviceMismatch`).
2. `keys/query` own user. No published master key: `ErrCrossSigningMissing`.
3. With `RecoveryKey`: read the default secret-storage key, verify the recovery key, read the
   cross-signing private keys (`ErrCrossSigningMissing` if absent, `ErrRecoveryKeyMismatch` if the
   key is wrong). **The master public key derived from secret storage must equal the published
   one**, else `ErrRecoveryKeyMismatch`. Nothing has been written yet.
4. Without `RecoveryKey`: succeed only if an own pin exists, equals the published master key, and
   the device is already signed under it. Else `ErrRecoveryKeyRequired`. Stop here.
5. Device keys, comparing with **the state's account keys**, not "any keys":
   - server has none: create the account if the state has none, **save it first**, then upload
     identity keys without one-time keys, and record that;
   - server has keys equal to the state's account (both `ed25519` and `curve25519`): record them as
     uploaded and continue, so a lost upload response can be retried;
   - anything else (including keys with an empty state): `ErrDeviceMismatch`.
6. If the device is not signed by the published self-signing key, sign and upload
   (`SignOwnDevice`). Signing the master key with the device (`SignOwnMasterKey`) is not done.
7. **Query again** and verify the chain (derived master signs self-signing key, which signs the
   device). Only then pin the derived master as our own (replacing an old pin) and report success.

`ErrConflict` restarts from step 1, at most 3 times. Every server write is idempotent, and no
account is uploaded before it is saved, so the loser of a race loads the winner's account and
continues with it.

Use the individual mautrix functions, not `VerifyWithRecoveryKey` or
`GenerateAndUploadCrossSigningKeys`: the first signs before the master key can be compared.

After a cross-signing reset in Element, `Encrypt` returns `ErrNotSetUp`; `Setup` with the new
recovery key re-pins and re-signs.

### 6.6 Account and device setup (documented for users)

- Use a **dedicated bot account**, invited and joined to the room.
- **Once, in Element, logged in as the bot:** set up recovery with "Create recovery key" (this
  creates cross-signing and secret storage) and keep the key. **Then use "Remove this device"** on
  that Element session, or it keeps receiving room keys. Cross-signing and secret storage stay with
  the account. User docs must use these two labels.
- Create a **new device** for Hermes and give its token to nothing else:
  `POST /_matrix/client/v3/login` with `m.login.password`. A token copied from Element will not
  work: that device already has keys.
- Run `Setup` with the recovery key. The host need not keep the key afterwards.
- After state loss: log in a new device, start with an empty `Store`, run `Setup`, update the token.
- The same after any change of device or token: `Setup` returns `ErrDeviceMismatch` until the host
  empties the `Store`, which drops every pin.

For Charon, the checkbox maps to `encrypt`; ticking it asks for the recovery key and runs `Setup`.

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
| Change the keys of a known device ID | Excluded and reported |
| Replace a user's cross-signing identity **after an identity was first seen** | Excluded (pinned) |
| Present a false identity before any was seen | **Accepted.** Trust on first use |
| **Re-list a removed but still cross-signed device** | **It gets the key.** The signature is still valid, so whoever holds that device's keys can read |
| **Add a member of its own to the room, or to the member list only** | **It gets the key**, unless `AllowedUsers` is set. Matrix membership is server-controlled; a bot has no human to notice |
| Present a false identity for the bot itself | `ErrNotSetUp`: our pin comes from secret storage |
| Withhold devices or members | Denial of service; reported or `ErrNoRecipients` |
| Huge or slow responses | Capped; bounded by the client timeout and `ctx` |
| Redirect elsewhere | Refused |
| Claim forged one-time keys | Signature check fails; device skipped |
| **A member cross-signs a copy of another device's identity key** (needs no homeserver control) | **The victim gets no key** while the copy is listed; reported (`SkipDuplicateKey`). A copy without cross-signing has no effect. `AllowedUsers` keeps members that are not listed from doing it |

**State loss resets pins:** with a new or older state, the next identity seen is a first contact
again (or, for a restored blob, an identity the user has since replaced is pinned again, and they
are skipped until `ResetUser`).

Metadata (sender, room, time, size) stays visible, as for any Matrix client.

SSRF: every request goes through the Wrapper's validator and the host's client, bound to the
configured homeserver's origin. No `.well-known`, no media.

### Known limitations (documented)

- No `/sync`: the bot never answers key requests and cannot repair a broken Olm session (a restart
  or `ResetUser` makes new ones). To-device messages sent to the bot stay queued on the server.
- A user who resets their identity gets nothing until `ResetUser`.
- The cost of short-lived hosts (section 6.2).

## 8. Repository changes

### 8.1 Coverage, CI, hooks, scripts

`go list ./...`, `go build`, `go vet`, `staticcheck` and `govulncheck` at the root **do not cover
the new module today**.

A new CI job would **not gate merges** (it is not a required check, and Renovate uses
`platformAutomerge`). So the module's steps go **inside the existing required jobs**, with their
names unchanged.

| File | Change |
|---|---|
| `scripts/test-coverage.sh` | Loop over every directory holding a `go.mod` (skip hidden ones), with `GOWORK=off`, same per-package 85% rule; each writes its own `coverage.out`; any failure fails the script. A later `ci:` commit also fails it, before any test, if `providers/matrix/e2ee` is not among them |
| `ci.yml`, job `Build, Vet, Lint, Test` | For each nested module, with `GOWORK=off` (the pinned root, what consumers get): `CGO_ENABLED=0 go build`, `go vet`, `go vet -tags=integration`, `staticcheck`; tests and coverage come from the script. Then a temporary `go.work` for both modules and test again, so a root change that breaks the module fails. No path filter. Codecov gets both files; `cache-dependency-path` lists both `go.sum` |
| `security-scan.yml`, job `govulncheck` | In the same job: scan and gate the module too; second SARIF with category `govulncheck-e2ee`. Unconditional from the `ci:` commit that requires the module, so a missing module fails |
| `security-scan.yml` Semgrep, Grype, Trivy | No change expected: they scan the tree. **Not verified.** Confirm on the first run that mautrix appears in the Grype and Trivy catalogs |
| `codeql.yml` | No change expected, but **CodeQL does not count as covering the module until a run shows it**: today's log says "Found 1 go.mod files"; it must say 2, with no extraction errors |
| `lefthook.yml`, `scripts/pre-commit-hooks/staticcheck.sh` | Vet and staticcheck both modules |
| `scripts/deps/go/*.sh` | These hold `GO_MODULES` and end with `go work sync`. Add the module to `GO_MODULES` only in the scripts whose dependency it has. `go work sync` needs a `go.work`, which is not committed: run it only if one exists |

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
- This repo merges with merge commits, the merge message carries the PR body, and a `feat:` line in
  it is a changelog entry of its own (see `v0.8.0`). PR 2 touches root files, so **its merge title
  must be `chore:`, and no line of its body may start with `feat:` or `fix:`**.
- Not verified without a token. Check the first release PR: tag `providers/matrix/e2ee/v0.1.0`,
  root version unchanged.

### 8.3 Renovate

Local dry run (`renovate` 45.49.13, `--platform=local --dry-run=lookup`, scratch copy with a stub
nested `go.mod`, no token):

- The `gomod` manager matched both `go.mod` files.
- Updates were found for the module's direct, indirect and `go` entries, including
  `github.com/styxworks/hermes` itself.
- A dependency in both modules gets one branch, so one PR.

Not verified there: `baseBranchPatterns`, automerge, commit titles, artifact updates. The `gomod`
rules in `renovate.json` have no path filter, so they apply to the module: `development`,
automerge (majors manual), indirect deps tracked, `fix(deps):`.

Changes to `renovate.json`: add `"gomodTidy"` to `postUpdateOptions`, and append one rule:

```json
{
  "description": "mautrix is v0.x and does the encryption: update it by a reviewed PR",
  "matchManagers": ["gomod"],
  "matchPackageNames": ["maunium.net/go/mautrix"],
  "automerge": false
}
```

The module's requirement on `github.com/styxworks/hermes` follows the normal rules (`fix(deps):`,
automerged), so each root release is followed by a module patch release once that update reaches
`main` (decision M6).

**Limit of this rule:** it does not cover security fix PRs. Renovate turns
`vulnerabilityAlerts` into rules appended after ours, with `force`, so its `automerge: true` wins
(read in Renovate's `lib/workers/repository/init/vulnerability.ts`). The version test (section 9)
closes this: any bump fails CI until a human commits the new version to it. See decision M10.

`fix(deps):` on the module releases only the module; a dependency shared with the root releases
both.

## 9. Tests

- **transport:** foreign origin refused with no hit and no validator call; a **rewriting validator**
  (the request arrives at the returned URL); a **caller `Host` override** is overwritten; a base URL
  with a path; validator on redirects; `302` and cross-origin redirect refused; redirect loop
  (server stops after 50); request limit with known and unknown length; response limit on a gzip
  body; leftover `Content-Encoding`; factory `Timeout` and `CheckRedirect` kept; nil factory client.
- **matrix:** fake `Encryptor`; every row of the section 4.2 table; each allowlist violation; a
  failing encryptor leaves the fake server with zero `PUT`s; registry strictness including `nil` and
  typed nil.
- **e2ee:** an own fake homeserver (`httptest`) for the calls in 2.1, which **answers 500 after 500
  requests** and limits body sizes. Recipients are mautrix `OlmMachine`s against the same fake, so
  tests decrypt what was sent. No testify, no SQLite.
  - Round trip; reuse within one Encryptor; new session after a new Encryptor; rotation on join,
    leave, new device, visibility change, expiry, retry time.
  - **Restore an old state blob, send, and the recipient decrypts.**
  - **Replace the `Store` contents (another account) under one Encryptor, send, and the recipient
    decrypts.**
  - `OnSkipped` calling `ResetUser` does not deadlock (the test has its own timeout).
  - Dropped key entries: unpinned user skipped; pinned user per section 6.3; surviving signatures
    verify.
  - Unverified, identity changed, **changed device identity key**, no one-time key, omitted user,
    multi-key `master_keys`, own device only gives `ErrNoRecipients`, `AllowedUsers`, `ResetUser`.
  - `Setup`: every branch; **failure at each step (each request, each save) followed by a retry
    that succeeds**, including a lost upload response; wrong recovery key and mismatched master
    write nothing; conflict restart is bounded.
  - `Store`: a failed save means no ciphertext and, if before sharing, no `sendToDevice`; pins are
    kept when the call fails after `keys/query`; tampered blob; state from another device; unknown
    version.
  - No error text contains the token, keys or server text, including after a forced panic. With
    `zerolog.DefaultContextLogger` set to a capturing logger (restored afterwards), it gets nothing.
  - **Version pin:** a test reads the module's `go.mod` and fails unless the required
    `maunium.net/go/mautrix` version equals a constant in the test file, so every bump, security fix
    PRs included, needs a human commit.
  - **Field guard:** reflect over the mautrix structs the state codec copies (`OlmAccount`,
    `id.Device`, the cross-signing key type, `MemoryStore`) and fail on an unknown exported field,
    so a bump cannot silently drop state.
- **Integration** (`//go:build integration`, module only): skipped unless `HERMES_MATRIX_TEST_URL`
  and test credentials are set, loopback only. The module README gives the `docker run` commands.
  CI does not start a homeserver.
- `example_test.go`: `New`, `Setup`, use with `matrix.New`; compiled, not run; fake credentials.

All test runs use the memory cap from `CLAUDE.md`.

## 10. Commit slicing and PR split

Two PRs with a root release between them, so the module can require a real version. **The module
is built before that release**, so `HTTPClient` and `Encryptor` are proven by their user while
still free to change:

1. **First**, before any module code is built around it: with throwaway code, run the `Setup`
   steps of section 6.5 against cross-signing and secret storage **created in Element** (local
   homeserver). If it fails, stop and revisit M9.
2. Write PR 1's commits.
3. On the stacked branch `feat/matrix-e2ee-module` (not yet pushed), write the module against a
   local, uncommitted `go.work`, with `go.mod` requiring `v0.8.0` for the time being. Run its tests
   and the manual run below.
4. Fix PR 1's API if needed. Merge PR 1; promote and release `v0.9.0`.
5. Rebase the module branch, make the commit that adds `go.mod` require `v0.9.0` (the branch is
   unpushed, so no force push), check each commit with `GOWORK=off`, open PR 2.

**Manual run (gate for step 4):** local homeserver; cross-signing and recovery set up **in
Element** for the bot; `Setup` with that recovery key; a message sent twice across a process
restart; a second Element user reads both with the "exclude insecure devices" Labs flag on (not the
"only send to verified users" setting). Then take that
user's Element device offline, send **more than 50 messages from fresh processes** (claims go past
its one-time keys into the fallback key), bring it online, and read them all.

### PR 1: root module (this branch)

| # | Commit | Files | Gate |
|---|---|---|---|
| 1 | `docs: plan Matrix encryption` | this file | n/a |
| 2 | `feat: add a guarded HTTP client to the transport` | `transport/client.go`, `client_test.go`, `example_test.go` | Definition of Done |
| 3 | `feat: add an opt-in encryptor to the Matrix provider` | `providers/matrix/{encrypt,matrix,register}.go` and tests | Definition of Done; independent of commit 2 |
| 4 | `docs: document the Matrix encryption seam` | `docs/providers/{matrix,index}.md`, `README.md`, `docs/INTEGRATION.md`, `ARCHITECTURE.md`, `SECURITY.md`, doc comments in `transport/client.go` and `providers/matrix/encrypt.go`, this file | docs site build |
| 5 | `docs: add the QA report` | `docs/reports/qa_report.md` | n/a |

### PR 2: the module

| # | Commit | Scope | Gate |
|---|---|---|---|
| 1 | `ci: cover nested Go modules` | section 8.1 CI, coverage loop, hooks; passes with one module | actionlint, shellcheck, script |
| 2 | `chore: release and update the nested module separately` | release-please, Renovate, `.gitignore`, `scripts/deps/go/*.sh` | JSON valid, shellcheck |
| 3 | `feat: add the Matrix encryption module state` | `go.mod`, `go.sum`, state codec, `Store`, field guard | build, vet, staticcheck, tests, 85% |
| 4 | `ci: require the Matrix encryption module in coverage` | the "e2ee present" check in `test-coverage.sh`; drop the `hashFiles` condition in `security-scan.yml` | script, actionlint |
| 5 | `feat: encrypt Matrix messages` | `Encrypt`, `ResetUser`, fake homeserver | as commit 3 |
| 6 | `feat: set up and cross-sign the Matrix device` | `Setup`, `example_test.go`, integration test | as commit 3 |
| 7 | `docs: document Matrix encryption` | module `README.md`, `docs/providers/matrix.md`, `README.md`, `SECURITY.md`, `ARCHITECTURE.md`, `CONTRIBUTING.md`, `CLAUDE.md` layout note; drop "planned"/"not shipped yet" there, in `docs/INTEGRATION.md` and in the `matrix.Encryptor` doc comment | docs site build |
| 8 | `docs: add the QA report` | `docs/reports/qa_report.md` | n/a |

No `feat:` commit in PR 2 touches a root file. Merge title and body: section 8.2.

Commit 5's tests create the cross-signing state with mautrix directly and write the state with the
codec of commit 3; `Setup` arrives in commit 6.

## 11. Acceptance criteria

- [ ] `go build`, `go vet`, `staticcheck` clean in both modules; module builds with `CGO_ENABLED=0`
- [ ] Tests pass, every package at 85% or more, in both modules
- [ ] Doc comments on every new exported identifier
- [ ] No `github.com/Wikid82/charon/*` import
- [ ] Root `go.mod` and `go.sum` unchanged
- [ ] With `Encrypt` false, behaviour is unchanged
- [ ] With `Encrypt` true, no path sends plain text
- [ ] The manual run of section 10 passes
- [ ] The required checks build, test and vulnerability-scan the module

## 12. Decisions for the maintainer

| # | Decision | Recommendation |
|---|---|---|
| M1 | Module location: `providers/matrix/e2ee` (long tag) or a top-level directory | `providers/matrix/e2ee` |
| M2 | Release `v0.9.0` between the PRs, or one PR requiring a pseudo-version | Release between, but build the module against a local `go.work` **before** releasing |
| M3 | Non-cross-signed recipient devices: excluded, or an option to include them | Exclude, no option in v1 (adding one later breaks nothing). Users with an unverified device will not read alerts on it |
| M4 | A user's identity changes: pin first seen, or accept any cross-signed | Pin, with `ResetUser` |
| M5 | Some recipients cannot get the key: send anyway and report, or fail | Send and report, with `OnSkipped` **required**; fail only when no other user can read. Failing would make hosts retry and post duplicates |
| M6 | Renovate raising the module's root requirement after each root release | Decided by the maintainer: `fix(deps):` like other dependencies, no special rule. The module releases after each root release |
| M7 | Allowlist against a server injecting members | Add optional `AllowedUsers` in v1. Without it an injected member receives the key |
| M8 | A `Login` helper so a host can ask for a password instead of a token | Not in v1; document the `curl` call |
| M9 | Does `Setup` create cross-signing? | No. v1 requires it to exist (set up once in Element) and only signs the bot device. Creating it can be added later |
| M10 | Automerge for `maunium.net/go/mautrix` | Off, including security fixes: the Renovate rule plus the version test (section 9). A security fix then waits for a human commit |
