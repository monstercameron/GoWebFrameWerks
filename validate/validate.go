// Package validate provides zero-reflection, client-and-server shared typed
// validation schemas and reactive form state management.
package validate

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unsafe"
)

// Errors maps field names to validation error messages.
type Errors map[string]string

// HasErrors reports whether any field has a validation error.
func (e Errors) HasErrors() bool {
	return len(e) > 0
}

// FieldErrors returns the underlying map, satisfying structural RPC error interfaces.
func (e Errors) FieldErrors() map[string]string {
	return e
}

// Error implements the error interface with deterministic key ordering.
func (e Errors) Error() string {
	if len(e) == 0 {
		return ""
	}
	keys := make([]string, 0, len(e))
	for k := range e {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(e[k])
	}
	return b.String()
}

// Ordered constrains numeric types supported by Range.
type Ordered interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64
}

// FieldRule validates a single typed field value, returning "" when valid or an
// error message when invalid.
type FieldRule[F any] func(val F) string

// Rule validates one field on a struct/value of type T.
type Rule[T any] struct {
	name           string
	validateTyped  func(v T) string
	validateString func(s string) string
	validateCross  func(val string, lookup func(field string) string) string
	initialString  func(v T) string
}

// Field binds one or more FieldRules to a named field extracted by get.
//
// F may be string, bool, or a predeclared integer or float type (int, int8,
// int16, int32, int64, uint, uint8, uint16, uint32, uint64, uintptr, float32,
// float64). Field cannot recognise named types such as `type Age int`; use
// NumberField for those. For any other F the form cannot parse typed input and
// reports "invalid value" on Form.Validate; Schema.Validate is unaffected.
func Field[T any, F any](name string, get func(T) F, rules ...FieldRule[F]) Rule[T] {
	return newFieldRule(name, get, rules, parseFieldString[F], formatFieldValue[F])
}

// NumberField binds one or more FieldRules to a numeric field of any integer or
// float type, including named types such as `type Age int` that Field cannot
// recognise. Parsing uses the Ordered constraint and needs no reflection.
// Input is rejected (not truncated) when it does not fit the field's type.
func NumberField[T any, N Ordered](name string, get func(T) N, rules ...FieldRule[N]) Rule[T] {
	return newFieldRule(name, get, rules, parseNumber[N], formatNumber[N])
}

func newFieldRule[T any, F any](
	name string,
	get func(T) F,
	rules []FieldRule[F],
	parse func(string) (F, bool),
	format func(F) string,
) Rule[T] {
	return Rule[T]{
		name: name,
		validateTyped: func(v T) string {
			if get == nil {
				return ""
			}
			fv := get(v)
			for _, r := range rules {
				if r == nil {
					continue
				}
				if msg := r(fv); msg != "" {
					return msg
				}
			}
			return ""
		},
		validateString: func(s string) string {
			fv, ok := parse(s)
			if !ok {
				return "invalid value"
			}
			for _, r := range rules {
				if r == nil {
					continue
				}
				if msg := r(fv); msg != "" {
					return msg
				}
			}
			return ""
		},
		initialString: func(v T) string {
			if get == nil {
				return ""
			}
			return format(get(v))
		},
	}
}

// formatFieldValue renders v for Form.Value. The work lives in the non-generic
// formatFieldAny so each field type does not instantiate its own copy of the
// per-type switch, which would be linked into every Wasm bundle that uses Field.
func formatFieldValue[F any](v F) string {
	return formatFieldAny(any(v))
}

// formatFieldAny renders a string, bool, or predeclared numeric value. Any other
// dynamic type renders as "".
func formatFieldAny(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return formatNumberBits(uint64(int64(x)), numSigned, strconv.IntSize)
	case int8:
		return formatNumberBits(uint64(int64(x)), numSigned, 8)
	case int16:
		return formatNumberBits(uint64(int64(x)), numSigned, 16)
	case int32:
		return formatNumberBits(uint64(int64(x)), numSigned, 32)
	case int64:
		return formatNumberBits(uint64(x), numSigned, 64)
	case uint:
		return formatNumberBits(uint64(x), numUnsigned, strconv.IntSize)
	case uint8:
		return formatNumberBits(uint64(x), numUnsigned, 8)
	case uint16:
		return formatNumberBits(uint64(x), numUnsigned, 16)
	case uint32:
		return formatNumberBits(uint64(x), numUnsigned, 32)
	case uint64:
		return formatNumberBits(x, numUnsigned, 64)
	case uintptr:
		return formatNumberBits(uint64(x), numUnsigned, int(unsafe.Sizeof(x))*8)
	case float32:
		return formatNumberBits(math.Float64bits(float64(x)), numFloat, 32)
	case float64:
		return formatNumberBits(math.Float64bits(x), numFloat, 64)
	}
	return ""
}

// parseFieldString parses form input into F. The type switch runs once in the
// non-generic parseFieldInto, so the generic layer stays a thin wrapper and no
// per-type copy of the parser is linked.
func parseFieldString[F any](s string) (F, bool) {
	var v F
	if !parseFieldInto(s, &v) {
		var zero F
		return zero, false
	}
	return v, true
}

