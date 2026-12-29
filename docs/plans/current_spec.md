# Spec: MQTT provider (issue #235)

The maintainer asked to start the issue and has decided: `providers/mqtt` is a **nested module**
using `github.com/coder/websocket`, with our own MQTT packet code. Implementation waits for
approval of the rest of this plan.

Two PRs (section 6): root changes on `feat/mqtt-provider` and a release, then the module.

## 1. Introduction

Add `providers/mqtt`, a Go module of its own (like `providers/matrix/e2ee`) holding a `notify.Sender` that publishes one message to an MQTT topic on a broker.
Per the maintainer's comment on #235: **MQTT 3.1.1, over TCP and over WebSocket**. In scope because
the maintainer asked to start #235 (part of #116).

The provider only publishes. It opens a connection, sends `CONNECT`, one `PUBLISH` and
`DISCONNECT`, and closes it.

### 1.1 Decisions at a glance

Decided by the maintainer:

- Nested module `github.com/styxworks/hermes/providers/mqtt`.
- WebSocket by `github.com/coder/websocket`.
- Our own publish-only MQTT code. No paho (it requires `gorilla/websocket`, which Charon dropped as
  unmaintained; Charon now uses `coder/websocket`), no gorilla.

Recommended, **not yet approved** (section 7):

| Topic | Recommendation | Alternative (not chosen) |
|---|---|---|
| Network seam | Required host-supplied `mqtt.Dialer`; `transport.NewDialer` is the ready-made safe one | Optional dialer with a public-only default |
| Private brokers | `transport.NewDialer(prefixes...)` | A user-facing "allow private network" setting (unsafe) |
| Plaintext | Refused unless the host sets `allow_plaintext` | Choosing `mqtt://` is consent enough |
| TLS | TLS 1.2+, system roots or a `ca_cert` PEM that replaces them; no skip-verify | Host-supplied `*tls.Config` |
| Auth | User name and password | Also client certificates |
| QoS | 0 and 1, default 1 | Also QoS 2 |
| Retries | Only while no `PUBLISH` byte has been written | Retry QoS 1 after publishing too |
| Payload | The shared JSON templates | Any rendered text |

## 2. Research findings

### 2.1 This module

- `dependencies_test.go` fails the build if the root module imports anything but the standard
  library and itself, or imports a nested module. So `providers/all` cannot include `mqtt`.
- A nested module under this path may import the root's `internal/` and `providers/internal/`
  packages. There is **no precedent** for doing so in shipped code: `e2ee` imports
  `internal/testguard` from tests only. See 3.11.
- HTTP providers get their network policy from `*transport.Wrapper` (`URLValidator` for the URL,
  `ClientFactory` for dial-time checks). Its validator accepts only `http` and `https`, so it cannot
  be reused for `mqtt://`. `email` shows the other shape: a host-supplied interface in `Config`
  (`Mailer`), no transport.
- The address rules (`isPrivateIP`, `isAllowedIP`, `privateCIDRs`) are unexported in
  `transport/validate_default.go`. The module has no dial-time check of its own today:
  `DefaultURLValidator` resolves before dialling, and its doc comment leaves DNS rebinding to the
  host.
- `notify.Connection` has only `http` and `host`. Its doc says a host treats an unknown value as
  unsupported, so a new value is additive.
- `providers/all` tests are tables over the root's registered providers, and `source_test.go`
  skips nested modules. None of them will see `mqtt`; the module needs its own equivalents.
- `testguard_coverage_test.go` does walk nested modules.
- PRs are merged with merge commits (`3f66ab9` has two parents), and the merge commit carries the
  PR title.
- `render` provides the templates and bounds template output to 1 MiB.
- `/projects/Charon/docs/plans/notifications_extraction_spec.md` does not mention MQTT or WebSocket.

### 2.2 The protocol (OASIS MQTT 3.1.1, read from docs.oasis-open.org)

- First packet each way is `CONNECT` / `CONNACK` [MQTT-3.1.0-1, 3.2.0-1]. Return codes 1-5 refuse
  the connection and the broker then closes it.
- With Clean Session 1 the broker's `CONNACK` has Session Present 0 [MQTT-3.2.2-1].
- A password without the user name flag is forbidden [MQTT-3.1.2-22]. An empty user name string
  with the flag set is well-formed.
- Brokers must accept client IDs of 1-23 bytes of `0-9a-zA-Z` [MQTT-3.1.3-5]; more is optional.
  A second connection with the same client ID disconnects the first (section 3.1.4).
- Topic names: at least one character, at most 65535 bytes of UTF-8, no U+0000, no `+` or `#`
  [MQTT-3.3.2-2, 4.7.3]. Control characters SHOULD NOT be used (section 1.5.3).
