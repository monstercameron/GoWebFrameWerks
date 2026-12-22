// Package storage provides reactive browser storage signals (localStorage,
// sessionStorage), Origin Private File System (OPFS) helpers, and cookie
// utilities with zero-reflection codecs and in-memory native test backends.
package storage

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	// ErrInvalidKey indicates an empty or invalid storage or cookie key.
	ErrInvalidKey = errors.New("storage: key must not be empty")
	// ErrInvalidValue indicates a cookie value or attribute contains forbidden characters (';', '\r', '\n').
	ErrInvalidValue = errors.New("storage: invalid cookie value")
	// ErrInvalidPath indicates an empty or invalid OPFS file path.
	ErrInvalidPath = errors.New("storage: path must not be empty")
	// ErrNotFound indicates a requested file or cookie does not exist.
	ErrNotFound = errors.New("storage: not found")
	// ErrSecurity indicates browser storage access was blocked by security policy.
	ErrSecurity = errors.New("storage: security error")
	// ErrQuotaExceeded indicates browser storage quota was exceeded.
	ErrQuotaExceeded = errors.New("storage: quota exceeded")
	// ErrNoCodec indicates no StorageCodec was configured for a custom type T.
	ErrNoCodec = errors.New("storage: no codec configured for type")
	// ErrUnavailable indicates the requested browser storage API is unavailable.
	ErrUnavailable = errors.New("storage: api unavailable")
)

// Area identifies a Web Storage area.
type Area uint8

const (
	// AreaLocal corresponds to window.localStorage.
	AreaLocal Area = iota
	// AreaSession corresponds to window.sessionStorage.
	AreaSession
)

// StorageCodec encodes and decodes values of type T to/from strings without reflection.
type StorageCodec[T any] interface {
	Encode(v T) (string, error)
	Decode(raw string) (T, error)
}

// StringCodec is a zero-reflection StorageCodec for string.
var StringCodec StorageCodec[string] = stringCodec{}

// IntCodec is a zero-reflection StorageCodec for int.
var IntCodec StorageCodec[int] = intCodec{}

// BoolCodec is a zero-reflection StorageCodec for bool.
var BoolCodec StorageCodec[bool] = boolCodec{}

// Float64Codec is a zero-reflection StorageCodec for float64.
var Float64Codec StorageCodec[float64] = float64Codec{}

type stringCodec struct{}

func (stringCodec) Encode(v string) (string, error)   { return v, nil }
func (stringCodec) Decode(raw string) (string, error) { return raw, nil }

type intCodec struct{}

func (intCodec) Encode(v int) (string, error)   { return strconv.Itoa(v), nil }
func (intCodec) Decode(raw string) (int, error) { return strconv.Atoi(raw) }

type boolCodec struct{}

func (boolCodec) Encode(v bool) (string, error) { return strconv.FormatBool(v), nil }
func (boolCodec) Decode(raw string) (bool, error) {
	return strconv.ParseBool(raw)
}

type float64Codec struct{}

func (float64Codec) Encode(v float64) (string, error) {
	return strconv.FormatFloat(v, 'g', -1, 64), nil
}
func (float64Codec) Decode(raw string) (float64, error) {
	return strconv.ParseFloat(raw, 64)
}

func defaultCodec[T any](zero T) StorageCodec[T] {
	switch any(zero).(type) {
	case string:
		return any(StringCodec).(StorageCodec[T])
	case int:
		return any(IntCodec).(StorageCodec[T])
	case bool:
		return any(BoolCodec).(StorageCodec[T])
	case float64:
		return any(Float64Codec).(StorageCodec[T])
	default:
		return nil
	}
}

// Option configures LocalSignal and SessionSignal.
type Option[T any] func(*signalConfig[T])

type signalConfig[T any] struct {
	codec      StorageCodec[T]
	hasVersion bool
	version    int
	migrate    func(oldVer int, raw string) (T, error)
}

