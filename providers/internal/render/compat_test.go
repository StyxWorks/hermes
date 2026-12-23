package render

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"text/template"
)

type pointerStringer struct{ s string }

func (p *pointerStringer) String() string { return "<" + p.s + ">" }

// assertRender requires tmpl to render data as want.
func assertRender(t *testing.T, tmpl string, data any, want string) {
	t.Helper()
	got, err := Render(tmpl, data)
	if err != nil {
		t.Fatalf("%s: unexpected error: %v", tmpl, err)
	}
	if got != want {
		t.Fatalf("%s: output differs: got %d bytes %.200q, want %d bytes %.200q", tmpl, len(got), got, len(want), want)
	}
}

// TestEscapersFormatPointersAsTheBuiltinsDo compares against the exported
// text/template escapers.
func TestEscapersFormatPointersAsTheBuiltinsDo(t *testing.T) {
	u, err := url.Parse("https://example.com/a b?q=<1>&r=2")
	if err != nil {
		t.Fatal(err)
	}
	ps := &pointerStringer{"x&y"}
	n := 7
	pn := &n
	data := map[string]any{
		"u": u, "e": errors.New("a <b> & c"), "big": big.NewInt(-1234567), "pp": &ps, "n": &pn,
		"nil": (*url.URL)(nil), "val": pointerStringer{"v"},
	}
	for name, escape := range map[string]func(...any) string{
		"html": template.HTMLEscaper, "js": template.JSEscaper, "urlquery": template.URLQueryEscaper,
	} {
		for key, value := range data {
			assertRender(t, "{{"+name+" ."+key+"}}", data, escape(value))
			assertRender(t, "{{"+name+` "a" .`+key+"}}", data, escape("a", value))
		}
	}
	assertRender(t, "{{urlquery .u}}", data, "https%3A%2F%2Fexample.com%2Fa%2520b%3Fq%3D%3C1%3E%26r%3D2")
	assertRender(t, "{{html .e}}", data, "a &lt;b&gt; &amp; c")
	assertRender(t, "{{js .big}}", data, "-1234567")
	assertRender(t, `{{html "a" .u}}`, data, "ahttps://example.com/a%20b?q=&lt;1&gt;&amp;r=2")
	assertRender(t, "{{html .pp}}", data, "&lt;x&amp;y&gt;")
}

type reading struct {
	Timestamp string
	Latitude  float64
	Longitude float64
	OK        bool
}

// ordinaryData returns larger, plain data sets whose formatted size is in the
// hundreds of kilobytes at most.
func ordinaryData() map[string]any {
	floats := make([]float64, 20_000)
	ints := make([]int, 40_000)
	strs := make([]string, 20_000)
	bools := make([]bool, 40_000)
	anys := make([]any, 20_000)
	counts := map[string]int{}
	readings := make([]reading, 4_000)
	for i := range floats {
		floats[i] = float64(i) * 1.5
		strs[i] = "item" + strconv.Itoa(i)
		anys[i] = i
		counts[strs[i]] = i
	}
	for i := range ints {
		ints[i] = i
		bools[i] = i%2 == 0
	}
	for i := range readings {
		readings[i] = reading{"2024-01-02T03:04:05Z", 51.5 + float64(i), -0.12, true}
	}
	return map[string]any{
		"floats": floats, "ints": ints, "strings": strs, "bools": bools, "anys": anys,
		"map": counts, "structs": readings, "bytes": []byte(strings.Repeat("\xff", 100_000)),
		"text": strings.Repeat("plain text, ", 25_000), "extreme": []float64{math.MaxFloat64, -math.SmallestNonzeroFloat64},
	}
}

