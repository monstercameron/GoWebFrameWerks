//go:build fwdev

package devtools

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/fwlog"
)

// fieldKind is the type tag a Field carries so that formatting and conditions never
// need reflection.
type fieldKind uint8

const (
	kindInt fieldKind = iota
	kindFloat
	kindBool
	kindStr
	kindAny
)

func (k fieldKind) String() string {
	switch k {
	case kindInt:
		return "int"
	case kindFloat:
		return "float"
	case kindBool:
		return "bool"
	case kindStr:
		return "string"
	default:
		return "any"
	}
}

// Field is one named value passed to Break or Probe. Build one with Int, Str, Bool,
// Float or Any; the zero Field has no key and is ignored.
type Field struct {
	key  string
	kind fieldKind
	i    int64
	f    float64
	s    string
	a    any
}

// Int builds an integer Field.
func Int(key string, v int) Field { return Field{key: key, kind: kindInt, i: int64(v)} }

// Str builds a string Field.
func Str(key, v string) Field { return Field{key: key, kind: kindStr, s: v} }

// Bool builds a boolean Field.
func Bool(key string, v bool) Field {
	f := Field{key: key, kind: kindBool}
	if v {
		f.i = 1
	}
	return f
}

// Float builds a floating-point Field.
func Float(key string, v float64) Field { return Field{key: key, kind: kindFloat, f: v} }

// Any builds a Field from a value of any type. It formats only without reflection, so
// it understands nil, strings, booleans, every integer and float type, error values,
// values with a String() string method (such as time.Duration) and []string, []int and
// []float64 slices. Any other type is shown as "(unsupported type)": pass its parts as
// separate Int, Str, Bool or Float fields instead.
func Any(key string, v any) Field { return Field{key: key, kind: kindAny, a: v} }

// formatField renders one Field as a redacted, length-bounded FieldValue.
func formatField(f Field) FieldValue {
	var s string
	switch f.kind {
	case kindInt:
		s = strconv.FormatInt(f.i, 10)
	case kindFloat:
		s = strconv.FormatFloat(f.f, 'g', -1, 64)
	case kindBool:
		s = strconv.FormatBool(f.i != 0)
	case kindStr:
		s = f.s
	default:
		s = formatAny(f.a)
	}
	return FieldValue{Key: f.key, Kind: f.kind.String(), Value: boundValue(fwlog.RedactValue(f.key, s))}
}

// formatFields renders at most MaxSnapshotFields fields, skipping keyless ones.
func formatFields(kv []Field) []FieldValue {
	if len(kv) == 0 {
		return nil
	}
	n := len(kv)
	if n > MaxSnapshotFields {
		n = MaxSnapshotFields
	}
	out := make([]FieldValue, 0, n)
	for _, f := range kv {
		if f.key == "" {
			continue
		}
		out = append(out, formatField(f))
		if len(out) == n {
			break
		}
	}
	return out
}

// boundValue cuts s to MaxFieldValueBytes without splitting a UTF-8 sequence.
func boundValue(s string) string {
	if len(s) <= MaxFieldValueBytes {
		return s
	}
	cut := MaxFieldValueBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// stringer is the one method set formatAny calls on a user value, other than Error.
type stringer interface{ String() string }

// formatAny formats the narrow set of types documented on Any. A panic inside a user
// String or Error method is contained: debug tooling must never take the page down.
func formatAny(v any) (s string) {
	defer func() {
		if recover() != nil {
			s = "(panic while formatting)"
		}
	}()
	switch x := v.(type) {
	case nil:
		return "nil"
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.FormatInt(int64(x), 10)
	case int8:
		return strconv.FormatInt(int64(x), 10)
	case int16:
		return strconv.FormatInt(int64(x), 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint:
		return strconv.FormatUint(uint64(x), 10)
	case uint8:
		return strconv.FormatUint(uint64(x), 10)
	case uint16:
		return strconv.FormatUint(uint64(x), 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case error:
		return x.Error()
	case stringer:
		return x.String()
	case []string:
		return "[" + strings.Join(x, ",") + "]"
	case []int:
		var b strings.Builder
		b.WriteByte('[')
		for i, n := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.Itoa(n))
			if b.Len() > MaxFieldValueBytes {
				break
			}
		}
		b.WriteByte(']')
		return b.String()
	case []float64:
		var b strings.Builder
		b.WriteByte('[')
		for i, n := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.FormatFloat(n, 'g', -1, 64))
			if b.Len() > MaxFieldValueBytes {
				break
			}
		}
		b.WriteByte(']')
		return b.String()
	default:
		return "(unsupported type)"
	}
}
