// Package validate provides zero-reflection, client-and-server shared typed
// validation schemas and reactive form state management.
package validate

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/rx"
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

// Required rejects empty or whitespace-only strings.
func Required(msg string) FieldRule[string] {
	return func(v string) string {
		if strings.TrimSpace(v) == "" {
			return msg
		}
		return ""
	}
}

// MinLen rejects strings with fewer than n Unicode runes.
func MinLen(n int, msg string) FieldRule[string] {
	return func(v string) string {
		if utf8.RuneCountInString(v) < n {
			return msg
		}
		return ""
	}
}

// MaxLen rejects strings with more than n Unicode runes.
func MaxLen(n int, msg string) FieldRule[string] {
	return func(v string) string {
		if utf8.RuneCountInString(v) > n {
			return msg
		}
		return ""
	}
}

// Email validates non-empty email addresses without regular expressions.
// Pair with Required to disallow empty strings.
func Email(msg string) FieldRule[string] {
	return func(v string) string {
		if v == "" {
			return ""
		}
		if !isValidEmail(v) {
			return msg
		}
		return ""
	}
}

func isValidEmail(s string) bool {
	if len(s) > 254 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] == 0x7f {
			return false
		}
	}
	at := strings.IndexByte(s, '@')
	if at <= 0 || at != strings.LastIndexByte(s, '@') {
		return false
	}
	local := s[:at]
	domain := s[at+1:]
	if len(local) == 0 || len(local) > 64 || len(domain) < 3 {
		return false
	}
	if domain[0] == '.' || domain[len(domain)-1] == '.' || strings.Contains(domain, "..") {
		return false
	}
	return strings.IndexByte(domain, '.') > 0
}

// URL validates non-empty http:// or https:// URLs with a non-empty host
// without importing net/url or regexp. Pair with Required to disallow empty
// strings.
func URL(msg string) FieldRule[string] {
	return func(v string) string {
		if v == "" {
			return ""
		}
		if !isValidHTTPURL(v) {
			return msg
		}
		return ""
	}
}

func isValidHTTPURL(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] == 0x7f {
			return false
		}
	}
	var rest string
	if len(s) >= 7 && strings.EqualFold(s[:7], "http://") {
		rest = s[7:]
	} else if len(s) >= 8 && strings.EqualFold(s[:8], "https://") {
		rest = s[8:]
	} else {
		return false
	}
	authEnd := strings.IndexAny(rest, "/?#")
	authority := rest
	if authEnd >= 0 {
		authority = rest[:authEnd]
	}
	if authority == "" {
		return false
	}
	hostport := authority
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		if at == 0 {
			return false
		}
		hostport = authority[at+1:]
	}
	if hostport == "" {
		return false
	}
	if hostport[0] == '[' {
		closeIdx := strings.IndexByte(hostport, ']')
		if closeIdx <= 1 {
			return false
		}
		ipv6 := hostport[1:closeIdx]
		for i := 0; i < len(ipv6); i++ {
			c := ipv6[i]
			ok := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == ':' || c == '.'
			if !ok {
				return false
			}
		}
		tail := hostport[closeIdx+1:]
		if tail == "" {
			return true
		}
		if tail[0] != ':' {
			return false
		}
		return isValidPort(tail[1:])
	}

	host := hostport
	if colon := strings.IndexByte(hostport, ':'); colon >= 0 {
		if strings.IndexByte(hostport[colon+1:], ':') >= 0 {
			return false
		}
		host = hostport[:colon]
		if !isValidPort(hostport[colon+1:]) {
			return false
		}
	}
	return isValidHost(host)
}

func isValidPort(p string) bool {
	if len(p) == 0 || len(p) > 5 {
		return false
	}
	n := 0
	for i := 0; i < len(p); i++ {
		if p[i] < '0' || p[i] > '9' {
			return false
		}
		n = n*10 + int(p[i]-'0')
	}
	return n >= 1 && n <= 65535
}

func isValidHost(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	if host[0] == '.' || host[len(host)-1] == '.' || strings.Contains(host, "..") {
		return false
	}
	start := 0
	for start < len(host) {
		end := strings.IndexByte(host[start:], '.')
		var label string
		if end < 0 {
			label = host[start:]
			start = len(host)
		} else {
			label = host[start : start+end]
			start += end + 1
		}
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-'
			if !ok {
				return false
			}
		}
	}
	return true
}

// OneOf validates that a string value is equal to one of the allowed values.
func OneOf(allowed []string, msg string) FieldRule[string] {
	cp := make([]string, len(allowed))
	copy(cp, allowed)
	return func(v string) string {
		if slices.Contains(cp, v) {
			return ""
		}
		return msg
	}
}

