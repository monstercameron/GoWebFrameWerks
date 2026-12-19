package router

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const defaultHandoffKeyPrefix = "fw:handoff:"

type routerConstError string

func (e routerConstError) Error() string { return string(e) }

type handoffStoreContextKey struct{}

const errEmptyHandoffKey routerConstError = "router: handoff key must not be empty"

// HandoffStore persists short-lived cross-binary session handoff payloads
// across full-document lazy binary transitions.
type HandoffStore interface {
	Get(key string) (string, bool)
	Set(key, value string) error
	Delete(key string)
}

type memoryHandoffStore struct {
	mu   sync.RWMutex
	data map[string]string
}

// NewMemoryHandoffStore returns a concurrency-safe in-memory HandoffStore
// suitable for deterministic native and WebAssembly tests.
func NewMemoryHandoffStore() HandoffStore {
	return &memoryHandoffStore{
		data: make(map[string]string),
	}
}

func (s *memoryHandoffStore) Get(key string) (string, bool) {
	s.mu.RLock()
	v, ok := s.data[key]
	s.mu.RUnlock()
	return v, ok
}

func (s *memoryHandoffStore) Set(key, value string) error {
	s.mu.Lock()
	if s.data == nil {
		s.data = make(map[string]string)
	}
	s.data[key] = value
	s.mu.Unlock()
	return nil
}

func (s *memoryHandoffStore) Delete(key string) {
	s.mu.Lock()
	delete(s.data, key)
	s.mu.Unlock()
}

// WithHandoffStore attaches a custom HandoffStore to ctx for WriteHandoff,
// ReadHandoff, ConsumeHandoff, and LazyBinary transitions.
func WithHandoffStore(ctx context.Context, store HandoffStore) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, handoffStoreContextKey{}, store)
}

func resolveHandoffStore(ctx context.Context) HandoffStore {
	if ctx != nil {
		if store, ok := ctx.Value(handoffStoreContextKey{}).(HandoffStore); ok && store != nil {
			return store
		}
	}
	return defaultHandoffStore()
}

// WriteHandoff deterministically encodes data without encoding/json and stores
// it under key in ctx's HandoffStore (or window.sessionStorage on js/wasm).
func WriteHandoff(ctx context.Context, key string, data map[string]string) error {
	if key == "" {
		return errEmptyHandoffKey
	}
	store := resolveHandoffStore(ctx)
	if store == nil {
		return nil
	}
	return store.Set(key, encodeHandoff(data))
}

// ReadHandoff reads and decodes the handoff payload stored under key without
// removing it. It returns (nil, false) when missing, unavailable, or corrupt.
func ReadHandoff(ctx context.Context, key string) (map[string]string, bool) {
	if key == "" {
		return nil, false
	}
	store := resolveHandoffStore(ctx)
	if store == nil {
		return nil, false
	}
	raw, ok := store.Get(key)
	if !ok {
		return nil, false
	}
	return decodeHandoff(raw)
}

// ConsumeHandoff reads, decodes, and deletes the handoff payload stored under
// key in a single call. It returns (nil, false) when missing, unavailable, or corrupt.
func ConsumeHandoff(ctx context.Context, key string) (map[string]string, bool) {
	if key == "" {
		return nil, false
	}
	store := resolveHandoffStore(ctx)
	if store == nil {
		return nil, false
	}
	raw, ok := store.Get(key)
	if !ok {
		return nil, false
	}
	store.Delete(key)
	return decodeHandoff(raw)
}

// encodeHandoff serializes a string map into a deterministic length-prefixed
// wire format ("<len(k)>:<k>=<len(v)>:<v>;") sorted by key ascending.
func encodeHandoff(data map[string]string) string {
	if len(data) == 0 {
		return ""
	}
	keys := make([]string, 0, len(data))
	total := 0
	for k, v := range data {
		keys = append(keys, k)
		total += len(k) + len(v) + 12
	}
	slices.Sort(keys)

	var b strings.Builder
	b.Grow(total)
	for _, k := range keys {
		v := data[k]
		b.WriteString(strconv.Itoa(len(k)))
		b.WriteByte(':')
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(strconv.Itoa(len(v)))
		b.WriteByte(':')
		b.WriteString(v)
		b.WriteByte(';')
	}
	return b.String()
}

// decodeHandoff parses the length-prefixed wire format produced by encodeHandoff.
// Any malformed, truncated, or overflowing payload returns (nil, false).
func decodeHandoff(raw string) (map[string]string, bool) {
	out := make(map[string]string)
	if raw == "" {
		return out, true
	}
	pos := 0
	n := len(raw)
	for pos < n {
		kLen, nextPos, ok := parseDecLen(raw, pos, ':')
		if !ok || kLen > n-nextPos {
			return nil, false
		}
		k := raw[nextPos : nextPos+kLen]
		pos = nextPos + kLen
		if pos >= n || raw[pos] != '=' {
			return nil, false
		}
		pos++

		vLen, nextPos, ok := parseDecLen(raw, pos, ':')
		if !ok || vLen > n-nextPos {
			return nil, false
		}
		v := raw[nextPos : nextPos+vLen]
		pos = nextPos + vLen
		if pos >= n || raw[pos] != ';' {
			return nil, false
		}
		pos++

		out[k] = v
	}
	return out, true
}

func parseDecLen(s string, pos int, delim byte) (int, int, bool) {
	start := pos
	limit := len(s)
	val := 0
	for pos < limit {
		c := s[pos]
		if c == delim {
			if pos == start {
				return 0, pos, false
			}
			return val, pos + 1, true
		}
		if c < '0' || c > '9' {
			return 0, pos, false
		}
		d := int(c - '0')
		if val > (limit-d)/10 {
			return 0, pos, false
		}
		val = val*10 + d
		pos++
	}
	return 0, pos, false
}

