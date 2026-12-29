# Spec: MQTT provider (issue #235)

Branch: `feat/mqtt-provider`, off `development`. The maintainer asked to start the issue;
implementation waits for approval of this plan.

## 1. Introduction

Add `providers/mqtt`, a `notify.Sender` that publishes one message to an MQTT topic on a broker.
Per the maintainer's comment on #235: **MQTT 3.1.1, over TCP and over WebSocket**. In scope because
the maintainer asked to start #235 (part of #116).

The provider only publishes. It opens a connection, sends `CONNECT`, one `PUBLISH` and
`DISCONNECT`, and closes it.

### 1.1 Decisions at a glance

| Topic | Recommendation | Alternative (not chosen) |
|---|---|---|
| Client | Own publish-only client, standard library, in the root module | `eclipse/paho.mqtt.golang` in a nested module |
| WebSocket | Own minimal RFC 6455 client on the dialled connection | `github.com/coder/websocket` in a nested module |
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
  library and itself. A third-party client therefore has to be a nested module.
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
- `providers/all` tests are tables over every registered provider, many of them HTTP-shaped
  (`capture`, `secretCases`, `constructionCases`, `wiringFixtures`, the flags table,
  `testdata/settings.golden`). `source_test.go` requires every registering package under
  `providers/` to be imported by `all.go`, and one call each of `regconfig.CheckFormerKeys` and
  `regconfig.CheckTypes` in the factory.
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

| Library (latest, per proxy.golang.org) | Notes |
|---|---|
| `eclipse/paho.mqtt.golang` v1.5.2 | MQTT 3.1.1. Requires `gorilla/websocket`, `x/net`, `x/sync`. Licence EPL-2.0 or EDL-1.0. Has a custom-connection hook. Its built-in dialing honours proxy environment variables, and `packets.ReadPacket` has no size limit unless a limit is passed |
| `eclipse/paho.golang` v0.24.0 | MQTT 5 client (from prior knowledge), so not what was asked |
| `coder/websocket` v1.8.17 | No requirements of its own; WebSocket only. It dials through an `http.Client` (from prior knowledge), so check it against the problem in 3.6 before using it |
| `gorilla/websocket` v1.5.3 | WebSocket only |

Why write it: publishing needs four packet types out (`CONNECT`, `PUBLISH`, `DISCONNECT`, and the
WebSocket frames around them) and two fixed 4-byte packets in. A client library brings sessions,
reconnection and subscriptions that would all be switched off. The provider also stays in
`providers/all` and needs no second module.

The cost of writing it: protocol code to maintain, mainly the WebSocket framing. If the maintainer
ever wants subscribe, QoS 2 or MQTT 5, revisit.

A nested module would additionally need: a `release-please-config.json` and manifest entry plus a
root `exclude-paths` entry; `e2ee-bump.yml` and `scripts/e2ee-bump.sh` generalised or copied; a CI
`cache-dependency-path` and Codecov file entry; a second required module in
`scripts/test-coverage.sh`; its own blank import for hosts (not in `providers/all`), and none of the
cross-provider table tests. Renovate picks up new `go.mod` files by itself.

The recommended route needs none of that. The `feat:` commits release the root module (minor bump),
and the existing `e2ee-bump` workflow then runs as usual.

### 2.4 Not verified

