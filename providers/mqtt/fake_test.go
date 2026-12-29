package mqtt

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"runtime"
	"sync"
	"testing"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

const (
	maxFakeConns = 5
	maxFakeBytes = 1 << 20
	fakeDeadline = 5 * time.Second
)

var (
	connAccepted = []byte{0x20, 0x02, 0x00, 0x00}
	pubAck       = []byte{0x40, 0x02, 0x00, 0x01}
)

// broker is a loopback fake broker. It accepts at most maxFakeConns
// connections and every connection ends on its own after fakeDeadline.
type broker struct {
	addr string

	mu      sync.Mutex
	conns   int
	packets [][][]byte // by connection
	frames  [][]byte   // WebSocket frames received: first byte, then payload
}

// session is one accepted connection.
type session struct {
	b     *broker
	index int
	conn  net.Conn
	r     io.Reader
	ws    bool // send wraps each packet in a binary message
}

func newBroker(t *testing.T, tlsConfig *tls.Config, handle func(s *session)) *broker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &broker{addr: ln.Addr().String()}
	var wg sync.WaitGroup
	wg.Go(func() {
		defer ln.Close()
		for range maxFakeConns {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(fakeDeadline))
			b.mu.Lock()
			index := b.conns
			b.conns++
			b.packets = append(b.packets, nil)
			b.mu.Unlock()
			if tlsConfig != nil {
				conn = tls.Server(conn, tlsConfig)
			}
			wg.Go(func() {
				defer conn.Close()
				handle(&session{b: b, index: index, conn: conn, r: io.LimitReader(conn, maxFakeBytes)})
			})
		}
	})
	t.Cleanup(func() {
		ln.Close()
		wg.Wait()
	})
	return b
}

func (b *broker) connections() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conns
}

func (b *broker) received(conn int) [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if conn >= len(b.packets) {
		return nil
	}
	return append([][]byte(nil), b.packets[conn]...)
}

// read reads one whole packet and records it. It returns nil when there is none.
func (s *session) read() []byte {
	var packet []byte
	one := make([]byte, 1)
	next := func() bool {
		if _, err := io.ReadFull(s.r, one); err != nil {
			return false
		}
		packet = append(packet, one[0])
		return true
	}
	if !next() {
		return nil
	}
	length, shift := 0, 0
	for range 4 {
		if !next() {
			return nil
		}
		length |= int(one[0]&0x7f) << shift
		shift += 7
		if one[0]&0x80 == 0 {
			break
		}
	}
	if length > maxFakeBytes {
		return nil
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(s.r, body); err != nil {
		return nil
	}
	packet = append(packet, body...)
	s.b.mu.Lock()
	s.b.packets[s.index] = append(s.b.packets[s.index], packet)
	s.b.mu.Unlock()
	return packet
}

func (s *session) send(p []byte) {
	if s.ws {
		p = frame(0x82, p)
	}
	s.write(p)
}

// write sends bytes as they are.
func (s *session) write(p []byte) { _, _ = s.conn.Write(p) }

// hold reads until the client closes or the connection deadline passes.
func (s *session) hold() { _, _ = io.Copy(io.Discard, s.r) }

// serve is a well-behaved broker.
func serve(s *session) {
	if s.read() == nil {
		return
	}
	s.send(connAccepted)
	publish := s.read()
	if publish == nil {
		return
	}
	if publish[0]&0x06 != 0 {
		s.send(pubAck)
	}
	s.read() // DISCONNECT
	s.hold()
}

// testCA issues server certificates for one test.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newCA(t testing.TB) testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return testCA{cert: cert, key: key, pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

// server returns a server config with a certificate for the given names, or
// for the loopback address if there are none.
func (ca testCA) server(t testing.TB, names ...string) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     names,
	}
	if len(names) == 0 {
		template.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
}

func loopbackDialer() *net.Dialer {
	return transport.NewDialer(netip.MustParsePrefix("127.0.0.0/8"))
}

type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

func (f dialFunc) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return f(ctx, network, address)
}

// spyDialer records what the client does with a dialer and its connections.
type spyDialer struct {
	inner Dialer
	// failWrite makes the Nth write (from 1) of every connection fail.
	failWrite int

	mu        sync.Mutex
	read      int // bytes read from every connection
	dials     int
	deadlines int // dials whose ctx had a deadline
	open      int // connections not yet closed
}

func (d *spyDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	d.dials++
	if _, ok := ctx.Deadline(); ok {
		d.deadlines++
	}
	d.mu.Unlock()
	conn, err := d.inner.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.open++
	d.mu.Unlock()
	return &spyConn{Conn: conn, d: d}, nil
}

func (d *spyDialer) counts() (dials, deadlines, open int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dials, d.deadlines, d.open
}

type spyConn struct {
	net.Conn
	d      *spyDialer
	writes int
	once   sync.Once
}

func (c *spyConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.d.mu.Lock()
	c.d.read += n
	c.d.mu.Unlock()
	return n, err
}

func (d *spyDialer) consumed() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.read
}

func (c *spyConn) Write(p []byte) (int, error) {
	c.d.mu.Lock()
	c.writes++
	fail := c.writes == c.d.failWrite
	c.d.mu.Unlock()
	if fail {
		// Part of the packet goes out, then the connection breaks.
		n, _ := c.Conn.Write(p[:1])
		return n, &net.OpError{Op: "write", Net: "tcp", Err: errors.New("marker-write")}
	}
	return c.Conn.Write(p)
}

func (c *spyConn) Close() error {
	c.once.Do(func() {
		c.d.mu.Lock()
		c.d.open--
		c.d.mu.Unlock()
	})
	return c.Conn.Close()
}

// newClient returns a client for b with a short budget and no backoff.
func newClient(b *broker, edit ...func(*Config)) *Client {
	cfg := Config{Dialer: loopbackDialer(), BrokerURL: "mqtt://" + b.addr, Topic: "alerts/test", AllowPlaintext: true}
	for _, e := range edit {
		e(&cfg)
	}
	c := New(cfg)
	c.backoff = 0
	c.budget = 2 * time.Second
	return c
}

func testMessage() notify.Message {
	return notify.Message{Title: "t", Body: "b", EventType: "e", Timestamp: time.Unix(0, 0).UTC()}
}

// noLeak fails if more goroutines than before are still running after a while.
func noLeak(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			var buf bytes.Buffer
			stack := make([]byte, 1<<16)
			buf.Write(stack[:runtime.Stack(stack, true)])
			t.Fatalf("goroutines left: %d, want %d\n%s", runtime.NumGoroutine(), before, buf.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
