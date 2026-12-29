# hermes/providers/mqtt

A `notify.Sender` that publishes one message to a topic on an MQTT 3.1.1 broker, over TCP or TLS.
It is a Go module of its own and is not part of `providers/all`.

```sh
go get github.com/styxworks/hermes/providers/mqtt
```

The host supplies the `Dialer`, which alone decides which addresses can be reached.
`transport.NewDialer()` allows public addresses only; pass it a prefix to reach a broker on a
private network. Plaintext `mqtt://` is refused unless the host sets `AllowPlaintext`.

One `Send` never publishes twice. An error reading `delivery unknown` means the broker may or may
not have the message. See the package documentation and `example_test.go`.
