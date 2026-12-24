package render

import (
	"strings"
	"unicode/utf16"
)

// MessageWithTitle returns the text to send for a payload that has a "message"
// for a service that shows no title of its own: title and message on separate
// lines, or the title alone if message is empty. message is returned as it is
// if title is absent, empty or not a string, or if message is not a string.
//
// limit is the most UTF-16 code units the service takes, or 0 for no limit. If
// both do not fit but message alone does, they are cut to the limit. message is
// returned as it is if it does not fit either, or if the cut would keep nothing
// of it but whitespace: it is never cut away entirely.
func MessageWithTitle(message, title any, limit int) any {
	text, isText := message.(string)
	heading, _ := title.(string)
	if !isText || heading == "" {
		return message
	}
	combined := heading
	if text != "" {
		combined += "\n" + text
	}
	if limit <= 0 {
		return combined
	}
	cut := cutUTF16(combined, limit)
	if cut != combined {
		// The title and the line break may leave no room for anything of the
		// text that can be seen.
		kept := cut[min(len(cut), len(heading)+len("\n")):]
		lost := strings.TrimSpace(text) != "" && strings.TrimSpace(kept) == ""
		if lost || cutUTF16(text, limit) != text {
			return message
		}
	}
	return cut
}

// cutUTF16 returns the longest start of s, ending between two runes, that is at
// most limit UTF-16 code units long.
func cutUTF16(s string, limit int) string {
	units := 0
	for i, r := range s {
		if units += utf16.RuneLen(r); units > limit {
			return s[:i]
		}
	}
	return s
}
