package mqtt

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"

	"github.com/coder/websocket"

	"github.com/styxworks/hermes/providers/internal/render"
)

// MQTT over WebSocket (MQTT 3.1.1 section 6). The library does the framing,
// over the connection the host's Dialer opened.
const (
	subprotocol = "mqtt"

	// maxHeaderBytes bounds the handshake response.
	maxHeaderBytes = 8 << 10
	// maxSocketBytes bounds everything read after it, control frames included.
	maxSocketBytes = 64 << 10

	maxMessageBytes = 4096
	maxMessages     = 32
)

// cappedReader ends the stream after left bytes and records that it did, as
// its io.EOF looks like a closed connection. It also keeps the error of the
// connection, which the library can hide: an io.EOF between the fragments of a
// message reads to it as the message's end.
type cappedReader struct {
	r    io.Reader
	left int
	hit  bool
	err  error // the last from r
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		c.hit = true
		return 0, io.EOF
	}
	n, err := c.r.Read(p[:min(len(p), c.left)])
	c.left -= n
	if err != nil {
		c.err = err
	}
	return n, err
}

// upgrader is the http.RoundTripper of one handshake, over a connection that is
// already open. It never dials, follows nothing and uses no proxy. It keeps
// what classifies a failed handshake, as the library's errors quote the URL and
// the server's text.
type upgrader struct {
	conn net.Conn // carries the request, the response and the frames
	raw  net.Conn // the dialled connection, which conn may wrap in TLS

	used   bool
	in     cappedReader
	status int   // of the response; 0 if there was none
	ioErr  error // from writing the request or reading the response
}

func (u *upgrader) RoundTrip(req *http.Request) (*http.Response, error) {
	if u.used {
		return nil, errors.New("mqtt: the connection is already used")
	}
	u.used = true
	if err := req.Write(u.conn); err != nil {
		u.ioErr = err
		return nil, err
	}
	u.in = cappedReader{r: u.conn, left: maxHeaderBytes}
	br := bufio.NewReader(&u.in)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		u.ioErr = err
		return nil, err
	}
	u.status = resp.StatusCode
	if resp.StatusCode != http.StatusSwitchingProtocols {
		resp.Body = http.NoBody
		return resp, nil
	}
	u.in.left = maxSocketBytes
	// br may already hold the first frames.
	resp.Body = &upgraded{Reader: br, Writer: u.conn, raw: u.raw}
	return resp, nil
}

// upgraded is the connection after the handshake.
type upgraded struct {
	io.Reader
	io.Writer
	raw net.Conn
}

// Close closes the dialled connection: closing a TLS one over it can block.
func (u *upgraded) Close() error { return u.raw.Close() }

// stream carries the MQTT byte stream in binary messages. Packets need not
// align with them.
type stream struct {
	ctx      context.Context
	conn     *websocket.Conn
	in       *cappedReader
	message  io.Reader // the current one, kept until its io.EOF
	messages int
}

func (s *stream) Write(p []byte) (int, error) {
	if err := s.conn.Write(s.ctx, websocket.MessageBinary, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s *stream) Read(p []byte) (int, error) {
	for {
		if s.message == nil {
			if s.messages == maxMessages {
				return 0, errProtocol
			}
			kind, message, err := s.conn.Reader(s.ctx)
			if err != nil {
				return 0, s.readError(err)
			}
			if kind != websocket.MessageBinary {
				return 0, errProtocol
			}
			s.message = message
			s.messages++
		}
		n, err := s.message.Read(p)
		switch {
		case err == io.EOF:
			s.message = nil
			if n == 0 {
				continue
			}
			return n, nil
		case err != nil:
			return n, s.readError(err)
		}
		return n, nil
	}
}

// readError sorts a library error into a lost connection, a timeout or a
// protocol error.
func (s *stream) readError(err error) error {
	switch {
	case s.in.hit:
		return errProtocol
	case websocket.CloseStatus(err) != -1:
		return io.EOF
	case s.in.err != nil:
		return s.in.err
	case isTimeout(err), isDropped(err):
		return err
	}
	return errProtocol
}

// openWebSocket does the handshake on conn and returns the stream. The caller
// closes it with stream.conn.CloseNow: there is no close handshake.
func openWebSocket(ctx context.Context, url string, conn, raw net.Conn) (*stream, *failure) {
	u := &upgrader{conn: conn, raw: raw}
	ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{ //nolint:bodyclose // the library owns it
		HTTPClient: &http.Client{
			Transport:     u,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		HTTPHeader:      http.Header{"User-Agent": {render.DefaultUserAgent}},
		Subprotocols:    []string{subprotocol},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, handshakeFailure(u)
	}
	// The library accepts a server that selects none, and ignores case.
	if ws.Subprotocol() != subprotocol {
		_ = ws.CloseNow()
		return nil, handshakeFailure(u)
	}
	ws.SetReadLimit(maxMessageBytes)
	return &stream{ctx: ctx, conn: ws, in: &u.in}, nil
}
