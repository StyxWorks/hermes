package render

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxNesting is how deeply a value may nest before it counts as too large.
const maxNesting = 1_000

// sizer adds up an upper bound of the bytes that formatting a value will
// produce, so that the bound can be checked before anything is built. It
// stops walking a value once the bound passes max.
type sizer struct {
	n, max int
}

func (s *sizer) over() bool { return s.n > s.max }

// add adds k bytes, saturating just above max.
func (s *sizer) add(k int) {
	if s.over() || k > s.max-s.n {
		s.n = s.max + 1
		return
	}
	s.n += k
}

// spec is one fmt directive.
type spec struct {
	verb        rune
	flags       string // each flag at most once
	width, prec int
	hasPrec     bool
}

func (sp spec) has(flag byte) bool { return strings.IndexByte(sp.flags, flag) >= 0 }

func (sp spec) goSyntax() bool { return sp.verb == 'v' && sp.has('#') }

// directive returns sp as a format for one value. It writes 'z', which fmt does
// not know and so prints with the type name, for the address and type verbs and
// for ASCII verbs that would be read as part of the width or flags.
func (sp spec) directive() string {
	d := "%" + sp.flags
	if sp.width > 0 {
		d += strconv.Itoa(sp.width)
	}
	if sp.hasPrec {
		d += "." + strconv.Itoa(sp.prec)
	}
	verb := sp.verb
	if verb == 'p' || verb == 'T' || (verb < utf8.RuneSelf && !unicode.IsLetter(verb)) {
		verb = 'z'
	}
	return d + string(verb)
}

// printed adds the size of a value that is formatted in one piece, by
// formatting it.
func (s *sizer) printed(value any, sp spec) {
	if sp.width > s.max {
		s.add(sp.width)
		return
	}
	s.add(len(fmt.Sprintf(sp.directive(), value)))
}

// text adds a string, or a byte slice formatted as one. Only a precision can
// make it print shorter than it is, so a long one is not formatted without.
func (s *sizer) text(v reflect.Value, sp spec) {
	if v.Len() > s.max && (!sp.hasPrec || sp.prec > s.max) {
		s.add(s.max + 1)
		return
	}
	s.printed(v, sp)
}

// arg adds one argument of a fmt call.
func (s *sizer) arg(a any, sp spec) {
	switch {
	case a == nil:
		s.add(16 + sp.width) // "<nil>", padded for some verbs, or a marker
	case sp.verb == 'T':
		s.add(len(reflect.TypeOf(a).String()) + sp.width)
	default:
		if sp.verb == 'p' {
			s.add(24 + sp.width + sp.prec) // an address, padded
		}
		s.value(reflect.ValueOf(a), sp, 0)
	}
}

// method adds v if fmt would format it by calling one of its methods.
func (s *sizer) method(v reflect.Value, sp spec) bool {
	if !v.CanInterface() {
		return false
	}
	iface := v.Interface()
	_, calls := iface.(fmt.Formatter)
	switch iface.(type) {
	case error, fmt.Stringer:
		calls = calls || !sp.goSyntax() && strings.ContainsRune("vsxXq", sp.verb)
	}
	if _, ok := iface.(fmt.GoStringer); ok && sp.goSyntax() {
		calls = true
	}
	if calls {
		s.printed(iface, sp)
	}
	return calls
}

// value adds v formatted as sp. Width and precision apply to every element of
// a container, so each element is sized on its own.
func (s *sizer) value(v reflect.Value, sp spec, depth int) {
	switch {
	case s.over():
		return
	case depth > maxNesting:
		s.add(s.max + 1)
		return
	case !v.IsValid():
		s.add(16 + sp.width)
		return
	case s.method(v, sp):
		return
	}

	switch v.Kind() {
	case reflect.String:
		s.text(v, sp)
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		s.printed(v, sp)
	case reflect.Slice, reflect.Array:
		s.list(v, sp, depth)
	case reflect.Map:
		separator := s.enclose(v.Type(), sp)
		for it := v.MapRange(); !s.over() && it.Next(); {
			s.add(separator + 1) // and the colon
			s.value(it.Key(), sp, depth+1)
			s.value(it.Value(), sp, depth+1)
		}
	case reflect.Struct:
		separator := s.enclose(v.Type(), sp)
		names := sp.verb == 'v' && (sp.has('+') || sp.has('#'))
		for i := 0; !s.over() && i < v.NumField(); i++ {
			s.add(separator)
			if names {
				s.add(len(v.Type().Field(i).Name) + 1)
			}
			s.value(v.Field(i), sp, depth+1)
		}
	case reflect.Pointer:
		// fmt follows a pointer only at the top level, else prints the address.
		if depth == 0 && !v.IsNil() {
			switch v.Elem().Kind() {
			case reflect.Struct, reflect.Slice, reflect.Array, reflect.Map:
				s.add(1) // "&"
				s.value(v.Elem(), sp, depth+1)
				return
			}
		}
		s.address(v.Type(), sp)
	case reflect.Interface:
		switch {
		case !v.IsNil():
			s.value(v.Elem(), sp, depth+1)
		case sp.goSyntax():
			s.address(v.Type(), sp)
		default:
			s.printed(nil, sp)
		}
	default:
		s.address(v.Type(), sp)
	}
}

// address adds a value that prints as an address or nil, perhaps with its type.
// Precision zero-pads an address.
func (s *sizer) address(t reflect.Type, sp spec) {
	s.add(len(t.String()) + 32 + sp.width + sp.prec)
}