// EqualsField returns a cross-field Rule[T] verifying that field has the same
// value as otherField (for example, password confirmation). It works in both
// Schema.Validate(v) and reactive Form.Validate().
func EqualsField[T any](field, otherField, msg string) Rule[T] {
	return Rule[T]{
		name: field,
		validateCross: func(val string, lookup func(string) string) string {
			if lookup == nil {
				return ""
			}
			if val != lookup(otherField) {
				return msg
			}
			return ""
		},
	}
}

// Range validates that a numeric value is within [min, max] inclusive.
func Range[N Ordered](min, max N, msg string) FieldRule[N] {
	return func(v N) string {
		if !(v >= min && v <= max) {
			return msg
		}
		return ""
	}
}

// Custom wraps an arbitrary validation predicate as a FieldRule.
func Custom[F any](fn func(F) string) FieldRule[F] {
	return fn
}

// Schema holds an ordered set of typed validation Rules for T.
type Schema[T any] struct {
	rules []Rule[T]
}

// NewSchema constructs a Schema[T] from the given rules.
func NewSchema[T any](rules ...Rule[T]) *Schema[T] {
	cp := make([]Rule[T], len(rules))
	copy(cp, rules)
	return &Schema[T]{rules: cp}
}

// Validate runs all rules against v and returns any field errors.
func (s *Schema[T]) Validate(v T) Errors {
	if s == nil || len(s.rules) == 0 {
		return nil
	}
	var initByName map[string]func(T) string
	for _, r := range s.rules {
		if r.validateCross != nil {
			initByName = make(map[string]func(T) string, len(s.rules))
			for _, rr := range s.rules {
				if rr.name != "" && rr.initialString != nil {
					if _, exists := initByName[rr.name]; !exists {
						initByName[rr.name] = rr.initialString
					}
				}
			}
			break
		}
	}
	lookup := func(field string) string {
		if fn := initByName[field]; fn != nil {
			return fn(v)
		}
		return ""
	}

	var errs Errors
	for _, r := range s.rules {
		if r.name == "" {
			continue
		}
		if _, exists := errs[r.name]; exists {
			continue
		}
		var msg string
		if r.validateTyped != nil {
			msg = r.validateTyped(v)
		} else if r.validateCross != nil {
			msg = r.validateCross(lookup(r.name), lookup)
		}
		if msg != "" {
			if errs == nil {
				errs = make(Errors)
			}
			errs[r.name] = msg
		}
	}
	return errs
}

type fieldState struct {
	value   *rx.Signal[string]
	err     *rx.Signal[string]
	touched *rx.Signal[bool]
	initial string
	dirty   bool
	// syncErr is the last schema error, serverErr the last ApplyRPCError message
	// and asyncErr the last async-rule result. All three are written only while
	// Form.opMu is held. err shows the first non-empty of them, so Validate never
	// erases an async error.
	syncErr   string
	serverErr string
	asyncErr  string
}

// shownErrorLocked returns the error message a field displays. Callers hold
// Form.mu or Form.opMu.
func shownErrorLocked(fs *fieldState) string {
	switch {
	case fs.syncErr != "":
		return fs.syncErr
	case fs.serverErr != "":
		return fs.serverErr
	default:
		return fs.asyncErr
	}
}

type crossRule struct {
	field string
	fn    func(value string, lookup func(other string) string) string
}

// Form manages reactive per-field value, touched, and error signals for T.
type Form[T any] struct {
	opMu       sync.Mutex // serializes SetField, TouchField, Validate, Reset, ApplyRPCError
	mu         sync.Mutex // protects fields, order, crossRules, async, and fieldState.dirty (never held across signal writes)
	ctx        context.Context
	initial    T
	schema     *Schema[T]
	fields     map[string]*fieldState
	order      []string
	crossRules []crossRule
	async      *AsyncValidator
	valid      *rx.Signal[bool]
	// unmapped holds ApplyRPCError messages for names that are not fields of
	// the form. They live here, not in fields, so a server response cannot add
	// fields to the form, and they are still readable through FieldError.
	unmapped map[string]*rx.Signal[string]
}

// NewForm creates a reactive Form[T] seeded from initial and validated by schema.
func NewForm[T any](ctx context.Context, initial T, schema *Schema[T]) *Form[T] {
	if ctx == nil {
		ctx = context.Background()
	}
	f := &Form[T]{
		ctx:     ctx,
		initial: initial,
		schema:  schema,
		fields:  make(map[string]*fieldState),
		valid:   rx.New(true),
	}
	if schema != nil {
		for _, r := range schema.rules {
			if r.name == "" {
				continue
			}
			if _, exists := f.fields[r.name]; exists {
				continue
			}
			initVal := ""
			if r.initialString != nil {
				initVal = r.initialString(initial)
			}
			f.fields[r.name] = &fieldState{
				value:   rx.New(initVal),
				err:     rx.New(""),
				touched: rx.New(false),
				initial: initVal,
			}
			f.order = append(f.order, r.name)
		}
	}
	return f
}