// ValidateLazyBinaryURL enforces strict same-origin relative URL validation for
// lazy route binaries and Wasm asset prefetching. It allows "/path", "./path",
// and "../path" (with optional query and hash) and rejects empty strings,
// schemes ("http:", "https:", "javascript:", "data:"), protocol-relative
// ("//host"), backslashes ('\'), leading/trailing whitespace, and control chars.
func ValidateLazyBinaryURL(raw string) (string, error) {
	if raw == "" {
		return "", errcode.New(errcode.SecUnsafeURL, "lazy binary URL must not be empty", nil)
	}
	if raw[0] == ' ' || raw[len(raw)-1] == ' ' {
		return "", errcode.New(errcode.SecUnsafeURL, "lazy binary URL must not have leading or trailing spaces", nil)
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "", errcode.New(errcode.SecUnsafeURL, "lazy binary URL contains disallowed character", nil)
		}
	}
	switch {
	case raw[0] == '/':
		if len(raw) >= 2 && raw[1] == '/' {
			return "", errcode.New(errcode.SecUnsafeURL, "lazy binary URL must not be protocol-relative", nil)
		}
		return raw, nil
	case strings.HasPrefix(raw, "./"), strings.HasPrefix(raw, "../"):
		return raw, nil
	default:
		return "", errcode.New(errcode.SecUnsafeURL, "lazy binary URL must be a same-origin relative path (/..., ./..., or ../...)", nil)
	}
}

// PrefetchBinary validates wasmURL via ValidateLazyBinaryURL and, on js/wasm,
// idempotently injects a Strict-CSP-safe <link rel="preload" as="fetch"
// crossorigin="anonymous"> into document.head.
func PrefetchBinary(wasmURL string) error {
	safeURL, err := ValidateLazyBinaryURL(wasmURL)
	if err != nil {
		return err
	}
	return prefetchBinaryPlatform(safeURL)
}

// LazyBinaryConfig configures a route backed by a separate lazy-loaded Wasm
// binary with optional session handoff and preload directives.
type LazyBinaryConfig struct {
	// EntryURL is the same-origin relative URL of the split binary HTML entry
	// point (required; validated via ValidateLazyBinaryURL).
	EntryURL string

	// WasmURL is an optional same-origin relative .wasm URL to preload.
	WasmURL string

	// HandoffKey is the storage key used for session state handoff.
	// Defaults to "fw:handoff:" + EntryURL when empty.
	HandoffKey string

	// OnHandoff computes key-value session state written before transitioning
	// to the lazy route binary.
	OnHandoff func(ctx context.Context, rc *Context) map[string]string

	// Loading renders an optional transition/SSR fallback node. When nil, a
	// progressive-enhancement <a href="EntryURL"> link is rendered.
	Loading func(ctx context.Context, rc *Context) h.Node

	// Navigate overrides the client navigation call (defaults to
	// window.location.assign(url) on js/wasm). Primarily used for tests or
	// custom navigation wrappers.
	Navigate func(ctx context.Context, url string)
}

// LazyBinary creates a PageFunc that transitions cleanly to a standalone split
// Wasm binary in a fresh linear heap while preserving handoff state.
//
// Invalid EntryURL or WasmURL values are rejected safely without performing an
// open redirect. During SSR (!js || !wasm), it emits a <link rel="preload">
// element when WasmURL is set alongside cfg.Loading or a progressive-enhancement
// link. On js/wasm (or when cfg.Navigate is provided), it schedules a non-blocking
// post-mount rx.Effect that writes handoff state, prefetches WasmURL, and
// triggers navigation.
func LazyBinary(cfg LazyBinaryConfig) PageFunc {
	entryURL, entryErr := ValidateLazyBinaryURL(cfg.EntryURL)
	var wasmURL string
	var wasmErr error
	if cfg.WasmURL != "" {
		wasmURL, wasmErr = ValidateLazyBinaryURL(cfg.WasmURL)
	}
	handoffKey := cfg.HandoffKey
	if handoffKey == "" && entryErr == nil {
		handoffKey = defaultHandoffKeyPrefix + entryURL
	}

	return func(ctx context.Context, rc *Context) h.Node {
		if entryErr != nil || wasmErr != nil {
			return h.Div(
				h.Role("alert"),
				h.Data("fw-lazy-binary-error", "invalid-url"),
				h.T("Invalid lazy route binary configuration."),
			)
		}

		if isWasmRuntime || cfg.Navigate != nil {
			if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
				triggered := false
				rx.Effect(ctx, func(effCtx context.Context, _ *rx.Track) {
					if triggered {
						return
					}
					triggered = true
					if cfg.OnHandoff != nil {
						if data := cfg.OnHandoff(effCtx, rc); data != nil {
							_ = WriteHandoff(effCtx, handoffKey, data)
						}
					}
					if wasmURL != "" {
						_ = PrefetchBinary(wasmURL)
					}
					if cfg.Navigate != nil {
						cfg.Navigate(effCtx, entryURL)
					} else {
						defaultLazyNavigate(effCtx, entryURL)
					}
				})
			}
		}

		var body h.Node
		if cfg.Loading != nil {
			body = cfg.Loading(ctx, rc)
		}
		if body == nil {
			body = h.Div(
				h.Data("fw-lazy-binary", entryURL),
				h.A(
					h.Href(entryURL),
					h.T("Continue to application"),
				),
			)
		}

		if !isWasmRuntime && wasmURL != "" {
			return h.Fragment(
				h.LinkEl(
					h.Rel("preload"),
					h.As("fetch"),
					h.CrossOrigin("anonymous"),
					h.Href(wasmURL),
				),
				body,
			)
		}
		return body
	}
}