// WithCodec configures a custom StorageCodec[T].
func WithCodec[T any](c StorageCodec[T]) Option[T] {
	return func(cfg *signalConfig[T]) {
		cfg.codec = c
	}
}

// WithVersion configures schema versioning and migration for stored values.
func WithVersion[T any](v int, migrate func(oldVer int, raw string) (T, error)) Option[T] {
	return func(cfg *signalConfig[T]) {
		cfg.hasVersion = true
		cfg.version = v
		cfg.migrate = migrate
	}
}

// SameSite controls the SameSite attribute of a cookie.
type SameSite uint8

const (
	// SameSiteDefault leaves the SameSite attribute to the browser.
	SameSiteDefault SameSite = iota
	// SameSiteLax sends the cookie on same-site and top-level navigations.
	SameSiteLax
	// SameSiteStrict never sends the cookie on cross-site requests.
	SameSiteStrict
	// SameSiteNone sends the cookie on cross-site requests and requires Secure.
	SameSiteNone
)

// CookieOptions configures SetCookie attributes.
type CookieOptions struct {
	Path      string
	Domain    string
	MaxAge    int
	HasMaxAge bool
	Expires   time.Time
	Secure    bool
	SameSite  SameSite
}

// StoredSignal wraps an *rx.Signal[T] backed by Web Storage with reactive error
// reporting and in-memory fallback on SecurityError / QuotaExceededError.
type StoredSignal[T any] struct {
	*rx.Signal[T]
	errSig *rx.Signal[error]
	def    T
	area   Area
	key    string
	codec  StorageCodec[T]
	hasVer bool
	ver    int
	mig    func(oldVer int, raw string) (T, error)
	write  func(key, val string) error
	read   func(key string) (string, bool, error)
	remove func(key string) error
}

// Err returns the most recent storage error (reactive read).
func (s *StoredSignal[T]) Err(t *rx.Track) error {
	return s.errSig.Get(t)
}

// Set updates the reactive signal and persists the encoded value to storage.
// If storage fails (e.g. SecurityError or QuotaExceededError), the in-memory
// signal value is preserved and Err is updated.
func (s *StoredSignal[T]) Set(v T) {
	s.Signal.Set(v)
	if s.codec == nil {
		s.errSig.Set(ErrNoCodec)
		return
	}
	raw, err := s.codec.Encode(v)
	if err != nil {
		s.errSig.Set(err)
		return
	}
	if s.hasVer {
		raw = encodeVersioned(s.ver, raw)
	}
	if s.write != nil {
		if err := s.write(s.key, raw); err != nil {
			s.errSig.Set(err)
			return
		}
	}
	s.errSig.Set(nil)
}

// Update atomically transforms the current value using fn and persists it.
func (s *StoredSignal[T]) Update(fn func(T) T) {
	if fn == nil {
		return
	}
	s.Set(fn(s.Peek()))
}

// Remove deletes the key from storage and resets the signal to its default value.
func (s *StoredSignal[T]) Remove() {
	s.Signal.Set(s.def)
	if s.remove != nil {
		if err := s.remove(s.key); err != nil {
			s.errSig.Set(err)
			return
		}
	}
	s.errSig.Set(nil)
}

func (s *StoredSignal[T]) applyRemote(raw string, removed bool) {
	if removed {
		s.Signal.Set(s.def)
		s.errSig.Set(nil)
		return
	}
	val, _, err := decodeStored(raw, s.def, s.codec, s.hasVer, s.ver, s.mig)
	if err != nil {
		s.errSig.Set(err)
		return
	}
	// Skip write-back on remote storage events to prevent echo loops.
	s.Signal.Set(val)
	s.errSig.Set(nil)
}

// Reload refreshes the signal from the underlying storage backend without writing back.
func (s *StoredSignal[T]) Reload() {
	if s == nil || s.key == "" || s.read == nil || s.codec == nil {
		return
	}
	raw, found, err := s.read(s.key)
	if err != nil {
		s.errSig.Set(err)
		return
	}
	if !found {
		s.Signal.Set(s.def)
		s.errSig.Set(nil)
		return
	}
	val, _, decErr := decodeStored(raw, s.def, s.codec, s.hasVer, s.ver, s.mig)
	if decErr != nil {
		s.errSig.Set(decErr)
		return
	}
	s.Signal.Set(val)
	s.errSig.Set(nil)
}

