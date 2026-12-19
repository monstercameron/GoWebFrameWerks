package validate

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"unsafe"
)

// The bugfixSiteSizeOld* functions are the generic implementations that shipped
// in v1.5.9. They are kept here as the reference for the non-generic numeric core.

func bugfixSiteSizeOldIsFloat[N Ordered](_ N) bool  { return N(1)/N(2) != 0 }
func bugfixSiteSizeOldIsSigned[N Ordered](_ N) bool { return N(0)-N(1) < N(0) }

func bugfixSiteSizeOldFormat[N Ordered](n N) string {
	if bugfixSiteSizeOldIsFloat(n) {
		bits := 64
		if unsafe.Sizeof(n) == 4 {
			bits = 32
		}
		return strconv.FormatFloat(float64(n), 'g', -1, bits)
	}
	if bugfixSiteSizeOldIsSigned(n) {
		return strconv.FormatInt(int64(n), 10)
	}
	return strconv.FormatUint(uint64(n), 10)
}

func bugfixSiteSizeOldParse[N Ordered](s string) (N, bool) {
	var zero N
	s = strings.TrimSpace(s)
	if bugfixSiteSizeOldIsFloat(zero) {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return zero, false
		}
		n := N(f)
		if math.IsInf(float64(n), 0) && !math.IsInf(f, 0) {
			return zero, false
		}
		return n, true
	}
	if bugfixSiteSizeOldIsSigned(zero) {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return zero, false
		}
		n := N(v)
		if int64(n) != v {
			return zero, false
		}
		return n, true
	}
	u, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return zero, false
	}
	n := N(u)
	if uint64(n) != u {
		return zero, false
	}
	return n, true
}

type bugfixSiteSizeNamedInt int8
type bugfixSiteSizeNamedUint uint16
type bugfixSiteSizeNamedFloat float32

var bugfixSiteSizeInputs = []string{
	"", " ", "0", "-0", "+0", "1", "+5", "-1", " 7 ", "\t42\n", "007", "1_000", "0x10", "0b1", "1e3", "1.5", ".5", "5.", "-.5",
	"127", "128", "-128", "-129", "255", "256", "32767", "32768", "-32768", "-32769", "65535", "65536",
	"2147483647", "2147483648", "-2147483648", "-2147483649", "4294967295", "4294967296",
	"9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809",
	"18446744073709551615", "18446744073709551616", "99999999999999999999999",
	"3.4028234663852886e38", "3.4028235677973366e38", "3.5e38", "1e39", "-3.5e38", "1e-50", "1e-400", "1e400", "-1e400",
	"1.7976931348623157e308", "1.7976931348623159e308", "4.9e-324", "0.1", "16777217", "123456789.123456789",
	"NaN", "nan", "Inf", "+Inf", "-Inf", "inf", "Infinity", "-infinity", "abc", "1.2.3", "--1", "1 2", "٣",
}

func bugfixSiteSizeCheckParse[N Ordered](t *testing.T, name string) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		for _, in := range bugfixSiteSizeInputs {
			want, wantOK := bugfixSiteSizeOldParse[N](in)
			got, gotOK := parseNumber[N](in)
			if gotOK != wantOK || (gotOK && math.Float64bits(float64(got)) != math.Float64bits(float64(want)) && got != want) {
				t.Errorf("parseNumber(%q) = %v, %v; want %v, %v", in, got, gotOK, want, wantOK)
			}
			if gotOK && bugfixSiteSizeOldFormat(got) != formatNumber(got) {
				t.Errorf("formatNumber(%v) = %q, want %q", got, formatNumber(got), bugfixSiteSizeOldFormat(got))
			}
		}
	})
}

