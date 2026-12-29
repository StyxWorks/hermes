package mqtt

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

// publishBody returns the payload of a PUBLISH packet.
func publishBody(t *testing.T, p []byte) []byte {
	t.Helper()
	i := 1
	for p[i]&0x80 != 0 {
		i++
	}
	i++
	n := int(p[i])<<8 | int(p[i+1])
	i += 2 + n
	if p[0]&0x06 != 0 {
		i += 2
	}
	return p[i:]
}

func TestSendPublishes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		qos    string
		retain bool
		header byte
	}{
		{"default qos", "", false, 0x32},
		{"qos1 retained", "1", true, 0x33},
		{"qos0", "0", false, 0x30},
		{"qos0 retained", "0", true, 0x31},
	} {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan struct{})
			b := newBroker(t, nil, func(s *session) { serve(s); close(done) })
			c := newClient(b, func(cfg *Config) {
				cfg.QoS, cfg.Retain = tc.qos, tc.retain
				cfg.Username, cfg.Password, cfg.ClientID = "user", "pw", "myclient"
			})
			if err := c.Send(context.Background(), testMessage()); err != nil {
				t.Fatal(err)
			}
			<-done
			packets := b.received(0)
			if len(packets) != 3 {
				t.Fatalf("got %d packets", len(packets))
			}
			if want := connectPacket("myclient", "user", "pw"); !bytes.Equal(packets[0], want) {
				t.Errorf("CONNECT = %x, want %x", packets[0], want)
			}
			if packets[1][0] != tc.header {
				t.Errorf("PUBLISH header = %#x, want %#x", packets[1][0], tc.header)
			}
			var payload map[string]any
			if err := json.Unmarshal(publishBody(t, packets[1]), &payload); err != nil {
				t.Fatal(err)
			}
			if payload["title"] != "t" || payload["message"] != "b" {
				t.Errorf("payload = %v", payload)
			}
			if !bytes.Equal(packets[2], []byte{0xe0, 0}) {
				t.Errorf("DISCONNECT = %x", packets[2])
			}
		})
	}
}

func TestSendLargePayload(t *testing.T) {
	done := make(chan struct{})
	b := newBroker(t, nil, func(s *session) { serve(s); close(done) })
	msg := testMessage()
	msg.Body = strings.Repeat("a", 70000)
	if err := newClient(b).Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	<-done
	if got := publishBody(t, b.received(0)[1]); !bytes.Contains(got, []byte(msg.Body)) {
		t.Errorf("payload of %d bytes is not whole", len(got))
	}
}

func TestSendGeneratesClientID(t *testing.T) {
	b := newBroker(t, nil, func(s *session) {
		if s.index == 0 { // drop the first attempt
			s.read()
			return
		}
		serve(s)
	})
	c := newClient(b)
	for range 2 {
		if err := c.Send(context.Background(), testMessage()); err != nil {
			t.Fatal(err)
		}
	}
	id := func(conn int) string { return string(b.received(conn)[0][14:]) }
	if len(id(0)) != 22 || !strings.HasPrefix(id(0), "hermes") {
		t.Errorf("client ID %q", id(0))
	}
	if id(0) != id(1) {
		t.Error("a retry changed the client ID")
	}
	if id(1) == id(2) {
		t.Error("two sends used the same client ID")
	}
}

func TestSendOverTLS(t *testing.T) {
	ca := newCA(t)
	b := newBroker(t, ca.server(t), serve)
	c := newClient(b, func(cfg *Config) {
		cfg.BrokerURL, cfg.CACert, cfg.AllowPlaintext = "mqtts://"+b.addr, ca.pem, false
	})
	if err := c.Send(context.Background(), testMessage()); err != nil {
		t.Fatal(err)
	}
}