func (f *Form[T]) ensureAsyncLocked() *AsyncValidator {
	if f.async == nil {
		av := NewAsyncValidator(f.ctx, 0)
		av.onResult = f.applyAsyncResult
		f.async = av
	}
	return f.async
}

func (f *Form[T]) applyAsyncResult(field, msg string) {
	f.opMu.Lock()
	defer f.opMu.Unlock()

	f.mu.Lock()
	fs := f.ensureFieldLocked(field)
	fs.asyncErr = msg
	shown := shownErrorLocked(fs)
	allValid := !f.anyErrorLocked()
	f.mu.Unlock()

	fs.err.Set(shown)
	f.valid.Set(allValid)
}

// anyErrorLocked reports whether any field or unmapped server name currently
// holds an error. Callers hold Form.mu.
func (f *Form[T]) anyErrorLocked() bool {
	for _, fs := range f.fields {
		if fs.syncErr != "" || fs.serverErr != "" || fs.asyncErr != "" {
			return true
		}
	}
	for _, sig := range f.unmapped {
		if sig.Peek() != "" {
			return true
		}
	}
	return false
}

// AddCrossRule attaches a cross-field validator function to field. During
// Form.Validate, fn receives field's current string value and a lookup function
// returning any other field's current string value.
func (f *Form[T]) AddCrossRule(field string, fn func(value string, get func(other string) string) string) {
	if f == nil || field == "" || fn == nil {
		return
	}
	f.mu.Lock()
	f.ensureFieldLocked(field)
	f.crossRules = append(f.crossRules, crossRule{field: field, fn: fn})
	f.mu.Unlock()
}

// EqualsField attaches a cross-field validation rule ensuring field equals
// otherField (for example, password confirmation).
func (f *Form[T]) EqualsField(field, otherField, msg string) {
	f.AddCrossRule(field, func(value string, get func(other string) string) string {
		if value != get(otherField) {
			return msg
		}
		return ""
	})
}

// AddAsyncRule registers a debounced asynchronous validator for field.
// Subsequent calls to SetField for field automatically schedule debounced
// checks, cancelling any stale in-flight check.
func (f *Form[T]) AddAsyncRule(field string, debounce time.Duration, rule AsyncRule) {
	if f == nil || field == "" || rule == nil {
		return
	}
	f.mu.Lock()
	f.ensureFieldLocked(field)
	av := f.ensureAsyncLocked()
	f.mu.Unlock()
	av.RegisterWithDebounce(field, debounce, rule)
}

// validatingGetter returns a reactive Getter[bool] reporting whether field currently
// has a pending or in-flight async validation check.
func (f *Form[T]) validatingGetter(field string) rx.Getter[bool] {
	if f == nil {
		return func(*rx.Track) bool { return false }
	}
	f.mu.Lock()
	av := f.ensureAsyncLocked()
	f.mu.Unlock()
	return rx.At(av.IsValidating, field)
}

// anyValidatingGetter returns a reactive Getter[bool] reporting whether any field in
// the form currently has a pending or in-flight async validation check.
func (f *Form[T]) anyValidatingGetter() rx.Getter[bool] {
	if f == nil {
		return func(*rx.Track) bool { return false }
	}
	f.mu.Lock()
	av := f.ensureAsyncLocked()
	f.mu.Unlock()
	return av.IsAnyValidating
}

// ValidateFieldAsync manually triggers async validation for field using its
// current value.
func (f *Form[T]) ValidateFieldAsync(field string) {
	if f == nil || field == "" {
		return
	}
	f.mu.Lock()
	fs := f.fields[field]
	av := f.async
	f.mu.Unlock()
	if av == nil || !av.HasRule(field) {
		return
	}
	var val string
	if fs != nil {
		val = fs.value.Peek()
	}
	av.Check(field, val)
}

func (f *Form[T]) ensureFieldLocked(name string) *fieldState {
	if fs, ok := f.fields[name]; ok {
		return fs
	}
	fs := &fieldState{
		value:   rx.New(""),
		err:     rx.New(""),
		touched: rx.New(false),
	}
	// A name read through FieldError before it became a field already has an
	// error signal; reuse it so the earlier reader keeps receiving updates.
	if sig, ok := f.unmapped[name]; ok {
		fs.err = sig
		fs.serverErr = sig.Peek()
		delete(f.unmapped, name)
	}
	f.fields[name] = fs
	f.order = append(f.order, name)
	return fs
}