const versionPrefix = "\x00fwv:"

func encodeVersioned(ver int, payload string) string {
	return versionPrefix + strconv.Itoa(ver) + ":" + payload
}

func decodeVersioned(raw string) (ver int, payload string, versioned bool) {
	if !strings.HasPrefix(raw, versionPrefix) {
		return 0, raw, false
	}
	rest := raw[len(versionPrefix):]
	idx := strings.IndexByte(rest, ':')
	if idx < 0 {
		return 0, raw, false
	}
	v, err := strconv.Atoi(rest[:idx])
	if err != nil {
		return 0, raw, false
	}
	return v, rest[idx+1:], true
}

func decodeStored[T any](
	raw string,
	def T,
	codec StorageCodec[T],
	hasVer bool,
	targetVer int,
	migrate func(oldVer int, raw string) (T, error),
) (val T, migrated bool, err error) {
	if codec == nil {
		return def, false, ErrNoCodec
	}
	if !hasVer {
		v, err := codec.Decode(raw)
		if err != nil {
			return def, false, err
		}
		return v, false, nil
	}
	oldVer, payload, _ := decodeVersioned(raw)
	if oldVer == targetVer {
		v, err := codec.Decode(payload)
		if err != nil {
			return def, false, err
		}
		return v, false, nil
	}
	if migrate != nil {
		v, err := migrate(oldVer, payload)
		if err != nil {
			return def, false, err
		}
		return v, true, nil
	}
	v, err := codec.Decode(payload)
	if err != nil {
		return def, false, err
	}
	return v, true, nil
}

// LocalSignal returns a reactive StoredSignal backed by window.localStorage.
// Calls sharing the same *rx.Runtime and key return the same StoredSignal.
func LocalSignal[T any](ctx context.Context, key string, def T, opts ...Option[T]) *StoredSignal[T] {
	return newStoredSignal(ctx, AreaLocal, key, def, opts...)
}

// SessionSignal returns a reactive StoredSignal backed by window.sessionStorage.
// Calls sharing the same *rx.Runtime and key return the same StoredSignal.
func SessionSignal[T any](ctx context.Context, key string, def T, opts ...Option[T]) *StoredSignal[T] {
	return newStoredSignal(ctx, AreaSession, key, def, opts...)
}

type regKey struct {
	area Area
	key  string
}

type regEntry struct {
	sig      any
	onRemote func(raw string, removed bool)
}

type keyRegistry struct {
	mu      sync.Mutex
	entries map[regKey]*regEntry
	owners  map[*rx.Owner]struct{}
}

func newKeyRegistry() *keyRegistry {
	return &keyRegistry{
		entries: make(map[regKey]*regEntry),
		owners:  make(map[*rx.Owner]struct{}),
	}
}

func (r *keyRegistry) get(area Area, key string) (*regEntry, bool) {
	r.mu.Lock()
	e, ok := r.entries[regKey{area: area, key: key}]
	r.mu.Unlock()
	return e, ok
}

func (r *keyRegistry) set(area Area, key string, e *regEntry) {
	r.mu.Lock()
	r.entries[regKey{area: area, key: key}] = e
	r.mu.Unlock()
}

func (r *keyRegistry) notifyRemote(area Area, key, newVal string, removed bool) {
	r.mu.Lock()
	e, ok := r.entries[regKey{area: area, key: key}]
	r.mu.Unlock()
	if ok && e.onRemote != nil {
		e.onRemote(newVal, removed)
	}
}