func TestSendRefusesTLS(t *testing.T) {
	ca := newCA(t)
	oldTLS := ca.server(t)
	oldTLS.MinVersion, oldTLS.MaxVersion = tls.VersionTLS10, tls.VersionTLS11
	for name, tc := range map[string]struct {
		server *tls.Config
		caCert string
	}{
		"system roots": {ca.server(t), ""},
		"other ca":     {ca.server(t), newCA(t).pem},
		"wrong name":   {ca.server(t, "other.example"), ca.pem},
		"tls 1.1":      {oldTLS, ca.pem},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t, tc.server, serve)
			c := newClient(b, func(cfg *Config) { cfg.BrokerURL, cfg.CACert = "mqtts://"+b.addr, tc.caCert })
			err := c.Send(context.Background(), testMessage())
			assertError(t, err, "mqtt: connect: tls handshake failed")
			if n := b.connections(); n != 1 {
				t.Errorf("%d connections, want 1", n)
			}
		})
	}
}

func assertError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
}

// Each broker behaviour, what Send reports and how often it connects.
func TestSendBrokerFailures(t *testing.T) {
	connack := func(reply ...byte) func(*session) {
		return func(s *session) {
			s.read()
			s.send(reply)
			s.hold()
		}
	}
	puback := func(reply []byte, thenClose bool) func(*session) {
		return func(s *session) {
			s.read()
			s.send(connAccepted)
			s.read()
			s.send(reply)
			if !thenClose {
				s.hold()
			}
		}
	}
	const unknown = "mqtt: publish: delivery unknown"
	for name, tc := range map[string]struct {
		handle func(*session)
		want   string
		conns  int
	}{
		"code 1":              {connack(0x20, 2, 0, 1), "mqtt: connect: unacceptable protocol version", 1},
		"code 2":              {connack(0x20, 2, 0, 2), "mqtt: connect: client identifier rejected", 1},
		"code 3":              {connack(0x20, 2, 0, 3), "mqtt: connect: server unavailable", 3},
		"code 4":              {connack(0x20, 2, 0, 4), "mqtt: connect: bad user name or password", 1},
		"code 5":              {connack(0x20, 2, 0, 5), "mqtt: connect: not authorized", 1},
		"unknown code":        {connack(0x20, 2, 0, 200), "mqtt: connect: unknown return code 200", 1},
		"session present":     {connack(0x20, 2, 1, 0), "mqtt: connect: protocol error", 1},
		"wrong reply":         {connack(0x40, 2, 0, 1), "mqtt: connect: protocol error", 1},
		"oversized reply":     {connack(0x20, 0xff, 0xff, 0x7f), "mqtt: connect: protocol error", 1},
		"short then close":    {func(s *session) { s.read(); s.send([]byte{0x20, 2}) }, "mqtt: connect: connection failed", 3},
		"short then silent":   {connack(0x20, 2), "mqtt: connect: request timed out", 3},
		"close at once":       {func(*session) {}, "mqtt: connect: connection failed", 3},
		"close on connect":    {func(s *session) { s.read() }, "mqtt: connect: connection failed", 3},
		"silent":              {func(s *session) { s.hold() }, "mqtt: connect: request timed out", 3},
		"close on publish":    {puback(nil, true), unknown, 1},
		"close after connack": {func(s *session) { s.read(); s.send(connAccepted) }, unknown, 1},
		"silent puback":       {puback(nil, false), unknown, 1},
		"wrong puback":        {puback([]byte{0x40, 2, 0, 9}, false), unknown, 1},
		"short puback":        {puback([]byte{0x40, 2}, true), unknown, 1},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t, nil, tc.handle)
			c := newClient(b)
			c.budget = 100 * time.Millisecond
			before := runtime.NumGoroutine()
			err := c.Send(context.Background(), testMessage())
			assertError(t, err, tc.want)
			if errors.Is(err, context.DeadlineExceeded) {
				t.Error("the attempt's own timeout was reported as a context error")
			}
			if n := b.connections(); n != tc.conns {
				t.Errorf("%d connections, want %d", n, tc.conns)
			}
			noLeak(t, before)
		})
	}
}

func TestSendTLSHandshakeFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		handle func(*session)
		want   string
		conns  int
	}{
		"close":  {func(*session) {}, "mqtt: connect: connection failed", 3},
		"silent": {func(s *session) { s.hold() }, "mqtt: connect: request timed out", 3},
		"not tls": {func(s *session) {
			s.send([]byte("marker: this is not a TLS server\r\n"))
			s.hold()
		}, "mqtt: connect: tls handshake failed", 1},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t, nil, tc.handle)
			spy := &spyDialer{inner: loopbackDialer()}
			c := newClient(b, func(cfg *Config) { cfg.BrokerURL, cfg.Dialer = "mqtts://"+b.addr, spy })
			c.budget = 100 * time.Millisecond
			before := runtime.NumGoroutine()
			assertError(t, c.Send(context.Background(), testMessage()), tc.want)
			if dials, deadlines, open := spy.counts(); dials != tc.conns || deadlines != dials || open != 0 {
				t.Errorf("dials %d, with deadline %d, open %d", dials, deadlines, open)
			}
			noLeak(t, before)
		})
	}
}

func TestSendWriteFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		failWrite int
		want      string
		dials     int
	}{
		"connect":    {1, "mqtt: connect: connection failed", 3},
		"publish":    {2, "mqtt: publish: delivery unknown", 1},
		"disconnect": {3, "", 1},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t, nil, serve)
			spy := &spyDialer{inner: loopbackDialer(), failWrite: tc.failWrite}
			err := newClient(b, func(cfg *Config) { cfg.Dialer = spy }).Send(context.Background(), testMessage())
			if tc.want == "" {
				if err != nil {
					t.Error(err)
				}
			} else {
				assertError(t, err, tc.want)
			}
			if dials, deadlines, open := spy.counts(); dials != tc.dials || deadlines != dials || open != 0 {
				t.Errorf("dials %d, with deadline %d, open %d", dials, deadlines, open)
			}
		})
	}
}

func TestSendDialFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		err   error
		want  string
		dials int
	}{
		"dns":         {&net.OpError{Op: "dial", Err: &net.DNSError{Err: "marker", Name: "marker-host"}}, "dns lookup failed", 3},
		"refused":     {&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, "connection refused", 3},
		"network":     {&net.OpError{Op: "dial", Err: syscall.ENETUNREACH}, "network unreachable", 3},
		"host":        {&net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH}, "network unreachable", 3},
		"timeout":     {context.DeadlineExceeded, "request timed out", 3},
		"other":       {errors.New("marker-dial"), "connection failed", 3},
		"not allowed": {&net.OpError{Op: "dial", Err: transport.ErrAddressNotAllowed}, "address not allowed", 1},
	} {
		t.Run(name, func(t *testing.T) {
			dials := 0
			c := New(Config{BrokerURL: "mqtts://marker-host", Topic: "x", Dialer: dialFunc(
				func(_ context.Context, network, address string) (net.Conn, error) {
					dials++
					if network != "tcp" || address != "marker-host:8883" {
						t.Errorf("dialled %s %s", network, address)
					}
					return nil, tc.err
				})})
			c.backoff = time.Millisecond
			err := c.Send(context.Background(), testMessage())
			assertError(t, err, "mqtt: connect: "+tc.want)
			if dials != tc.dials {
				t.Errorf("%d dials, want %d", dials, tc.dials)
			}
			if got := errors.Is(err, transport.ErrAddressNotAllowed); got != (name == "not allowed") {
				t.Errorf("errors.Is(ErrAddressNotAllowed) = %v", got)
			}
			if errors.Is(err, context.DeadlineExceeded) {
				t.Error("a dial error was wrapped")
			}
		})
	}
}

func TestSendRefusesPrivateAddress(t *testing.T) {
	b := newBroker(t, nil, serve)
	err := newClient(b, func(cfg *Config) { cfg.Dialer = transport.NewDialer() }).Send(context.Background(), testMessage())
	if !errors.Is(err, transport.ErrAddressNotAllowed) {
		t.Errorf("error = %v", err)
	}
	if n := b.connections(); n != 0 {
		t.Errorf("%d connections", n)
	}
}

