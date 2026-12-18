package flags

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Source is a live, subscribable key-value flag source (for example, backed by
// SSE, WebSocket, RPC polling, or a remote feature-flag service).
type Source interface {
	Get(key string) (any, bool)
	Subscribe(fn func()) (unsubscribe func())
}

// ExposureEvent records a single feature flag evaluation for analytics,
// experimentation tracking, or audit logging.
type ExposureEvent struct {
	Key       string
	Value     any
	Defaulted bool
	Timestamp time.Time
}

type remoteConfig struct {
	onExposure func(ExposureEvent)
}

// Option configures a RemoteFlags provider.
type Option func(*remoteConfig)

// WithOnExposure registers a callback invoked whenever a flag is evaluated.
func WithOnExposure(fn func(ExposureEvent)) Option {
	return func(cfg *remoteConfig) {
		cfg.onExposure = fn
	}
}

type reactiveProvider interface {
	bindEnabled(ctx context.Context, flag string) rx.Getter[bool]
	bindVariant(ctx context.Context, flag string) rx.Getter[string]
}

// RemoteFlags is a reactive Provider backed by a live Source (such as an SSE,
// WebSocket, or RPC flag stream). When the underlying Source notifies
// subscribers of changes, reactive bindings created via BindEnabled,
// BindVariant, BindBool, BindString, or Bind automatically re-evaluate.
type RemoteFlags struct {
	mu         sync.RWMutex
	src        Source
	unsub      func()
	version    *rx.Signal[uint64]
	verCount   uint64
	onExposure func(ExposureEvent)
	closed     bool
	stopCtx    func() bool
}

// NewRemoteFlags constructs a RemoteFlags provider bound to ctx's lifetime.
// When ctx is cancelled or its rx.Owner is disposed, the underlying Source
// subscription is cleaned up automatically.
func NewRemoteFlags(ctx context.Context, src Source, opts ...Option) *RemoteFlags {
	var cfg remoteConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	rf := &RemoteFlags{
		version:    rx.New[uint64](0),
		onExposure: cfg.onExposure,
	}

	if src != nil {
		rf.SetSource(src)
	}

	if ctx != nil {
		if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
			owner.OnCleanup(rf.Close)
		}
		if ctx.Done() != nil {
			rf.mu.Lock()
			if !rf.closed {
				rf.stopCtx = context.AfterFunc(ctx, rf.Close)
			}
			rf.mu.Unlock()
		}
	}

	return rf
}

func (rf *RemoteFlags) bump() {
	if rf == nil {
		return
	}
	rf.mu.Lock()
	if rf.closed {
		rf.mu.Unlock()
		return
	}
	rf.verCount++
	next := rf.verCount
	rf.mu.Unlock()
	rf.version.Set(next)
}

// SetSource replaces the underlying flag Source, unsubscribing from any
// previous Source, subscribing to src, and notifying reactive readers.
func (rf *RemoteFlags) SetSource(src Source) {
	if rf == nil {
		return
	}
	rf.mu.Lock()
	if rf.closed {
		rf.mu.Unlock()
		return
	}
	oldUnsub := rf.unsub
	rf.unsub = nil
	rf.src = src
	rf.verCount++
	next := rf.verCount
	rf.mu.Unlock()

	if oldUnsub != nil {
		oldUnsub()
	}

	if src != nil {
		unsub := src.Subscribe(rf.bump)
		rf.mu.Lock()
		if rf.closed || rf.src != src {
			rf.mu.Unlock()
			if unsub != nil {
				unsub()
			}
			return
		}
		rf.unsub = unsub
		rf.mu.Unlock()
	}

	rf.version.Set(next)
}

// Close unsubscribes from the current Source and prevents further updates.
func (rf *RemoteFlags) Close() {
	if rf == nil {
		return
	}
	rf.mu.Lock()
	if rf.closed {
		rf.mu.Unlock()
		return
	}
	rf.closed = true
	unsub := rf.unsub
	rf.unsub = nil
	sc := rf.stopCtx
	rf.stopCtx = nil
	rf.mu.Unlock()

	if sc != nil {
		sc()
	}
	if unsub != nil {
		unsub()
	}
}

