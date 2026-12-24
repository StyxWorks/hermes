package all

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
)

var update = flag.Bool("update", false, "rewrite testdata/settings.golden")

const settingsGolden = "testdata/settings.golden"

// stableSettings lists what hosts store or depend on, in an order that does not
// change with the form order.
func stableSettings(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, name := range notify.RegisteredTypes() {
		d := describe(t, name)
		groups := make([]string, len(d.ExactlyOne))
		for i, group := range d.ExactlyOne {
			groups[i] = strings.Join(slices.Sorted(slices.Values(group)), "|")
		}
		slices.Sort(groups)
		fmt.Fprintf(&b, "%s categories=%v connection=%s self_hosted=%t host_code=%t exactly_one=%v\n",
			name, d.Categories, d.Connection, d.SelfHosted, d.HostCode != "", groups)

		settings := slices.SortedFunc(slices.Values(d.Settings), func(x, y notify.Setting) int {
			return strings.Compare(x.Key, y.Key)
		})
		for _, s := range settings {
			fmt.Fprintf(&b, "  %s %s", s.Key, s.Type)
			for _, f := range []struct {
				name string
				set  bool
			}{
				{"required", s.Required}, {"secret", s.Secret}, {"destination", s.Destination},
				{"advanced", s.Advanced}, {"host_provided", s.HostProvided},
			} {
				if f.set {
					b.WriteString(" " + f.name)
				}
			}
			if s.Needs != "" {
				b.WriteString(" needs=" + s.Needs)
			}
			b.WriteString("\n")

			values := make([]string, len(s.Choices))
			for i, c := range s.Choices {
				values[i] = c.Value
			}
			slices.Sort(values)
			for _, v := range values {
				fmt.Fprintf(&b, "    choice %s\n", v)
			}
			former := slices.SortedFunc(slices.Values(s.FormerKeys), func(x, y notify.FormerKey) int {
				return strings.Compare(x.Key, y.Key)
			})
			for _, f := range former {
				fmt.Fprintf(&b, "    former %s note=%t\n", f.Key, f.Note != "")
			}
		}
	}
	return b.String()
}

// A removed or renamed key or choice breaks hosts that stored it, and a former
// key is never removed. Regenerate the file with -update after a deliberate
// change.
func TestSettingNamesAreStable(t *testing.T) {
	got := stableSettings(t)
	if *update {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settingsGolden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(settingsGolden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		gotLines, wantLines := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		for i := range max(len(gotLines), len(wantLines)) {
			if i >= len(gotLines) || i >= len(wantLines) || gotLines[i] != wantLines[i] {
				t.Fatalf("settings differ from %s at line %d:\ngot  %q\nwant %q", settingsGolden, i+1,
					strings.Join(gotLines[min(i, len(gotLines)):min(i+1, len(gotLines))], ""),
					strings.Join(wantLines[min(i, len(wantLines)):min(i+1, len(wantLines))], ""))
			}
		}
	}
}
