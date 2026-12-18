//go:build !js || !wasm

package testkit

import (
	"context"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

// WithBroadcastHub attaches an isolated *realtime.BroadcastHub to ctx so tests
// and multi-tab harnesses can retrieve a shared BroadcastChannel hub from context
// and route realtime.OpenChannel calls through it.
func WithBroadcastHub(ctx context.Context, hub *realtime.BroadcastHub) context.Context {
	return realtime.WithBroadcastHub(ctx, hub)
}

// BroadcastHubFromContext returns the *realtime.BroadcastHub attached to ctx,
// or nil if none was attached.
func BroadcastHubFromContext(ctx context.Context) *realtime.BroadcastHub {
	return realtime.BroadcastHubFromContext(ctx)
}

// MultiTab coordinates multiple isolated *Env browser tabs that share a single
// in-memory Web Storage backend, a single IndexedDB Manager, and isolated
// BroadcastChannel hubs (both realtime and storage), while keeping each tab's
// reactive runtime, DOM tree, clock, and owner lifecycle completely isolated.
type MultiTab struct {
	t          testing.TB
	tabs       []*Env
	cancels    []context.CancelFunc
	storage    *storage.Storage
	storageHub *storage.BroadcastHub
	idb        *idb.Manager
	hub        *realtime.BroadcastHub

	mu       sync.Mutex
	channels []*realtime.BroadcastBus
	closed   bool
}

// NewMultiTab creates count (default 2) isolated *Env tabs sharing a single
// in-memory storage.Storage, storage.BroadcastHub, idb.Manager, and
// realtime.BroadcastHub. Cleanup is registered automatically on t.Cleanup.
func NewMultiTab(t testing.TB, count ...int) *MultiTab {
	t.Helper()

	n := 2
	if len(count) > 0 && count[0] > 0 {
		n = count[0]
	}

	st := storage.NewMemoryStorage()
	stHub := storage.NewBroadcastHub()
	mgr := idb.NewMemoryManager()
	hub := realtime.NewBroadcastHub()

	mt := &MultiTab{
		t:          t,
		tabs:       make([]*Env, n),
		cancels:    make([]context.CancelFunc, n),
		storage:    st,
		storageHub: stHub,
		idb:        mgr,
		hub:        hub,
	}

	for i := 0; i < n; i++ {
		env := New(t)
		tabCtx, cancel := context.WithCancel(env.ctx)
		tabCtx = storage.WithStorage(tabCtx, st)
		tabCtx = storage.WithBroadcastHub(tabCtx, stHub)
		tabCtx = idb.WithManager(tabCtx, mgr)
		tabCtx = realtime.WithBroadcastHub(tabCtx, hub)
		env.storage = st
		env.ctx = tabCtx
		mt.tabs[i] = env
		mt.cancels[i] = cancel
	}

	t.Cleanup(func() {
		mt.Close()
	})

	return mt
}

// Len returns the number of tabs managed by this MultiTab harness.
func (m *MultiTab) Len() int {
	if m == nil {
		return 0
	}
	return len(m.tabs)
}

// Tab returns the i-th tab's *Env, or nil if i is out of range.
func (m *MultiTab) Tab(i int) *Env {
	if m == nil || i < 0 || i >= len(m.tabs) {
		return nil
	}
	return m.tabs[i]
}

// TabA returns the first tab's *Env (Tab(0)).
func (m *MultiTab) TabA() *Env {
	return m.Tab(0)
}

// TabB returns the second tab's *Env (Tab(1)).
func (m *MultiTab) TabB() *Env {
	return m.Tab(1)
}

// Context returns the i-th tab's context with the shared storage.Storage,
// idb.Manager, and realtime.BroadcastHub injected.
func (m *MultiTab) Context(i int) context.Context {
	tab := m.Tab(i)
	if tab == nil {
		return context.Background()
	}
	return tab.Ctx()
}

// Storage returns the shared in-memory Web Storage backend across all tabs.
func (m *MultiTab) Storage() *storage.Storage {
	if m == nil {
		return nil
	}
	return m.storage
}

// IDB returns the shared in-memory IndexedDB Manager across all tabs.
func (m *MultiTab) IDB() *idb.Manager {
	if m == nil {
		return nil
	}
	return m.idb
}

// Hub returns the shared in-memory BroadcastChannel hub across all tabs.
func (m *MultiTab) Hub() *realtime.BroadcastHub {
	if m == nil {
		return nil
	}
	return m.hub
}

// OpenChannel opens a named BroadcastChannel for tab i on the shared BroadcastHub.
// The channel is automatically closed synchronously when Close() or t.Cleanup runs.
func (m *MultiTab) OpenChannel(i int, name string) (*realtime.BroadcastBus, error) {
	if m == nil {
		return nil, realtime.ErrClosed
	}
	tab := m.Tab(i)
	if tab == nil {
		return nil, realtime.ErrClosed
	}
	bus, err := realtime.OpenChannelWithHub(tab.Ctx(), m.hub, name)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = bus.Close()
		return nil, realtime.ErrClosed
	}
	m.channels = append(m.channels, bus)
	m.mu.Unlock()
	return bus, nil
}

