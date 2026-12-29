package mqtt

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"time"

	"github.com/styxworks/hermes/transport"
)

// The stages of a Send, as errors name them.
const (
	stagePayload = "payload"
	stageConnect = "connect"
	stagePublish = "publish"
)

const (
	reasonTimeout  = "request timed out"
	reasonFailed   = "connection failed"
	reasonUnknown  = "delivery unknown"
	reasonProtocol = "protocol error"
)

// codeUnavailable is the one CONNACK refusal that a retry may get past.
const codeUnavailable = 3

// sendError is built from fixed text only: never a setting, broker bytes or
// the text of another error, which can quote an address.
type sendError struct {
	text    string
	wrapped error // nil or an exported sentinel
}

func (e *sendError) Error() string { return e.text }

func (e *sendError) Unwrap() error { return e.wrapped }

func newError(stage, reason string, wrapped error) error {
	return &sendError{text: "mqtt: " + stage + ": " + reason, wrapped: wrapped}
}

// failure is why one attempt failed.
type failure struct {
	stage, reason string
	wrapped       error
	retry         bool
}

func (f *failure) err() error { return newError(f.stage, f.reason, f.wrapped) }

// interrupted is the error for a failure after the caller's ctx ended with
// cause.
func (f *failure) interrupted(cause error) error {
	reason := cause.Error()
	if f.reason == reasonUnknown {
		reason = reasonUnknown + ": " + reason
	}
	return newError(f.stage, reason, cause)
}

// ended returns why ctx has ended, or nil. The connection's deadline can fire
// just before ctx reports that its own has passed, so the time counts too.
func ended(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

// isTimeout reports whether the attempt ran out of time. Only the end of its
// ctx closes the connection under a read or write, so a closed one counts.
func isTimeout(err error) bool {
	if errors.Is(err, net.ErrClosed) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// isDropped reports whether err is a lost connection. A TLS alert is a
// *net.OpError too, with another Op.
func isDropped(err error) bool {
	for _, target := range []error{io.EOF, io.ErrUnexpectedEOF, io.ErrClosedPipe, syscall.ECONNRESET, syscall.EPIPE} {
		if errors.Is(err, target) {
			return true
		}
	}
	var op *net.OpError
	return errors.As(err, &op) && (op.Op == "read" || op.Op == "write")
}

func dialFailure(err error) *failure {
	f := &failure{stage: stageConnect, reason: reasonFailed, retry: true}
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, transport.ErrAddressNotAllowed):
		f.reason, f.wrapped, f.retry = "address not allowed", transport.ErrAddressNotAllowed, false
	case errors.As(err, &dnsErr):
		f.reason = "dns lookup failed"
	case errors.Is(err, syscall.ECONNREFUSED):
		f.reason = "connection refused"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		f.reason = "network unreachable"
	case isTimeout(err):
		f.reason = reasonTimeout
	}
	return f
}

func tlsFailure(err error) *failure {
	f := &failure{stage: stageConnect, reason: "tls handshake failed"}
	var certErr *tls.CertificateVerificationError
	switch {
	case errors.As(err, &certErr):
	case isTimeout(err):
		f.reason, f.retry = reasonTimeout, true
	case isDropped(err):
		f.reason, f.retry = reasonFailed, true
	}
	return f
}

// handshakeFailure is a failed WebSocket handshake. Only a lost connection and
// the statuses 429 and 5xx are retried.
func handshakeFailure(u *upgrader) *failure {
	f := &failure{stage: stageConnect, reason: "websocket handshake failed"}
	switch {
	case u.in.hit:
	case u.status == http.StatusSwitchingProtocols:
	case u.status != 0:
		f.reason += " with status " + strconv.Itoa(u.status)
		f.retry = u.status == http.StatusTooManyRequests || u.status/100 == 5
	case isTimeout(u.ioErr):
		f.reason, f.retry = reasonTimeout, true
	default:
		f.reason, f.retry = reasonFailed, true
	}
	return f
}

// connectFailure is a failed CONNECT write or CONNACK read.
func connectFailure(err error) *failure {
	f := &failure{stage: stageConnect, reason: reasonFailed}
	switch {
	case errors.Is(err, errProtocol):
		f.reason = reasonProtocol
	case isTimeout(err):
		f.reason, f.retry = reasonTimeout, true
	case isDropped(err):
		f.retry = true
	}
	return f
}

// refusal is a CONNACK with a return code other than 0.
func refusal(code byte) *failure {
	reasons := map[byte]string{
		1:               "unacceptable protocol version",
		2:               "client identifier rejected",
		codeUnavailable: "server unavailable",
		4:               "bad user name or password",
		5:               "not authorized",
	}
	reason, ok := reasons[code]
	if !ok {
		reason = "unknown return code " + strconv.Itoa(int(code))
	}
	return &failure{stage: stageConnect, reason: reason, retry: code == codeUnavailable}
}