- No behaviour was tested against a real broker (Mosquitto, EMQX, HiveMQ, AWS IoT, Home
  Assistant's add-on), including whether they accept an empty user name with a password.
- Broker-side rate and message size limits are broker configuration; the protocol has no rate limit
  signal.
- Library notes come from their `go.mod` files and, for paho 1.5.2, only its `netconn.go` and
  `ReadPacket`. No other MQTT libraries were surveyed.

## 3. Technical specification

### 3.1 New exported API (all additive)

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
  leave the process until the host supplies it. This matters on upgrade: a host that imports
  `providers/all` gains the `mqtt` type, and its `URLValidator` and `ClientFactory` do not apply to
  it.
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

WebSocket (`websocket.go`), presenting an `io.ReadWriter` over binary frames, on the connection
already dialled (and, for `wss`, already through TLS):

- **Do not use `http.Transport`.** It dials with a context detached from the request
  (`context.WithoutCancel` in `net/http/transport.go`), so a silent server leaves goroutines and
  sockets behind and the dialer sees no deadline.
- Handshake: build a `GET` with `http.NewRequestWithContext`, `req.Write(conn)`, then
  `http.ReadResponse` over a `bufio.Reader` whose source is limited to 8 KiB. After the headers,
  lift the limit and **keep reading frames from the same `bufio.Reader`**, which may already hold
  frame bytes. Do not read the response body. Hitting the limit is a handshake failure, not a
  dropped connection. Redirects are never followed.
- Request headers: `Upgrade: websocket`, `Connection: Upgrade`, `Sec-WebSocket-Version: 13`,
  `Sec-WebSocket-Key` (base64 of 16 bytes from `crypto/rand`), `Sec-WebSocket-Protocol: mqtt`,
  `User-Agent` `render.DefaultUserAgent`.
- Require status 101, an `Upgrade` token `websocket` and a `Connection` token `upgrade` (both
  matched ignoring case, in comma-separated lists), the correct `Sec-WebSocket-Accept`,
  `Sec-WebSocket-Protocol: mqtt` exactly, and no `Sec-WebSocket-Extensions`.
- Send each packet as one masked binary frame with a fresh random masking key. Pong and close
  frames are masked too; a pong echoes the ping's payload.
- Receive: refuse masked frames, any reserved bit, reserved opcodes (`0x3`-`0x7`, `0xB`-`0xF`),
  text frames, bad continuation order, a control frame that is fragmented or over 125 bytes, and a
  data frame over 4 KiB. A 64-bit length is compared as `uint64`, before any conversion. Ping and
  pong are allowed between the fragments of a message; a pong is ignored; close counts as closed.
  At most 32 frames are read per connection.
- After `DISCONNECT`, send a close frame and close without waiting for the answer.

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
- Template errors are returned as `render` gives them, like other providers; they hold no settings.
- Setting errors are `*notify.SettingError` via `regconfig.Invalid`, without the value.

### 3.9 Registration and description

Factory in `register.go`: assert `config["dialer"]` is a `Dialer` if present, then
`CheckFormerKeys`, `CheckTypes`, fill `Config`, `validate` (dialer, broker URL, topic, user name,
password, QoS, client ID, CA certificate), `New`. The `transport` key is not used.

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

## 4. Implementation plan

Strict Red/Green in each commit. Every test run is capped:
`systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...`

### 4.1 Tests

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
- WebSocket: every refusal in 3.6, the handshake request headers, token matching in any case,
  fragmentation with ping and pong between fragments, masked pong echoing the payload, frame bytes
  arriving together with the headers, frame-count bound (the fake stops after 64 frames even if the
  client does not), oversized handshake headers, redirect not followed.
- Errors: markers in every setting and in broker-controlled header values never appear.
- Settings: every `validate` rule, at factory and at `Send`.

`transport/dialer_test.go`: a table over public, private, loopback, link-local, metadata, IPv4
mapped, NAT64/6to4, zoned, unspecified and multicast addresses, with and without `allow`, calling
`ControlContext` directly; plus one real loopback dial refused and one allowed, and a host name that
resolves to loopback (`localhost`) refused.

Fuzz targets `FuzzReadReply`, `FuzzWebSocketRead`, `FuzzCheckTopic`: skip inputs over 4 KiB, read
from a `bytes.Reader` (never a network), seed corpus only in CI.

Changes to `providers/all` tests (commit 5):

- Add `mqtt` rows to `usableConfigs`, `constructionCases`, `wiringFixtures` (with a test CA), the
  flags table, `TestObjectErrorsAreSettingErrors` (`dialer`), and `hostValues`.
- `snakeCase` maps the field `QoS` to `qos`, as it already special-cases `URLs`.
- The `Connection` check in `TestDescriptions_Present` accepts `direct` (commit 4); `transport`
  stays required exactly for `http`.
- `capture`-based tests (`ValuesAreAccepted`, `ValuesAreRejected`, title/body) use a bounded fake
  dialer: for the accepted-values test add `ca_cert` for the test CA to the `mqtt` base config so
  the `mqtts` example completes. Title/body gets its own `mqtt` block, like `email`.
- `secretCases` is built on HTTP error replies: list `mqtt` as covered by its own package's tests,
  with a comment, as done for `email`.
- Regenerate `testdata/settings.golden` with
  `go test ./providers/all -run TestSettingNamesAreStable -update` (capped) and review the diff.

### 4.2 Example

`providers/mqtt/example_test.go`, package `mqtt_test`: `ExampleNew` (public broker over `mqtts`)
and `ExampleNew_privateNetwork` (`NewDialer` with a LAN prefix, `wss`), both without `// Output:`,
with fake credentials. `transport/example_test.go` gains `ExampleNewDialer`.

### 4.3 Documentation

- `docs/providers/mqtt.md` (dialer, LAN brokers, TLS and `ca_cert`, what success means at QoS 0 and
  1, duplicates, client ID), a row in `docs/providers/index.md`, a nav line in
  `docs-site/zensical.toml`.
- `README.md`: provider mentions, and that the `Wrapper`'s policy covers HTTP providers only.
- `docs/INTEGRATION.md`: the `direct` connection in the host filtering snippet and rules, the
  dialer seam, and an upgrade note: a host that lists `RegisteredTypes` without filtering on
  `Connection` will now show `mqtt`, which fails with a `dialer` error until a dialer is supplied.
- `ARCHITECTURE.md`: the third way out (no `transport.Wrapper`).
- `SECURITY.md` Scope: the MQTT dialer, that an allowed prefix exposes **every port** of every
  address in it, plaintext opt-in, bounded reads, what is not checked for a custom dialer.
- `message.go` package comment: add MQTT to the provider list.
- `CLAUDE.md` also lists the providers; the main session decides whether to edit it.

## 5. Acceptance criteria

1. MQTT 3.1.1 publish works over `mqtt`, `mqtts`, `ws` and `wss` against the fake broker.
2. No network connection is possible without a host-supplied dialer; `NewDialer()` refuses private
   and loopback addresses at dial time.
3. One `Send` never writes `PUBLISH` twice.
4. No error quotes a setting or broker-supplied text.
5. No existing exported signature changes; no new requirement in any `go.mod`.
6. `go build ./...`, `go vet ./...`, `staticcheck ./...` clean; `GOARCH=386 go vet ./...` clean.
7. `scripts/test-coverage.sh` passes with at least 85% per package.
8. New exported identifiers have doc comments; no `github.com/Wikid82/charon` import.
9. `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` passes.
10. Manual, before release if the maintainer wants it: one publish to a real Mosquitto over each
    scheme.

## 6. Commit slicing strategy

One PR. The main session commits this spec first (`docs:`). Each commit builds, passes all tests and
meets the coverage gate on its own.

| # | Commit | Files | Depends on | Validation |
|---|---|---|---|---|
| 1 | `feat(transport): add a dialer that refuses private addresses` | `transport/dialer.go`, `dialer_test.go`, `example_test.go` | none | build, vet, staticcheck, tests |
| 2 | `feat(mqtt): publish over TCP and TLS` | `providers/mqtt/{mqtt,packet,errors}.go`, `{main,fake,mqtt,packet,fuzz}_test.go`, `example_test.go` | 1 | same, coverage of `mqtt`. `ws`/`wss` refused; not registered yet |
| 3 | `feat(mqtt): connect over WebSocket` | `providers/mqtt/websocket.go`, `websocket_test.go`, `mqtt.go`, tests, example | 2 | same |
| 4 | `feat(notify): add the direct connection kind` | `description.go`, `description_test.go` (`TestDescriptionConstants`), `providers/all/description_test.go` | none | same |
| 5 | `feat(mqtt): register the mqtt provider` | `providers/mqtt/{register,describe}.go`, `register_test.go`, `providers/all/all.go`, its tests and golden file | 3, 4 | same, golden diff reviewed |
| 6 | `docs: document the mqtt provider` | section 4.3 | 5 | docs site strict build |

The `notify.Sender` assertion (`var _ notify.Sender = (*Client)(nil)`) is in commit 2. Commit 2
ships the example, as the Definition of Done requires for a new provider.

## 7. Open questions for the maintainer

1. Own client in the root module (recommended), or paho in a nested module?
2. Is a required dialer acceptable, rather than a public-only default?
3. Is `transport.NewDialer` the right home, or should it be private to `providers/mqtt` for now?
4. Should plaintext need the host's `allow_plaintext`? Many LAN brokers only offer 1883.
5. Are client certificates needed in this first version (AWS IoT and some Mosquitto setups)?
6. Keep the JSON-only payload, or allow plain text such as `ON` for Home Assistant automations?
7. Default QoS 1 (confirmed by the broker) rather than 0: agreed?
