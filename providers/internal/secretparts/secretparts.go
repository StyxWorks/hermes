// Package secretparts splits a secret URL into the parts that a server might
// quote on their own, for transport.Request.Secrets. Each function returns a
// part as written and, where that differs, percent-decoded.
//
// Route and option words, such as "webhook" or "yes", are never returned, so
// that ordinary error messages are still reported. No function fails: a value
// that cannot be split gives no parts, and the caller passes the whole value
// as a secret in any case.
package secretparts

import (
	neturl "net/url"
	"regexp"
	"strings"
)

// commonWord matches the route and option words, ignoring case.
var commonWord = regexp.MustCompile(
	`(?i)^(api|hooks?|webhooks?|services|send|messages?|notify|yes|no|true|false|v[0-9]+)$`)

var digits = regexp.MustCompile(`^[0-9]+$`)

// parts collects the parts of one value.
type parts []string

// add appends written and then decoded, leaving out empty strings, route and
// option words, and a decoded form that equals the written one.
func (p *parts) add(written, decoded string) {
	for i, s := range []string{written, decoded} {
		if s == "" || commonWord.MatchString(s) || (i == 1 && s == written) {
			continue
		}
		*p = append(*p, s)
	}
}

// addEscaped appends a part of a URL path, where "+" stands for itself.
func (p *parts) addEscaped(written string) {
	// With its error, PathUnescape returns "", which add leaves out.
	decoded, _ := neturl.PathUnescape(written)
	p.add(written, decoded)
}

// pathSegments returns the segments of the path of rawURL, which may include
// empty ones, and the URL. It returns nil for both if rawURL does not parse.
func pathSegments(rawURL string) ([]string, *neturl.URL) {
	u, err := neturl.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, nil
	}
	return strings.Split(u.EscapedPath(), "/"), u
}

// URL returns every path segment and query value of rawURL. A query pair
// without "=" is taken whole.
func URL(rawURL string) []string {
	segments, u := pathSegments(rawURL)
	if u == nil {
		return nil
	}
	var p parts
	for _, segment := range segments {
		p.addEscaped(segment)
	}
	for pair := range strings.SplitSeq(u.RawQuery, "&") {
		value := pair[strings.Index(pair, "=")+1:]
		decoded, _ := neturl.QueryUnescape(value)
		p.add(value, decoded)
	}
	return p
}

// DiscordWebhook returns the token of a ".../webhooks/{id}/{token}" URL, where
// id is a number. For any other shape it returns what URL does.
func DiscordWebhook(rawURL string) []string {
	segments, _ := pathSegments(rawURL)
	for i := 0; i+2 < len(segments); i++ {
		if segments[i] == "webhooks" && digits.MatchString(segments[i+1]) && segments[i+2] != "" {
			var p parts
			p.addEscaped(segments[i+2])
			return p
		}
	}
	return URL(rawURL)
}

// LastSegment returns the last non-empty path segment of rawURL.
func LastSegment(rawURL string) []string {
	segments, _ := pathSegments(rawURL)
	for i := len(segments) - 1; i >= 0; i-- {
		if segments[i] != "" {
			var p parts
			p.addEscaped(segments[i])
			return p
		}
	}
	return nil
}

// appriseSeparators divide an Apprise URL into its pieces.
const appriseSeparators = "/@:?&=,"

// Apprise returns the pieces of an Apprise URL: the text after "://", or all of
// it if there is none, split at any of "/@:?&=,". It is not parsed as a URL,
// since Apprise URLs often are not valid ones. After the first "?", a piece that
// directly follows that "?" or a "&", and is followed by "=", is a parameter
// name and is left out. Every other piece is kept, so that a value holding or
// ending in "=" is not lost.
func Apprise(rawURL string) []string {
	rest := strings.TrimSpace(rawURL)
	if _, after, ok := strings.Cut(rest, "://"); ok {
		rest = after
	}

	var p parts
	// atName is true where a parameter name would start.
	query, atName := false, false
	for {
		end := strings.IndexAny(rest, appriseSeparators)
		if end < 0 {
			p.addEscaped(rest)
			return p
		}
		separator := rest[end]
		if !atName || separator != '=' {
			p.addEscaped(rest[:end])
		}
		atName = (separator == '?' && !query) || (separator == '&' && query)
		query = query || separator == '?'
		rest = rest[end+1:]
	}
}
