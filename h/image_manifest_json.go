package h

import (
	"errors"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// The fw-images.json reader is a small RFC 8259 parser. It exists because the
// client Wasm core may not import encoding/json, and it returns plain Go values:
// jsonObject, []any, string, bool, jsonNumber or nil.

const jsonMaxDepth = 64

type jsonMember struct {
	key   string
	value any
}

// jsonObject keeps members in document order. Manifests are small, so a
// linear lookup beats building a map.
type jsonObject []jsonMember

type jsonNumber string

func (o jsonObject) get(key string) any {
	for _, m := range o {
		if m.key == key {
			return m.value
		}
	}
	return nil
}

func (o jsonObject) stringField(key string) (string, bool) {
	s, ok := o.get(key).(string)
	return s, ok
}

func (o jsonObject) boolField(key string) bool {
	b, _ := o.get(key).(bool)
	return b
}

// intField returns an integer-valued number. A fractional or exponent form is
// rejected, because a pixel size or byte count is never fractional.
func (o jsonObject) intField(key string) (int64, bool) {
	n, ok := o.get(key).(jsonNumber)
	if !ok {
		return 0, false
	}
	return parseJSONInt(string(n))
}

// parseJSONInt parses an optional minus sign and decimal digits. It is written
// by hand because strconv's error type would link its Unicode tables into
// every client.
func parseJSONInt(s string) (int64, bool) {
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if s == "" || len(s) > 18 {
		return 0, false
	}
	var v int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int64(c-'0')
	}
	if neg {
		v = -v
	}
	return v, true
}

var errJSONSyntax = errors.New("json syntax error")

type jsonReader struct {
	b     []byte
	i     int
	depth int
}

func parseJSONDocument(data []byte) (any, error) {
	if !utf8.Valid(data) {
		return nil, errJSONSyntax
	}
	r := jsonReader{b: data}
	v, err := r.value()
	if err != nil {
		return nil, err
	}
	r.skipSpace()
	if r.i != len(r.b) {
		return nil, errJSONSyntax
	}
	return v, nil
}

func (r *jsonReader) skipSpace() {
	for r.i < len(r.b) {
		switch r.b[r.i] {
		case ' ', '\t', '\n', '\r':
			r.i++
		default:
			return
		}
	}
}

func (r *jsonReader) value() (any, error) {
	r.skipSpace()
	if r.i >= len(r.b) {
		return nil, errJSONSyntax
	}
	switch c := r.b[r.i]; {
	case c == '{':
		return r.object()
	case c == '[':
		return r.array()
	case c == '"':
		return r.str()
	case c == '-' || (c >= '0' && c <= '9'):
		return r.number()
	case c == 't':
		return true, r.literal("true")
	case c == 'f':
		return false, r.literal("false")
	case c == 'n':
		return nil, r.literal("null")
	}
	return nil, errJSONSyntax
}

func (r *jsonReader) literal(word string) error {
	if len(r.b)-r.i < len(word) || string(r.b[r.i:r.i+len(word)]) != word {
		return errJSONSyntax
	}
	r.i += len(word)
	return nil
}

func (r *jsonReader) enter() error {
	r.depth++
	if r.depth > jsonMaxDepth {
		return errJSONSyntax
	}
	return nil
}

func (r *jsonReader) object() (jsonObject, error) {
	if err := r.enter(); err != nil {
		return nil, err
	}
	defer func() { r.depth-- }()
	r.i++ // '{'
	obj := jsonObject{}
	r.skipSpace()
	if r.i < len(r.b) && r.b[r.i] == '}' {
		r.i++
		return obj, nil
	}
	for {
		r.skipSpace()
		if r.i >= len(r.b) || r.b[r.i] != '"' {
			return nil, errJSONSyntax
		}
		key, err := r.str()
		if err != nil {
			return nil, err
		}
		r.skipSpace()
		if r.i >= len(r.b) || r.b[r.i] != ':' {
			return nil, errJSONSyntax
		}
		r.i++
		v, err := r.value()
		if err != nil {
			return nil, err
		}
		obj = append(obj, jsonMember{key: key, value: v})
		r.skipSpace()
		if r.i >= len(r.b) {
			return nil, errJSONSyntax
		}
		switch r.b[r.i] {
		case ',':
			r.i++
		case '}':
			r.i++
			return obj, nil
		default:
			return nil, errJSONSyntax
		}
	}
}

