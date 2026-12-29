// Package mqtt implements notify.Sender for MQTT 3.1.1: it publishes one
// message to a topic on a broker, over TCP or WebSocket, with or without TLS.
// Each Send opens its own connection and only publishes. No proxy is used.
//
// It is experimental: it has not been tried against a real broker.
//
// It is a module of its own and is not part of providers/all. To construct it
// with notify.New, import it for its registration:
//
//	import _ "github.com/styxworks/hermes/providers/mqtt"
//
// # Network
//
// The host supplies the Dialer, which alone decides which addresses can be
// reached; a transport.Wrapper does not apply. transport.NewDialer allows public
// addresses only. A broker on a private network needs an allowed prefix, which
// exposes every port of every address in it.
//
// Plaintext mqtt and ws need Config.AllowPlaintext. TLS is 1.2 or later and
// always verified; Config.CACert replaces the system roots. Client certificates
// are not supported.
//
// # Delivery
//
// At QoS 1, the default, success means that the broker acknowledged the
// message; at QoS 0, only that it was written. Neither shows that anyone
// receives it. One Send never publishes twice: an error reading "delivery
// unknown" means that the broker may or may not have the message, and sending
// again may duplicate it. A broker may close the connection instead of
// acknowledging a publish it does not authorise, which reads the same.
//
// Each Send uses a random client identifier unless Config.ClientID is set. A
// broker drops a connection when another uses the same one, so concurrent Sends
// with a fixed one can fail.
//
// # Dependencies
//
// WebSocket framing is by github.com/coder/websocket (ISC licence).
package mqtt

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/providers/internal/render"
	"github.com/styxworks/hermes/transport"
)

const (
	providerName = "mqtt"

	maxAttempts    = 3
	attemptBudget  = 10 * time.Second
	initialBackoff = 200 * time.Millisecond

	maxStringBytes = 65535
	maxCACertBytes = 64 << 10
)

// Dialer opens the connection to the broker and is the whole network policy of
// the provider: the package checks no address itself. *net.Dialer satisfies it;
// use transport.NewDialer, not a zero net.Dialer, for user-supplied addresses.
// A custom Dialer has to check the address it really connects to, or a DNS
// answer that changes can get past it. It should honour ctx: a dial that does
// not cannot be interrupted.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// Config configures an MQTT Sender.
type Config struct {
	// Dialer opens the connection. Required.
	Dialer Dialer

	// BrokerURL is one of "mqtts://host[:port]" (TLS, port 8883),
	// "mqtt://host[:port]" (plaintext, port 1883), "wss://host[:port][/path]"
	// (WebSocket over TLS, port 443) or "ws://host[:port][/path]" (WebSocket,
	// port 80). The plaintext mqtt and ws need AllowPlaintext. A WebSocket path
	// is used as written; many brokers want "/mqtt", which is not added.
	// Required.
	BrokerURL string

	// Topic is the topic to publish to, used as written, without the
	// wildcards + and #. Required.
	Topic string

	// Username and Password authenticate to the broker. Optional. A Password
	// without a Username is sent with an empty user name.
	Username string
	Password string

	// QoS is "0" or "1"; empty means "1". At 1, Send waits for the broker's
	// acknowledgement, which does not show that anyone receives the message.
	// At 0, Send succeeds once the bytes are written.
	QoS string

	// Retain asks the broker to keep the message for later subscribers.
	Retain bool

	// ClientID is the MQTT client identifier. Empty means a random one for each
	// Send. A broker drops a connection when another uses the same identifier,
	// so concurrent Sends with a fixed one can fail.
	ClientID string

	// CACert holds PEM certificates that replace the system roots for mqtts
	// and wss. Optional; ignored for mqtt and ws.
	CACert string

	// AllowPlaintext allows mqtt and ws URLs, which send the password in clear text.
	// It is the host's choice.
	AllowPlaintext bool

	// Template selects the JSON payload: "minimal", "detailed" or "custom".
	// "custom", unset or any other value uses CustomTemplate if it is not
	// empty, and otherwise the minimal payload.
	Template string

	// CustomTemplate is a Go text/template that renders JSON.
	CustomTemplate string
}

// Client publishes notify.Message values to one topic.
type Client struct {
	cfg Config

	budget  time.Duration // of one attempt
	backoff time.Duration // before the first retry; doubles after it
}

var _ notify.Sender = (*Client)(nil)

// New constructs an MQTT Client. It checks nothing; Send does.
func New(cfg Config) *Client {
	return &Client{cfg: cfg, budget: attemptBudget, backoff: initialBackoff}
}

