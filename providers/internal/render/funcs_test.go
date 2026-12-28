package render

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"math"
	"math/big"
	"runtime"
	"strings"
	"testing"
	"text/template"
	"time"
)

const (
	valueLimit = "template value exceeds maximum limit of 1048576 bytes"
	totalLimit = "template values exceed maximum total of 8388608 bytes"
)

func TestBoundedFunctionsRejectLargeResults(t *testing.T) {
	text := func(c string, n int) string { return strings.Repeat(c, n) }
	strs := make([]string, 100)
	for i := range strs {
		strs[i] = "item"
	}
	data := map[string]any{
		"plain": text("a", 600_000),
		"quote": text(`"`, 300_000),
		"ctrl":  text("\x01", 200_000),
		"strs":  strs,
		"bytes": make([]byte, 600_000),
		"deep":  nested(2000),
	}
	for name, tmpl := range map[string]string{
		"print":                  `{{$x := print .plain .plain}}`,
		"print many arguments":   `{{$x := print` + text(" .plain", 500) + `}}`,
		"println":                `{{$x := println .plain .plain}}`,
		"printf repeated index":  `{{$x := printf "%[1]s%[1]s" .plain}}`,
		"printf repeated index2": `{{$x := printf "` + text("%[1]s", 500) + `" .plain}}`,
		"printf width":           `{{$x := printf "` + text("%999999d", 5) + `" 1 2 3 4 5}}`,
		"printf star width":      `{{$x := printf "%*d%*d" 999999 1 999999 2}}`,
		"printf star precision":  `{{$x := printf "%.*f%.*f" 999999 1.5 999999 2.5}}`,
		"printf element width":   `{{$x := printf "%100000s" .strs}}`,
		"printf quoting":         `{{$x := printf "%q%q" .ctrl .ctrl}}`,
		"printf hex":             `{{$x := printf "% X" .plain}}`,
		"printf bytes":           `{{$x := printf "%v" .bytes}}`,
		"printf extra arguments": `{{$x := printf "" .plain .plain}}`,
		"printf deep data":       `{{$x := printf "%v" .deep}}`,
		"html":                   `{{$x := html .quote}}`,
		"html arguments":         `{{$x := html .plain .plain}}`,
		"js":                     `{{$x := js .ctrl}}`,
		"urlquery":               `{{$x := urlquery .quote .quote}}`,
		"urlquery expansion":     `{{$x := urlquery .ctrl .ctrl}}`,
		"toJSON":                 `{{$x := toJSON .ctrl}}`,
		"toJSON nested":          `{{$x := toJSON (toJSON (toJSON .quote))}}`,
	} {
		t.Run(name, func(t *testing.T) {
			assertExecLimit(t, tmpl, data, valueLimit)
		})
	}
}

// nested returns maps nested levels deep: finite, so that it can also be
// formatted without any limit.
func nested(levels int) map[string]any {
	m := map[string]any{}
	for range levels {
		m = map[string]any{"in": m}
	}
	return m
}

type selfEncoded struct{}

// MarshalJSONTo writes more than the empty struct it is declared as suggests.
func (selfEncoded) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.String(strings.Repeat("a", 2<<20)))
}

// TestBoundedFunctionsCheckTheResultToo covers a value whose size cannot be
// worked out in advance.
func TestBoundedFunctionsCheckTheResultToo(t *testing.T) {
	assertExecLimit(t, `{{$x := toJSON .}}`, selfEncoded{}, valueLimit)
}

func TestBoundedFunctionsShareATotal(t *testing.T) {
	data := map[string]any{"s": strings.Repeat("a", 900_000)}
	for name, call := range map[string]string{
		"print":    `print .s`,
		"printf":   `printf "%s" .s`,
		"println":  `println .s`,
		"html":     `html .s`,
		"js":       `js .s`,
		"urlquery": `urlquery .s`,
		"toJSON":   `toJSON .s`,
	} {
		t.Run(name, func(t *testing.T) {
			assertExecLimit(t, strings.Repeat(`{{$x := `+call+`}}`, 10), data, totalLimit)
		})
	}
}