func (r *jsonReader) array() ([]any, error) {
	if err := r.enter(); err != nil {
		return nil, err
	}
	defer func() { r.depth-- }()
	r.i++ // '['
	arr := []any{}
	r.skipSpace()
	if r.i < len(r.b) && r.b[r.i] == ']' {
		r.i++
		return arr, nil
	}
	for {
		v, err := r.value()
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)
		r.skipSpace()
		if r.i >= len(r.b) {
			return nil, errJSONSyntax
		}
		switch r.b[r.i] {
		case ',':
			r.i++
		case ']':
			r.i++
			return arr, nil
		default:
			return nil, errJSONSyntax
		}
	}
}

// str reads a string token starting at the opening quote.
func (r *jsonReader) str() (string, error) {
	r.i++ // opening quote
	var sb strings.Builder
	for r.i < len(r.b) {
		c := r.b[r.i]
		switch {
		case c == '"':
			r.i++
			return sb.String(), nil
		case c < 0x20:
			return "", errJSONSyntax
		case c != '\\':
			sb.WriteByte(c)
			r.i++
			continue
		}
		if r.i+1 >= len(r.b) {
			return "", errJSONSyntax
		}
		esc := r.b[r.i+1]
		r.i += 2
		switch esc {
		case '"', '\\', '/':
			sb.WriteByte(esc)
		case 'b':
			sb.WriteByte('\b')
		case 'f':
			sb.WriteByte('\f')
		case 'n':
			sb.WriteByte('\n')
		case 'r':
			sb.WriteByte('\r')
		case 't':
			sb.WriteByte('\t')
		case 'u':
			cp, err := r.hex4()
			if err != nil {
				return "", err
			}
			if utf16.IsSurrogate(rune(cp)) {
				cp = r.pairSurrogate(cp)
			}
			sb.WriteRune(rune(cp))
		default:
			return "", errJSONSyntax
		}
	}
	return "", errJSONSyntax
}

// pairSurrogate reads the low half of a \u surrogate pair after a high half.
// A lone surrogate becomes U+FFFD.
func (r *jsonReader) pairSurrogate(hi rune) rune {
	if hi >= 0xdc00 || r.i+6 > len(r.b) || r.b[r.i] != '\\' || r.b[r.i+1] != 'u' {
		return utf8.RuneError
	}
	save := r.i
	r.i += 2
	lo, err := r.hex4()
	if err != nil || lo < 0xdc00 || lo > 0xdfff {
		r.i = save
		return utf8.RuneError
	}
	return utf16.DecodeRune(hi, rune(lo))
}

func (r *jsonReader) hex4() (rune, error) {
	if r.i+4 > len(r.b) {
		return 0, errJSONSyntax
	}
	var v rune
	for _, c := range r.b[r.i : r.i+4] {
		var d byte
		switch {
		case c >= '0' && c <= '9':
			d = c - '0'
		case c >= 'a' && c <= 'f':
			d = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			d = c - 'A' + 10
		default:
			return 0, errJSONSyntax
		}
		v = v<<4 | rune(d)
	}
	r.i += 4
	return v, nil
}

func (r *jsonReader) number() (jsonNumber, error) {
	start := r.i
	if r.b[r.i] == '-' {
		r.i++
	}
	digits := r.i
	for r.i < len(r.b) && r.b[r.i] >= '0' && r.b[r.i] <= '9' {
		r.i++
	}
	if r.i == digits || (r.b[digits] == '0' && r.i-digits > 1) {
		return "", errJSONSyntax
	}
	// Fraction and exponent are scanned so the document stays valid JSON, then
	// kept as text: intField will reject them.
	if r.i < len(r.b) && r.b[r.i] == '.' {
		r.i++
		frac := r.i
		for r.i < len(r.b) && r.b[r.i] >= '0' && r.b[r.i] <= '9' {
			r.i++
		}
		if r.i == frac {
			return "", errJSONSyntax
		}
	}
	if r.i < len(r.b) && (r.b[r.i] == 'e' || r.b[r.i] == 'E') {
		r.i++
		if r.i < len(r.b) && (r.b[r.i] == '+' || r.b[r.i] == '-') {
			r.i++
		}
		exp := r.i
		for r.i < len(r.b) && r.b[r.i] >= '0' && r.b[r.i] <= '9' {
			r.i++
		}
		if r.i == exp {
			return "", errJSONSyntax
		}
	}
	return jsonNumber(r.b[start:r.i]), nil
}