// Mount mounts render into tab i's isolated headless TestDOM using tab i's
// reactive runtime and context (with shared storage, IndexedDB, and BroadcastHub).
func (m *MultiTab) Mount(i int, render func(ctx context.Context) h.Node) *TestDOM {
	if m == nil {
		return nil
	}
	m.t.Helper()
	tab := m.Tab(i)
	if tab == nil {
		m.t.Fatalf("testkit.MultiTab.Mount: tab index %d out of range [0, %d)", i, len(m.tabs))
		return nil
	}
	dom := newTestDOM(m.t, tab, tab.ctx, tab.rootOwner)
	tab.registerDOM(dom)

	rxinternal.BeginMount(tab.rt)
	if render != nil {
		dom.mountNode(tab.ctx, dom.root, render(tab.ctx))
	}
	rxinternal.EndMount(tab.rt)
	tab.Flush()
	return dom
}

// SetStorageBlocked toggles simulated private-browsing / SecurityError failures
// on the shared Web Storage and IndexedDB backends.
func (m *MultiTab) SetStorageBlocked(blocked bool) {
	if m == nil {
		return
	}
	if blocked {
		if m.storage != nil {
			m.storage.SetError(storage.AreaLocal, storage.ErrSecurity)
			m.storage.SetError(storage.AreaSession, storage.ErrSecurity)
		}
		if m.idb != nil {
			m.idb.SetOpenError(idb.ErrSecurity)
		}
		return
	}
	if m.storage != nil {
		m.storage.SetError(storage.AreaLocal, nil)
		m.storage.SetError(storage.AreaSession, nil)
	}
	if m.idb != nil {
		m.idb.SetOpenError(nil)
	}
}

// Close cancels all tab contexts and disposes all tab environments.
// Close is safe to call multiple times.
func (m *MultiTab) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	channels := append([]*realtime.BroadcastBus(nil), m.channels...)
	m.channels = nil
	cancels := append([]context.CancelFunc(nil), m.cancels...)
	tabs := append([]*Env(nil), m.tabs...)
	m.mu.Unlock()

	for _, ch := range channels {
		if ch != nil {
			_ = ch.Close()
		}
	}
	for _, cancel := range cancels {
		if cancel != nil {
			cancel()
		}
	}
	for _, tab := range tabs {
		if tab != nil {
			tab.dispose()
		}
	}
}

// BlockStorage returns a derived context whose Web Storage (localStorage and
// sessionStorage) and IndexedDB Manager fail with SecurityError, simulating
// private-browsing or strict browser privacy policies so applications can test
// graceful degradation (e.g. idb.OpenWithFallback and storage.LocalSignal).
func BlockStorage(ctx context.Context) context.Context {
	return WithBlockedStorage(ctx)
}

// WithBlockedStorage returns a derived context with blocked Web Storage and
// IndexedDB backends. By default, Web Storage fails with storage.ErrSecurity
// and IndexedDB Open fails with idb.ErrSecurity. Optional errs arguments can
// override the storage error (errs[0]) and/or the IndexedDB open error (errs[1],
// defaulting to errs[0] when only one error is supplied).
func WithBlockedStorage(ctx context.Context, errs ...error) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}

	stErr := storage.ErrSecurity
	idbErr := idb.ErrSecurity
	if len(errs) > 0 && errs[0] != nil {
		stErr = errs[0]
		idbErr = errs[0]
	}
	if len(errs) > 1 && errs[1] != nil {
		idbErr = errs[1]
	}

	st := storage.NewMemoryStorage()
	st.SetError(storage.AreaLocal, stErr)
	st.SetError(storage.AreaSession, stErr)

	mgr := idb.NewMemoryManager()
	mgr.SetOpenError(idbErr)

	ctx = storage.WithStorage(ctx, st)
	ctx = idb.WithManager(ctx, mgr)
	return ctx
}
