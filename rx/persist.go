package rx

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
)

var (
	errPersistNilCodec   = errcode.New(errcode.RXPersistNilCodec, "rx: persist codec function is nil", nil)
	errPersistNilLoader  = errcode.New(errcode.RXPersistNilLoader, "rx: persist loader function is nil", nil)
	errPersistNilBag     = errcode.New(errcode.RXPersistNilBag, "rx: persist bag is nil", nil)
	errPersistWireFormat = errcode.New(errcode.RXPersistWire, "rx: invalid persist wire payload", nil)
)

// PersistCodec encodes and decodes typed values as raw strings for declarative
// prerender-to-hydration state transfer without reflection or encoding/json.
type PersistCodec[T any] struct {
	Encode func(T) (string, error)
	Decode func(string) (T, error)
}

// StringPersistCodec persists string values verbatim. Treat this package-level
// value as read-only: reassigning it changes process-wide persistence behavior
// and can race with callers using the default codec.
var StringPersistCodec = PersistCodec[string]{
	Encode: func(v string) (string, error) { return v, nil },
	Decode: func(s string) (string, error) { return s, nil },
}

// IntPersistCodec persists base-10 integer values. Treat this package-level
// value as read-only: reassigning it changes process-wide persistence behavior
// and can race with callers using the default codec.
var IntPersistCodec = PersistCodec[int]{
	Encode: func(v int) (string, error) { return strconv.Itoa(v), nil },
	Decode: strconv.Atoi,
}

// BoolPersistCodec persists boolean values ("true" / "false"). Treat this
// package-level value as read-only: reassigning it changes process-wide
// persistence behavior and can race with callers using the default codec.
var BoolPersistCodec = PersistCodec[bool]{
	Encode: func(v bool) (string, error) { return strconv.FormatBool(v), nil },
	Decode: strconv.ParseBool,
}

// PersistBag is a concurrency-safe key/value store carrying prerendered state
// from server-side rendering (SSR) to client-side Wasm hydration.
//
// SECURITY WARNING: NEVER store secrets, credentials, session tokens, API keys,
// private PII, or authorization decisions in a PersistBag. All entries are
// serialized directly into the public HTML document (for example, inside
// <script type="application/json" id="__fw_persist__">...</script>) and can be
// read and tampered with by any client.
type PersistBag struct {
	mu      rwMutex
	entries map[string]string
}

// NewPersistBag returns an empty concurrency-safe PersistBag.
func NewPersistBag() *PersistBag {
	return &PersistBag{}
}

// SetRaw stores raw under key in b. Calling SetRaw on a nil bag is a no-op.
func (b *PersistBag) SetRaw(key, value string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.entries == nil {
		b.entries = make(map[string]string)
	}
	b.entries[key] = value
	b.mu.Unlock()
}

// Raw returns the raw string stored under key and whether it was present.
func (b *PersistBag) Raw(key string) (string, bool) {
	if b == nil {
		return "", false
	}
	b.mu.RLock()
	v, ok := b.entries[key]
	b.mu.RUnlock()
	return v, ok
}

// Len returns the number of entries stored in b.
func (b *PersistBag) Len() int {
	if b == nil {
		return 0
	}
	b.mu.RLock()
	n := len(b.entries)
	b.mu.RUnlock()
	return n
}

// Entries returns a shallow copy of all key/value pairs in b.
func (b *PersistBag) Entries() map[string]string {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	if len(b.entries) == 0 {
		b.mu.RUnlock()
		return nil
	}
	out := make(map[string]string, len(b.entries))
	for k, v := range b.entries {
		out[k] = v
	}
	b.mu.RUnlock()
	return out
}

// EncodeWire serializes b as a deterministic JSON object mapping string keys
// to string values without importing encoding/json, fmt, or reflect. Characters
// significant in HTML <script> contexts (<, >, &, U+2028, U+2029) are escaped
// as \uXXXX sequences.
func (b *PersistBag) EncodeWire() string {
	if b == nil {
		return "{}"
	}
	b.mu.RLock()
	if len(b.entries) == 0 {
		b.mu.RUnlock()
		return "{}"
	}
	keys := make([]string, 0, len(b.entries))
	for k := range b.entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	vals := make([]string, len(keys))
	for i, k := range keys {
		vals[i] = b.entries[k]
	}
	b.mu.RUnlock()

	var sb strings.Builder
	sb.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			sb.WriteByte(',')
		}
		writeJSONString(&sb, k)
		sb.WriteByte(':')
		writeJSONString(&sb, vals[i])
	}
	sb.WriteByte('}')
	return sb.String()
}