func TestOrdinaryDataStillRenders(t *testing.T) {
	for name, data := range ordinaryData() {
		t.Run(name, func(t *testing.T) {
			assertRender(t, "{{print .}}", data, fmt.Sprint(data))
			assertRender(t, "{{println .}}", data, fmt.Sprintln(data))
			assertRender(t, `{{printf "%v" .}}`, data, fmt.Sprintf("%v", data))
			encoded, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			assertRender(t, "{{toJSON .}}", data, string(encoded))
		})
	}
	d := ordinaryData()
	for format, key := range map[string]string{
		"%.2f": "floats", "%f": "floats", "%6.1f": "floats", "%d": "ints", "%5d": "ints", "%x": "text",
		"%q": "text", "%#v": "floats", "%s": "strings", "%+v": "structs", "% x": "bytes", "%t": "bools",
	} {
		t.Run(format+" "+key, func(t *testing.T) {
			assertRender(t, `{{printf "`+format+`" .}}`, d[key], fmt.Sprintf(format, d[key]))
		})
	}
	t.Run("detailed", func(t *testing.T) {
		got, err := Render(DetailedTemplate, map[string]any{"Title": "t", "Message": "m", "Time": "", "EventType": "e", "Data": d["floats"]})
		if err != nil || !json.Valid([]byte(got)) {
			t.Fatalf("expected valid JSON, got %d bytes, err %v", len(got), err)
		}
	})
}

func TestToJSONMatchesMarshal(t *testing.T) {
	self := map[string]any{}
	self["self"] = self
	values := append(sizedValues(), self, nested(2000), math.NaN(), []any{"kept", make(chan int)})
	for _, v := range values {
		for _, value := range []any{v, []any{v, v}, map[string]any{"<k>": v}} {
			encoded, _ := json.Marshal(value) // toJSON renders "" on an error
			assertRender(t, "{{toJSON .v}}", map[string]any{"v": value}, string(encoded))
		}
	}
}

type caller struct{}

func (caller) Twice(s string) string { return s + s }

func (caller) Channel(string) chan int { return nil }

// TestExecutionErrorsReadAsTextTemplateWritesThem compares against an
// execution by text/template alone.
func TestExecutionErrorsReadAsTextTemplateWritesThem(t *testing.T) {
	data := map[string]any{"s": "text", "r": caller{}, "n": 1}
	for _, tmpl := range []string{
		`{{range .s}}{{end}}`,
		"line one\n  {{range $i, $v := .s}}{{end}}",
		`{{$s := .s}}{{range $s}}{{end}}`,
		`{{range "lit"}}{{end}}`,
		`{{range .r.Twice "a"}}{{end}}`,
		`{{.r.Twice "a" | .r.Twice 1}}`,
		`{{index (.r.Twice "a") 9}}`,
		`{{(.r.Twice "a").Missing}}`,
		`{{lt (.r.Twice "a") .n}}`,
		`{{template "nope" .r.Twice "a"}}`,
		`{{define "d"}}{{range .}}{{end}}{{end}}{{template "d" .r.Twice "a"}}`,
		`{{if .n}}{{else}}{{end}}{{with .s}}{{.Missing}}{{end}}`,
		`{{range "a | _range b"}}{{end}}`,
		`{{range "x | _value y\x00z <_enter >"}}{{end}}`,
		"{{.r.Twice \"> | _value \" | .r.Twice `\x00 | _range ` 1}}",
		`{{.r.Channel "a"}}`,
		`{{.r.Channel "}} of type " | print | .r.Channel}}`,
		`{{(.r.Twice "a") 1}}`,
	} {
		std := template.Must(template.New("notify").Parse(tmpl))
		want := std.Execute(&strings.Builder{}, data)
		if want == nil {
			t.Fatalf("%s: expected text/template to fail", tmpl)
		}
		_, got := Render(tmpl, data)
		if got == nil || got.Error() != "failed to execute template: "+want.Error() {
			t.Errorf("%s:\n got: %v\nwant: failed to execute template: %v", tmpl, got, want)
		}
		var execErr template.ExecError
		if !errors.As(got, &execErr) {
			t.Errorf("%s: error does not unwrap to template.ExecError: %v", tmpl, got)
		}
	}
}
