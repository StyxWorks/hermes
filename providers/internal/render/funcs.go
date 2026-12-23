package render

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"strings"
	"text/template"
	"unicode/utf8"
)

// funcs returns the "toJSON" helper and replacements for the text/template
// builtins that build strings. Each one is held to the budget: print, println
// and printf size their result before building it, and the others write into a
// buffer that stops at the limit.
func (b *budget) funcs() template.FuncMap {
	return template.FuncMap{
		"toJSON":  b.toJSON,
		"print":   b.print,
		"printf":  b.printf,
		"println": b.println,
		"html": b.escaper(func(w io.Writer, s string) {
			template.HTMLEscape(w, []byte(s))
		}),
		"js": b.escaper(func(w io.Writer, s string) {
			template.JSEscape(w, []byte(s))
		}),
		"urlquery": b.escaper(func(w io.Writer, s string) {
			_, _ = io.WriteString(w, url.QueryEscape(s)) // overflow is read from the writer
		}),
	}
}

func (b *budget) valueError() error {
	return fmt.Errorf("template value exceeds maximum limit of %d bytes", b.value)
}

func (b *budget) totalError() error {
	return fmt.Errorf("template values exceed maximum total of %d bytes", b.total)
}

// reserve checks that a result of at most size bytes fits the budget.
func (b *budget) reserve(size int) error {
	switch {
	case size > b.value:
		return b.valueError()
	case size > b.total-b.usedTotal:
		return b.totalError()
	}
	return b.checkTime()
}

// charge checks the size of a built result, which covers methods that return
// more when called again, and counts it against the total budget.
func (b *budget) charge(s string) (string, error) {
	if len(s) > b.value {
		return "", b.valueError()
	}
	b.usedTotal += len(s)
	if b.usedTotal > b.total {
		return "", b.totalError()
	}
	return s, nil
}

// toJSON returns v as json.Marshal would encode it.
func (b *budget) toJSON(v any) (string, error) {
	if err := b.checkTime(); err != nil {
		return "", err
	}
	out := limitedBuffer{max: b.value}
	err := jsonv2.MarshalWrite(&out, v, json.DefaultOptionsV1())
	switch {
	case out.overflow:
		return "", b.valueError()
	case err != nil:
		return "", nil // a value JSON cannot encode renders as ""
	}
	return b.charge(out.String())
}

func (b *budget) print(args ...any) (string, error) {
	if err := b.reserveArgs(args); err != nil {
		return "", err
	}
	return b.charge(fmt.Sprint(args...))
}

func (b *budget) println(args ...any) (string, error) {
	if err := b.reserveArgs(args); err != nil {
		return "", err
	}
	return b.charge(fmt.Sprintln(args...))
}

func (b *budget) printf(format string, args ...any) (string, error) {
	size := sizer{max: b.value}
	size.format(format, args)
	if err := b.reserve(size.n); err != nil {
		return "", err
	}
	return b.charge(fmt.Sprintf(format, args...))
}

// reserveArgs reserves room for fmt.Sprint or fmt.Sprintln of args.
func (b *budget) reserveArgs(args []any) error {
	size := sizer{max: b.value}
	size.add(1) // newline
	for _, arg := range args {
		size.add(1) // separating space
		size.arg(arg, spec{verb: 'v'})
		if size.over() {
			break
		}
	}
	return b.reserve(size.n)
}

// escapeChunk is how much input the escapers handle at a time.
const escapeChunk = 4096

// escaper returns the bounded form of a text/template escaping builtin.
func (b *budget) escaper(escape func(io.Writer, string)) func(...any) (string, error) {
	return func(args ...any) (string, error) {
		s, err := b.argString(args)
		if err != nil {
			return "", err
		}
		if err := b.checkTime(); err != nil {
			return "", err
		}
		out := limitedBuffer{max: b.value}
		for len(s) > 0 && !out.overflow {
			n := chunkLen(s)
			escape(&out, s[:n])
			s = s[n:]
		}
		if out.overflow {
			return "", b.valueError()
		}
		return b.charge(out.String())
	}
}

// chunkLen returns the length of the next piece of s to escape, ending it
// before the start of a rune so that no rune is split.
func chunkLen(s string) int {
	if len(s) <= escapeChunk {
		return len(s)
	}
	for n := escapeChunk; n > escapeChunk-utf8.UTFMax; n-- {
		if utf8.RuneStart(s[n]) {
			return n
		}
	}
	return escapeChunk
}

// argString turns an escaper's arguments into one string the way
// text/template's own escapers do.
func (b *budget) argString(args []any) (string, error) {
	if len(args) == 1 {
		if s, ok := args[0].(string); ok {
			return s, nil
		}
	}
	for i, arg := range args {
		if v, ok := printableValue(reflect.ValueOf(arg)); ok {
			args[i] = v
		}
	}
	if err := b.reserveArgs(args); err != nil {
		return "", err
	}
	return fmt.Sprint(args...), nil
}

// printableValue mirrors the unexported text/template function of that name,
// including taking the address again after following pointers.
func printableValue(v reflect.Value) (any, bool) {
	if v.Kind() == reflect.Pointer {
		for (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) && !v.IsNil() {
			v = v.Elem()
		}
	}
	if !v.IsValid() {
		return "<no value>", true
	}
	if !printsItself(v.Type()) {
		switch {
		case v.CanAddr() && printsItself(reflect.PointerTo(v.Type())):
			v = v.Addr()
		case v.Kind() == reflect.Chan || v.Kind() == reflect.Func:
			return nil, false
		}
	}
	return v.Interface(), true
}

func printsItself(t reflect.Type) bool {
	return t.Implements(reflect.TypeFor[error]()) || t.Implements(reflect.TypeFor[fmt.Stringer]())
}

var errBufferFull = errors.New("buffer limit reached")

// limitedBuffer collects writes up to max bytes and refuses the rest.
type limitedBuffer struct {
	buf      strings.Builder
	max      int
	overflow bool
}

// Write implements io.Writer.
func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.overflow || len(p) > l.max-l.buf.Len() {
		l.overflow = true
		return 0, errBufferFull
	}
	return l.buf.Write(p)
}

// String returns what has been written.
func (l *limitedBuffer) String() string { return l.buf.String() }
