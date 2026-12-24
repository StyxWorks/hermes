package render

import (
	"strings"
	"testing"
)

func TestMessageWithTitle(t *testing.T) {
	for name, tt := range map[string]struct {
		message, title, want any
	}{
		"both":                 {"body", "head", "head\nbody"},
		"empty message":        {"", "head", "head"},
		"no title":             {"body", nil, "body"},
		"empty title":          {"body", "", "body"},
		"title not a string":   {"body", 5.0, "body"},
		"message not a string": {7.0, "head", 7.0},
		"message null":         {nil, "head", nil},
		"neither":              {"", "", ""},
	} {
		for _, limit := range []int{0, 100} {
			if got := MessageWithTitle(tt.message, tt.title, limit); got != tt.want {
				t.Errorf("%s, limit %d: got %#v, want %#v", name, limit, got, tt.want)
			}
		}
	}
}

// The limit is 10 UTF-16 code units. "é" is one unit and two bytes, "😀" two
// units and one rune.
func TestMessageWithTitleLimit(t *testing.T) {
	rep := strings.Repeat
	for name, tt := range map[string]struct {
		message, title, want string
	}{
		"combined at the limit":            {rep("é", 8), "T", "T\n" + rep("é", 8)},
		"combined at it in pairs":          {rep("😀", 4), "T", "T\n" + rep("😀", 4)},
		"message at the limit":             {rep("b", 10), "T", "T\n" + rep("b", 8)},
		"one unit over":                    {rep("é", 9), "T", "T\n" + rep("é", 8)},
		"cut keeps a pair whole":           {rep("b", 7) + "😀", "T", "T\n" + rep("b", 7)},
		"room for one unit of the message": {"bc", rep("h", 8), rep("h", 8) + "\nb"},
		"title and newline fill the limit": {"body", rep("h", 9), "body"},
		"title fills the limit":            {"body", rep("h", 10), "body"},
		"title over the limit":             {"body", rep("h", 12), "body"},
		"no room for the first pair":       {"😀", rep("h", 8), "😀"},
		"only line breaks of it kept":      {"\n\nkey", rep("h", 8), "\n\nkey"},
		"only spaces of it kept":           {"  key", rep("h", 7), "  key"},
		"one visible character kept":       {"\nkey", rep("h", 7), rep("h", 7) + "\n\nk"},
		"blank message, nothing to lose":   {"    ", rep("h", 8), rep("h", 8) + "\n "},
		"empty message, title at it":       {"", rep("h", 10), rep("h", 10)},
		"title alone over the limit":       {"", rep("h", 12), rep("h", 10)},
		"message over the limit":           {rep("b", 11), "T", rep("b", 11)},
		"message over it in units only":    {rep("😀", 6), "T", rep("😀", 6)},
	} {
		if got := MessageWithTitle(tt.message, tt.title, 10); got != tt.want {
			t.Errorf("%s: got %q, want %q", name, got, tt.want)
		}
	}
	long := rep("b", 100)
	if got := MessageWithTitle(long, "T", 0); got != "T\n"+long {
		t.Errorf("no limit: got %q", got)
	}
}