func (rf *RemoteFlags) readSource(key string) (any, bool, func(ExposureEvent)) {
	rf.mu.RLock()
	src := rf.src
	hook := rf.onExposure
	rf.mu.RUnlock()
	if src == nil {
		return nil, false, hook
	}
	v, ok := src.Get(key)
	return v, ok, hook
}

func emitExposure(hook func(ExposureEvent), key string, val any, defaulted bool) {
	if hook != nil {
		hook(ExposureEvent{
			Key:       key,
			Value:     val,
			Defaulted: defaulted,
			Timestamp: time.Now(),
		})
	}
}

// Get retrieves the raw value for key and emits an ExposureEvent.
func (rf *RemoteFlags) Get(key string) (any, bool) {
	if rf == nil {
		return nil, false
	}
	v, ok, hook := rf.readSource(key)
	emitExposure(hook, key, v, !ok)
	return v, ok
}

// Bool evaluates a boolean flag with fallback and emits an ExposureEvent.
func (rf *RemoteFlags) Bool(key string, fallback bool) bool {
	if rf == nil {
		return fallback
	}
	v, ok, hook := rf.readSource(key)
	if ok {
		if b, isBool := v.(bool); isBool {
			emitExposure(hook, key, b, false)
			return b
		}
	}
	emitExposure(hook, key, fallback, true)
	return fallback
}

// String evaluates a string flag with fallback and emits an ExposureEvent.
func (rf *RemoteFlags) String(key string, fallback string) string {
	if rf == nil {
		return fallback
	}
	v, ok, hook := rf.readSource(key)
	if ok {
		if s, isStr := v.(string); isStr {
			emitExposure(hook, key, s, false)
			return s
		}
	}
	emitExposure(hook, key, fallback, true)
	return fallback
}

// Enabled implements Provider, evaluating flag as a boolean (defaulting to false).
func (rf *RemoteFlags) Enabled(_ context.Context, flag string) bool {
	return rf.Bool(flag, false)
}

// Variant implements Provider, evaluating flag as a string variant (defaulting to "").
func (rf *RemoteFlags) Variant(_ context.Context, flag string) string {
	return rf.String(flag, "")
}

// Snapshot implements Provider. If the underlying Source implements
// Snapshot() map[string]bool, a detached copy is returned.
func (rf *RemoteFlags) Snapshot(_ context.Context) map[string]bool {
	if rf == nil {
		return nil
	}
	rf.mu.RLock()
	src := rf.src
	rf.mu.RUnlock()
	if snapSrc, ok := src.(interface{ Snapshot() map[string]bool }); ok && snapSrc != nil {
		raw := snapSrc.Snapshot()
		if len(raw) == 0 {
			return nil
		}
		out := make(map[string]bool, len(raw))
		for k, v := range raw {
			out[k] = v
		}
		return out
	}
	return nil
}

// BindEnabled returns a reactive Getter[bool] that re-evaluates flag whenever
// the underlying Source notifies of changes.
func (rf *RemoteFlags) BindEnabled(flag string) rx.Getter[bool] {
	return rf.BindBool(flag, false)
}

// BindVariant returns a reactive Getter[string] that re-evaluates flag's
// variant whenever the underlying Source notifies of changes.
func (rf *RemoteFlags) BindVariant(flag string) rx.Getter[string] {
	return rf.BindString(flag, "")
}

// BindBool returns a reactive Getter[bool] for key with the given fallback.
func (rf *RemoteFlags) BindBool(key string, fallback bool) rx.Getter[bool] {
	if rf == nil {
		return func(*rx.Track) bool { return fallback }
	}
	return func(t *rx.Track) bool {
		_ = rf.version.Get(t)
		return rf.Bool(key, fallback)
	}
}