// TestBoundedFunctionsStopBeforeBuilding requires a rejected call to allocate
// a small part of what building its result would have taken.
func TestBoundedFunctionsStopBeforeBuilding(t *testing.T) {
	part := strings.Repeat("a", 600_000)
	parts := make([]string, 1_000)
	for i := range parts {
		parts[i] = part[:64_000]
	}
	data := map[string]any{"part": part, "parts": parts, "huge": strings.Repeat("<", 32<<20)}
	many := strings.Repeat(" .part", 500)
	for name, tmpl := range map[string]string{
		"print":          `{{$x := print` + many + `}}`,
		"println":        `{{$x := println` + many + `}}`,
		"printf":         `{{$x := printf "` + strings.Repeat("%[1]s", 500) + `" .part}}`,
		"html arguments": `{{$x := html` + many + `}}`,
		"html":           `{{$x := html .huge}}`,
		"js":             `{{$x := js .huge}}`,
		"urlquery":       `{{$x := urlquery .huge}}`,
		"toJSON":         `{{$x := toJSON .parts}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			assertExecLimit(t, tmpl, data, valueLimit)
			runtime.ReadMemStats(&after)
			if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 16 {
				t.Fatalf("allocated %d MiB before rejecting the call", used)
			}
		})
	}
}

// growing returns a longer string from its second call on.
type growing struct{ calls *int }

func (g growing) String() string {
	*g.calls++
	if *g.calls == 1 {
		return "short"
	}
	return strings.Repeat("a", 2<<20)
}

func TestBoundedFunctionsCheckAResultThatGrew(t *testing.T) {
	assertExecLimit(t, `{{$x := print .}}`, growing{new(int)}, valueLimit)
}

func TestPrintfPrecisionTruncatesLargeValues(t *testing.T) {
	data := map[string]any{"s": strings.Repeat("a", 5_000_000), "b": []byte(strings.Repeat("b", 5_000_000))}
	got, err := Render(`{{printf "%.3s|%.2q|%.2x|%.2s" .s .s .s .b}}`, data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := `aaa|"aa"|6161|bb`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestEscapersMatchBuiltins covers inputs longer than one escaping chunk,
// with multi-byte and invalid bytes around the chunk boundary.
func TestEscapersMatchBuiltins(t *testing.T) {
	for _, piece := range []string{"é", "\u2028", "😀<", "\x80", "a'&=\x00", "\xff\xfe"} {
		for offset := range 4 {
			s := strings.Repeat("a", offset) + strings.Repeat(piece, 3*escapeChunk/len(piece))
			for name, want := range map[string]string{
				"html":     template.HTMLEscapeString(s),
				"js":       template.JSEscapeString(s),
				"urlquery": template.URLQueryEscaper(s),
			} {
				got, err := Render("{{"+name+" .}}", s)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if got != want {
					t.Fatalf("%s(%q, offset %d) differs from the builtin", name, piece, offset)
				}
			}
		}
	}
}

type named struct {
	A string `json:"a_much_longer_name,string"`
	B []int
	c map[string]int
	embedded
}

type embedded struct{ E float64 }

type text struct{}

func (text) MarshalText() ([]byte, error) { return []byte("<text>"), nil }

type goString struct{}

func (goString) GoString() string { return strings.Repeat("g", 50) }

type smallBytes uint8

func (smallBytes) String() string { return "a longer description" }

func sizedValues() []any {
	n := 7
	ch := make(chan int)
	return []any{
		nil, true, 0, math.MinInt, uint64(math.MaxUint64), 'x', 1.5, -math.MaxFloat64, float32(3),
		complex(-math.MaxFloat64, math.MaxFloat64), "", "plain", "a\"\\\n<>&\x00\x7f\u2028é\U000e0001\xff",
		[]byte{0, 128, 255}, [3]byte{1, 2, 3}, []string{"a", "b"}, []any{nil, 1, "x", []any{}},
		map[string]any{"k<": []float64{1e300}}, map[int]string{-5: "v"}, map[text]int{{}: 1},
		named{A: "\"", B: []int{1}, c: map[string]int{"z": 1}}, &named{}, (*named)(nil), &n, ch,
		time.Unix(0, 0).UTC(), time.Duration(-1 << 63), errors.New("boom <&>"), text{}, &text{},
		goString{}, []any{goString{}}, []int{}, map[int]int{}, []any{&n, ch}, []smallBytes{1, 2}, big.NewInt(-12345), big.NewFloat(1.5),
		json.RawMessage(`"<&>"`), json.Number("12"), struct{ F func() }{}, []*int{&n, nil},
	}
}

var sizedFormats = []string{
	"%v", "%+v", "%#v", "%s", "%q", "%+q", "%#q", "%x", "% X", "%# x", "%d", "%b", "%o", "%O",
	"%c", "%U", "%#U", "%t", "%100T", "%100v", "%.500p", "%#.500p", "%40p", "%.500z", "%.500v", "%e", "%f", "%#g", "%p", "%T", "%z", "%w", "%!", "%", "%%",
	"%40v", "%-40s|", "%040d", "%.40f", "%.2s", "%.0q", "%.1x", "%30.20v", "%*d", "%.*f",
	"%[1]v%[1]v", "%[2]d", "%[9]d", "%[0]d", "%[x]d", "%[1", "%[]d", "%[1]*d", "%.[1]*d",
	"%[1].2d", "%[1]2d", "%*0", "%*.", "%*5", "%.*3", "%.3[1]#", "%5é", "%\xff", "a%vb%vc", "%.v", "%6.v|%-#6.3x", "é%é", "",
}

func checkFormatBound(t *testing.T, format string, args []any) {
	t.Helper()
	size := sizer{max: 1 << 30}
	size.format(format, args)
	if got := len(fmt.Sprintf(format, args...)); got > size.n && !size.over() {
		t.Fatalf("Sprintf(%q, %#v) is %d bytes, bound is %d", format, args, got, size.n)
	}
}

func TestFormatBoundCoversSprintf(t *testing.T) {
	for _, format := range sizedFormats {
		for _, v := range sizedValues() {
			checkFormatBound(t, format, []any{v})
			checkFormatBound(t, format, []any{25, v})
			checkFormatBound(t, format, []any{v, -25, v})
		}
		checkFormatBound(t, format, nil)
	}
	// Multi-megabyte widths, on a few values: each case builds the whole string.
	for _, format := range []string{"%9999999d", "%.9999999d"} {
		for _, v := range []any{7, "s", []int{1}, (*named)(nil)} {
			checkFormatBound(t, format, []any{v})
		}
	}
}

func FuzzFormatBound(f *testing.F) {
	for _, format := range sizedFormats {
		f.Add(format, "value \x00é", 12)
	}
	f.Fuzz(func(t *testing.T, format, s string, n int) {
		// Keeps each case small: fmt accepts widths of up to a million.
		if len(format) > 40 || n > 1000 || n < -1000 {
			t.Skip()
		}
		checkFormatBound(t, format, []any{s, n, []any{s, n}})
		checkFormatBound(t, format, []any{n, n, s})
		values := sizedValues()
		v := values[((n%len(values))+len(values))%len(values)]
		checkFormatBound(t, format, []any{v, n, v})
	})
}

func TestPrintBoundCoversSprint(t *testing.T) {
	values := sizedValues()
	for _, v := range values {
		b := &budget{limits: defaultLimits}
		args := []any{v, v, "s", v}
		size := sizer{max: 1 << 30}
		size.add(1)
		for _, a := range args {
			size.add(1)
			size.arg(a, spec{verb: 'v'})
		}
		if got := len(fmt.Sprintln(args...)); got > size.n {
			t.Fatalf("Sprintln of %#v is %d bytes, bound is %d", v, got, size.n)
		}
		if err := b.reserveArgs(args); err != nil && !errors.Is(err, errTimeout) {
			t.Fatalf("%#v: %v", v, err)
		}
	}
}

// slowProbe passes the render deadline and records whether execution went on.
type slowProbe struct {
	wait   time.Duration
	marked *bool
}

func (p slowProbe) Slow() string {
	time.Sleep(p.wait) // never shorter than the timeout under test
	return ""
}

func (p slowProbe) Mark() string {
	*p.marked = true
	return ""
}

// TestRenderTimeoutStopsExecution passes the deadline inside a template and
// requires the next check to stop it, so that .Mark never runs.
func TestRenderTimeoutStopsExecution(t *testing.T) {
	lim := defaultLimits
	lim.timeout = 100 * time.Millisecond
	for name, next := range map[string]string{
		"range iteration":     `{{range 1}}{{end}}{{.Mark}}`,
		"template invocation": `{{template "e"}}{{.Mark}}`,
		"print":               `{{$x := print 1}}{{.Mark}}`,
		"escaper":             `{{$x := html "a"}}{{.Mark}}`,
		"toJSON":              `{{$x := toJSON 1}}{{.Mark}}`,
		"end of execution":    ``,
	} {
		t.Run(name, func(t *testing.T) {
			var marked bool
			_, err := render(`{{define "e"}}{{end}}{{.Slow}}`+next, slowProbe{2 * lim.timeout, &marked}, lim)
			if err == nil || err.Error() != "template execution timed out after 100ms" {
				t.Fatalf("expected the timeout error, got: %v", err)
			}
			if marked {
				t.Fatal("execution went on past the check")
			}
		})
	}
}
