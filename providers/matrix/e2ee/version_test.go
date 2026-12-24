package e2ee

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// mautrixVersion is the version of maunium.net/go/mautrix that this module has
// been reviewed and tested with. mautrix is v0.x and does the encryption, so
// every change of the required version, a security fix included, must be made
// here by hand, after reading what changed.
const mautrixVersion = "v0.34.0"

func TestMautrixVersionIsPinned(t *testing.T) {
	src, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	var required []string
	for line := range strings.Lines(string(src)) {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "require" {
			fields = fields[1:]
		}
		if slices.Contains(fields, "=>") && slices.Contains(fields, "maunium.net/go/mautrix") {
			t.Errorf("go.mod replaces mautrix, which bypasses the pinned version: %q", strings.TrimSpace(line))
			continue
		}
		if len(fields) >= 2 && fields[0] == "maunium.net/go/mautrix" {
			required = append(required, fields[1])
		}
	}
	if !slices.Equal(required, []string{mautrixVersion}) {
		t.Errorf("go.mod requires maunium.net/go/mautrix %v, want [%s]; see the comment on mautrixVersion", required, mautrixVersion)
	}
}
