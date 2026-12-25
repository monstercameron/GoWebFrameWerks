//go:build !js || !wasm

package storage

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/reqdep"
)

type storageCtxKey struct{}

// Storage is a thread-safe in-memory backend for Web Storage, OPFS, and cookies
// on native/SSR targets, enabling 100% isolated unit tests.
type Storage struct {
	mu         sync.RWMutex
	local      map[string]string
	session    map[string]string
	opfs       map[string][]byte
	cookies    map[string]string
	areaErrs   map[Area]error
	fallback   *keyRegistry
	registries []*keyRegistry
}

// NewMemoryStorage creates a new isolated in-memory Storage backend.
func NewMemoryStorage() *Storage {
	fb := newKeyRegistry()
	return &Storage{
		local:      make(map[string]string),
		session:    make(map[string]string),
		opfs:       make(map[string][]byte),
		cookies:    make(map[string]string),
		areaErrs:   make(map[Area]error),
		fallback:   fb,
		registries: []*keyRegistry{fb},
	}
}

// WithStorage attaches an isolated Storage backend to ctx. An SSR render
// attaches a new Storage per request, seeded with the request's cookies, so
// use this to share state between calls outside a render (tests, tools).
func WithStorage(ctx context.Context, s *Storage) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, storageCtxKey{}, s)
}

// storageFromContext returns the Storage attached with WithStorage. A context
// without one gets a new empty Storage on every call, so nothing written
// through it can be read by another caller. There is deliberately no
// process-wide fallback: on the server every request would share it. SSR
// renders attach a per-request Storage (see app), and a signal or cookie call
// outside a render stays private to that call's binding.
func storageFromContext(ctx context.Context) *Storage {
	if ctx != nil {
		if s, ok := ctx.Value(storageCtxKey{}).(*Storage); ok && s != nil {
			return s
		}
	}
	return NewMemoryStorage()
}

// SetError injects a simulated error (e.g. ErrSecurity or ErrQuotaExceeded)
// for subsequent reads and writes on area. Pass nil to clear.
func (s *Storage) SetError(area Area, err error) {
	s.mu.Lock()
	if err == nil {
		delete(s.areaErrs, area)
	} else {
		s.areaErrs[area] = err
	}
	s.mu.Unlock()
}

// RawGet returns the raw stored string for area and key.
func (s *Storage) RawGet(area Area, key string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.areaMapLocked(area)
	v, ok := m[key]
	return v, ok
}

// RawSet writes a raw string directly into area without triggering signals.
func (s *Storage) RawSet(area Area, key, val string) {
	s.mu.Lock()
	s.areaMapLocked(area)[key] = val
	s.mu.Unlock()
}

// SimulateStorageEvent simulates a cross-tab storage event on area, updating
// the backing store and notifying registered StoredSignals without write-back.
func (s *Storage) SimulateStorageEvent(area Area, key, newValue string, present bool) {
	s.mu.Lock()
	m := s.areaMapLocked(area)
	if present {
		m[key] = newValue
	} else {
		delete(m, key)
	}
	regs := make([]*keyRegistry, len(s.registries))
	copy(regs, s.registries)
	s.mu.Unlock()

	for _, reg := range regs {
		reg.notifyRemote(area, key, newValue, !present)
	}
}

func (s *Storage) areaMapLocked(area Area) map[string]string {
	if area == AreaSession {
		return s.session
	}
	return s.local
}

func (s *Storage) registerRegistry(reg *keyRegistry) {
	s.mu.Lock()
	for _, r := range s.registries {
		if r == reg {
			s.mu.Unlock()
			return
		}
	}
	s.registries = append(s.registries, reg)
	s.mu.Unlock()
}

