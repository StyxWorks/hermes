package transport

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	neturl "net/url"
	"regexp"
	"strings"
)

// minSecretRun is the number of consecutive characters that an error hint must
// share with a request secret to be withheld. A shorter value is not protected.
const minSecretRun = 8

var percentEscape = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

// hintRepeatsSecret reports whether hint, as written or percent-decoded, shares
// a run of minSecretRun characters with one of the lower-cased secrets,
// ignoring case. It walks the runs of the hint, which is short, rather than
// those of the secrets.
func hintRepeatsSecret(hint string, secrets []string) bool {
	// Escapes are decoded one by one, so that a stray "%" does not stop the
	// rest from being read.
	decoded := percentEscape.ReplaceAllStringFunc(hint, func(escape string) string {
		b, _ := neturl.PathUnescape(escape) // A matched escape always decodes.
		return b
	})
	for _, form := range []string{hint, decoded} {
		runes := []rune(strings.ToLower(form))
		for i := 0; i+minSecretRun <= len(runes); i++ {
			run := string(runes[i : i+minSecretRun])
			for _, secret := range secrets {
				if strings.Contains(secret, run) {
					return true
				}
			}
		}
	}
	return false
}

// requestSecrets returns, lower-cased, the parts of a request that an error
// hint must not repeat. rawURL is the caller's URL and sent is the validated
// one, which a URLValidator may have changed. final is the request that was
// answered, which differs after a redirect; it may be nil.
func requestSecrets(rawURL string, sent *neturl.URL, final *http.Request, headers map[string]string, body []byte) []string {
	var secrets []string
	add := func(values ...string) {
		for _, v := range values {
			// A shorter value cannot hold a run of minSecretRun.
			if len(v) >= minSecretRun {
				secrets = append(secrets, strings.ToLower(v))
			}
		}
	}

	urls := []*neturl.URL{sent}
	if u, err := neturl.Parse(rawURL); err == nil {
		urls = append(urls, u)
	}
	if final != nil && final.URL != nil {
		urls = append(urls, final.URL)
	}
	for _, u := range urls {
		for _, segment := range strings.Split(u.EscapedPath(), "/") {
			unescaped, _ := neturl.PathUnescape(segment) // EscapedPath is valid.
			add(segment, unescaped)
		}
		for _, pair := range strings.Split(u.RawQuery, "&") {
			// A pair without "=" is taken whole.
			value := pair[strings.Index(pair, "=")+1:]
			unescaped, _ := neturl.QueryUnescape(value)
			add(value, unescaped)
		}
		if u.User != nil {
			password, _ := u.User.Password()
			add(u.User.String(), u.User.Username(), password)
		}
	}

	// Runs are matched within a value, so the whole Authorization header also
	// covers the credential after its scheme.
	authorization := headers["Authorization"]
	add(authorization, headers["X-Gotify-Key"])
	if scheme, credential, ok := strings.Cut(authorization, " "); ok && strings.EqualFold(scheme, "Basic") {
		decoded, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(credential))
		add(string(decoded)) // The user name and the password.
	}

	var payload any
	// A body that is not JSON leaves payload nil. After any other error, such
	// as an out-of-range number, the strings that were decoded still count.
	_ = json.Unmarshal(body, &payload)
	addJSONStrings(payload, add)
	return secrets
}

// addJSONStrings passes each word of every string value within v to add. Words
// are compared one at a time so that ordinary prose in a message does not
// withhold a hint; tokens and URLs hold no spaces.
func addJSONStrings(v any, add func(...string)) {
	switch v := v.(type) {
	case string:
		add(strings.Fields(v)...)
	case []any:
		for _, item := range v {
			addJSONStrings(item, add)
		}
	case map[string]any:
		for _, item := range v {
			addJSONStrings(item, add)
		}
	}
}
