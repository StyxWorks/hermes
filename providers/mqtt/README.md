# hermes/providers/mqtt

A `notify.Sender` that publishes one message to a topic on an MQTT 3.1.1 broker, over TCP
or WebSocket, with or without TLS. It is a Go module of its own, with its own version tags, so a
host that does not use it gets none of its dependencies. It only publishes.

**Experimental, and not released yet:** the first release will be `providers/mqtt/v0.1.0`. It has
been tested against a fake broker only, not against a real one.

## Install

```sh
go get github.com/styxworks/hermes/providers/mqtt
```

It is not part of `providers/all`. For `notify.New("mqtt", ...)`, import it yourself:

```go
import _ "github.com/styxworks/hermes/providers/mqtt" // registers "mqtt"
```

## Use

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

What you should know before you wire it in:

- **You supply the `Dialer`**, which alone decides which addresses can be reached. The
  `transport.Wrapper`, its `URLValidator` and its `ClientFactory` do not apply. No proxy is used.
- A broker on a private network needs `transport.NewDialer(prefix)`. Every port of every address in
  the prefix can then be reached.
- Plaintext `mqtt://` and `ws://` are refused unless your code sets `AllowPlaintext`.
- TLS is 1.2 or later and always verified. `CACert` replaces the system roots.
- At QoS 1 (the default), success means that the broker acknowledged the message; at QoS 0, only
  that it was written. Neither shows that anyone receives it.
- One `Send` never publishes twice. An error reading `delivery unknown` means that the broker may or
  may not have the message, and sending again may duplicate it.
- Leave `ClientID` empty unless your broker requires one: concurrent sends with the same one can
  fail.

The [provider page](../../docs/providers/mqtt.md) has every setting, the registry form, the retry
rules and the limits.

## Dependencies and licences

Hermes is MIT. WebSocket framing is by [`coder/websocket`](https://github.com/coder/websocket) (ISC
licence). The MQTT packets are written here; no MQTT library is used.