// parseFieldInto parses s and stores the result through dst, a pointer to a
// string, bool, or predeclared numeric type. It reports false when s is invalid
// or dst points to any other type.
func parseFieldInto(s string, dst any) bool {
	switch p := dst.(type) {
	case *string:
		*p = s
		return true
	case *bool:
		b, err := strconv.ParseBool(strings.TrimSpace(s))
		*p = b
		return err == nil
	case *int:
		n, ok := parseNumberBits(s, numSigned, strconv.IntSize)
		*p = int(int64(n))
		return ok
	case *int8:
		n, ok := parseNumberBits(s, numSigned, 8)
		*p = int8(int64(n))
		return ok
	case *int16:
		n, ok := parseNumberBits(s, numSigned, 16)
		*p = int16(int64(n))
		return ok
	case *int32:
		n, ok := parseNumberBits(s, numSigned, 32)
		*p = int32(int64(n))
		return ok
	case *int64:
		n, ok := parseNumberBits(s, numSigned, 64)
		*p = int64(n)
		return ok
	case *uint:
		n, ok := parseNumberBits(s, numUnsigned, strconv.IntSize)
		*p = uint(n)
		return ok
	case *uint8:
		n, ok := parseNumberBits(s, numUnsigned, 8)
		*p = uint8(n)
		return ok
	case *uint16:
		n, ok := parseNumberBits(s, numUnsigned, 16)
		*p = uint16(n)
		return ok
	case *uint32:
		n, ok := parseNumberBits(s, numUnsigned, 32)
		*p = uint32(n)
		return ok
	case *uint64:
		n, ok := parseNumberBits(s, numUnsigned, 64)
		*p = n
		return ok
	case *uintptr:
		n, ok := parseNumberBits(s, numUnsigned, int(unsafe.Sizeof(*p))*8)
		*p = uintptr(n)
		return ok
	case *float32:
		n, ok := parseNumberBits(s, numFloat, 32)
		*p = float32(math.Float64frombits(n))
		return ok
	case *float64:
		n, ok := parseNumberBits(s, numFloat, 64)
		*p = math.Float64frombits(n)
		return ok
	}
	return false
}

// numClass is the representation family of a numeric type.
type numClass uint8

const (
	numFloat numClass = iota
	numSigned
	numUnsigned
)

// numberClass reports N's representation family and size in bits. Integer
// division truncates to zero while float division does not, and unsigned
// subtraction wraps around to a large positive value.
func numberClass[N Ordered]() (numClass, int) {
	var zero N
	bits := int(unsafe.Sizeof(zero)) * 8
	switch {
	case N(1)/N(2) != 0:
		return numFloat, bits
	case N(0)-N(1) < N(0):
		return numSigned, bits
	default:
		return numUnsigned, bits
	}
}

// numberFromBits converts the common representation used by parseNumberBits to N.
func numberFromBits[N Ordered](u uint64, class numClass) N {
	switch class {
	case numFloat:
		return N(math.Float64frombits(u))
	case numSigned:
		return N(int64(u))
	default:
		return N(u)
	}
}

// numberToBits converts n to the common representation: float64 bits for
// floats, the sign-extended value for signed integers, and the value for
// unsigned integers.
func numberToBits[N Ordered](n N, class numClass) uint64 {
	switch class {
	case numFloat:
		return math.Float64bits(float64(n))
	case numSigned:
		return uint64(int64(n))
	default:
		return uint64(n)
	}
}

// formatNumber renders n in decimal, using the shortest representation that
// round-trips through its own bit size.
func formatNumber[N Ordered](n N) string {
	class, bits := numberClass[N]()
	return formatNumberBits(numberToBits(n, class), class, bits)
}

// parseNumber parses decimal input into N. Integers are rejected when they do
// not fit N exactly, and floats when they overflow N. NaN and Inf are parsed
// and left to the field's rules, which reject them with their own message.
func parseNumber[N Ordered](s string) (N, bool) {
	class, bits := numberClass[N]()
	u, ok := parseNumberBits(s, class, bits)
	if !ok {
		var zero N
		return zero, false
	}
	return numberFromBits[N](u, class), true
}

// formatNumberBits is the non-generic core of formatNumber. A float of 32 bits
// is formatted at float32 precision.
func formatNumberBits(u uint64, class numClass, bits int) string {
	switch class {
	case numFloat:
		size := 64
		if bits == 32 {
			size = 32
		}
		return strconv.FormatFloat(math.Float64frombits(u), 'g', -1, size)
	case numSigned:
		return strconv.FormatInt(int64(u), 10)
	default:
		return strconv.FormatUint(u, 10)
	}
}

// parseNumberBits is the non-generic core shared by every numeric type. It
// returns the parsed value in the common representation of numberToBits.
func parseNumberBits(s string, class numClass, bits int) (uint64, bool) {
	s = strings.TrimSpace(s)
	switch class {
	case numFloat:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false
		}
		if bits == 32 {
			f32 := float32(f)
			if math.IsInf(float64(f32), 0) && !math.IsInf(f, 0) {
				return 0, false
			}
			f = float64(f32)
		}
		return math.Float64bits(f), true
	case numSigned:
		v, err := strconv.ParseInt(s, 10, bits)
		if err != nil {
			return 0, false
		}
		return uint64(v), true
	default:
		u, err := strconv.ParseUint(s, 10, bits)
		if err != nil {
			return 0, false
		}
		return u, true
	}
}
