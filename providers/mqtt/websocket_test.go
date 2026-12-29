package mqtt

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/styxworks/hermes/providers/internal/render"
)

// frame builds an unmasked frame, as a server sends it.
func frame(first byte, payload []byte) []byte {
	out := []byte{first}
	switch n := len(payload); {
	case n < 126:
		out = append(out, byte(n))
	case n <= 0xffff:
		out = binary.BigEndian.AppendUint16(append(out, 126), uint16(n))
	default:
		out = binary.BigEndian.AppendUint64(append(out, 127), uint64(n))
	}
	return append(out, payload...)
}

// readFrame reads one masked client frame and returns its first byte, unmasked
// payload included.
func readFrame(r io.Reader) (byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	if head[1]&0x80 == 0 {
		return 0, nil, errors.New("unmasked client frame")
	}
	length := uint64(head[1] & 0x7f)
	var ext [8]byte
	switch length {
	case 126:
		if _, err := io.ReadFull(r, ext[:2]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:2]))
	case 127:
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return 0, nil, err
	}
	if length > maxFakeBytes {
		return 0, nil, errors.New("frame too large")
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return head[0], payload, nil
}

// unframer turns client frames into the MQTT byte stream.
type unframer struct {
	s    *session
	r    io.Reader
	rest []byte
}

func (u *unframer) Read(p []byte) (int, error) {
	for len(u.rest) == 0 {
		first, payload, err := readFrame(u.r)
		if err != nil {
			return 0, err
		}
		u.s.b.mu.Lock()
		u.s.b.frames = append(u.s.b.frames, append([]byte{first}, payload...))
		u.s.b.mu.Unlock()
		switch first & 0x0f {
		case 0x0, 0x2:
			u.rest = payload
		case 0x8:
			return 0, io.EOF
		}
	}
	n := copy(p, u.rest)
	u.rest = u.rest[n:]
	return n, nil
}

func (b *broker) receivedFrames() [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.frames)
}

// readUpgrade reads the handshake request and leaves the session reading
// frames.
func (s *session) readUpgrade() *http.Request {
	br := bufio.NewReader(s.r)
	req, err := http.ReadRequest(br)
	if err != nil {
		return nil
	}
	s.r = &unframer{s: s, r: br}
	return req
}

