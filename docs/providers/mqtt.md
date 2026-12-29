# MQTT

`providers/mqtt` publishes one message to a topic on an [MQTT](https://mqtt.org/) 3.1.1 broker, over
TCP or WebSocket, with or without TLS. Each `Send` opens its own connection, sends `CONNECT`, one
`PUBLISH` and `DISCONNECT`, and closes it. It does not subscribe.

**Experimental, and not released yet:** the first release will be `providers/mqtt/v0.1.0`. It has
been tested against a fake broker only, not against a real one.

## Install

It is a Go module of its own, so only hosts that use it get its WebSocket dependency:

```sh
go get github.com/styxworks/hermes/providers/mqtt
```

It is not part of `providers/all`. The registry knows `"mqtt"` only if your binary imports the
package (the typed constructor imports it anyway):

```go
import _ "github.com/styxworks/hermes/providers/mqtt"
```

## Config

| Field | Registry key | Required | Description |
|---|---|---|---|
| `Dialer` | `dialer` | Yes | Opens the connection and decides which addresses are allowed; see [The dialer](#the-dialer). |
| `BrokerURL` | `broker_url` | Yes | `mqtts`, `mqtt`, `wss` or `ws` URL; see [Broker URL](#broker-url). |
| `Topic` | `topic` | Yes | Topic to publish to, used as written. No wildcards `+` or `#`, no control characters. |
| `Username` | `username` | No | User name. |
| `Password` | `password` | No | Secret. Without a user name it is sent with an empty one. No CR, LF or NUL. |
| `QoS` | `qos` | No | The string `"0"` or `"1"`. Empty means `"1"`. QoS 2 is not supported. |
| `Retain` | `retain` | No | `bool`. Asks the broker to keep the message for later subscribers. |
| `ClientID` | `client_id` | No | Empty means a random one for each `Send`. |
| `CACert` | `ca_cert` | No | PEM certificates that replace the system roots for `mqtts` and `wss`, at most 64 KiB. |
| `AllowPlaintext` | `allow_plaintext` | No | `bool`. Allows `mqtt` and `ws`. Set it in your code, not from user input. |
| `Template` | `template` | No | `"minimal"`, `"detailed"` or `"custom"`; see [Payload](#payload). |
| `CustomTemplate` | `custom_template` | No | A Go `text/template` string that renders JSON. |

`User name`, `Password`, `Topic` and `ClientID` are each at most 65535 bytes. The `transport` key is
not used.

## Usage

Typed constructor:

```go
sender := mqtt.New(mqtt.Config{
	Dialer:    transport.NewDialer(), // public addresses only
	BrokerURL: "mqtts://broker.example.com",
	Topic:     "alerts/hermes",
	Username:  "not-a-real-user",
	Password:  "not-a-real-password",
})

err := sender.Send(ctx, notify.Message{Title: "Backup", Body: "The backup finished."})
```

Registry form:

```go
sender, err := notify.New("mqtt", map[string]any{
	"dialer":     transport.NewDialer(),
	"broker_url": "mqtts://broker.example.com",
	"topic":      "alerts/hermes",
	"username":   "not-a-real-user",
	"password":   "not-a-real-password",
})
```

A broker on a private network, over WebSocket:

```go
sender := mqtt.New(mqtt.Config{
	Dialer:    transport.NewDialer(netip.MustParsePrefix("192.168.1.0/24")),
	BrokerURL: "wss://broker.home.example:8884/mqtt",
	Topic:     "alerts/hermes",
	Username:  "not-a-real-user",
	Password:  "not-a-real-password",
})
```

`New` checks nothing; `Send` does. `notify.New` checks the settings offline. Both report a bad one as
a `*notify.SettingError` naming the key.

## The dialer

```go
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}
```

The dialer is the whole network policy: the package checks no address itself, and your
`transport.Wrapper`, `URLValidator` and `ClientFactory` do not apply. There is no default. The
package calls it with `"tcp"` and `host:port`, the host name unresolved, for all four schemes, and
layers TLS and WebSocket on the connection it returns. No proxy is used, and no proxy environment
variable is read.

[`transport.NewDialer`](../INTEGRATION.md#guarded-dialer) is the ready-made one:

- `transport.NewDialer()` connects to public addresses only, and checks each resolved address just
  before connecting, so a changed DNS answer cannot get past it.
- `transport.NewDialer(prefix)` also reaches the addresses in `prefix`, which is needed for a broker
  on a LAN or on loopback. A prefix is trusted in full: **every port** of every address in it,
  link-local and cloud metadata addresses included. Keep it as narrow as you can, and do not let a
  user choose it.

`*net.Dialer` satisfies the interface, but a zero one has no address checks: do not use it for
user-supplied brokers.

Your own dialer must check the address it really connects to, and should honour `ctx` (a dial that
does not cannot be interrupted). Return an error that wraps `transport.ErrAddressNotAllowed` for a
refusal, so that it is not retried. For example, to allow one broker only:

```go
type oneBroker struct {
	next    mqtt.Dialer
	address string // "broker.example.com:8883"
}

func (d oneBroker) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if address != d.address {
		return nil, transport.ErrAddressNotAllowed
	}
	return d.next.DialContext(ctx, network, address)
}
```

```go
var dialer mqtt.Dialer = oneBroker{next: transport.NewDialer(), address: "broker.example.com:8883"}
```

## Broker URL

| Scheme | Transport | Default port |
|---|---|---|
| `mqtts` | TLS | 8883 |
| `mqtt` | Plaintext; needs `AllowPlaintext` | 1883 |
| `wss` | WebSocket over TLS | 443 |
| `ws` | WebSocket; needs `AllowPlaintext` | 80 |

- There are no aliases (`tcp`, `ssl`, `tls`). Userinfo, a query and a fragment are rejected.
- `mqtt` and `mqtts` take no path. For `ws` and `wss` the path is used as written, empty meaning
  `/`. Many brokers want `/mqtt`, which is **not** added.
- An IPv6 address is bracketed, without a zone. Write a non-ASCII host name in its `xn--` form.

## TLS and plaintext

- TLS 1.2 or later. The certificate is always verified against the URL's host name; there is no
  option to skip that.
- `CACert`, if set, **replaces** the system roots. It is ignored for `mqtt` and `ws`.
- Client certificates (mutual TLS) are not supported
  ([#340](https://github.com/StyxWorks/hermes/issues/340)).
- With `AllowPlaintext`, the password and the message travel in clear text.

## Payload

The payload is the rendered JSON, at most 256 KiB (`transport.MaxRequestBodyBytes`). `"minimal"`
gives `event`, `message`, `time` and `title`; `"detailed"` adds `data`. `"custom"`, unset or any
other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. Any valid
JSON is accepted. Insert values with `toJSON`, for example
`{"text": {{toJSON .Message}}}`. See [Template limits](../INTEGRATION.md#template-limits).

The topic never comes from the message or the template.

## Delivery

| QoS | A nil error means |
|---|---|
| `"1"` (default) | The broker acknowledged the message (`PUBACK`). |
| `"0"` | The bytes were written. Nothing confirms that the broker got them. |

Neither shows that a subscriber received the message, or that there is one.

- Each attempt has 10 seconds. `ctx` bounds the whole `Send`.
- Up to 3 attempts, with a backoff of 200 ms, then 400 ms, plus jitter, **only while nothing of the
  message has been written**: dial errors, timeouts and dropped connections before the publish, a
  WebSocket handshake status of `429` or `5xx`, and a "server unavailable" refusal.
- A refused address, a certificate error, other refusals and protocol errors are not retried. If a
  name resolves to several addresses and the first one tried is refused, `Send` reports the refusal
  without a retry, even if another failed for another reason.
- So one `Send` never publishes twice. A failure once writing has started reads
  `mqtt: publish: delivery unknown`: the broker may or may not have the message, and **sending again
  may duplicate it**.
- A broker may close the connection, rather than acknowledge, when the account is not authorised to
  publish to the topic. That also reads `delivery unknown`, so check the broker's access rules if it
  persists. A broker may also acknowledge and discard such a message, and at QoS 0 you learn nothing.

## Errors

Errors read `mqtt: <stage>: <reason>` and never quote the URL, host, credentials, topic, client ID,
payload or anything the broker sent. `errors.Is` matches `context.Canceled`,
`context.DeadlineExceeded` and `transport.ErrAddressNotAllowed`. Template errors are returned as the
template engine gives them, and can quote a custom template.

## Notes / caveats

- A broker drops a connection when another one uses the same client ID, so concurrent sends with a
  fixed `ClientID` can fail. The random one is `hermes` plus 16 letters and digits.
- Not supported: MQTT 5 and 3.1, subscribing, QoS 2, will messages, persistent or reused
  connections, custom WebSocket headers or query strings (so no AWS IoT request signing).
- What a broker can send is bounded. It is read as fixed four-byte replies, and over WebSocket also
  limited to 8 KiB of handshake response, 64 KiB after it, 4 KiB a message and 32 messages.
- Dependency: [`coder/websocket`](https://github.com/coder/websocket) (ISC licence).

## Upgrade note

A host that offers every `notify.RegisteredTypes()` entry without filtering on `Connection` shows
`mqtt` as soon as it imports the package. It is `notify.ConnectionDirect`, and fails with a `dialer`
error until your code supplies one. See
[Describing providers](../INTEGRATION.md#describing-providers).