- A broker that does not authorise a publish may still acknowledge it [MQTT-3.3.5-2]. A `PUBACK`
  does not prove that anyone will receive the message.
- A retained publish with an empty payload deletes the retained message [MQTT-3.3.1-10].
- Registered ports: 1883 plain, 8883 TLS.
- WebSocket (section 6): binary frames only, packets need not align with frames, the client offers
  subprotocol `mqtt` and the server must select it.
- RFC 6455: client frames are masked, server frames are not; control frames are at most 125 bytes
  and not fragmented.

### 2.3 Libraries

| Library | Notes |
|---|---|
| `coder/websocket` v1.8.17 (latest) | Chosen. ISC licence, no requirements, `go 1.26`. Source read and probed, below |
| `eclipse/paho.mqtt.golang` v1.5.2 | Rejected: requires `gorilla/websocket` |
| `gorilla/websocket` v1.5.3 | Rejected: dropped by Charon as unmaintained |

#### 2.3.1 How `coder/websocket` behaves (v1.8.17 source)

| Area | Behaviour | What we do |
|---|---|---|
| Dialing | No dialer of its own: `Dial` calls `DialOptions.HTTPClient.Do`. A nil client means `http.DefaultClient` (own dialing, environment proxies) | Always pass a client whose `Transport` is our one-shot `RoundTripper` over the already dialled connection (3.6). Never `http.Transport`, so its detached dial (3.6) cannot happen |
| Proxies | Whatever the client's transport does | None: our `RoundTripper` only uses the connection |
| Redirects | `Dial` wraps `CheckRedirect` to rewrite `ws`/`wss` to `http`/`https`, then calls ours; with none it follows. 1.8.16 added `ErrBadStatus`. The 1.8.15-1.8.17 release notes mention no other redirect change | `CheckRedirect` returns `http.ErrUseLastResponse`; a 3xx is then a failed handshake |
| `ctx` | Each read and write registers `context.AfterFunc` that closes the connection. No goroutine is started for a plain `Dial`, read or write (only `CloseRead`, unused) | Our own `AfterFunc` also closes the raw connection |
| Deadlines | None of its own on the body; some internal writes use 5 s timeouts on `context.Background` | Closing the raw connection at the attempt's end bounds them all |
| `Close` | Writes a close frame and waits for the peer, up to 5 s each, ignoring the caller's `ctx` | Use `CloseNow` |
| Read limit | Per message, 32 KiB by default. Ping, pong and empty continuation frames are consumed in a loop with no count | `SetReadLimit(4096)`, at most 32 messages, and **64 KiB total inbound** enforced by our body reader |
| Compression | Disabled by default; an extension the client did not offer is refused | Set `CompressionDisabled` explicitly |
| Ping | Answered by itself with the same payload | Nothing |
| Subprotocol | Accepts a server that selects **none**, and matches ignoring case | Require `conn.Subprotocol() == "mqtt"` ourselves |
| Framing checks | Refuses reserved bits and opcodes, bad continuation, fragmented or over-125 control frames, negative 64-bit lengths. A client does **not** refuse a masked server frame (RFC 6455 says it must) | Accepted: the masked bytes fail the MQTT reply comparison, and memory stays bounded |
| `NetConn` | Sets the read limit to unlimited, and reports mock addresses | Do not use it; use `Write` and `Reader` |
| Errors | Quote the URL and server-supplied text | Never wrap or print them |

Probe (scratch module, capped, go1.27.5) with the one-shot `RoundTripper` and a 500 ms context:
silent at the handshake, silent after 101, a ping flood and an empty-fragment flood all returned
within 550 ms (the fragment flood by the byte cap); redirect, 401, unoffered extension and bad
headers failed at once; every case left no goroutine. A missing subprotocol was accepted by the
library, as the source says. TLS was not part of the probe.

**Verdict:** `coder/websocket` can meet the guarantees, on the conditions in the right-hand column.
They depend on its behaviour, so the tests in 4.1 pin it against upgrades.

### 2.4 Not verified