func TestBugfixSiteSizeNumberParseMatchesGeneric(t *testing.T) {
	bugfixSiteSizeCheckParse[int](t, "int")
	bugfixSiteSizeCheckParse[int8](t, "int8")
	bugfixSiteSizeCheckParse[int16](t, "int16")
	bugfixSiteSizeCheckParse[int32](t, "int32")
	bugfixSiteSizeCheckParse[int64](t, "int64")
	bugfixSiteSizeCheckParse[uint](t, "uint")
	bugfixSiteSizeCheckParse[uint8](t, "uint8")
	bugfixSiteSizeCheckParse[uint16](t, "uint16")
	bugfixSiteSizeCheckParse[uint32](t, "uint32")
	bugfixSiteSizeCheckParse[uint64](t, "uint64")
	bugfixSiteSizeCheckParse[uintptr](t, "uintptr")
	bugfixSiteSizeCheckParse[float32](t, "float32")
	bugfixSiteSizeCheckParse[float64](t, "float64")
	bugfixSiteSizeCheckParse[bugfixSiteSizeNamedInt](t, "named int8")
	bugfixSiteSizeCheckParse[bugfixSiteSizeNamedUint](t, "named uint16")
	bugfixSiteSizeCheckParse[bugfixSiteSizeNamedFloat](t, "named float32")
}

func bugfixSiteSizeCheckFormat[N Ordered](t *testing.T, name string, values ...N) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		for _, v := range values {
			if got, want := formatNumber(v), bugfixSiteSizeOldFormat(v); got != want {
				t.Errorf("formatNumber(%v) = %q, want %q", v, got, want)
			}
		}
	})
}

func TestBugfixSiteSizeNumberFormatMatchesGeneric(t *testing.T) {
	bugfixSiteSizeCheckFormat[int](t, "int", 0, 1, -1, math.MaxInt, math.MinInt)
	bugfixSiteSizeCheckFormat[int8](t, "int8", 0, 1, -1, math.MaxInt8, math.MinInt8)
	bugfixSiteSizeCheckFormat[int16](t, "int16", 0, -1, math.MaxInt16, math.MinInt16)
	bugfixSiteSizeCheckFormat[int32](t, "int32", 0, -1, math.MaxInt32, math.MinInt32)
	bugfixSiteSizeCheckFormat[int64](t, "int64", 0, -1, math.MaxInt64, math.MinInt64)
	bugfixSiteSizeCheckFormat[uint](t, "uint", 0, 1, math.MaxUint)
	bugfixSiteSizeCheckFormat[uint8](t, "uint8", 0, 1, math.MaxUint8)
	bugfixSiteSizeCheckFormat[uint16](t, "uint16", 0, math.MaxUint16)
	bugfixSiteSizeCheckFormat[uint32](t, "uint32", 0, math.MaxUint32)
	bugfixSiteSizeCheckFormat[uint64](t, "uint64", 0, math.MaxUint64)
	bugfixSiteSizeCheckFormat[uintptr](t, "uintptr", 0, ^uintptr(0))
	bugfixSiteSizeCheckFormat[float32](t, "float32", 0, 0.1, -0.1, 1e-45, math.MaxFloat32, -math.MaxFloat32, float32(math.Inf(1)), float32(math.NaN()), 16777217)
	bugfixSiteSizeCheckFormat[float64](t, "float64", 0, 0.1, -2.5, 5e-324, math.MaxFloat64, math.Inf(-1), math.NaN(), 123456789.123456789)
	bugfixSiteSizeCheckFormat(t, "named float32", bugfixSiteSizeNamedFloat(0.3), bugfixSiteSizeNamedFloat(-7))
	bugfixSiteSizeCheckFormat(t, "named int8", bugfixSiteSizeNamedInt(-100))
}