func TestSendCancellation(t *testing.T) {
	ca := newCA(t)
	tlsURL := func(b *broker) func(*Config) {
		return func(cfg *Config) { cfg.BrokerURL, cfg.CACert = "mqtts://"+b.addr, ca.pem }
	}
	for name, tc := range map[string]struct {
		// stall runs in the broker; it calls reached, then holds.
		stall   func(s *session, reached func())
		secure  bool
		blocked bool // the dialer blocks
		prefix  string
	}{
		"dial":    {blocked: true, prefix: "mqtt: connect: "},
		"tls":     {stall: func(s *session, reached func()) { reached(); s.hold() }, secure: true, prefix: "mqtt: connect: "},
		"connack": {stall: func(s *session, reached func()) { s.read(); reached(); s.hold() }, prefix: "mqtt: connect: "},
		"puback": {stall: func(s *session, reached func()) {
			s.read()
			s.send(connAccepted)
			s.read()
			reached()
			s.hold()
		}, prefix: "mqtt: publish: delivery unknown: "},
	} {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			t.Run(name+" "+cause.Error(), func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				reached := cancel
				if cause == context.DeadlineExceeded {
					ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
					defer cancel()
					reached = func() {}
				}
				b := newBroker(t, nil, func(s *session) {
					if tc.stall != nil {
						tc.stall(s, reached)
					}
				})
				spy := &spyDialer{inner: loopbackDialer()}
				if tc.blocked {
					spy.inner = dialFunc(func(ctx context.Context, _, _ string) (net.Conn, error) {
						reached()
						<-ctx.Done()
						return nil, errors.New("marker-blocked")
					})
				}
				c := newClient(b, func(cfg *Config) {
					if tc.secure {
						tlsURL(b)(cfg)
					}
					cfg.Dialer = spy
				})
				c.budget = 10 * time.Second
				before := runtime.NumGoroutine()
				start := time.Now()
				err := c.Send(ctx, testMessage())
				if took := time.Since(start); took > 2*time.Second {
					t.Errorf("Send took %v", took)
				}
				assertError(t, err, tc.prefix+cause.Error())
				if !errors.Is(err, cause) {
					t.Errorf("errors.Is(%v) is false", cause)
				}
				if dials, deadlines, open := spy.counts(); dials != 1 || deadlines != 1 || open != 0 {
					t.Errorf("dials %d, with deadline %d, open %d", dials, deadlines, open)
				}
				noLeak(t, before)
			})
		}
	}
}

// A dialer that blocks until its ctx ends is bounded by the attempt budget.
func TestSendBoundsDial(t *testing.T) {
	dials := 0
	c := New(Config{BrokerURL: "mqtts://broker.example.com", Topic: "x", Dialer: dialFunc(
		func(ctx context.Context, _, _ string) (net.Conn, error) {
			dials++
			<-ctx.Done()
			return nil, ctx.Err()
		})})
	c.budget, c.backoff = 20*time.Millisecond, 0
	err := c.Send(context.Background(), testMessage())
	assertError(t, err, "mqtt: connect: request timed out")
	if dials != 3 {
		t.Errorf("%d dials", dials)
	}
}

func TestSendEndedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b := newBroker(t, nil, serve)
	err := newClient(b).Send(ctx, testMessage())
	if !errors.Is(err, context.Canceled) || b.connections() != 0 {
		t.Errorf("error = %v, %d connections", err, b.connections())
	}
}

func TestSendBackoffEndsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := newBroker(t, nil, func(*session) {})
	c := newClient(b)
	c.backoff = time.Hour
	timer := time.AfterFunc(100*time.Millisecond, cancel)
	defer timer.Stop()
	err := c.Send(ctx, testMessage())
	assertError(t, err, "mqtt: connect: context canceled")
	if !errors.Is(err, context.Canceled) || b.connections() != 1 {
		t.Errorf("%d connections", b.connections())
	}
}

func TestSendRetrySucceeds(t *testing.T) {
	b := newBroker(t, nil, func(s *session) {
		if s.index < 2 {
			return
		}
		serve(s)
	})
	c := newClient(b)
	c.backoff = time.Millisecond
	if err := c.Send(context.Background(), testMessage()); err != nil {
		t.Fatal(err)
	}
}