- No behaviour was tested against a real broker (Mosquitto, EMQX, HiveMQ, AWS IoT, Home
  Assistant's add-on), including whether they accept an empty user name with a password.
- Broker-side rate and message size limits are broker configuration; the protocol has no rate limit
  signal.
- Whether CodeQL's autobuild reaches a second or third module.
- Release attribution was not tested here. The supervisor's finding: the individual `feat(mqtt):`
  commits of PR B, merged with a merge commit, still release `providers/mqtt/v0.1.0`, and the
  root's `exclude-paths` keeps them out of the root release.

## 3. Technical specification

### 3.1 New exported API (all additive)

`transport` and `notify` changes are in the root module (PR A); `providers/mqtt` is the new module
(PR B).

`transport/dialer.go`:

```go
// ErrAddressNotAllowed is returned (wrapped) by a dialer from NewDialer that
// refuses an address.
var ErrAddressNotAllowed = errors.New("destination address is not allowed")

// NewDialer returns a dialer that connects only to public addresses, judged
// like DefaultURLValidator judges them, plus the addresses in allow. The check
// runs on each resolved address just before it is connected to, so a DNS answer
// that changes cannot get past it. Unspecified and multicast addresses are
// refused even if allow covers them. A prefix in allow is trusted in full,
// every port of it, link-local and cloud metadata addresses included. When a
// name resolves to several addresses and the dial fails, the error of the first
// one tried is returned, so a refused first address reports
// ErrAddressNotAllowed even if a later one failed for another reason. The
// caller may set Timeout and Resolver. The check is in ControlContext:
// replacing or clearing it removes the check, and Control is ignored while
// ControlContext is set.
func NewDialer(allow ...netip.Prefix) *net.Dialer
```

- Uses `net.Dialer.ControlContext`; parses the address with `netip.ParseAddrPort`, drops the zone,
  unmaps IPv4-mapped addresses, then: refuse unspecified or multicast; accept if an `allow` prefix
  contains it; else refuse if `isPrivateIP` (which covers loopback). Anything unparseable is
  refused.
- `allow` is copied. No change to `DefaultURLValidator` or `Wrapper`.
- It lives in `transport` because the address rules already do, and because later non-HTTP
  providers (#116: syslog, queues) and HTTP hosts writing a `ClientFactory` can use it.

`description.go`:

```go
// ConnectionDirect is for a provider that speaks its own protocol over a
// connection opened by a dialer the host supplies.
ConnectionDirect Connection = "direct"
```

`providers/mqtt`:

```go
// Dialer opens the connection to the broker and is the whole network policy of
// the provider: the package checks no address itself. *net.Dialer satisfies it;
// use transport.NewDialer, not a zero net.Dialer, for user-supplied addresses.
// It should honour ctx.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// Config configures an MQTT Sender.
type Config struct {
	Dialer         Dialer // required
	BrokerURL      string // required: mqtt, mqtts, ws or wss
	Topic          string // required
	Username       string
	Password       string
	QoS            string // "0" or "1"; empty means "1"
	Retain         bool
	ClientID       string // empty: a random one for each Send
	CACert         string // PEM; replaces the system roots
	AllowPlaintext bool   // allows mqtt and ws
	Template       string
	CustomTemplate string
}

// Client publishes notify.Message values to one topic.
type Client struct{ /* unexported: cfg Config, test seams */ }

// New constructs an MQTT Client. It checks nothing; Send does.
func New(cfg Config) *Client

// Send renders msg and publishes it over a new connection.
func (c *Client) Send(ctx context.Context, msg notify.Message) error
```

No existing exported signature changes.

### 3.2 Network seam and SSRF

- The dialer is **required** and has no default. Like `transport` for HTTP providers, nothing can
  leave the process until the host supplies it, even once `mqtt` is imported: the host's
  `URLValidator` and `ClientFactory` do not apply to it.
- Typical host code: `transport.NewDialer()` for public brokers only, or
  `transport.NewDialer(netip.MustParsePrefix("192.168.1.0/24"))` for a LAN broker.
- For all four schemes the package itself calls `Dialer.DialContext(attemptCtx, "tcp", hostport)`,
  with the attempt's context and its deadline, then sets the connection deadline and
  `context.AfterFunc` (3.7). TLS (`tls.Client(...).HandshakeContext(attemptCtx)`, for `mqtts` and
  `wss`) and WebSocket are layered on that connection. No proxy is used and no proxy
  environment variable is read.
- DNS rebinding: `NewDialer` checks the address actually being connected to. A custom dialer owns
  this itself (say so in its doc comment).
- There are no redirects: the WebSocket handshake is one request and one response (3.6).
- A nil dialer, typed nil included, is a `*notify.SettingError` for `dialer`.

### 3.3 Broker URL, TLS and plaintext

| Scheme | Transport | Default port |
|---|---|---|
| `mqtts` | TLS | 8883 |
| `mqtt` | plaintext, needs `AllowPlaintext` | 1883 |
| `wss` | WebSocket over TLS | 443 |
| `ws` | WebSocket, needs `AllowPlaintext` | 80 |

- No aliases (`tcp`, `ssl`, `tls`). A host name is required. Userinfo, a fragment and a query are
  refused. A path other than empty or `/` is refused for `mqtt`/`mqtts`; for `ws`/`wss` it is kept
  as written, empty meaning `/`. Nothing like `/mqtt` is appended. Surrounding space is trimmed.
- A bare `?` (`url.URL.ForceQuery`) or a bare `#` (which `url.Parse` drops, so look for it in the
  string) counts as a query or fragment.
- A port, if given, is 1-65535; anything else is a `*notify.SettingError`.
- IPv6 literals are bracketed and accepted; **zones** (`[fe80::1%25eth0]`) are refused. A
  **non-ASCII host name** is refused; write it in its `xn--` form.
- TLS: `MinVersion` 1.2, `ServerName` from the URL's host name, verification always on.
- `CACert`: if set, the root pool holds only these certificates. It must contain at least one
  parseable certificate and be at most 64 KiB. Setting it with a plaintext scheme is ignored.
- `AllowPlaintext` is the host's choice, like `transport.WithAllowHTTP`. With it, the password
  travels in clear text.

### 3.4 Auth, topic and other settings

- `Password` is sent only as a field, never in a URL. If it is set and `Username` is empty, the
  user name flag is set with an empty string (the protocol forbids a password alone).
- `Username`: valid UTF-8, no control characters, at most 65535 bytes. `Password`: at most 65535
  bytes, and no CR, LF or NUL.
- `Topic`: used exactly as written (no trimming). Required and not only white space; valid UTF-8;
  at most 65535 bytes; no `+`, `#`, U+0000 or other control character (C0, DEL, C1). A leading `$`
  and empty levels (`a//b`, `/a`) are legal and allowed. The message and template cannot change the
  topic.
- `QoS`: `"1"` waits for `PUBACK`. `"0"` succeeds once the bytes are written and confirms nothing.
  QoS 2 is not supported: its exactly-once guarantee needs session state across connections, which
  a one-shot publisher does not keep.
- `Retain`: default false, passed through as the RETAIN bit.
- `ClientID`: empty generates `"hermes"` plus 16 characters from `crypto/rand.Text` (22
  alphanumerics), the same for the retries of one `Send`. A set value: valid UTF-8, no control
  characters, at most 65535 bytes, used as is. Two concurrent sends with the same ID make the
  broker drop one; document it, do not serialise.
- Clean Session is always 1 and Keep Alive 60 s (a connection lives far shorter, so no `PINGREQ`).

### 3.5 Payload

- As in `webhook`: `render.SelectTemplate`, `render.Render`, `json.Valid`. The rendered bytes are
  the payload. No title or field rules.
- An empty payload cannot occur (it is not valid JSON), so a retained message is never deleted by
  accident.
- At most `transport.MaxRequestBodyBytes` (256 KiB), checked before dialling.

### 3.6 Wire exchange and bounds (hostile broker)

Encoding (`packet.go`): `CONNECT` `0x10`, protocol name `MQTT`, level 4; `PUBLISH`
`0x30 | qos<<1 | retain`, packet identifier 1 at QoS 1, DUP 0; `DISCONNECT` `0xE0 0x00`.

Reading: the only packets expected are `CONNACK` (`20 02 00 rc`) and `PUBACK` (`40 02 00 01`). Read
**exactly 4 bytes** with `io.ReadFull` and compare. No buffer is ever sized from a length the broker
declares. Anything else, including Session Present 1, is a protocol error and closes the
connection.

WebSocket (`websocket.go`), over the connection already dialled (and, for `wss`, already through
TLS):

- **Never `http.Transport`** (it dials with a context detached by `context.WithoutCancel`), and
  never a nil `HTTPClient`.
- A one-shot `http.RoundTripper` holds the connection. It serves one request (a second call is an
  error): `req.Write(conn)`, then `http.ReadResponse` over a `bufio.Reader` whose source is limited
  to 8 KiB. For a status other than 101 it returns `http.NoBody`. For 101 it raises the limit to
  64 KiB of total further input and returns a body that reads **from the same `bufio.Reader`**,
  writes to the connection, and closes the **raw** connection (closing a `tls.Conn` can block on
  `close_notify`).
- `websocket.Dial(attemptCtx, url, &websocket.DialOptions{...})` with that client (no `Timeout`, no
  `Jar`), `CheckRedirect` returning `http.ErrUseLastResponse`, `Subprotocols: ["mqtt"]`,
  `User-Agent` `render.DefaultUserAgent`, `CompressionMode: websocket.CompressionDisabled`.
- The library sends version 13 and a 16-byte random key, and checks status, `Upgrade`,
  `Connection` (any case), `Sec-WebSocket-Accept` and extensions. We additionally require
  `conn.Subprotocol() == "mqtt"` exactly [MQTT-6.0.0-4].
- `conn.SetReadLimit(4096)`. Each packet is one `conn.Write(ctx, websocket.MessageBinary, p)`.
  Replies are read with `conn.Reader` as a byte stream (packets need not align with messages),
  requiring `MessageBinary`, at most 32 messages. The adapter **keeps the current message reader
  until it returns `io.EOF`**, and only then calls `conn.Reader` again.
- `defer conn.CloseNow()`; no close handshake. The MQTT `DISCONNECT` is sent first.
- The one-shot `RoundTripper` **records the status** it read and **whether the read limit was
  hit**, and classification uses those two, not `Dial`'s response or error: an exhausted
  `io.LimitedReader` just returns EOF, and an unparseable `Location` makes `Dial` return a nil
  response. Limit hit (oversized headers): handshake failure, **not retried**. A recorded status
  other than 101: retried only for 429 or 5xx. No status and no limit hit: a dropped connection,
  retried. No library error text is used.

### 3.7 Timeouts, cancellation, retries

- Each attempt has a 10 s budget (`context.WithTimeout`), covering dial, TLS, handshake, `CONNACK`,
  publish and `PUBACK`. The context deadline is set on the connection as soon as it is dialled, and
  `context.AfterFunc` closes it when the context ends, so no read or write outlives it. The attempt
  budget is an unexported field, so tests can shorten it.
- If the caller's `ctx` has ended, the error wraps `context.Canceled` or
  `context.DeadlineExceeded`. The attempt's own timeout is not reported as a context error. A custom
  dialer that ignores `ctx` cannot be interrupted while dialling.
- Up to 3 attempts, backoff 200 ms then 400 ms plus jitter, the wait ending with `ctx`.
- **Retried** only while no `PUBLISH` byte has been written: dial errors, timeouts or dropped
  connections during TLS, the WebSocket handshake or before `CONNACK`, handshake status 429 or
  5xx, and `CONNACK` code 3.
- A refused address that is first in a name's list reports not-allowed and is **not retried**,
  even if another address failed only transiently. Document this.
- **Not retried:** `ErrAddressNotAllowed`, certificate errors, other handshake statuses, `CONNACK`
  codes 1, 2, 4, 5, protocol errors, a template or size error, and anything once `PUBLISH` writing
  has started.
- So the package never publishes twice for one `Send`. Any failure once writing has started and
  before success (a partial write, a lost or wrong `PUBACK`, the timeout or `ctx` ending) is
  reported with the fixed reason `delivery unknown` (`mqtt: publish: delivery unknown`, still
  wrapping the context error if `ctx` ended). A host that re-sends may duplicate. A broker may also
  close the connection instead of acknowledging an unauthorised publish [MQTT-3.3.5-2], which looks
  the same; say so in the docs.
- After a successful `PUBACK` (or QoS 0 write), errors from `DISCONNECT` or closing are ignored.

### 3.8 Errors and redaction

- Errors are built from fixed strings: `mqtt: <stage>: <reason>`. They never include the URL, host,
  port, user name, password, topic, client ID, payload, broker bytes, or the text of an underlying
  error (a custom dialer, DNS and certificate errors all quote names).
- Wrapped sentinels: only `context.Canceled`, `context.DeadlineExceeded` and
  `transport.ErrAddressNotAllowed`.
- Reasons include: `delivery unknown`, `dns lookup failed`, `connection refused`, `network unreachable`,
  `request timed out`, `tls handshake failed`, `connection failed`, `address not allowed`,
  `websocket handshake failed` (plus the numeric status), `protocol error`, and for `CONNACK`:
  `unacceptable protocol version`, `client identifier rejected`, `server unavailable`,
  `bad user name or password`, `not authorized`, or the unknown numeric code.
- `coder/websocket` errors quote the URL and server text: never wrap them.
- Template errors are returned as `render` gives them, like other providers; they hold no settings.
- Setting errors are `*notify.SettingError` via `regconfig.Invalid`, without the value.

### 3.9 Registration and description

Factory in `register.go`: assert `config["dialer"]` is a `Dialer` if present, then
`CheckFormerKeys`, `CheckTypes`, fill `Config`, `validate` (dialer, broker URL, topic, user name,
password, QoS, client ID, CA certificate), `New`. The `transport` key is not used.

The package registers itself in `init()`, but only a host that imports it gets it:

```go
import _ "github.com/styxworks/hermes/providers/mqtt"
```

It is not part of `providers/all`.

`describe.go`: name `mqtt`, display name `MQTT`, category `automation`, connection `direct`,
`SelfHosted` true, `HostCode`: "A Dialer that opens the connection and decides which addresses are
allowed, for example transport.NewDialer."

| Key | Type | Flags | Default | Example |
|---|---|---|---|---|
| `dialer` | object | required, host-provided | | |
| `broker_url` | url | required, destination | | `mqtts://broker.example.com` |
| `topic` | string | required, destination | | `alerts/hermes` |
| `username` | string | | | `not-a-real-user` |
| `password` | string | secret | | `not-a-real-password` |
| `qos` | select `0`, `1` | advanced | `1` | |
| `retain` | bool | advanced | `false` | |
| `client_id` | string | advanced | | `hermesalerts` |
| `ca_cert` | multiline | advanced, destination | | |
| `allow_plaintext` | bool | advanced, host-provided | `false` | |
| `template`, `custom_template` | `regconfig.TemplateSettings(false)` | advanced | | |

### 3.10 Out of scope

MQTT 5 and 3.1; subscribe; QoS 2; will messages; persistent sessions, connection reuse or pooling;
keep-alive pings; client certificates (mTLS), enhanced auth, token signing (AWS SigV4, custom
authorizers); TLS skip-verify; custom WebSocket headers or query strings; WebSocket extensions and
compression; proxies; Unix sockets; SRV or mDNS discovery; topics from templates or message data;
non-JSON payloads; Home Assistant discovery.
Also out: MQTT in `providers/all`.

### 3.11 Root internals the module depends on

`providers/mqtt`'s non-test code imports `providers/internal/render` and
`providers/internal/regconfig`. A host that updates the root module alone builds the released
`mqtt` against the new internals, so a changed signature would break that host's build.

**Rule:** every internal identifier that a released nested module uses is **additive-only**, in
signature and in the behaviour relied on. It goes into `ARCHITECTURE.md` (PR A).

PR A pins the signatures in `providers/all/nested_api_test.go` (inside `providers/`, so it can
import `providers/internal`; the root package cannot), with a comment saying why:

- `render`: `Render`, `SelectTemplate`, `TemplateData`, `MinimalTemplate`, `DetailedTemplate`,
  `DefaultUserAgent`.
- `regconfig`: `Invalid`, `CheckTypes`, `CheckFormerKeys`, `StringField`, `TemplateSettings`.
- `internal/testguard`: `Run` (test-only use).

Each is a `var _ <signature> = pkg.Name` line. A later need to change one adds a new identifier.
The module must not use an identifier that is not pinned there; extend the list first, in a
released root. Behaviour stays covered by those packages' own tests.

## 4. Implementation plan

Strict Red/Green in each commit. Every test run is capped:
`systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...`

### 4.1 Tests

PR A:

`transport/dialer_test.go`: a table over public, private, loopback, link-local, metadata, IPv4
mapped, NAT64/6to4, zoned, unspecified and multicast addresses, with and without `allow`, calling
`ControlContext` directly; plus one real loopback dial refused and one allowed, and a host name that
resolves to loopback (`localhost`) refused.

`description_test.go`: `ConnectionDirect` in `TestDescriptionConstants`;
`providers/all/description_test.go`: the `Connection` check accepts `direct`.
`providers/all/nested_api_test.go`: the signature pins of 3.11.

PR B, all inside `providers/mqtt`:

`providers/mqtt/main_test.go` has `TestMain` calling `testguard.Run(m)`, added with the first test.

Fake broker (`fake_test.go`): a loopback TCP listener (not `net.Pipe`, which can deadlock a TLS
1.3 handshake) with modes for plain, TLS (CA generated in the test), `ws` and `wss`. It accepts at
most 5 connections then closes the listener, sets a 5 s deadline on each, reads at most 1 MiB per
connection, and closes in `t.Cleanup` after joining its goroutines. Tests reach it through
`transport.NewDialer(netip.MustParsePrefix("127.0.0.0/8"))`.

Cases:

- `CONNECT`/`PUBLISH` bytes for QoS 0 and 1, retain, user name/password combinations, client ID,
  payload over 65535 bytes (WebSocket 64-bit length) and remaining-length boundaries (127/128,
  16383/16384).
- Every `CONNACK` code, short, wrong or oversized replies, Session Present 1, silent broker, close
  at each stage.
- Retry: count connections; prove nothing is retried after `PUBLISH`; no retry for blocked address,
  certificate or auth errors. The backoff is an unexported field so tests do not wait.
- Cancellation at each stage, with the `errors.Is` results; no goroutine left.
- TLS: untrusted CA, wrong host name, custom CA, TLS 1.1 refused.
- Hangs, over `ws` and `wss`: a server silent at TLS (`wss`), a server silent at the WebSocket
  handshake, and a dialer that blocks until its `ctx` ends. Each asserts that the dialer saw a
  deadline, that the connection (where one was made) was closed, and that no goroutine is left.
- WebSocket, pinning what 2.3.1 relies on: the request headers; no or wrong subprotocol, text
  message, extension, wrong accept key, non-101, redirect not followed; frame bytes arriving with
  the headers; packets split over messages, and two packets in one message; ping answered; ping and
  empty-fragment floods end at the byte cap, run with a long attempt budget and asserting the bytes
  the client consumed (otherwise a ping flood over `wss` hits the deadline first and proves nothing
  about the cap; the fake stops after 100000 frames even if the client does not); message over the
  read limit; oversized handshake headers; `Send` returns promptly when the broker ignores the
  close.
- Errors: markers in every setting and in broker-controlled header values never appear.
- Settings: every `validate` rule, at factory and at `Send`.

Fuzz targets `FuzzReadReply`, `FuzzCheckTopic`: skip inputs over 4 KiB, read from a
`bytes.Reader` (never a network), seed corpus only in CI. No fuzzing of the library's framing.

Because the `providers/all` tables cannot see this module, `description_test.go` repeats their
checks for `mqtt`: description complete and consistent; flags table; `testdata/settings.golden`
with an `-update` flag; `Config` fields match the described keys and each setting reaches its field
(`QoS` is `qos`); necessary settings, examples, defaults and choices are accepted (with a test CA
so the `mqtts` example completes); wrong types, missing required values and unknown choices are
rejected with a `*notify.SettingError`; factory and `Send` report the same construction errors; no
error quotes a marker; a plain title and body reach the payload's `title` and `message`.

### 4.2 Example

`providers/mqtt/example_test.go`, package `mqtt_test`: `ExampleNew` (public broker over `mqtts`)
and `ExampleNew_privateNetwork` (`transport.NewDialer` with a LAN prefix, `wss`), both without
`// Output:`, with fake credentials. In PR A, `transport/example_test.go` gains
`ExampleNewDialer`.

### 4.3 Documentation

PR A:

- `docs/INTEGRATION.md`: the `direct` connection in the host filtering snippet and rules;
  `transport.NewDialer` in a `ClientFactory`.
- `ARCHITECTURE.md`: the additive-only rule for internals that released nested modules use (3.11).
- `SECURITY.md` Scope: `NewDialer`, and that an allowed prefix exposes **every port** of every
  address in it.

PR B:

- `providers/mqtt/README.md` and package doc: blank import (not in `providers/all`), dialer, LAN
  brokers, TLS and `ca_cert`, what success means at QoS 0 and 1, `delivery unknown` and
  duplicates, client ID, dependency and licence.
- `docs/providers/mqtt.md`, a row in `docs/providers/index.md`, a nav line in
  `docs-site/zensical.toml`.
- `README.md`: the sentence that says no provider ships as its own module yet, the blank import,
  and that the `Wrapper`'s policy covers HTTP providers only.
- `docs/INTEGRATION.md`: the dialer seam and the import. A host that offers every
  `RegisteredTypes` entry without filtering on `Connection` shows `mqtt` once it imports it, and
  it fails with a `dialer` error until a dialer is supplied.
- `ARCHITECTURE.md`: the third way out, the nested module list, the release text on the bump
  workflow. `CONTRIBUTING.md`: the nested module section covers both.
- `SECURITY.md`: plaintext opt-in, bounded reads, what is not checked for a custom dialer.
- `CLAUDE.md` names `e2ee` as the only nested module and lists providers; the main session decides
  whether to edit it.

### 4.4 Repository wiring (PR B)

| File | Change |
|---|---|
| `release-please-config.json` | Package `providers/mqtt`: `component` `providers/mqtt`, `include-component-in-tag`, `tag-separator` `/`, `initial-version` `0.1.0`, `bump-minor-pre-major`. Add it to the root's `exclude-paths`. No manifest entry (as `e2ee` was added) |
| `.github/workflows/ci.yml` | Add `providers/mqtt/go.sum` to `cache-dependency-path` and `./providers/mqtt/coverage.out` to Codecov. Build, vet, staticcheck, 386 vet and the workspace test already loop over `scripts/list-go-modules.sh` |
| `scripts/test-coverage.sh` | `REQUIRED_MODULE` becomes a list: `e2ee` and `mqtt` |
| `.github/workflows/security-scan.yml` | `go.sum` cache path; copy the three `e2ee` govulncheck steps for `mqtt` (SARIF category `govulncheck-mqtt`). Semgrep, Grype and Trivy scan the whole tree already |
| `scripts/e2ee-bump.sh` | Rename to `module-bump.sh`, module directory from a `MODULE` variable |
| `.github/workflows/e2ee-bump.yml` | **Generalise, not copy**: a `fail-fast: false` matrix over the two modules, with branch `bot/bump-<name>-hermes`, `add-paths` and messages per module, and `concurrency` per module. Keeps the file name and `release-please.yml` call. A copy would duplicate the token handling |
| `renovate.json` | No change: the `gomod` manager finds the new `go.mod`. A `coder/websocket` bump is a `fix(deps):` touching only the module, so it releases only the module; the tests in 4.1 gate it |
| CodeQL, lefthook | No change (see 2.4) |

`go.work` stays uncommitted.

## 5. Acceptance criteria

1. MQTT 3.1.1 publish works over `mqtt`, `mqtts`, `ws` and `wss` against the fake broker.
2. No network connection is possible without a host-supplied dialer; `NewDialer()` refuses private
   and loopback addresses at dial time.
3. One `Send` never writes `PUBLISH` twice.
4. No error quotes a setting or broker-supplied text.
5. No existing exported signature changes. The root `go.mod` gains no requirement; the new module
   requires only a released `hermes` and `coder/websocket`, with no `replace`.
6. In every module with `GOWORK=off`: build, vet, `staticcheck` and `GOARCH=386 go vet` clean.
7. `scripts/test-coverage.sh` passes with at least 85% per package.
8. New exported identifiers have doc comments; no `github.com/Wikid82/charon` import.
9. `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` passes.
10. Manual, before release if the maintainer wants it: one publish to a real Mosquitto over each
    scheme.

## 6. Release sequencing and commit slicing

The module must require a **released** root that has `transport.NewDialer`,
`ErrAddressNotAllowed` and `notify.ConnectionDirect`. A `replace` is ignored by users, and a
pseudo-version of a `development` commit is fragile. So:

1. PR A into `development`, promote to `main`, release-please releases the next minor root
   version, `e2ee-bump` runs as usual, and `main` is propagated to `development`. This release is
   one that another piece of work waits for.
2. PR B, on a new branch `feat/mqtt-module` off the updated `development`.
3. Promote and release: `providers/mqtt/v0.1.0`.

**PR A** (`feat/mqtt-provider`; the main session commits this spec first):

| # | Commit | Files | Depends on |
|---|---|---|---|
| A1 | `feat(transport): add a dialer that refuses private addresses` | `transport/dialer.go`, `dialer_test.go`, `example_test.go` | none |
| A2 | `feat(notify): add the direct connection kind` | `description.go`, `description_test.go`, `providers/all/description_test.go` | none |
| A3 | `test: pin the internal signatures nested modules use` | `providers/all/nested_api_test.go` | none |
| A4 | `docs: document the dialer and the direct connection` | section 4.3, PR A | A1, A2, A3 |

**PR B.** Merge with a merge commit, under a **non-releasing title** (`chore: add the mqtt
module`): a `feat:` title would count the whole PR toward the root release. The PR body, which the
merge commit takes, must have **no line starting** `feat`, `fix`, `deps`, `perf`, `revert` or
`BREAKING CHANGE`, and no `BEGIN_COMMIT_OVERRIDE`. Every `feat:` commit touches only
`providers/mqtt/`; those commits still release `providers/mqtt/v0.1.0`, and `exclude-paths` keeps
them out of the root release (supervisor's finding, 2.4).

| # | Commit | Files | Depends on |
|---|---|---|---|
| B1 | `feat(mqtt): publish over TCP and TLS` | `providers/mqtt/go.mod`, `go.sum`, `{mqtt,packet,errors}.go`, `{main,fake,mqtt,packet,fuzz}_test.go`, `example_test.go`, a short `README.md` | released root |
| B2 | `feat(mqtt): connect over WebSocket` | `websocket.go`, `websocket_test.go`, `mqtt.go`, `go.mod`, `go.sum`, example | B1 |
| B3 | `feat(mqtt): register the mqtt provider` | `register.go`, `describe.go`, `register_test.go`, `description_test.go`, `testdata/settings.golden` | B2 |
| B4 | `ci: build, scan, release and bump the mqtt module` | section 4.4 | B1 |
| B5 | `docs: document the mqtt module` | section 4.3, PR B | B3, B4 |

Every commit builds, passes all tests and meets the coverage gate, checked with `GOWORK=off` from
each module directory (B1 on also via `scripts/test-coverage.sh`). `ws`/`wss` are refused in B1.
`var _ notify.Sender = (*Client)(nil)` and the example are in B1.

## 7. Open questions for the maintainer

Settled: nested module, `coder/websocket`, own MQTT code. None of these six is approved yet:

1. Is a required dialer acceptable, rather than a public-only default? (With an opt-in import the
   upgrade risk is gone; the reason left is that the host sets network policy, as with
   `transport`.)
2. Is `transport.NewDialer` the right home, or should it be private to `providers/mqtt`? (PR A is
   needed either way, for `ConnectionDirect`.)
3. Should plaintext need the host's `allow_plaintext`? Many LAN brokers only offer 1883.
4. Are client certificates needed in this first version (AWS IoT and some Mosquitto setups)?
5. Keep the JSON-only payload, or allow plain text such as `ON` for Home Assistant automations?
6. Default QoS 1 (confirmed by the broker) rather than 0: agreed?