func acceptKey(req *http.Request) string {
	sum := sha1.Sum([]byte(req.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// switching is the reply that accepts req, with extra header lines.
func switching(req *http.Request, extra ...string) []byte {
	lines := []string{"HTTP/1.1 101 Switching Protocols", "Upgrade: websocket", "Connection: Upgrade",
		"Sec-WebSocket-Accept: " + acceptKey(req)}
	lines = append(lines, extra...)
	return []byte(strings.Join(lines, "\r\n") + "\r\n\r\n")
}

const offered = "Sec-WebSocket-Protocol: mqtt"

// overWS upgrades the connection and then runs handle.
func overWS(handle func(*session)) func(*session) {
	return func(s *session) {
		req := s.readUpgrade()
		if req == nil {
			return
		}
		s.write(switching(req, offered))
		s.ws = true
		handle(s)
	}
}

// wsSchemes returns a broker and client for ws and for wss.
func wsSchemes(t *testing.T, handle func(*session), run func(t *testing.T, b *broker, c *Client, spy *spyDialer)) {
	t.Helper()
	ca := newCA(t)
	for _, scheme := range []string{"ws", "wss"} {
		t.Run(scheme, func(t *testing.T) {
			var server *tls.Config
			if scheme == "wss" {
				server = ca.server(t)
			}
			b := newBroker(t, server, handle)
			spy := &spyDialer{inner: loopbackDialer()}
			c := newClient(b, func(cfg *Config) {
				cfg.BrokerURL, cfg.CACert, cfg.Dialer = scheme+"://"+b.addr+"/mqtt", ca.pem, spy
				cfg.AllowPlaintext = scheme == "ws"
			})
			run(t, b, c, spy)
		})
	}
}

func assertClosed(t *testing.T, spy *spyDialer, dials int) {
	t.Helper()
	if got, deadlines, open := spy.counts(); got != dials || deadlines != got || open != 0 {
		t.Errorf("dials %d (want %d), with deadline %d, open %d", got, dials, deadlines, open)
	}
}

func TestWebSocketPublishes(t *testing.T) {
	for _, size := range []int{1, 70000} {
		done := make(chan struct{}, 2)
		wsSchemes(t, overWS(func(s *session) { serve(s); done <- struct{}{} }), func(t *testing.T, b *broker, c *Client, spy *spyDialer) {
			msg := testMessage()
			msg.Body = strings.Repeat("a", size)
			if err := c.Send(context.Background(), msg); err != nil {
				t.Fatal(err)
			}
			<-done
			packets := b.received(0)
			if len(packets) != 3 || !bytes.Contains(publishBody(t, packets[1]), []byte(msg.Body)) {
				t.Fatalf("got %d packets", len(packets))
			}
			frames := b.receivedFrames()
			if len(frames) != 3 {
				t.Fatalf("got %d frames", len(frames))
			}
			for i, f := range frames {
				if f[0] != 0x82 || !bytes.Equal(f[1:], packets[i]) {
					t.Errorf("frame %d is not one binary message holding the packet", i)
				}
			}
			assertClosed(t, spy, 1)
		})
	}
}

func TestWebSocketRequest(t *testing.T) {
	requests := make(chan *http.Request, 1)
	b := newBroker(t, nil, func(s *session) {
		req := s.readUpgrade()
		requests <- req
		s.write(switching(req, offered))
		s.ws = true
		serve(s)
	})
	for path, want := range map[string]string{"": "/", "/": "/", "/a%2Fb/c": "/a%2Fb/c"} {
		if err := newClient(b, func(cfg *Config) { cfg.BrokerURL = "ws://" + b.addr + path }).Send(context.Background(), testMessage()); err != nil {
			t.Fatal(err)
		}
		req := <-requests
		if req.Method != http.MethodGet || req.RequestURI != want || req.Host != b.addr {
			t.Errorf("%s %s, host %s", req.Method, req.RequestURI, req.Host)
		}
		for name, value := range map[string]string{
			"Upgrade": "websocket", "Connection": "Upgrade", "Sec-Websocket-Version": "13",
			"Sec-Websocket-Protocol": "mqtt", "User-Agent": render.DefaultUserAgent,
		} {
			if got := req.Header.Get(name); got != value {
				t.Errorf("%s = %q", name, got)
			}
		}
		if key, err := base64.StdEncoding.DecodeString(req.Header.Get("Sec-Websocket-Key")); err != nil || len(key) != 16 {
			t.Error("bad key")
		}
		for _, name := range []string{"Sec-Websocket-Extensions", "Authorization", "Cookie", "Origin"} {
			if got := req.Header.Get(name); got != "" {
				t.Errorf("%s = %q", name, got)
			}
		}
	}
}

func TestWebSocketHandshakeFailures(t *testing.T) {
	reply := func(build func(req *http.Request) []byte) func(*session) {
		return func(s *session) {
			if req := s.readUpgrade(); req != nil {
				s.write(build(req))
				s.hold()
			}
		}
	}
	text := func(lines ...string) func(*session) {
		return reply(func(*http.Request) []byte { return []byte(strings.Join(lines, "\r\n") + "\r\n\r\n") })
	}
	accepting := func(extra ...string) func(*session) {
		return reply(func(req *http.Request) []byte { return switching(req, extra...) })
	}
	status := func(code string) func(*session) {
		return text("HTTP/1.1 "+code+" marker", "X-Marker: marker", "Content-Length: 0")
	}
	target := newBroker(t, nil, serve)
	const failed = "mqtt: connect: websocket handshake failed"
	withStatus := func(code string) string { return failed + " with status " + code }
	for name, tc := range map[string]struct {
		handle func(*session)
		want   string
		conns  int
	}{
		"no subprotocol":    {accepting(), failed, 1},
		"wrong subprotocol": {accepting("Sec-WebSocket-Protocol: marker"), failed, 1},
		"subprotocol case":  {accepting("Sec-WebSocket-Protocol: MQTT"), failed, 1},
		"extension":         {accepting(offered, "Sec-WebSocket-Extensions: permessage-deflate"), failed, 1},
		"wrong accept": {text("HTTP/1.1 101 Switching Protocols", "Upgrade: websocket", "Connection: Upgrade",
			"Sec-WebSocket-Accept: marker", offered), failed, 1},
		"no upgrade": {reply(func(req *http.Request) []byte {
			return bytes.Replace(switching(req, offered), []byte("Upgrade: websocket\r\n"), nil, 1)
		}), failed, 1},
		"200":      {status("200"), withStatus("200"), 1},
		"401":      {status("401"), withStatus("401"), 1},
		"429":      {status("429"), withStatus("429"), 3},
		"503":      {status("503"), withStatus("503"), 3},
		"redirect": {text("HTTP/1.1 302 Found", "Location: ws://"+target.addr+"/", "Content-Length: 0"), withStatus("302"), 1},
		"308":      {text("HTTP/1.1 308 marker", "Location: /marker", "Content-Length: 0"), withStatus("308"), 1},
		"bad location": {text("HTTP/1.1 302 Found", "Location: ://marker", "Content-Length: 0"),
			withStatus("302"), 1},
		"oversized headers": {text("HTTP/1.1 503 marker", "X-Marker: "+strings.Repeat("a", 9<<10)), failed, 1},
		"oversized upgrade": {accepting(offered, "X-Marker: "+strings.Repeat("a", 9<<10)), failed, 1},
		"not http":          {text("marker"), "mqtt: connect: connection failed", 3},
		"closed":            {func(s *session) { s.readUpgrade() }, "mqtt: connect: connection failed", 3},
		"closed in headers": {func(s *session) { s.readUpgrade(); s.write([]byte("HTTP/1.1 101 marker\r\n")) }, "mqtt: connect: connection failed", 3},
	} {
		t.Run(name, func(t *testing.T) {
			wsSchemes(t, tc.handle, func(t *testing.T, b *broker, c *Client, spy *spyDialer) {
				before := runtime.NumGoroutine()
				assertError(t, c.Send(context.Background(), testMessage()), tc.want)
				assertClosed(t, spy, tc.conns)
				noLeak(t, before)
			})
		})
	}
	if n := target.connections(); n != 0 {
		t.Errorf("a redirect was followed %d times", n)
	}
}

// Nothing answers: at TLS, at the handshake, or while dialling.
func TestWebSocketHangs(t *testing.T) {
	check := func(t *testing.T, c *Client, spy *spyDialer) {
		t.Helper()
		c.budget = 100 * time.Millisecond
		before := runtime.NumGoroutine()
		start := time.Now()
		assertError(t, c.Send(context.Background(), testMessage()), "mqtt: connect: request timed out")
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("Send took %v", took)
		}
		assertClosed(t, spy, 3)
		noLeak(t, before)
	}
	t.Run("handshake", func(t *testing.T) {
		wsSchemes(t, func(s *session) { s.readUpgrade(); s.hold() }, func(t *testing.T, _ *broker, c *Client, spy *spyDialer) {
			check(t, c, spy)
		})
	})
	t.Run("tls", func(t *testing.T) {
		b := newBroker(t, nil, func(s *session) { s.hold() })
		spy := &spyDialer{inner: loopbackDialer()}
		check(t, newClient(b, func(cfg *Config) { cfg.BrokerURL, cfg.Dialer = "wss://"+b.addr, spy }), spy)
	})
	for _, scheme := range []string{"ws", "wss"} {
		t.Run("dial "+scheme, func(t *testing.T) {
			spy := &spyDialer{inner: dialFunc(func(ctx context.Context, _, _ string) (net.Conn, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			})}
			check(t, New(Config{BrokerURL: scheme + "://broker.example.com", Topic: "x", Dialer: spy, AllowPlaintext: true}), spy)
		})
	}
}

func TestWebSocketAfterUpgrade(t *testing.T) {
	// sends replies to CONNECT with raw bytes.
	sends := func(replies ...[]byte) func(*session) {
		return overWS(func(s *session) {
			s.read()
			s.write(bytes.Join(replies, nil))
			s.hold()
		})
	}
	const (
		protocol = "mqtt: connect: protocol error"
		dropped  = "mqtt: connect: connection failed"
		unknown  = "mqtt: publish: delivery unknown"
	)
	// The library does not unmask, so the masked bytes are not a CONNACK.
	masked := []byte{0x82, 0x84, 1, 2, 3, 4}
	for i, c := range connAccepted {
		masked = append(masked, c^masked[2+i])
	}
	for name, tc := range map[string]struct {
		handle func(*session)
		want   string
		conns  int
	}{
		"text message":  {sends(frame(0x81, connAccepted)), protocol, 1},
		"reserved bits": {sends(frame(0xc2, connAccepted)), protocol, 1},
		"bad opcode":    {sends(frame(0x83, connAccepted)), protocol, 1},
		"continuation":  {sends(frame(0x80, connAccepted)), protocol, 1},
		"long ping":     {sends(frame(0x89, make([]byte, 126))), protocol, 1},
		"masked frame":  {sends(masked), protocol, 1},
		// This fails on its first four bytes. Replies are read four at a time,
		// so the read limit itself is not reached.
		"long message of zeros": {sends(frame(0x82, make([]byte, 5000))), protocol, 1},
		"negative length":       {sends([]byte{0x82, 127, 0xff, 0, 0, 0, 0, 0, 0, 0}), protocol, 1},
		"empty messages":        {sends(bytes.Repeat(frame(0x82, nil), 32), frame(0x82, connAccepted)), protocol, 1},
		"close frame":           {sends(frame(0x88, []byte{0x03, 0xe8})), dropped, 3},
		"closed":                {overWS(func(s *session) { s.read() }), dropped, 3},
		"closed between fragments": {overWS(func(s *session) {
			s.read()
			s.write(frame(0x02, connAccepted[:2]))
		}), dropped, 3},
		"closed between fragments of puback": {overWS(func(s *session) {
			s.read()
			s.send(connAccepted)
			s.read()
			s.write(frame(0x02, pubAck[:2]))
		}), unknown, 1},
		"silent": {sends(), "mqtt: connect: request timed out", 3},
		"text puback": {overWS(func(s *session) {
			s.read()
			s.send(connAccepted)
			s.read()
			s.write(frame(0x81, pubAck))
			s.hold()
		}), unknown, 1},
		"closed after publish": {overWS(func(s *session) {
			s.read()
			s.send(connAccepted)
			s.read()
		}), unknown, 1},
		"silent puback": {overWS(func(s *session) {
			s.read()
			s.send(connAccepted)
			s.hold()
		}), unknown, 1},
	} {
		t.Run(name, func(t *testing.T) {
			wsSchemes(t, tc.handle, func(t *testing.T, b *broker, c *Client, spy *spyDialer) {
				c.budget = 200 * time.Millisecond
				before := runtime.NumGoroutine()
				assertError(t, c.Send(context.Background(), testMessage()), tc.want)
				assertClosed(t, spy, tc.conns)
				noLeak(t, before)
			})
		})
	}
}

// Replies need not align with frames or messages.
func TestWebSocketStream(t *testing.T) {
	for name, handle := range map[string]func(*session){
		"one byte messages": overWS(func(s *session) {
			s.read()
			for _, c := range connAccepted {
				s.send([]byte{c})
			}
			s.read()
			for _, c := range pubAck {
				s.send([]byte{c})
			}
			s.hold()
		}),
		"fragments": overWS(func(s *session) {
			s.read()
			s.write(slices.Concat(frame(0x02, connAccepted[:1]), frame(0x00, nil), frame(0x80, connAccepted[1:])))
			s.read()
			s.send(pubAck)
			s.hold()
		}),
		"two packets in one message": overWS(func(s *session) {
			s.read()
			s.send(slices.Concat(connAccepted, pubAck))
			s.hold()
		}),
		"frame with the headers": func(s *session) {
			if req := s.readUpgrade(); req != nil {
				s.write(slices.Concat(switching(req, offered), frame(0x82, connAccepted)))
				s.ws = true
				s.read()
				s.read()
				s.send(pubAck)
				s.hold()
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			wsSchemes(t, handle, func(t *testing.T, _ *broker, c *Client, spy *spyDialer) {
				if err := c.Send(context.Background(), testMessage()); err != nil {
					t.Fatal(err)
				}
				assertClosed(t, spy, 1)
			})
		})
	}
}

func TestWebSocketAnswersPing(t *testing.T) {
	done := make(chan struct{})
	b := newBroker(t, nil, overWS(func(s *session) {
		s.read()
		s.write(frame(0x89, []byte("hi")))
		s.send(connAccepted)
		s.read()
		s.send(pubAck)
		s.hold()
		close(done)
	}))
	c := newClient(b, func(cfg *Config) { cfg.BrokerURL = "ws://" + b.addr })
	if err := c.Send(context.Background(), testMessage()); err != nil {
		t.Fatal(err)
	}
	<-done
	if !slices.ContainsFunc(b.receivedFrames(), func(f []byte) bool { return bytes.Equal(f, []byte("\x8ahi")) }) {
		t.Errorf("no pong in %x", b.receivedFrames())
	}
}

// flood sends block until the client is gone, but no more than maxFrames
// frames, and drains what the client answers.
func flood(s *session, first, block []byte, framesPerBlock int) {
	const maxFrames = 100_000
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(io.Discard, s.conn)
	}()
	defer func() {
		_ = s.conn.Close()
		<-drained
	}()
	s.write(first)
	for sent := 0; sent < maxFrames; sent += framesPerBlock {
		if _, err := s.conn.Write(block); err != nil {
			return
		}
	}
}

// The byte cap, not the attempt's deadline, ends a flood of frames that carry
// no data.
func TestWebSocketFloods(t *testing.T) {
	ping := frame(0x89, make([]byte, 125))
	for name, tc := range map[string]struct {
		first, block []byte
		frames       int
	}{
		"ping":           {nil, bytes.Repeat(ping, 32), 32},
		"empty fragment": {frame(0x02, nil), bytes.Repeat(frame(0x00, nil), 2048), 2048},
	} {
		for stage, want := range map[string]string{
			"connack": "mqtt: connect: protocol error",
			"puback":  "mqtt: publish: delivery unknown",
		} {
			t.Run(name+" "+stage, func(t *testing.T) {
				handle := overWS(func(s *session) {
					s.read()
					if stage == "puback" {
						s.send(connAccepted)
						s.read()
					}
					flood(s, tc.first, tc.block, tc.frames)
				})
				wsSchemes(t, handle, func(t *testing.T, _ *broker, c *Client, spy *spyDialer) {
					c.budget = 30 * time.Second
					before := runtime.NumGoroutine()
					start := time.Now()
					assertError(t, c.Send(context.Background(), testMessage()), want)
					if took := time.Since(start); took > 5*time.Second {
						t.Errorf("Send took %v", took)
					}
					// TLS adds its handshake and record overhead.
					if n := spy.consumed(); n < maxSocketBytes || n > maxSocketBytes+32<<10 {
						t.Errorf("client consumed %d bytes", n)
					}
					assertClosed(t, spy, 1)
					noLeak(t, before)
				})
			})
		}
	}
}

// Send does not wait for a broker that never closes its end.
func TestWebSocketDoesNotWaitForClose(t *testing.T) {
	release := make(chan struct{})
	b := newBroker(t, nil, overWS(func(s *session) { serve(s); <-release }))
	defer close(release)
	c := newClient(b, func(cfg *Config) { cfg.BrokerURL = "ws://" + b.addr })
	start := time.Now()
	if err := c.Send(context.Background(), testMessage()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("Send took %v", took)
	}
}

func TestWebSocketWriteFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		failWrite int
		want      string
		dials     int
	}{
		"handshake": {1, "mqtt: connect: connection failed", 3},
		"connect":   {2, "mqtt: connect: connection failed", 3},
		"publish":   {3, "mqtt: publish: delivery unknown", 1},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBroker(t, nil, overWS(serve))
			spy := &spyDialer{inner: loopbackDialer(), failWrite: tc.failWrite}
			c := newClient(b, func(cfg *Config) { cfg.BrokerURL, cfg.Dialer = "ws://"+b.addr, spy })
			assertError(t, c.Send(context.Background(), testMessage()), tc.want)
			assertClosed(t, spy, tc.dials)
		})
	}
}