// target is where and how to connect, as validate reads it from a Config.
type target struct {
	address   string
	tls       *tls.Config // nil for plaintext
	webSocket string      // URL; empty for plain MQTT
}

// validate checks the settings, offline.
func (c Config) validate() (target, error) {
	invalid := func(key, message string) (target, error) {
		return target{}, regconfig.Invalid(providerName, key, errors.New(message))
	}
	if isNilDialer(c.Dialer) {
		return invalid("dialer", "mqtt dialer is not configured")
	}
	u, err := checkURL(c.BrokerURL)
	if err != nil {
		return target{}, regconfig.Invalid(providerName, "broker_url", err)
	}
	if err := checkTopic(c.Topic); err != nil {
		return target{}, regconfig.Invalid(providerName, "topic", err)
	}
	if !isText(c.Username) {
		return invalid("username", "mqtt user name must be UTF-8 without control characters, at most 65535 bytes")
	}
	if len(c.Password) > maxStringBytes || strings.ContainsAny(c.Password, "\r\n\x00") {
		return invalid("password", "mqtt password must be at most 65535 bytes without CR, LF or NUL")
	}
	switch c.QoS {
	case "", "0", "1":
	default:
		return invalid("qos", `mqtt QoS must be "0" or "1"`)
	}
	if !isText(c.ClientID) {
		return invalid("client_id", "mqtt client ID must be UTF-8 without control characters, at most 65535 bytes")
	}

	secure := u.Scheme == "mqtts" || u.Scheme == "wss"
	port := u.Port()
	if port == "" {
		port = defaultPorts[u.Scheme]
	}
	b := target{address: net.JoinHostPort(u.Hostname(), port)}
	if isWebSocket(u.Scheme) {
		b.webSocket = (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String()
		if u.Path == "" {
			b.webSocket += "/"
		}
	}
	if !secure {
		if !c.AllowPlaintext {
			return invalid("broker_url", "mqtt broker URL uses plaintext, which is not allowed")
		}
		return b, nil
	}
	b.tls = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}
	if c.CACert != "" {
		pool := x509.NewCertPool()
		if len(c.CACert) > maxCACertBytes || !pool.AppendCertsFromPEM([]byte(c.CACert)) {
			return invalid("ca_cert", "mqtt CA certificate must be PEM certificates, at most 64 KiB")
		}
		b.tls.RootCAs = pool
	}
	return b, nil
}

// defaultPorts holds the schemes a broker URL can have.
var defaultPorts = map[string]string{"mqtt": "1883", "mqtts": "8883", "ws": "80", "wss": "443"}

func isWebSocket(scheme string) bool { return scheme == "ws" || scheme == "wss" }

// isNilDialer reports whether d is nil, or holds a nil pointer or func.
func isNilDialer(d Dialer) bool {
	if d == nil {
		return true
	}
	switch v := reflect.ValueOf(d); v.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return v.IsNil()
	}
	return false
}

// checkURL parses the broker URL. Its errors do not quote raw.
func checkURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("mqtt broker URL is not configured")
	}
	u, err := url.Parse(raw)
	if err != nil {
		// The parse error quotes the URL, so it is not wrapped.
		return nil, errors.New("mqtt broker URL is invalid")
	}
	host := u.Hostname()
	switch {
	case defaultPorts[u.Scheme] == "":
		return nil, errors.New("mqtt broker URL must use mqtt, mqtts, ws or wss")
	case host == "":
		return nil, errors.New("mqtt broker URL has no host name")
	case u.User != nil:
		return nil, errors.New("mqtt broker URL must not contain userinfo")
	// url.Parse drops a bare "#".
	case u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#"):
		return nil, errors.New("mqtt broker URL must not contain a query or fragment")
	case !isWebSocket(u.Scheme) && u.EscapedPath() != "" && u.EscapedPath() != "/":
		return nil, errors.New("mqtt broker URL must not contain a path")
	case strings.Contains(host, "%"):
		return nil, errors.New("mqtt broker URL must not contain an IPv6 zone")
	case strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII }):
		return nil, errors.New("mqtt broker host name must be ASCII; use its xn-- form")
	case strings.Contains(host, ":") && !strings.HasPrefix(u.Host, "["):
		return nil, errors.New("mqtt broker URL needs brackets around an IPv6 address")
	}
	if port := u.Port(); port != "" || strings.HasSuffix(u.Host, ":") {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, errors.New("mqtt broker port must be from 1 to 65535")
		}
	}
	return u, nil
}