// enclose adds what surrounds the elements of a container of type t and returns
// the size of the separator between them.
func (s *sizer) enclose(t reflect.Type, sp spec) int {
	s.add(8)
	if sp.goSyntax() {
		s.add(len(t.String()))
		return 2
	}
	return 1
}

func (s *sizer) list(v reflect.Value, sp spec, depth int) {
	elem := v.Type().Elem()
	if elem.Kind() == reflect.Uint8 && elem.NumMethod() == 0 && strings.ContainsRune("sqxX", sp.verb) {
		s.text(v, sp)
		return
	}
	separator := s.enclose(v.Type(), sp)
	for i := 0; !s.over() && i < v.Len(); i++ {
		s.add(separator)
		s.value(v.Index(i), sp, depth+1)
	}
}

// format adds the result of fmt.Sprintf(format, args...). It reads the format
// the way fmt does, including "*" and explicit argument indexes.
func (s *sizer) format(format string, args []any) {
	p := formatParser{format: format, args: args}
	for !s.over() {
		literal := strings.IndexByte(format[p.i:], '%')
		if literal < 0 {
			s.add(len(format) - p.i)
			break
		}
		s.add(literal)
		p.i += literal + 1
		s.add(32) // any %!verb(...) marker this directive can produce

		sp, ok := p.directive()
		if !ok {
			break
		}
		switch {
		case sp.verb == '%', p.badIndex, p.argNum >= len(args):
		default:
			s.arg(args[p.argNum], sp)
			p.argNum++
		}
	}

	// fmt appends unused arguments unless the format used explicit indexes.
	if !p.reordered && p.argNum < len(args) {
		s.add(16)
		for _, a := range args[p.argNum:] {
			if a != nil {
				s.add(len(reflect.TypeOf(a).String()) + 3)
			}
			s.arg(a, spec{verb: 'v'})
			if s.over() {
				break
			}
		}
	}
}

// formatParser mirrors the parsing in fmt's Printf.
type formatParser struct {
	format    string
	args      []any
	i, argNum int
	reordered bool
	badIndex  bool
}

// directive parses the directive after a '%'. It reports false if the format
// ends before the verb.
func (p *formatParser) directive() (spec, bool) {
	var sp spec
	p.badIndex = false
	for ; p.i < len(p.format) && strings.IndexByte("#0+- ", p.format[p.i]) >= 0; p.i++ {
		if !sp.has(p.format[p.i]) {
			sp.flags += p.format[p.i : p.i+1]
		}
	}

	afterIndex := p.argIndex()
	if p.i < len(p.format) && p.format[p.i] == '*' {
		p.i++
		width, _ := p.intArg()
		sp.width = max(width, -width)
		afterIndex = false
	} else {
		var present bool
		sp.width, present = p.number()
		if afterIndex && present {
			p.badIndex = true
		}
	}

	if p.i+1 < len(p.format) && p.format[p.i] == '.' {
		p.i++
		if afterIndex {
			p.badIndex = true
		}
		afterIndex = p.argIndex()
		if p.i < len(p.format) && p.format[p.i] == '*' {
			p.i++
			prec, ok := p.intArg()
			sp.prec, sp.hasPrec = max(prec, 0), ok && prec >= 0
			afterIndex = false
		} else {
			sp.prec, _ = p.number()
			sp.hasPrec = true
		}
	}

	if !afterIndex {
		p.argIndex()
	}
	if p.i >= len(p.format) {
		return sp, false
	}
	verb, size := utf8.DecodeRuneInString(p.format[p.i:])
	p.i += size
	sp.verb = verb
	return sp, true
}

// fmtTooLarge is the largest width, precision or index fmt accepts.
const fmtTooLarge = 1_000_000

// number reads a decimal number, if there is one.
func (p *formatParser) number() (n int, present bool) {
	for ; p.i < len(p.format) && '0' <= p.format[p.i] && p.format[p.i] <= '9'; p.i++ {
		if n > fmtTooLarge {
			p.i = len(p.format)
			return 0, false
		}
		n = n*10 + int(p.format[p.i]-'0')
		present = true
	}
	return n, present
}

// argIndex reads an explicit argument index such as "[2]", if there is one.
func (p *formatParser) argIndex() bool {
	if p.i >= len(p.format) || p.format[p.i] != '[' {
		return false
	}
	p.reordered = true
	rest := p.format[p.i:]
	closing := strings.IndexByte(rest, ']')
	if len(rest) < 3 || closing < 0 {
		p.i++
		p.badIndex = true
		return false
	}
	inner := formatParser{format: rest[1:closing]}
	n, present := inner.number()
	p.i += closing + 1
	if !present || inner.i != closing-1 {
		p.badIndex = true
		return false
	}
	if n < 1 || n > len(p.args) {
		p.badIndex = true
		return true
	}
	p.argNum = n - 1
	return true
}

// intArg consumes the argument that a "*" refers to.
func (p *formatParser) intArg() (int, bool) {
	if p.argNum >= len(p.args) {
		return 0, false
	}
	v := reflect.ValueOf(p.args[p.argNum])
	p.argNum++
	var n int64
	switch {
	case v.CanInt():
		n = v.Int()
	case v.CanUint() && v.Uint() <= fmtTooLarge:
		n = int64(v.Uint())
	default:
		return 0, false
	}
	if n > fmtTooLarge || n < -fmtTooLarge {
		return 0, false
	}
	return int(n), true
}