// DecodeWire parses a JSON object of string-to-string pairs produced by
// EncodeWire (or JSON.stringify) and merges its entries into b atomically only
// after the entire payload validates cleanly.
func (b *PersistBag) DecodeWire(wire string) error {
	if b == nil {
		return errPersistNilBag
	}
	parsed, err := parseJSONStringMap(wire)
	if err != nil {
		return err
	}
	if len(parsed) == 0 {
		return nil
	}
	b.mu.Lock()
	if b.entries == nil {
		b.entries = make(map[string]string, len(parsed))
	}
	for k, v := range parsed {
		b.entries[k] = v
	}
	b.mu.Unlock()
	return nil
}

type persistBagKey struct{}

// WithPersistBag derives a context carrying bag for Persist and PersistString.
func WithPersistBag(ctx context.Context, bag *PersistBag) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, persistBagKey{}, bag)
}

// PersistBagFromContext returns the PersistBag attached to ctx, if any.
func PersistBagFromContext(ctx context.Context) (*PersistBag, bool) {
	if ctx == nil {
		return nil, false
	}
	if bag, ok := ctx.Value(persistBagKey{}).(*PersistBag); ok && bag != nil {
		return bag, true
	}
	if src, ok := rxinternal.LazyPersistSourceFromContext(ctx); ok {
		src.Once.Do(func() {
			bag := NewPersistBag()
			if err := bag.DecodeWire(src.Raw); err != nil {
				if src.OnError != nil {
					src.OnError(err)
				}
				return
			}
			src.Decoded = bag
		})
		if bag, ok := src.Decoded.(*PersistBag); ok && bag != nil {
			return bag, true
		}
	}
	return nil, false
}

// Persist declaratively transfers prerendered state from SSR to hydration.
//
// If ctx carries a PersistBag that already contains key, Persist decodes and
// returns (val, true, nil) WITHOUT invoking load — eliminating duplicate
// fetches and hydration flashes. Otherwise Persist calls load(), encodes the
// returned value into the bag (when present and err == nil), and returns
// (val, false, err).
//
// An entry that is present but cannot be decoded is not repaired: Persist returns the
// decode error and does not call load. This is deliberate, so a corrupt payload is
// reported instead of being silently replaced by a fresh fetch. A caller that wants the
// fallback must check the error and call its own loader.
//
// SECURITY WARNING: NEVER store secrets, credentials, session tokens, API keys,
// private PII, or authorization decisions via Persist. Everything stored in the
// PersistBag is serialized into the public HTML document and must be treated as
// attacker-readable and attacker-modifiable on the client.
func Persist[T any](ctx context.Context, key string, codec PersistCodec[T], load func() (T, error)) (T, bool, error) {
	var zero T
	bag, hasBag := PersistBagFromContext(ctx)
	if hasBag {
		if raw, ok := bag.Raw(key); ok {
			if codec.Decode == nil {
				return zero, false, errPersistNilCodec
			}
			val, err := codec.Decode(raw)
			if err != nil {
				return zero, false, err
			}
			return val, true, nil
		}
	}
	if load == nil {
		return zero, false, errPersistNilLoader
	}
	val, err := load()
	if err != nil {
		return val, false, err
	}
	if hasBag {
		if codec.Encode == nil {
			return val, false, errPersistNilCodec
		}
		raw, encErr := codec.Encode(val)
		if encErr != nil {
			return val, false, encErr
		}
		bag.SetRaw(key, raw)
	}
	return val, false, nil
}

// PersistString is a convenience wrapper around Persist using StringPersistCodec.
//
// SECURITY WARNING: NEVER store secrets, credentials, session tokens, API keys,
// private PII, or authorization decisions via PersistString. Everything stored
// in the PersistBag is serialized into the public HTML document.
func PersistString(ctx context.Context, key string, load func() (string, error)) (string, bool, error) {
	return Persist(ctx, key, StringPersistCodec, load)
}

func writeJSONString(b *strings.Builder, s string) {
	const hexDigits = "0123456789abcdef"
	b.WriteByte('"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c < 0x80 && c != '"' && c != '\\' && c != '<' && c != '>' && c != '&' {
			i++
			continue
		}
		if c >= 0x80 {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				if i > start {
					b.WriteString(s[start:i])
				}
				b.WriteString(`\ufffd`)
				i++
				start = i
				continue
			}
			if r == '\u2028' {
				if i > start {
					b.WriteString(s[start:i])
				}
				b.WriteString(`\u2028`)
				i += size
				start = i
				continue
			}
			if r == '\u2029' {
				if i > start {
					b.WriteString(s[start:i])
				}
				b.WriteString(`\u2029`)
				i += size
				start = i
				continue
			}
			i += size
			continue
		}
		if i > start {
			b.WriteString(s[start:i])
		}
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '<':
			b.WriteString(`\u003c`)
		case '>':
			b.WriteString(`\u003e`)
		case '&':
			b.WriteString(`\u0026`)
		default:
			b.WriteString(`\u00`)
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0f])
		}
		i++
		start = i
	}
	if start < len(s) {
		b.WriteString(s[start:])
	}
	b.WriteByte('"')
}