func (r *keyRegistry) notifyRemoteClear(area Area) {
	r.mu.Lock()
	cbs := make([]func(string, bool), 0, len(r.entries))
	for k, e := range r.entries {
		if k.area == area && e != nil && e.onRemote != nil {
			cbs = append(cbs, e.onRemote)
		}
	}
	r.mu.Unlock()
	for _, cb := range cbs {
		cb("", true)
	}
}

var (
	rtRegistriesMu sync.Mutex
	rtRegistries   = make(map[*rx.Runtime]*keyRegistry)
)

func registryForContext(ctx context.Context, fallback *keyRegistry) *keyRegistry {
	rt, ok := rx.RuntimeFromContext(ctx)
	if !ok || rt == nil {
		return fallback
	}
	o, hasOwner := rx.OwnerFromContext(ctx)
	if hasOwner && o != nil && o.Disposed() {
		return fallback
	}

	attachCleanup := false
	rtRegistriesMu.Lock()
	reg, exists := rtRegistries[rt]
	if !exists {
		reg = newKeyRegistry()
		rtRegistries[rt] = reg
	}
	if hasOwner && o != nil {
		if _, tracked := reg.owners[o]; !tracked {
			reg.owners[o] = struct{}{}
			attachCleanup = true
		}
	}
	rtRegistriesMu.Unlock()

	if attachCleanup {
		o.OnCleanup(func() {
			rtRegistriesMu.Lock()
			if cur, ok := rtRegistries[rt]; ok && cur == reg {
				delete(reg.owners, o)
				if len(reg.owners) == 0 {
					delete(rtRegistries, rt)
				}
			}
			rtRegistriesMu.Unlock()
		})
	}
	return reg
}

func newStoredSignal[T any](ctx context.Context, area Area, key string, def T, opts ...Option[T]) *StoredSignal[T] {
	reg, readFn, writeFn, removeFn := storageAdapter(ctx, area)
	return bindStoredSignal(reg, area, key, def, readFn, writeFn, removeFn, opts)
}

// bindStoredSignal returns the signal for key in reg, creating it from the
// stored value when the registry has none. The read, write and remove
// functions are the backend the signal persists through.
func bindStoredSignal[T any](
	reg *keyRegistry,
	area Area,
	key string,
	def T,
	readFn func(key string) (string, bool, error),
	writeFn func(key, val string) error,
	removeFn func(key string) error,
	opts []Option[T],
) *StoredSignal[T] {
	var cfg signalConfig[T]
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.codec == nil {
		cfg.codec = defaultCodec(def)
	}

	if key != "" && reg != nil {
		if existing, ok := reg.get(area, key); ok {
			if typed, ok := existing.sig.(*StoredSignal[T]); ok {
				return typed
			}
		}
	}

	initial := def
	var initErr error
	if key == "" {
		initErr = ErrInvalidKey
	} else if cfg.codec == nil {
		initErr = ErrNoCodec
	} else if readFn != nil {
		raw, found, err := readFn(key)
		if err != nil {
			initErr = err
		} else if found {
			val, migrated, decErr := decodeStored(raw, def, cfg.codec, cfg.hasVersion, cfg.version, cfg.migrate)
			if decErr != nil {
				initErr = decErr
			} else {
				initial = val
				if migrated && writeFn != nil {
					if enc, encErr := cfg.codec.Encode(val); encErr == nil {
						if cfg.hasVersion {
							enc = encodeVersioned(cfg.version, enc)
						}
						if wErr := writeFn(key, enc); wErr != nil {
							initErr = wErr
						}
					}
				}
			}
		}
	}

	sig := rx.NewEqual(initial, func(_, _ T) bool { return false })
	errSig := rx.NewEqual[error](initErr, func(a, b error) bool { return a == b })

	s := &StoredSignal[T]{
		Signal: sig,
		errSig: errSig,
		def:    def,
		area:   area,
		key:    key,
		codec:  cfg.codec,
		hasVer: cfg.hasVersion,
		ver:    cfg.version,
		mig:    cfg.migrate,
		write:  writeFn,
		read:   readFn,
		remove: removeFn,
	}

	if key != "" && reg != nil {
		reg.set(area, key, &regEntry{
			sig:      s,
			onRemote: s.applyRemote,
		})
	}
	return s
}