func TestWebSocketCancellation(t *testing.T) {
	for name, tc := range map[string]struct {
		handle func(reached func()) func(*session)
		prefix string
	}{
		"handshake": {func(reached func()) func(*session) {
			return func(s *session) { s.readUpgrade(); reached(); s.hold() }
		}, "mqtt: connect: "},
		"connack": {func(reached func()) func(*session) {
			return overWS(func(s *session) { s.read(); reached(); s.hold() })
		}, "mqtt: connect: "},
		"puback": {func(reached func()) func(*session) {
			return overWS(func(s *session) {
				s.read()
				s.send(connAccepted)
				s.read()
				reached()
				s.hold()
			})
		}, "mqtt: publish: delivery unknown: "},
	} {
		t.Run(name, func(t *testing.T) {
			reached := make(chan struct{}, 1)
			wsSchemes(t, tc.handle(func() { reached <- struct{}{} }), func(t *testing.T, _ *broker, c *Client, spy *spyDialer) {
				ctx, cancel := context.WithCancel(context.Background())
				var wg sync.WaitGroup
				defer wg.Wait()
				defer cancel()
				wg.Go(func() {
					select {
					case <-reached:
						cancel()
					case <-ctx.Done():
					}
				})
				c.budget = 10 * time.Second
				before := runtime.NumGoroutine()
				err := c.Send(ctx, testMessage())
				assertError(t, err, tc.prefix+"context canceled")
				if !errors.Is(err, context.Canceled) {
					t.Error("errors.Is(context.Canceled) is false")
				}
				assertClosed(t, spy, 1)
				noLeak(t, before)
			})
		})
	}
}

func TestUpgraderServesOneRequest(t *testing.T) {
	client, server := net.Pipe()
	_ = server.Close()
	defer client.Close()
	u := &upgrader{conn: client, raw: client}
	req, err := http.NewRequest(http.MethodGet, "http://broker.example.com/", nil)
	if err != nil {
		t.Fatal(err)
	}
	// The first request fails on the closed pipe, and still uses it up.
	for _, want := range []string{io.ErrClosedPipe.Error(), "mqtt: the connection is already used"} {
		resp, err := u.RoundTrip(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err == nil || err.Error() != want {
			t.Errorf("error = %v, want %q", err, want)
		}
	}
}
