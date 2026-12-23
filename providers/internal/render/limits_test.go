package render

import (
	"errors"
	"maps"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// assertExecLimit renders tmpl and requires an execution error naming want.
func assertExecLimit(t *testing.T, tmpl string, data any, want string) {
	t.Helper()
	got, err := Render(tmpl, data)
	if err == nil {
		t.Fatalf("expected a limit error, got %d bytes of output", len(got))
	}
	if !strings.HasPrefix(err.Error(), "failed to execute template: ") || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected execution error containing %q, got: %v", want, err)
	}
	if got != "" {
		t.Fatalf("expected no output with an error, got %d bytes", len(got))
	}
}

func TestRenderBoundsOutputSize(t *testing.T) {
	tmpl := "{{range 20000}}" + strings.Repeat("x", 100) + "{{end}}"
	assertExecLimit(t, tmpl, nil, "rendered output exceeds maximum limit of 1048576 bytes")
}

func TestRenderBoundsSilentLoops(t *testing.T) {
	assertExecLimit(t, "{{range 2000000}}{{end}}", nil, "exceeds maximum of 100000 steps")
}

func TestRenderBoundsRecursion(t *testing.T) {
	const tmpl = `{{define "a"}}{{if lt (len .) 18}}{{template "a" (print . "x")}}{{template "a" (print . "x")}}{{end}}{{end}}{{template "a" ""}}`
	assertExecLimit(t, tmpl, nil, "exceeds maximum of 100000 steps")
}

func TestRenderBoundsVariableGrowth(t *testing.T) {
	tmpl := `{{$s := "aaaaaaaaaa"}}` + strings.Repeat(`{{$s = print $s $s}}`, 18)
	assertExecLimit(t, tmpl, nil, "template value exceeds maximum limit of 1048576 bytes")
}

type callerProbe struct{ frames *[]string }

// Mark records the functions on the calling goroutine's stack.
func (p callerProbe) Mark() string {
	pcs := make([]uintptr, 128)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(1, pcs)])
	for {
		frame, more := frames.Next()
		*p.frames = append(*p.frames, frame.Function)
		if !more {
			return ""
		}
	}
}

func TestRenderExecutesOnTheCallingGoroutine(t *testing.T) {
	before := runtime.NumGoroutine()

	var frames []string
	if _, err := Render("{{.Mark}}", callerProbe{&frames}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(strings.Join(frames, "\n"), "TestRenderExecutesOnTheCallingGoroutine") {
		t.Fatalf("template executed on another goroutine: %v", frames)
	}

	_, _ = Render("{{range 2000000}}{{end}}", nil)
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines left behind: %d before, %d after", before, after)
	}
}

func TestRenderBoundsNestingDepth(t *testing.T) {
	const tmpl = `{{define "a"}}{{if lt (len .) 200}}{{template "a" (print . "x")}}{{end}}{{end}}{{template "a" ""}}`
	assertExecLimit(t, tmpl, nil, "template nesting exceeds maximum depth of 100")
}

type repeater struct{}

// Twice returns s twice, standing in for a host method that builds a string.
func (repeater) Twice(s string) string { return s + s }

func TestRenderBoundsStringsFromDataCalls(t *testing.T) {
	data := map[string]any{
		"r":   repeater{},
		"big": strings.Repeat("a", 600_000),
		"fn":  func(s string) []byte { return []byte(s + s) },
	}
	for name, tmpl := range map[string]string{
		"method":          `{{$x := .r.Twice .big}}`,
		"piped method":    `{{$x := .big | .r.Twice}}`,
		"variable method": `{{$r := .r}}{{$x := $r.Twice .big}}`,
		"chained method":  `{{$x := (.r).Twice .big}}`,
		"nested argument": `{{$x := len (.r.Twice .big)}}`,
		"call":            `{{$x := call .fn .big}}`,
		"in template":     `{{define "d"}}{{.r.Twice .big}}{{end}}{{template "d" .}}`,
		"template value":  `{{define "d"}}{{end}}{{template "d" .r.Twice .big}}`,
	} {
		t.Run(name, func(t *testing.T) {
			assertExecLimit(t, tmpl, data, "template value exceeds maximum limit of 1048576 bytes")
		})
	}
	t.Run("total", func(t *testing.T) {
		small := map[string]any{"r": repeater{}, "big": strings.Repeat("a", 400_000)}
		assertExecLimit(t, strings.Repeat(`{{$x := .r.Twice .big}}`, 11), small,
			"template values exceed maximum total of 8388608 bytes")
	})
}