func bugfixSiteSizeOldParseField[F any](s string) (F, bool) {
	var zero F
	var (
		v  any
		ok bool
	)
	switch any(zero).(type) {
	case string:
		return any(s).(F), true
	case bool:
		b, err := strconv.ParseBool(strings.TrimSpace(s))
		if err != nil {
			return zero, false
		}
		return any(b).(F), true
	case int:
		v, ok = bugfixSiteSizeOldParse[int](s)
	case int8:
		v, ok = bugfixSiteSizeOldParse[int8](s)
	case int16:
		v, ok = bugfixSiteSizeOldParse[int16](s)
	case int32:
		v, ok = bugfixSiteSizeOldParse[int32](s)
	case int64:
		v, ok = bugfixSiteSizeOldParse[int64](s)
	case uint:
		v, ok = bugfixSiteSizeOldParse[uint](s)
	case uint8:
		v, ok = bugfixSiteSizeOldParse[uint8](s)
	case uint16:
		v, ok = bugfixSiteSizeOldParse[uint16](s)
	case uint32:
		v, ok = bugfixSiteSizeOldParse[uint32](s)
	case uint64:
		v, ok = bugfixSiteSizeOldParse[uint64](s)
	case uintptr:
		v, ok = bugfixSiteSizeOldParse[uintptr](s)
	case float32:
		v, ok = bugfixSiteSizeOldParse[float32](s)
	case float64:
		v, ok = bugfixSiteSizeOldParse[float64](s)
	default:
		return zero, false
	}
	if !ok {
		return zero, false
	}
	return v.(F), true
}

func bugfixSiteSizeCheckField[F any](t *testing.T, name string) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		for _, in := range append([]string{"true", "false", "T", "1", "yes", " TRUE "}, bugfixSiteSizeInputs...) {
			want, wantOK := bugfixSiteSizeOldParseField[F](in)
			got, gotOK := parseFieldString[F](in)
			if gotOK != wantOK {
				t.Errorf("parseFieldString(%q) ok = %v, want %v", in, gotOK, wantOK)
				continue
			}
			if gotOK {
				if gs, ws := formatFieldValue(got), formatFieldValue(want); gs != ws {
					t.Errorf("parseFieldString(%q) = %q, want %q", in, gs, ws)
				}
				if gs, ws := formatFieldValue(got), bugfixSiteSizeOldFormatField(any(want)); gs != ws {
					t.Errorf("formatFieldValue(%v) = %q, want %q", want, gs, ws)
				}
			}
		}
	})
}

func bugfixSiteSizeOldFormatField(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return bugfixSiteSizeOldFormat(x)
	case int8:
		return bugfixSiteSizeOldFormat(x)
	case int16:
		return bugfixSiteSizeOldFormat(x)
	case int32:
		return bugfixSiteSizeOldFormat(x)
	case int64:
		return bugfixSiteSizeOldFormat(x)
	case uint:
		return bugfixSiteSizeOldFormat(x)
	case uint8:
		return bugfixSiteSizeOldFormat(x)
	case uint16:
		return bugfixSiteSizeOldFormat(x)
	case uint32:
		return bugfixSiteSizeOldFormat(x)
	case uint64:
		return bugfixSiteSizeOldFormat(x)
	case uintptr:
		return bugfixSiteSizeOldFormat(x)
	case float32:
		return bugfixSiteSizeOldFormat(x)
	case float64:
		return bugfixSiteSizeOldFormat(x)
	default:
		return ""
	}
}

func TestBugfixSiteSizeFieldParseMatchesGeneric(t *testing.T) {
	bugfixSiteSizeCheckField[string](t, "string")
	bugfixSiteSizeCheckField[bool](t, "bool")
	bugfixSiteSizeCheckField[int](t, "int")
	bugfixSiteSizeCheckField[int8](t, "int8")
	bugfixSiteSizeCheckField[int16](t, "int16")
	bugfixSiteSizeCheckField[int32](t, "int32")
	bugfixSiteSizeCheckField[int64](t, "int64")
	bugfixSiteSizeCheckField[uint](t, "uint")
	bugfixSiteSizeCheckField[uint8](t, "uint8")
	bugfixSiteSizeCheckField[uint16](t, "uint16")
	bugfixSiteSizeCheckField[uint32](t, "uint32")
	bugfixSiteSizeCheckField[uint64](t, "uint64")
	bugfixSiteSizeCheckField[uintptr](t, "uintptr")
	bugfixSiteSizeCheckField[float32](t, "float32")
	bugfixSiteSizeCheckField[float64](t, "float64")
	bugfixSiteSizeCheckField[struct{ X int }](t, "unsupported struct")
	bugfixSiteSizeCheckField[bugfixSiteSizeNamedInt](t, "named int is unsupported by Field")
}
