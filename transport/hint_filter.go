package transport

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	neturl "net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// minSecretRun is the number of consecutive characters that an error hint must
// share with a secret found in the request to be withheld. It is also the length
// below which a value of Request.Secrets counts only where it stands on its own.
const minSecretRun = 8

var percentEscape = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

// decodeEscapes returns s with its percent escapes decoded. They are decoded one
// by one, so that a stray "%" does not stop the rest from being read.
func decodeEscapes(s string) string {
	return percentEscape.ReplaceAllStringFunc(s, func(escape string) string {
		b, _ := neturl.PathUnescape(escape) // A matched escape always decodes.
		return b
	})
}

// readings returns the forms in which a text is searched for secrets: as
// written, percent-decoded, and as form text, where "+" stands for a space. The
// "+" is replaced first, so that "%2B" stays a "+".
func readings(s string) []string {
	return []string{s, decodeEscapes(s), decodeForm(s)}
}

// decodeForm decodes form-encoded text, leaving what is not a valid escape.
func decodeForm(s string) string {
	return decodeEscapes(strings.ReplaceAll(s, "+", " "))
}

// messageHoldsSecret reports whether message, in any of its readings,
// contains one of secrets, ignoring case. A value shorter than minSecretRun
// characters counts only where no letter or digit is directly next to it. Empty
// values are ignored.
func messageHoldsSecret(message string, secrets []string) bool {
	wanted := distinctSecrets(secrets)
	if len(wanted) == 0 {
		return false
	}
	for _, form := range readings(message) {
		form = strings.ToLower(form)
		for _, secret := range wanted {
			if containsSecret(form, secret) {
				return true
			}
		}
	}
	return false
}

// distinctSecrets returns secrets lower-cased, without empty values and
// repeats, so that each is looked for in a long message only once.
func distinctSecrets(secrets []string) []string {
	distinct := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		if secret != "" {
			distinct = append(distinct, strings.ToLower(secret))
		}
	}
	slices.Sort(distinct)
	return slices.Compact(distinct)
}

// containsSecret applies the matching rule of messageHoldsSecret to one
// non-empty secret.
func containsSecret(s, secret string) bool {
	if utf8.RuneCountInString(secret) >= minSecretRun {
		return strings.Contains(s, secret)
	}
	// Every match is looked at, including one that starts inside another.
	for from := 0; ; {
		i := strings.Index(s[from:], secret)
		if i < 0 {
			return false
		}
		start := from + i
		// At either end of s these give utf8.RuneError, which is neither.
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[start+len(secret):])
		if !isLetterOrDigit(before) && !isLetterOrDigit(after) {
			return true
		}
		from = start + 1
	}
}

func isLetterOrDigit(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// hintRepeatsSecret reports whether hint, in any of its readings, shares
// a run of minSecretRun characters with one of the lower-cased secrets,
// ignoring case. It walks the runs of the hint, which is short, rather than
// those of the secrets.
func hintRepeatsSecret(hint string, secrets []string) bool {
	for _, form := range readings(hint) {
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

// customHeaderSecrets returns the secret values of checked custom headers: each
// value, the credentials within it and the percent-decoded form of each.
// Content-Type, Accept and User-Agent are ordinary text.
func customHeaderSecrets(headers map[string]string) []string {
	var secrets []string
	add := func(value string) {
		secrets = append(secrets, value)
		if decoded := decodeEscapes(value); decoded != value {
			secrets = append(secrets, decoded)
		}
	}
	for name, value := range headers {
		switch name {
		case "Content-Type", "Accept", "User-Agent":
			continue
		case "Authorization":
			if i := strings.IndexAny(value, " \t"); i >= 0 {
				scheme, credential := value[:i], strings.TrimSpace(value[i:])
				add(credential)
				if strings.EqualFold(scheme, "Basic") {
					if decoded, ok := decodeBasic(credential); ok {
						user, password, _ := strings.Cut(decoded, ":")
						add(decoded)
						add(user)
						add(password)
					}
				}
			}
		case "Cookie":
			for pair := range strings.SplitSeq(value, ";") {
				// A pair without "=" is taken whole.
				v := strings.TrimSpace(pair[strings.Index(pair, "=")+1:])
				add(v)
				// The quotes are not part of the value a server reads.
				if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
					add(v[1 : len(v)-1])
				}
			}
		default:
			if fields := strings.Fields(value); len(fields) == 2 {
				add(fields[1])
			}
		}
		add(value)
	}
	return secrets
}

// decodeBasic decodes a Basic credential, padded or not.
func decodeBasic(credential string) (string, bool) {
	decoded, err := base64.StdEncoding.DecodeString(credential)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(credential)
	}
	return string(decoded), err == nil
}

// requestSecrets returns, lower-cased, the parts of a request that an error
// hint must not repeat. rawURL is the caller's URL and sent is the validated
// one, which a URLValidator may have changed. final is the request that was
// answered, which differs after a redirect; it may be nil. custom holds the
// values from customHeaderSecrets.
func requestSecrets(rawURL string, sent *neturl.URL, final *http.Request, headers map[string]string, body []byte, custom []string) []string {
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

	add(custom...)

	var payload any
	// A body that is not JSON leaves payload nil. After any other error, such
	// as an out-of-range number, the strings that were decoded still count.
	_ = json.Unmarshal(body, &payload)
	addJSONStrings(payload, add)
	// A custom Content-Type has replaced its namesake in headers by now.
	if isFormType(headers["Content-Type"]) {
		addFormValues(string(body), add)
	}
	return secrets
}

// isFormType reports whether contentType names a form body. Its parameters are
// not parsed, so that a malformed one does not switch redaction off.
func isFormType(contentType string) bool {
	mediaType, _, _ := strings.Cut(contentType, ";")
	return strings.EqualFold(strings.TrimSpace(mediaType), "application/x-www-form-urlencoded")
}

// addFormValues passes each value of a form body to add: as sent, and decoded
// as words, or as the words of its strings when it is a JSON object or array.
// url.ParseQuery is not used because it limits the number of pairs.
func addFormValues(body string, add func(...string)) {
	for pair := range strings.SplitSeq(body, "&") {
		// A pair without "=" is taken whole.
		value := pair[strings.Index(pair, "=")+1:]
		add(value)

		// A server may echo a word as it is or as encoding/json writes it.
		addWords := func(words ...string) {
			for _, word := range words {
				escaped, _ := json.Marshal(word) // A string always encodes.
				add(word, string(escaped[1:len(escaped)-1]))
			}
		}
		decoded := decodeForm(value)
		var parsed any
		// As for a JSON body, the strings decoded despite an error count.
		_ = json.Unmarshal([]byte(decoded), &parsed)
		switch parsed.(type) {
		case map[string]any, []any:
			addJSONStrings(parsed, addWords)
		default:
			addWords(strings.Fields(decoded)...)
		}
	}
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
