// Package headerrule holds the rules for headers that a caller's user chooses.
// transport and the providers that parse such headers share it, so that one set
// of rules applies. No error quotes a name or a value.
package headerrule

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
)

const (
	// maxHeaders is the most headers CheckAll accepts.
	maxHeaders = 32
	// maxBytes is the most bytes of names and trimmed values CheckAll accepts.
	maxBytes = 8 * 1024
)

var (
	errName     = errors.New("header name is invalid")
	errDenied   = errors.New("header is not allowed")
	errEmpty    = errors.New("header value is empty")
	errControl  = errors.New("header value holds a control character")
	errCount    = errors.New("too many headers")
	errSize     = errors.New("headers are too large")
	errRepeated = errors.New("header name is repeated")
)

// denied holds, lower-cased, the names that are rejected.
var denied = map[string]bool{
	// Routing and framing: set from the validated URL and the body.
	"host": true, "content-length": true, "transfer-encoding": true, "trailer": true,
	// Hop-by-hop: belong to one connection or a proxy.
	"connection": true, "keep-alive": true, "te": true, "upgrade": true,
	"proxy-connection": true, "proxy-authenticate": true, "proxy-authorization": true,
	// Protocol behaviour: change how the body is sent or the reply read.
	"expect": true, "accept-encoding": true, "content-encoding": true,
	// Cloud metadata services. This is partial defence in depth only: URL
	// validation and the dial-time IP check are what keep requests out.
	"metadata": true, "metadata-flavor": true, "x-google-metadata-request": true,
	"x-aws-ec2-metadata-token": true, "x-aws-ec2-metadata-token-ttl-seconds": true,
	"x-aliyun-ecs-metadata-token": true, "x-aliyun-ecs-metadata-token-ttl-seconds": true,
	"metadata-token": true, "metadata-token-expiry-seconds": true, "x-identity-header": true,
}

// Check returns the canonical name and trimmed value of a custom header. The
// name must be an HTTP token that is not rejected, and the value, trimmed of
// surrounding space, must be non-empty and hold no control character but tab.
func Check(name, value string) (canonical, trimmed string, err error) {
	if !isToken(name) {
		return "", "", errName
	}
	if denied[strings.ToLower(name)] {
		return "", "", errDenied
	}
	trimmed = strings.TrimSpace(value)
	if trimmed == "" {
		return "", "", errEmpty
	}
	for i := 0; i < len(trimmed); i++ {
		if c := trimmed[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return "", "", errControl
		}
	}
	return http.CanonicalHeaderKey(name), trimmed, nil
}

// CheckAll checks every header, the count, the total size and repeated names,
// and returns them as Check does. Headers are read in sorted order of their
// names, so that the reported error does not vary.
func CheckAll(headers map[string]string) (map[string]string, error) {
	if len(headers) > maxHeaders {
		return nil, errCount
	}
	checked := make(map[string]string, len(headers))
	size := 0
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		canonical, value, err := Check(name, headers[name])
		if err != nil {
			return nil, err
		}
		if _, ok := checked[canonical]; ok {
			return nil, errRepeated
		}
		size += len(canonical) + len(value)
		if size > maxBytes {
			return nil, errSize
		}
		checked[canonical] = value
	}
	return checked, nil
}

// isToken reports whether s is a non-empty token as RFC 9110 defines it.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}