// CookieSignal returns a reactive StoredSignal backed by the named cookie. Set
// writes the encoded value with opts (Path, MaxAge, Secure, SameSite and the
// rest); Remove expires the cookie and resets the signal to def. Cookies have
// no cross-tab storage event, so a change made elsewhere shows up on Reload.
//
// On the server the cookie lives in the request's storage, so it reads the
// visitor's cookies during SSR (see Cookie) and a Set does not reach the
// browser. Use rpc.SetCookie to send a cookie with the SSR response.
// Calls sharing the same *rx.Runtime and name return the same StoredSignal.
func CookieSignal[T any](ctx context.Context, name string, def T, opts CookieOptions, sopts ...Option[T]) *StoredSignal[T] {
	reg := registryForContext(ctx, newKeyRegistry())
	readFn := func(key string) (string, bool, error) {
		v, err := Cookie(ctx, key)
		if errors.Is(err, ErrNotFound) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		return v, true, nil
	}
	writeFn := func(key, val string) error { return SetCookie(ctx, key, val, opts) }
	removeFn := func(key string) error { return DeleteCookie(ctx, key) }
	return bindStoredSignal(reg, areaCookie, name, def, readFn, writeFn, removeFn, sopts)
}

// areaCookie namespaces cookie signals in a keyRegistry, so a cookie and a
// Web Storage key with the same name stay separate signals.
const areaCookie Area = AreaSession + 1

func validateCookieName(name string) error {
	if name == "" || strings.ContainsAny(name, ";=\r\n") {
		return ErrInvalidKey
	}
	return nil
}

func validateCookieValue(val string) error {
	if strings.ContainsAny(val, ";\r\n") {
		return ErrInvalidValue
	}
	return nil
}

func validateCookie(name, val string, opts CookieOptions) error {
	if err := validateCookieName(name); err != nil {
		return err
	}
	if err := validateCookieValue(val); err != nil {
		return err
	}
	if strings.ContainsAny(opts.Path, ";\r\n") || strings.ContainsAny(opts.Domain, ";\r\n") {
		return ErrInvalidValue
	}
	return nil
}

func buildCookieString(name, val string, opts CookieOptions) (string, error) {
	if err := validateCookie(name, val, opts); err != nil {
		return "", err
	}
	return formatCookieString(name, val, opts), nil
}

func formatCookieString(name, val string, opts CookieOptions) string {
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('=')
	b.WriteString(val)
	if opts.Path != "" {
		b.WriteString("; Path=")
		b.WriteString(opts.Path)
	}
	if opts.Domain != "" {
		b.WriteString("; Domain=")
		b.WriteString(opts.Domain)
	}
	if opts.HasMaxAge || opts.MaxAge != 0 {
		b.WriteString("; Max-Age=")
		b.WriteString(strconv.Itoa(opts.MaxAge))
	}
	if !opts.Expires.IsZero() {
		b.WriteString("; Expires=")
		b.WriteString(opts.Expires.UTC().Format(time.RFC1123))
	}
	if opts.Secure {
		b.WriteString("; Secure")
	}
	switch opts.SameSite {
	case SameSiteLax:
		b.WriteString("; SameSite=Lax")
	case SameSiteStrict:
		b.WriteString("; SameSite=Strict")
	case SameSiteNone:
		b.WriteString("; SameSite=None")
	}
	return b.String()
}

func parseCookieHeader(header, name string) (string, bool) {
	if header == "" || name == "" {
		return "", false
	}
	start := 0
	for start <= len(header) {
		end := strings.IndexByte(header[start:], ';')
		var part string
		if end < 0 {
			part = header[start:]
			start = len(header) + 1
		} else {
			part = header[start : start+end]
			start += end + 1
		}
		part = strings.TrimSpace(part)
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		if part[:eq] == name {
			return part[eq+1:], true
		}
	}
	return "", false
}