type jsonMapScanner struct {
	s string
	i int
}

func (sc *jsonMapScanner) skipWS() {
	for sc.i < len(sc.s) {
		switch sc.s[sc.i] {
		case ' ', '\t', '\r', '\n':
			sc.i++
		default:
			return
		}
	}
}

func (sc *jsonMapScanner) parseHex4() (rune, bool) {
	if sc.i+4 > len(sc.s) {
		return 0, false
	}
	var v rune
	for k := 0; k < 4; k++ {
		c := sc.s[sc.i+k]
		var d rune
		switch {
		case c >= '0' && c <= '9':
			d = rune(c - '0')
		case c >= 'a' && c <= 'f':
			d = rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = rune(c-'A') + 10
		default:
			return 0, false
		}
		v = (v << 4) | d
	}
	sc.i += 4
	return v, true
}

func (sc *jsonMapScanner) parseString() (string, error) {
	if sc.i >= len(sc.s) || sc.s[sc.i] != '"' {
		return "", errPersistWireFormat
	}
	sc.i++
	start := sc.i
	var b strings.Builder
	hasEscape := false
	for sc.i < len(sc.s) {
		c := sc.s[sc.i]
		if c == '"' {
			if !hasEscape {
				out := sc.s[start:sc.i]
				sc.i++
				return out, nil
			}
			if sc.i > start {
				b.WriteString(sc.s[start:sc.i])
			}
			sc.i++
			return b.String(), nil
		}
		if c < 0x20 {
			return "", errPersistWireFormat
		}
		if c != '\\' {
			sc.i++
			continue
		}
		if !hasEscape {
			hasEscape = true
		}
		if sc.i > start {
			b.WriteString(sc.s[start:sc.i])
		}
		sc.i++
		if sc.i >= len(sc.s) {
			return "", errPersistWireFormat
		}
		esc := sc.s[sc.i]
		sc.i++
		switch esc {
		case '"', '\\', '/':
			b.WriteByte(esc)
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'u':
			r1, ok := sc.parseHex4()
			if !ok {
				return "", errPersistWireFormat
			}
			const (
				surr1 = 0xd800
				surr2 = 0xdc00
				surr3 = 0xe000
			)
			if r1 >= surr1 && r1 < surr3 {
				if r1 < surr2 && sc.i+2 <= len(sc.s) && sc.s[sc.i] == '\\' && sc.s[sc.i+1] == 'u' {
					saved := sc.i
					sc.i += 2
					r2, ok2 := sc.parseHex4()
					if ok2 && r2 >= surr2 && r2 < surr3 {
						decoded := (((r1 - surr1) << 10) | (r2 - surr2)) + 0x10000
						b.WriteRune(decoded)
						start = sc.i
						continue
					}
					sc.i = saved
				}
				b.WriteRune(utf8.RuneError)
			} else {
				b.WriteRune(r1)
			}
		default:
			return "", errPersistWireFormat
		}
		start = sc.i
	}
	return "", errPersistWireFormat
}

func parseJSONStringMap(wire string) (map[string]string, error) {
	sc := jsonMapScanner{s: wire}
	sc.skipWS()
	if sc.i >= len(sc.s) || sc.s[sc.i] != '{' {
		return nil, errPersistWireFormat
	}
	sc.i++
	sc.skipWS()
	if sc.i >= len(sc.s) {
		return nil, errPersistWireFormat
	}
	if sc.s[sc.i] == '}' {
		sc.i++
		sc.skipWS()
		if sc.i != len(sc.s) {
			return nil, errPersistWireFormat
		}
		return nil, nil
	}
	out := make(map[string]string)
	for {
		sc.skipWS()
		k, err := sc.parseString()
		if err != nil {
			return nil, err
		}
		sc.skipWS()
		if sc.i >= len(sc.s) || sc.s[sc.i] != ':' {
			return nil, errPersistWireFormat
		}
		sc.i++
		sc.skipWS()
		v, err := sc.parseString()
		if err != nil {
			return nil, err
		}
		out[k] = v
		sc.skipWS()
		if sc.i >= len(sc.s) {
			return nil, errPersistWireFormat
		}
		if sc.s[sc.i] == ',' {
			sc.i++
			continue
		}
		if sc.s[sc.i] == '}' {
			sc.i++
			sc.skipWS()
			if sc.i != len(sc.s) {
				return nil, errPersistWireFormat
			}
			return out, nil
		}
		return nil, errPersistWireFormat
	}
}