// isText reports whether s can be sent as an MQTT string without control
// characters.
func isText(s string) bool {
	return len(s) <= maxStringBytes && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// checkTopic checks a topic name to publish to.
func checkTopic(topic string) error {
	switch {
	case strings.TrimSpace(topic) == "":
		return errors.New("mqtt topic is not configured")
	case !isText(topic):
		return errors.New("mqtt topic must be UTF-8 without control characters, at most 65535 bytes")
	case strings.ContainsAny(topic, "+#"):
		return errors.New("mqtt topic must not contain the wildcards + or #")
	}
	return nil
}

// payload renders msg as the JSON to publish.
func (c Config) payload(msg notify.Message) ([]byte, error) {
	tmpl := render.SelectTemplate(c.Template, c.CustomTemplate, render.MinimalTemplate, render.DetailedTemplate)
	rendered, err := render.Render(tmpl, render.TemplateData(msg))
	if err != nil {
		return nil, err
	}
	switch {
	case len(rendered) > transport.MaxRequestBodyBytes:
		return nil, newError(stagePayload, "too large", nil)
	case !json.Valid([]byte(rendered)):
		return nil, newError(stagePayload, "invalid JSON", nil)
	}
	return []byte(rendered), nil
}

// Send renders msg and publishes it over a new connection.
//
// It makes up to three attempts, but only while nothing of the message has been
// written, so one Send never publishes twice. A failure after that reads
// "delivery unknown": the broker may or may not have the message, and sending
// again may duplicate it. A broker that refuses a publish by closing the
// connection looks the same.
func (c *Client) Send(ctx context.Context, msg notify.Message) error {
	b, err := c.cfg.validate()
	if err != nil {
		return err
	}
	payload, err := c.cfg.payload(msg)
	if err != nil {
		return err
	}
	clientID := c.cfg.ClientID
	if clientID == "" {
		// 22 letters and digits, which every broker must accept.
		clientID = "hermes" + rand.Text()[:16]
	}
	qos := byte(1)
	if c.cfg.QoS == "0" {
		qos = 0
	}
	connect := connectPacket(clientID, c.cfg.Username, c.cfg.Password)
	publish := publishPacket(c.cfg.Topic, qos, c.cfg.Retain, payload)

	backoff := c.backoff
	for attempt := 1; ; attempt++ {
		if cause := ended(ctx); cause != nil {
			return newError(stageConnect, cause.Error(), cause)
		}
		f := c.attempt(ctx, b, connect, publish, qos)
		if f == nil {
			return nil
		}
		if cause := ended(ctx); cause != nil {
			return f.interrupted(cause)
		}
		if !f.retry || attempt == maxAttempts {
			return f.err()
		}
		// Up to a quarter of jitter.
		wait := backoff + jitter(backoff/4+1)
		backoff *= 2
		select {
		case <-ctx.Done():
			return f.interrupted(ctx.Err())
		case <-time.After(wait):
		}
	}
}

// jitter returns a random duration in [0, limit), limit being positive.
func jitter(limit time.Duration) time.Duration {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(limit)))
	if err != nil {
		return 0
	}
	return time.Duration(n.Int64())
}

// attempt connects and publishes once.
func (c *Client) attempt(ctx context.Context, b target, connect, publish []byte, qos byte) *failure {
	ctx, cancel := context.WithTimeout(ctx, c.budget)
	defer cancel()

	raw, err := c.cfg.Dialer.DialContext(ctx, "tcp", b.address)
	if err != nil {
		return dialFailure(err)
	}
	// Closing the dialled connection, not a TLS one over it, cannot block. It
	// ends every read and write when ctx does.
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		if err := raw.SetDeadline(deadline); err != nil {
			return &failure{stage: stageConnect, reason: reasonFailed, retry: true}
		}
	}

	conn := raw
	if b.tls != nil {
		secured := tls.Client(raw, b.tls)
		if err := secured.HandshakeContext(ctx); err != nil {
			return tlsFailure(err)
		}
		conn = secured
	}

	var link io.ReadWriter = conn
	if b.webSocket != "" {
		ws, f := openWebSocket(ctx, b.webSocket, conn, raw)
		if f != nil {
			return f
		}
		defer func() { _ = ws.conn.CloseNow() }()
		link = ws
	}

	if _, err := link.Write(connect); err != nil {
		return connectFailure(err)
	}
	code, err := readConnAck(link)
	if err != nil {
		return connectFailure(err)
	}
	if code != 0 {
		return refusal(code)
	}

	// From here on a retry could publish twice.
	unknown := &failure{stage: stagePublish, reason: reasonUnknown}
	if _, err := link.Write(publish); err != nil {
		return unknown
	}
	if qos > 0 {
		if err := readPubAck(link); err != nil {
			return unknown
		}
	}
	// The message is delivered; a failure to say goodbye changes nothing.
	_, _ = link.Write(disconnectPacket)
	return nil
}