func TestRenderPassesDataCallResultsThrough(t *testing.T) {
	data := map[string]any{"r": repeater{}, "fn": strings.ToUpper, "nil": nil}
	got, err := Render(`{{.r.Twice "ab"}} {{"c" | .r.Twice}} {{call .fn "d"}} {{len (.r.Twice "ab")}}`, data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := "abab cc D 4"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRenderRejectsRangeOverChannel(t *testing.T) {
	ch := make(chan int)
	close(ch) // closed, so ranging it ends even without the check
	for _, tmpl := range []string{`{{range .ch}}x{{end}}`, `{{range $v := .ch}}{{$v}}{{end}}`} {
		assertExecLimit(t, tmpl, map[string]any{"ch": ch}, "range over a channel is not supported")
	}
}

func TestRenderHidesCheckFunctions(t *testing.T) {
	for _, name := range []string{checkIteration, checkEnter, checkLeave, checkValue, checkRange} {
		_, err := Render("{{"+name+"}}", nil)
		if err == nil || !strings.HasPrefix(err.Error(), "failed to parse template: ") {
			t.Fatalf("%s: expected a parse error, got: %v", name, err)
		}
	}
}

func TestRenderRangesOverIterators(t *testing.T) {
	data := map[string]any{"seq": slices.Values([]string{"a", "b"}), "all": maps.All(map[string]int{"k": 1})}
	got, err := Render(`{{range .seq}}{{.}}{{end}}|{{range $k, $v := .all}}{{$k}}{{$v}}{{end}}`, data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := "ab|k1"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRenderErrorsKeepTheSourcePosition(t *testing.T) {
	_, err := Render("line one\n{{range .s}}{{end}}", map[string]any{"s": "text"})
	if err == nil || !strings.Contains(err.Error(), "notify:2:") || !strings.Contains(err.Error(), "range can't iterate over") {
		t.Fatalf("expected a range error on line 2, got: %v", err)
	}
}

func TestRenderChecksElseBranches(t *testing.T) {
	const loop = `{{range 200000}}{{end}}`
	for _, tmpl := range []string{
		`{{if false}}{{else}}` + loop + `{{end}}`,
		`{{with false}}{{else}}` + loop + `{{end}}`,
		`{{range 0}}{{else}}` + loop + `{{end}}`,
	} {
		assertExecLimit(t, tmpl, nil, "exceeds maximum of 100000 steps")
	}
}

type measured struct{ N int }

// Measure returns the length of s.
func (repeater) Measure(s string) measured { return measured{len(s)} }

// TestRenderBoundsDataCallsInsideAChain covers a call whose pipeline is
// followed by a field access.
func TestRenderBoundsDataCallsInsideAChain(t *testing.T) {
	data := map[string]any{"r": repeater{}, "big": strings.Repeat("a", 600_000)}
	assertExecLimit(t, `{{(.r.Measure (.r.Twice .big)).N}}`, data,
		"template value exceeds maximum limit of 1048576 bytes")
}

// TestRenderLimitsAreExact requires the documented counts to be usable in full.
func TestRenderLimitsAreExact(t *testing.T) {
	nest := func(levels int) string {
		return `{{define "a"}}{{if lt (len .) ` + strconv.Itoa(levels) + `}}{{template "a" (print . "x")}}{{end}}{{end}}{{template "a" "x"}}`
	}
	for _, tmpl := range []string{`{{range 100000}}{{end}}`, nest(100)} {
		if _, err := Render(tmpl, nil); err != nil {
			t.Fatalf("%s: unexpected error: %v", tmpl, err)
		}
	}
	assertExecLimit(t, `{{range 100001}}{{end}}`, nil, "exceeds maximum of 100000 steps")
	assertExecLimit(t, nest(101), nil, "template nesting exceeds maximum depth of 100")
}

func TestRenderLimitErrorsNameOnlyTheSource(t *testing.T) {
	ch := make(chan int)
	close(ch)
	data := map[string]any{"ch": ch, "r": repeater{}, "big": strings.Repeat("a", 600_000)}
	for tmpl, want := range map[string]string{
		`{{range .ch}}{{end}}`:                                  `notify:1:8: executing "notify" at <.ch>: range over a channel`,
		`{{range 200000}}{{end}}`:                               `notify:1:8: executing "notify" at <200000>: template execution exceeds`,
		`{{define "a"}}{{template "a"}}{{end}}{{template "a"}}`: `executing "a" at <template "a">: template nesting exceeds`,
		`{{.r.Twice .big}}`:                                     `notify:1:11: executing "notify" at <.big>: template value exceeds`,
		`{{range (.r.Twice .big)}}{{end}}`:                      `template value exceeds`,
		`{{print (.r.Twice "a") .big .big}}`:                    `at <print (.r.Twice "a") .big .big>: error calling print: template value exceeds`,
	} {
		_, err := Render(tmpl, data)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: expected an error containing %q, got: %v", tmpl, want, err)
		}
		for _, name := range []string{checkIteration, checkEnter, checkLeave, checkValue, checkRange, sourceEnd} {
			if strings.Contains(err.Error(), name) {
				t.Fatalf("%s: error mentions %q: %v", tmpl, name, err)
			}
		}
	}
}

// TestRenderRewordsAnErrorInOnePass covers a long value, made of the text that
// inserted commands print as, which text/template repeats in its message.
func TestRenderRewordsAnErrorInOnePass(t *testing.T) {
	tmpl := `{{$a := " | _value \x00"}}` + strings.Repeat(`{{$a = print $a $a}}`, 12) + `{{range $a}}{{end}}`

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Render(tmpl, nil)
	runtime.ReadMemStats(&after)

	want := "range can't iterate over " + strings.Repeat(" | _value \x00", 1<<12)
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Fatal("expected the range error to repeat the value unchanged")
	}
	if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 16 {
		t.Fatalf("allocated %d MiB", used)
	}
}

// TestHideChecksKeepsACommandWithNoEnd covers text that is not from an inserted
// command, which has no end marker.
func TestHideChecksKeepsACommandWithNoEnd(t *testing.T) {
	const message = `template: notify:1:2: executing "notify" at <.a | _value .b>: failed`
	if got := hideChecks(errors.New(message)).Error(); got != message {
		t.Fatalf("got %q, want %q", got, message)
	}
}
