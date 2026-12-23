package render

import (
	"testing"
	"time"

	notify "github.com/styxworks/hermes"
)

type goldenStruct struct {
	Name  string
	Count int
}

// TestRenderGolden pins the exact output of ordinary templates.
func TestRenderGolden(t *testing.T) {
	full := TemplateData(notify.Message{
		Title:     "Disk <full>",
		Body:      "line1\nline2 \"q\" & more é",
		EventType: "disk",
		Timestamp: time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		Data: map[string]any{
			"list":   []any{"a", "b", "c"},
			"map":    map[string]any{"z": 1, "a": 2},
			"num":    42,
			"ratio":  3.14159,
			"ok":     true,
			"none":   nil,
			"bytes":  []byte("hi"),
			"struct": goldenStruct{Name: "n", Count: 3},
			"ptr":    &goldenStruct{Name: "p", Count: 4},
			"dur":    90 * time.Second,
		},
	})
	empty := TemplateData(notify.Message{Timestamp: time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)})

	const body = `"line1\nline2 \"q\" \u0026 more é"`
	const title = `"Disk \u003cfull\u003e"`
	const stamp = `"2024-01-02T03:04:05Z"`
	const data = `{"bytes":"aGk=","dur":90000000000,"list":["a","b","c"],"map":{"a":2,"z":1},"none":null,"num":42,"ok":true,` +
		`"ptr":{"Name":"p","Count":4},"ratio":3.14159,"struct":{"Name":"n","Count":3}}`

	tests := []struct {
		name string
		tmpl string
		data any
		want string
	}{
		{"minimal", MinimalTemplate, full,
			`{"message": ` + body + `, "title": ` + title + `, "time": ` + stamp + `, "event": "disk"}`},
		{"detailed", DetailedTemplate, full,
			`{"title": ` + title + `, "message": ` + body + `, "time": ` + stamp + `, "event": "disk", "data": ` + data + `}`},
		{"detailed without data", DetailedTemplate, empty,
			`{"title": "", "message": "", "time": ` + stamp + `, "event": "", "data": null}`},
		{"pinglet detailed", `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}{{if .Data}}, "data": {{toJSON .Data}}{{end}}}`, full,
			`{"message": ` + body + `, "title": ` + title + `, "data": ` + data + `}`},
		{"apprise minimal", `{"body": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`, empty,
			`{"body": ""}`},
		{"notifiarr minimal", `{"discord": {"text": {"description": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}}}`, full,
			`{"discord": {"text": {"description": ` + body + `, "title": ` + title + `}}}`},
		{"range list", `{{range $i, $v := .Data.list}}{{if $i}},{{end}}{{$i}}={{$v}}{{end}}`, full, `0=a,1=b,2=c`},
		{"range map", `{{range $k, $v := .Data.map}}{{$k}}:{{$v}};{{end}}`, full, `a:2;z:1;`},
		{"range int", `{{range 3}}{{.}}{{end}}`, full, `012`},
		{"range else", `{{range .Data.none}}x{{else}}empty{{end}}`, full, `empty`},
		{"break and continue", `{{range .Data.list}}{{if eq . "a"}}{{continue}}{{end}}{{if eq . "c"}}{{break}}{{end}}{{.}}{{end}}!`, full, `b!`},
		{"nested range", `{{range $a := .Data.list}}{{range 2}}{{$a}}{{.}} {{end}}{{end}}`, full, `a0 a1 b0 b1 c0 c1 `},
		{"with else", `{{with .Data.none}}x{{else with .Title}}{{.}}{{end}}`, full, `Disk <full>`},
		{"if else chain", `{{if .Data.none}}a{{else if .Data.ok}}b{{else}}c{{end}}`, full, `b`},
		{"define and template", `{{define "row"}}[{{.}}]{{end}}{{range .Data.list}}{{template "row" .}}{{end}}`, full, `[a][b][c]`},
		{"block", `{{block "b" .Title}}<{{.}}>{{end}}`, full, `<Disk <full>>`},
		{"empty define", `{{define "e"}}{{end}}a{{template "e"}}b`, full, `ab`},
		{"small recursion", `{{define "r"}}{{if lt (len .) 4}}{{.}};{{template "r" (print . "x")}}{{end}}{{end}}{{template "r" ""}}`, full, `;x;xx;xxx;`},
		{"variables", `{{$x := "a"}}{{range .Data.list}}{{$x = print $x .}}{{end}}{{$x}}`, full, `aabc`},
		{"index len slice", `{{index .Data.list 1}} {{index .Data.map "z"}} {{len .Data.list}} {{slice .Title 0 4}}`, full, `b 1 3 Disk`},
		{"logic", `{{and 1 0}} {{or 0 "y"}} {{not true}} {{eq .Data.num 1 42}} {{ne 1 2}} {{le 1 1}} {{gt 2 1}} {{ge 1 2}}`, full,
			`0 y false true true true true false`},
		{"print", `{{print}}|{{print "a" "b" 1 2 "c" 3}}|{{print .Data.none}}|{{print .Data.list .Data.map}}`, full,
			`|ab1 2c3|<nil>|[a b c] map[a:2 z:1]`},
		{"println", `{{println "a" 1 .Data.ok}}{{println}}`, full, "a 1 true\n\n"},
		{"printf basics", `{{printf "%s=%d %5.2f|%-4s|%04d %t %%" "k" 7 .Data.ratio "ab" 9 .Data.ok}}`, full,
			`k=7  3.14|ab  |0009 true %`},
		{"printf star and index", `{{printf "%*d|%-*d|%.*f|%[1]d %[1]d" 4 7 4 8 2 .Data.ratio}}`, full,
			`   7|8   |3.14|4 4`},
		{"printf truncation", `{{printf "%.3s|%.10s|%8.2s|" "abcdef" "abc" "xyz"}}`, full, `abc|abc|      xy|`},
		{"printf quoting", `{{printf "%q %x % X %#x %+q" "a\"é" "hi" "hi" "hi" "é"}}`, full,
			`"a\"é" 6869 68 69 0x6869 "\u00e9"`},
		{"printf containers", `{{printf "%v %+v %v %s" .Data.map .Data.struct .Data.ptr .Data.bytes}}`, full,
			`map[a:2 z:1] {Name:n Count:3} &{p 4} hi`},
		{"printf go syntax", `{{printf "%#v %T" .Data.list .Data.num}}`, full, `[]interface {}{"a", "b", "c"} int`},
		{"printf stringer", `{{printf "%v %s %d" .Data.dur .Data.dur .Data.dur}} {{.Data.dur}} {{.Data.dur.Seconds}}`, full,
			`1m30s 1m30s 90000000000 1m30s 90`},
		{"printf malformed", `{{printf "%d %d" 1}}|{{printf "%d" 1 2}}|{{printf "%!" }}|{{printf "%[9]d" 1}}|{{printf "%"}}`, full,
			`1 %!d(MISSING)|1%!(EXTRA int=2)|%!!(MISSING)|%!d(BADINDEX)|%!(NOVERB)`},
		{"pipeline to printf", `{{.Title | printf "%s!"}}`, full, `Disk <full>!`},
		{"ntfy truncation", `{"message": {{toJSON (printf "%.5s" .Message)}}}`, full, `{"message": "line1"}`},
		{"html", `{{html .Title}}|{{html "a" 1 .Data.none}}|{{html .Data.ptr}}|{{html "'\"&\x00"}}`, full,
			"Disk &lt;full&gt;|a1&lt;no value&gt;|{p 4}|&#39;&#34;&amp;\uFFFD"},
		{"js", `{{js .Title}}|{{js "a'=\n\u2028é"}}|{{js 1 2}}`, full,
			`Disk \u003Cfull\u003E|a\'\u003D\u000A\u2028é|1 2`},
		{"urlquery", `{{urlquery "a b&c/é~-_."}}|{{urlquery "x" 1}}`, full, `a+b%26c%2F%C3%A9~-_.|x1`},
		{"toJSON values", `{{toJSON nil}} {{toJSON 1.5}} {{toJSON "<\u2028>"}} {{toJSON .Data.struct}} {{toJSON (toJSON "a")}}`, full,
			`null 1.5 "\u003c\u2028\u003e" {"Name":"n","Count":3} "\"a\""`},
		{"direct values", `{{.Data.num}} {{.Data.ok}} {{.Data.ratio}} {{.Data.list}} {{.Data.missing}}`, full,
			`42 true 3.14159 [a b c] <no value>`},
		{"trim markers and comments", "a {{- /* c */ -}} b", full, `ab`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Render(tt.tmpl, tt.data)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("output mismatch\n got: %q\nwant: %q", got, tt.want)
			}
		})
	}
}