func storageAdapter(ctx context.Context, area Area) (
	reg *keyRegistry,
	readFn func(key string) (string, bool, error),
	writeFn func(key, val string) error,
	removeFn func(key string) error,
) {
	st := storageFromContext(ctx)
	reg = registryForContext(ctx, st.fallback)
	st.registerRegistry(reg)

	readFn = func(key string) (string, bool, error) {
		st.mu.RLock()
		defer st.mu.RUnlock()
		if err := st.areaErrs[area]; err != nil {
			return "", false, err
		}
		v, ok := st.areaMapLocked(area)[key]
		return v, ok, nil
	}
	writeFn = func(key, val string) error {
		st.mu.Lock()
		defer st.mu.Unlock()
		if err := st.areaErrs[area]; err != nil {
			return err
		}
		st.areaMapLocked(area)[key] = val
		return nil
	}
	removeFn = func(key string) error {
		st.mu.Lock()
		defer st.mu.Unlock()
		if err := st.areaErrs[area]; err != nil {
			return err
		}
		delete(st.areaMapLocked(area), key)
		return nil
	}
	return reg, readFn, writeFn, removeFn
}

func normalizeOPFSPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	path = strings.TrimPrefix(path, "/")
	if path == "" {
		return "", ErrInvalidPath
	}
	return path, nil
}

// ReadFile reads the contents of path from OPFS (or the in-memory backend on native).
func ReadFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	norm, err := normalizeOPFSPath(path)
	if err != nil {
		return nil, err
	}
	st := storageFromContext(ctx)
	st.mu.RLock()
	data, ok := st.opfs[norm]
	st.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	return cp, nil
}

// WriteFile writes data to path in OPFS (or the in-memory backend on native).
func WriteFile(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	norm, err := normalizeOPFSPath(path)
	if err != nil {
		return err
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	st := storageFromContext(ctx)
	st.mu.Lock()
	st.opfs[norm] = cp
	st.mu.Unlock()
	return nil
}

// RemoveFile removes path from OPFS (or the in-memory backend on native).
func RemoveFile(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	norm, err := normalizeOPFSPath(path)
	if err != nil {
		return err
	}
	st := storageFromContext(ctx)
	st.mu.Lock()
	_, ok := st.opfs[norm]
	if ok {
		delete(st.opfs, norm)
	}
	st.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	return nil
}

// ListFiles lists all file paths stored in OPFS (sorted on native).
func ListFiles(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	st := storageFromContext(ctx)
	st.mu.RLock()
	files := make([]string, 0, len(st.opfs))
	for k := range st.opfs {
		files = append(files, k)
	}
	st.mu.RUnlock()
	sort.Strings(files)
	return files, nil
}

// Cookie returns the value of the named cookie, or ErrNotFound if absent. During
// SSR it reads the request's cookies, and the read marks the render as
// request-dependent, so the SSR route cache does not store it.
func Cookie(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if name == "" {
		return "", ErrInvalidKey
	}
	reqdep.NoteRead(ctx)
	st := storageFromContext(ctx)
	st.mu.RLock()
	val, ok := st.cookies[name]
	st.mu.RUnlock()
	if !ok {
		return "", ErrNotFound
	}
	return val, nil
}

// SetCookie sets a cookie with the given name, value, and options.
func SetCookie(ctx context.Context, name, val string, opts CookieOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if name == "" {
		return ErrInvalidKey
	}
	st := storageFromContext(ctx)
	st.mu.Lock()
	if (opts.HasMaxAge && opts.MaxAge <= 0) || opts.MaxAge < 0 {
		delete(st.cookies, name)
	} else {
		st.cookies[name] = val
	}
	st.mu.Unlock()
	return nil
}

// DeleteCookie deletes the named cookie.
func DeleteCookie(ctx context.Context, name string) error {
	return DeleteCookieWithOptions(ctx, name, CookieOptions{Path: "/"})
}

// DeleteCookieWithOptions deletes the named cookie with matching options.
func DeleteCookieWithOptions(ctx context.Context, name string, _ CookieOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if name == "" {
		return ErrInvalidKey
	}
	st := storageFromContext(ctx)
	st.mu.Lock()
	delete(st.cookies, name)
	st.mu.Unlock()
	return nil
}