func TestNewDefaults(t *testing.T) {
	c := New(Config{})
	if c.budget != 10*time.Second || c.backoff != 200*time.Millisecond {
		t.Errorf("budget %v, backoff %v", c.budget, c.backoff)
	}
}

func TestSettings(t *testing.T) {
	ca := newCA(t)
	var nilDialer *net.Dialer
	good := func() Config {
		return Config{Dialer: loopbackDialer(), BrokerURL: "mqtts://broker.example.com", Topic: "a/b"}
	}
	long := strings.Repeat("a", 65536)
	for name, tc := range map[string]struct {
		key  string
		edit func(*Config)
	}{
		"nil dialer":       {"dialer", func(c *Config) { c.Dialer = nil }},
		"typed nil dialer": {"dialer", func(c *Config) { c.Dialer = nilDialer }},
		"nil dial func":    {"dialer", func(c *Config) { c.Dialer = dialFunc(nil) }},
		"qos 2":            {"qos", func(c *Config) { c.QoS = "2" }},
		"long user":        {"username", func(c *Config) { c.Username = long }},
		"control in user":  {"username", func(c *Config) { c.Username = "marker\n" }},
		"bad user":         {"username", func(c *Config) { c.Username = "marker\xff" }},
		"long password":    {"password", func(c *Config) { c.Password = long }},
		"cr password":      {"password", func(c *Config) { c.Password = "marker\r" }},
		"lf password":      {"password", func(c *Config) { c.Password = "marker\n" }},
		"nul password":     {"password", func(c *Config) { c.Password = "marker\x00" }},
		"empty topic":      {"topic", func(c *Config) { c.Topic = "" }},
		"blank topic":      {"topic", func(c *Config) { c.Topic = "  " }},
		"plus topic":       {"topic", func(c *Config) { c.Topic = "marker/+" }},
		"hash topic":       {"topic", func(c *Config) { c.Topic = "marker/#" }},
		"nul topic":        {"topic", func(c *Config) { c.Topic = "marker\x00" }},
		"del topic":        {"topic", func(c *Config) { c.Topic = "marker\x7f" }},
		"c1 topic":         {"topic", func(c *Config) { c.Topic = "marker\u0085" }},
		"bad topic":        {"topic", func(c *Config) { c.Topic = "marker\xff" }},
		"long topic":       {"topic", func(c *Config) { c.Topic = long }},
		"long client id":   {"client_id", func(c *Config) { c.ClientID = long }},
		"bad client id":    {"client_id", func(c *Config) { c.ClientID = "marker\xff" }},
		"control id":       {"client_id", func(c *Config) { c.ClientID = "marker\t" }},
		"bad ca":           {"ca_cert", func(c *Config) { c.CACert = "marker" }},
		"long ca":          {"ca_cert", func(c *Config) { c.CACert = ca.pem + long }},
		"no url":           {"broker_url", func(c *Config) { c.BrokerURL = " " }},
		"unparseable url":  {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker host" }},
		"ws plaintext":     {"broker_url", func(c *Config) { c.BrokerURL = "ws://marker" }},
		"ws query":         {"broker_url", func(c *Config) { c.BrokerURL = "wss://marker/a?x=1" }},
		"ws fragment":      {"broker_url", func(c *Config) { c.BrokerURL = "wss://marker/a#" }},
		"ws userinfo":      {"broker_url", func(c *Config) { c.BrokerURL = "wss://marker@host/a" }},
		"ws bad ca":        {"ca_cert", func(c *Config) { c.BrokerURL, c.CACert = "wss://marker", "marker" }},
		"tcp":              {"broker_url", func(c *Config) { c.BrokerURL = "tcp://marker" }},
		"no host":          {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://:8883" }},
		"opaque":           {"broker_url", func(c *Config) { c.BrokerURL = "mqtts:marker" }},
		"userinfo":         {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker:marker@host" }},
		"empty userinfo":   {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://@marker" }},
		"fragment":         {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker#x" }},
		"bare hash":        {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker#" }},
		"query":            {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker?x=1" }},
		"bare query":       {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker?" }},
		"path":             {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker/mqtt" }},
		"encoded path":     {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker/%2F" }},
		"port 0":           {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker:0" }},
		"port 65536":       {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker:65536" }},
		"empty port":       {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://marker:" }},
		"zone":             {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://[fe80::1%25eth0]" }},
		"bare ipv6":        {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://::1" }},
		"non-ascii host":   {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://markér.example" }},
		"encoded host":     {"broker_url", func(c *Config) { c.BrokerURL = "mqtts://mark%C3%A9r.example" }},
		"plaintext":        {"broker_url", func(c *Config) { c.BrokerURL = "mqtt://marker" }},
		"template":         {"", func(c *Config) { c.CustomTemplate = "{{" }},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := good()
			dialled := false
			cfg.Dialer = dialFunc(func(context.Context, string, string) (net.Conn, error) {
				dialled = true
				return nil, errors.New("no")
			})
			tc.edit(&cfg)
			err := New(cfg).Send(context.Background(), testMessage())
			if err == nil || dialled {
				t.Fatalf("error = %v, dialled %v", err, dialled)
			}
			if strings.Contains(err.Error(), "mark") {
				t.Errorf("error quotes a setting: %v", err)
			}
			if tc.key == "" {
				return
			}
			var setting *notify.SettingError
			if !errors.As(err, &setting) || setting.Provider != "mqtt" || setting.Key != tc.key {
				t.Errorf("error = %#v, want a SettingError for %s", err, tc.key)
			}
		})
	}
}

func TestSettingsAccepted(t *testing.T) {
	ca := newCA(t)
	for url, address := range map[string]string{
		"mqtts://broker.example.com":      "broker.example.com:8883",
		" MQTTS://broker.example.com/ ":   "broker.example.com:8883",
		"mqtt://broker.example.com":       "broker.example.com:1883",
		"mqtt://broker.example.com:65535": "broker.example.com:65535",
		"mqtts://[2001:db8::1]":           "[2001:db8::1]:8883",
		"mqtts://[2001:db8::1]:1":         "[2001:db8::1]:1",
		"mqtts://xn--bcher-kva.example":   "xn--bcher-kva.example:8883",
		"wss://broker.example.com":        "broker.example.com:443",
		"wss://broker.example.com/mqtt":   "broker.example.com:443",
		"ws://broker.example.com/a/b":     "broker.example.com:80",
		"ws://[2001:db8::1]:9001/mqtt":    "[2001:db8::1]:9001",
	} {
		cfg := Config{BrokerURL: url, Topic: "$SYS//a", AllowPlaintext: true, ClientID: "any id é"}
		if strings.HasPrefix(url, "mqtt://") || strings.HasPrefix(url, "ws://") {
			cfg.CACert = "ignored for plaintext"
		} else {
			cfg.CACert = ca.pem
		}
		got := ""
		cfg.Dialer = dialFunc(func(_ context.Context, _, a string) (net.Conn, error) {
			got = a
			return nil, transport.ErrAddressNotAllowed
		})
		if err := New(cfg).Send(context.Background(), testMessage()); !errors.Is(err, transport.ErrAddressNotAllowed) || got != address {
			t.Errorf("%q: dialled %q, error %v", url, got, err)
		}
	}
}

func TestSendPayloadErrors(t *testing.T) {
	b := newBroker(t, nil, serve)
	big := testMessage()
	big.Body = strings.Repeat("a", transport.MaxRequestBodyBytes)
	assertError(t, newClient(b).Send(context.Background(), big), "mqtt: payload: too large")
	notJSON := newClient(b, func(cfg *Config) { cfg.CustomTemplate = "marker" })
	assertError(t, notJSON.Send(context.Background(), testMessage()), "mqtt: payload: invalid JSON")
	if n := b.connections(); n != 0 {
		t.Errorf("%d connections", n)
	}
}