// BindString returns a reactive Getter[string] for key with the given fallback.
func (rf *RemoteFlags) BindString(key string, fallback string) rx.Getter[string] {
	if rf == nil {
		return func(*rx.Track) string { return fallback }
	}
	return func(t *rx.Track) string {
		_ = rf.version.Get(t)
		return rf.String(key, fallback)
	}
}

// Bind returns a reactive Getter[any] for key, yielding fallback when unset.
func (rf *RemoteFlags) Bind(key string, fallback any) rx.Getter[any] {
	if rf == nil {
		return func(*rx.Track) any { return fallback }
	}
	return func(t *rx.Track) any {
		_ = rf.version.Get(t)
		v, ok, hook := rf.readSource(key)
		if !ok {
			emitExposure(hook, key, fallback, true)
			return fallback
		}
		emitExposure(hook, key, v, false)
		return v
	}
}

func (rf *RemoteFlags) bindEnabled(_ context.Context, flag string) rx.Getter[bool] {
	return rf.BindEnabled(flag)
}

func (rf *RemoteFlags) bindVariant(_ context.Context, flag string) rx.Getter[string] {
	return rf.BindVariant(flag)
}

// MemorySource is a thread-safe in-memory Source that broadcasts flag updates
// to all subscribers (useful for SSE/RPC flag push adapters and testing).
type MemorySource struct {
	mu     sync.RWMutex
	values map[string]any
	nextID uint64
	subs   map[uint64]func()
}

// NewMemorySource creates a MemorySource seeded with a defensive copy of initial.
func NewMemorySource(initial map[string]any) *MemorySource {
	cp := make(map[string]any, len(initial))
	for k, v := range initial {
		cp[k] = v
	}
	return &MemorySource{
		values: cp,
		subs:   make(map[uint64]func()),
	}
}

// Get implements Source.
func (m *MemorySource) Get(key string) (any, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.RLock()
	v, ok := m.values[key]
	m.mu.RUnlock()
	return v, ok
}

// Subscribe implements Source, returning an idempotent unsubscribe function.
func (m *MemorySource) Subscribe(fn func()) (unsubscribe func()) {
	if m == nil || fn == nil {
		return func() {}
	}
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	if m.subs == nil {
		m.subs = make(map[uint64]func())
	}
	m.subs[id] = fn
	m.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			delete(m.subs, id)
			m.mu.Unlock()
		})
	}
}

// Set updates a single flag key and notifies all subscribers.
func (m *MemorySource) Set(key string, val any) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.values == nil {
		m.values = make(map[string]any)
	}
	m.values[key] = val
	subs := m.snapshotSubsLocked()
	m.mu.Unlock()

	for _, fn := range subs {
		fn()
	}
}

// SetAll atomically replaces all flag values and notifies all subscribers.
func (m *MemorySource) SetAll(vals map[string]any) {
	if m == nil {
		return
	}
	cp := make(map[string]any, len(vals))
	for k, v := range vals {
		cp[k] = v
	}
	m.mu.Lock()
	m.values = cp
	subs := m.snapshotSubsLocked()
	m.mu.Unlock()

	for _, fn := range subs {
		fn()
	}
}

// Delete removes key and notifies all subscribers if key existed.
func (m *MemorySource) Delete(key string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if _, ok := m.values[key]; !ok {
		m.mu.Unlock()
		return
	}
	delete(m.values, key)
	subs := m.snapshotSubsLocked()
	m.mu.Unlock()

	for _, fn := range subs {
		fn()
	}
}

// Snapshot returns a detached copy of all boolean flag states in MemorySource.
func (m *MemorySource) Snapshot() map[string]bool {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out map[string]bool
	for k, v := range m.values {
		if b, ok := v.(bool); ok {
			if out == nil {
				out = make(map[string]bool)
			}
			out[k] = b
		}
	}
	return out
}

func (m *MemorySource) snapshotSubsLocked() []func() {
	if len(m.subs) == 0 {
		return nil
	}
	out := make([]func(), 0, len(m.subs))
	for _, fn := range m.subs {
		out = append(out, fn)
	}
	return out
}