// unmappedLocked returns the error signal for a server-reported name that is
// not a field, creating it on first use. Callers hold Form.mu.
func (f *Form[T]) unmappedLocked(name string) *rx.Signal[string] {
	if sig, ok := f.unmapped[name]; ok {
		return sig
	}
	if f.unmapped == nil {
		f.unmapped = make(map[string]*rx.Signal[string])
	}
	sig := rx.New("")
	f.unmapped[name] = sig
	return sig
}

// fieldValueRead returns the reactive string value signal for name.
func (f *Form[T]) fieldValueRead(name string) rx.Read[string] {
	f.mu.Lock()
	fs := f.ensureFieldLocked(name)
	f.mu.Unlock()
	return fs.value
}

// FieldValue returns the reactive string value signal for name.
func (f *Form[T]) FieldValue(t *rx.Track, name string) string {
	return f.fieldValueRead(name).Get(t)
}

// fieldErrorRead returns the reactive error message signal for name.
//
// For a name that is not a field, it returns the signal that ApplyRPCError
// writes, without adding a field to the form.
func (f *Form[T]) fieldErrorRead(name string) rx.Read[string] {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fs, ok := f.fields[name]; ok {
		return fs.err
	}
	return f.unmappedLocked(name)
}

// FieldError returns the reactive error message signal for name.
//
// For a name that is not a field, it returns the signal that ApplyRPCError
// writes, without adding a field to the form.
func (f *Form[T]) FieldError(t *rx.Track, name string) string {
	return f.fieldErrorRead(name).Get(t)
}

// fieldTouchedRead returns the reactive touched-state signal for name.
func (f *Form[T]) fieldTouchedRead(name string) rx.Read[bool] {
	f.mu.Lock()
	fs := f.ensureFieldLocked(name)
	f.mu.Unlock()
	return fs.touched
}

// IsFieldTouched returns the reactive touched-state signal for name.
func (f *Form[T]) IsFieldTouched(t *rx.Track, name string) bool {
	return f.fieldTouchedRead(name).Get(t)
}

// SetField updates the field's value signal and marks it as modified. If an
// AsyncRule is registered for name, a debounced async validation check is
// scheduled automatically.
func (f *Form[T]) SetField(name, value string) {
	f.opMu.Lock()
	f.mu.Lock()
	fs := f.ensureFieldLocked(name)
	fs.dirty = true
	av := f.async
	f.mu.Unlock()
	fs.value.Set(value)
	f.opMu.Unlock()

	if av != nil && av.HasRule(name) {
		av.Check(name, value)
	}
}

// TouchField marks the named field as touched.
func (f *Form[T]) TouchField(name string) {
	f.opMu.Lock()
	defer f.opMu.Unlock()

	f.mu.Lock()
	fs := f.ensureFieldLocked(name)
	f.mu.Unlock()
	fs.touched.Set(true)
}

// IsValid returns whether the form currently has zero validation errors.
func (f *Form[T]) IsValid(t *rx.Track) bool {
	return f.valid.Get(t)
}

type fieldSnapshot struct {
	fs    *fieldState
	dirty bool
}

