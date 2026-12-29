# hermes/providers/mqtt

A `notify.Sender` that publishes one message to a topic on an MQTT 3.1.1 broker, over TCP
or WebSocket, with or without TLS (`mqtts`, `mqtt`, `wss`, `ws`).
It is a Go module of its own and is not part of `providers/all`.

```sh
go get github.com/styxworks/hermes/providers/mqtt
```

The host supplies the `Dialer`, which alone decides which addresses can be reached.
`transport.NewDialer()` allows public addresses only; pass it a prefix to reach a broker on a
private network. No proxy is used.
Plaintext `mqtt://` and `ws://` are refused unless the host sets `AllowPlaintext`.

One `Send` never publishes twice. An error reading `delivery unknown` means the broker may or may
not have the message. See the package documentation and `example_test.go`.

WebSocket framing is by [`coder/websocket`](https://github.com/coder/websocket) (ISC licence).