// Validate runs all schema and cross-field rules against current field values,
// updates all field error signals, and returns true if the form is valid.
//
// Async-rule results are kept: a field whose last async check failed stays
// invalid until its value is rechecked and passes. Validate returns false while
// any async check is still pending, because a pending check has not yet
// vouched for the current value; the field error signals still update.
func (f *Form[T]) Validate() bool {
	f.opMu.Lock()
	defer f.opMu.Unlock()

	f.mu.Lock()
	schema := f.schema
	initial := f.initial
	snapshot := make(map[string]fieldSnapshot, len(f.fields))
	for k, v := range f.fields {
		snapshot[k] = fieldSnapshot{fs: v, dirty: v.dirty}
	}
	crossRules := make([]crossRule, len(f.crossRules))
	copy(crossRules, f.crossRules)
	av := f.async
	unmappedSigs := make([]*rx.Signal[string], 0, len(f.unmapped))
	for _, sig := range f.unmapped {
		unmappedSigs = append(unmappedSigs, sig)
	}
	f.mu.Unlock()

	lookup := func(field string) string {
		if snap, ok := snapshot[field]; ok {
			return snap.fs.value.Peek()
		}
		return ""
	}

	errs := make(map[string]string, len(snapshot))
	if schema != nil {
		for _, r := range schema.rules {
			if r.name == "" {
				continue
			}
			if _, already := errs[r.name]; already {
				continue
			}
			snap, exists := snapshot[r.name]
			var msg string
			if r.validateCross != nil {
				msg = r.validateCross(lookup(r.name), lookup)
			} else if exists && snap.dirty && r.validateString != nil {
				msg = r.validateString(snap.fs.value.Peek())
			} else if r.validateTyped != nil {
				msg = r.validateTyped(initial)
			}
			if msg != "" {
				errs[r.name] = msg
			}
		}
	}

	for _, cr := range crossRules {
		if _, already := errs[cr.field]; already {
			continue
		}
		if msg := cr.fn(lookup(cr.field), lookup); msg != "" {
			errs[cr.field] = msg
		}
	}

	// opMu is held, so no async result can change asyncErr while this runs.
	// A local validation pass replaces the last server response, so server
	// errors for fields and unmapped names are cleared here.
	allValid := len(errs) == 0 && !(av != nil && av.hasPending())
	for name, snap := range snapshot {
		fs := snap.fs
		fs.syncErr = errs[name]
		fs.serverErr = ""
		if fs.asyncErr != "" {
			allValid = false
		}
		fs.err.Set(shownErrorLocked(fs))
	}
	for _, sig := range unmappedSigs {
		sig.Set("")
	}
	f.valid.Set(allValid)
	return allValid
}

// Reset restores all fields to their initial values, cancels any in-flight
// async checks, and clears touched and error states.
func (f *Form[T]) Reset() {
	f.opMu.Lock()
	defer f.opMu.Unlock()

	f.mu.Lock()
	snapshot := make([]*fieldState, 0, len(f.fields))
	for _, fs := range f.fields {
		fs.dirty = false
		fs.syncErr = ""
		fs.serverErr = ""
		fs.asyncErr = ""
		snapshot = append(snapshot, fs)
	}
	unmappedSigs := make([]*rx.Signal[string], 0, len(f.unmapped))
	for _, sig := range f.unmapped {
		unmappedSigs = append(unmappedSigs, sig)
	}
	av := f.async
	f.mu.Unlock()

	if av != nil {
		av.CancelAll()
	}

	for _, fs := range snapshot {
		fs.value.Set(fs.initial)
		fs.err.Set("")
		fs.touched.Set(false)
	}
	for _, sig := range unmappedSigs {
		sig.Set("")
	}
	f.valid.Set(true)
}

// applyErrWrite is one error-signal update that ApplyRPCError performs after
// releasing Form.mu, because signal writes can run reactive effects.
type applyErrWrite struct {
	sig *rx.Signal[string]
	msg string
}

// ApplyRPCError inspects err for a structural FieldErrors() map[string]string
// method (without importing rpc) and applies the returned field errors to the
// form. Each structured response replaces the previous server errors, so fields
// and names the new response no longer reports are cleared. Empty messages are
// ignored. A name that is not a field is not added to the form; its message is
// readable through FieldError. Valid is false while any error is set.
func (f *Form[T]) ApplyRPCError(err error) {
	if err == nil {
		return
	}
	var provider interface{ FieldErrors() map[string]string }
	if !errors.As(err, &provider) {
		return
	}
	fieldErrs := provider.FieldErrors()

	f.opMu.Lock()
	defer f.opMu.Unlock()

	f.mu.Lock()
	for _, fs := range f.fields {
		fs.serverErr = ""
	}
	for name, msg := range fieldErrs {
		if fs, ok := f.fields[name]; ok && msg != "" {
			fs.serverErr = msg
		}
	}
	// allValid is computed from the messages being written, not from the
	// signals, which still hold the previous response until the writes below.
	allValid := true
	writes := make([]applyErrWrite, 0, len(f.fields)+len(f.unmapped)+len(fieldErrs))
	for _, fs := range f.fields {
		msg := shownErrorLocked(fs)
		if fs.syncErr != "" || fs.asyncErr != "" || msg != "" {
			allValid = false
		}
		writes = append(writes, applyErrWrite{sig: fs.err, msg: msg})
	}
	for _, sig := range f.unmapped {
		writes = append(writes, applyErrWrite{sig: sig, msg: ""})
	}
	for name, msg := range fieldErrs {
		if _, isField := f.fields[name]; isField || msg == "" {
			continue
		}
		sig := f.unmappedLocked(name)
		writes = append(writes, applyErrWrite{sig: sig, msg: msg})
		allValid = false
	}
	f.mu.Unlock()

	for _, w := range writes {
		w.sig.Set(w.msg)
	}
	f.valid.Set(allValid)
}
