//go:build js && wasm

package idb

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Manager is a no-op handle on js/wasm where window.indexedDB is used directly.
type Manager struct{}

// NewMemoryManager returns a Manager handle for API parity with native builds.
func NewMemoryManager() *Manager {
	return &Manager{}
}

// WithManager returns ctx unchanged on js/wasm.
func WithManager(ctx context.Context, _ *Manager) context.Context {
	return ctx
}

// SetOpenError is a no-op on js/wasm (real IndexedDB errors come from the browser).
func (m *Manager) SetOpenError(_ error) {}

var (
	wasmFallbackMu  sync.Mutex
	wasmFallbackDBs = make(map[string]*memDBData)
)

// DB represents an opened browser IndexedDB database (or degraded in-memory fallback).
type DB struct {
	name     string
	jsDB     js.Value
	mem      *memDBData // non-nil when opened in degraded in-memory mode
	outdated *rx.Signal[bool]
	mu       sync.Mutex
	closed   bool
	verCb    js.Func
}

type backfillJob struct {
	store string
	fn    func(key string, val []byte) ([]byte, bool, error)
}

// Upgrader provides schema mutation operations during IDBOpenDBRequest.onupgradeneeded
// or degraded in-memory fallback migrations.
type Upgrader struct {
	jsDB      js.Value
	tx        js.Value
	setErr    func(error)
	abandoned *atomic.Bool
	memStores map[string]*memStore
	pending   []backfillJob
}

func jsCallRecover(fn func() js.Value) (val js.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			if je, ok := r.(js.Error); ok {
				err = errors.New("idb: " + je.Error())
				return
			}
			panic(r)
		}
	}()
	return fn(), nil
}

// CreateStore creates an object store on the upgrading database.
func (u *Upgrader) CreateStore(s StoreSchema) error {
	if u.memStores != nil {
		return memCreateStore(u.memStores, s)
	}
	if s.Name == "" {
		return ErrInvalidName
	}
	opts := js.Global().Get("Object").New()
	if s.KeyPath != "" {
		opts.Set("keyPath", s.KeyPath)
	}
	if s.AutoIncrement {
		opts.Set("autoIncrement", true)
	}
	_, err := jsCallRecover(func() js.Value {
		return u.jsDB.Call("createObjectStore", s.Name, opts)
	})
	return err
}

// DeleteStore deletes an object store from the upgrading database.
func (u *Upgrader) DeleteStore(name string) error {
	if u.memStores != nil {
		return memDeleteStore(u.memStores, name)
	}
	_, err := jsCallRecover(func() js.Value {
		return u.jsDB.Call("deleteObjectStore", name)
	})
	return err
}

// AddIndex creates a secondary index on store during upgrade.
func (u *Upgrader) AddIndex(store string, idx IndexSchema) error {
	if u.memStores != nil {
		return memAddIndex(u.memStores, store, idx)
	}
	if idx.Name == "" {
		return ErrInvalidName
	}
	opts := js.Global().Get("Object").New()
	opts.Set("unique", idx.Unique)
	kp := idx.KeyPath
	if kp == "" {
		kp = idx.Name
	}
	_, err := jsCallRecover(func() js.Value {
		os := u.tx.Call("objectStore", store)
		return os.Call("createIndex", idx.Name, kp, opts)
	})
	return err
}

// DeleteIndex deletes a secondary index from store during upgrade.
func (u *Upgrader) DeleteIndex(store, name string) error {
	if u.memStores != nil {
		return memDeleteIndex(u.memStores, store, name)
	}
	_, err := jsCallRecover(func() js.Value {
		os := u.tx.Call("objectStore", store)
		return os.Call("deleteIndex", name)
	})
	return err
}

// Backfill iterates records in store using an IDB cursor inside the upgrade transaction.
// Pending backfills run sequentially before any subsequent migration version executes.
func (u *Upgrader) Backfill(store string, fn func(key string, val []byte) ([]byte, bool, error)) error {
	if u.memStores != nil {
		return memBackfill(u.memStores, store, fn)
	}
	if fn == nil {
		return nil
	}
	if _, err := jsCallRecover(func() js.Value {
		return u.tx.Call("objectStore", store)
	}); err != nil {
		return err
	}
	u.pending = append(u.pending, backfillJob{store: store, fn: fn})
	return nil
}

func (u *Upgrader) runBackfills(jobs []backfillJob, onDone func()) {
	if len(jobs) == 0 {
		if onDone != nil {
			onDone()
		}
		return
	}
	job := jobs[0]
	rest := jobs[1:]
	req, err := jsCallRecover(func() js.Value {
		os := u.tx.Call("objectStore", job.store)
		return os.Call("openCursor")
	})
	if err != nil {
		if u.setErr != nil {
			u.setErr(err)
		}
		safeAbortJS(u.tx)
		return
	}
	var onSuccess, onError js.Func
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			req.Set("onsuccess", js.Null())
			req.Set("onerror", js.Null())
			onSuccess.Release()
			onError.Release()
		})
	}
	onSuccess = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		if u.abandoned != nil && u.abandoned.Load() {
			cleanup()
			safeAbortJS(u.tx)
			return nil
		}
		cursor := req.Get("result")
		if cursor.IsNull() || cursor.IsUndefined() {
			cleanup()
			u.runBackfills(rest, onDone)
			return nil
		}
		key := cursor.Get("key").String()
		valBytes := jsToBytes(cursor.Get("value"))
		updated, changed, err := job.fn(key, valBytes)
		if err != nil {
			if u.setErr != nil {
				u.setErr(err)
			}
			cleanup()
			safeAbortJS(u.tx)
			return nil
		}
		if changed {
			if _, err := jsCallRecover(func() js.Value {
				return cursor.Call("update", bytesToJS(updated))
			}); err != nil {
				if u.setErr != nil {
					u.setErr(err)
				}
				cleanup()
				safeAbortJS(u.tx)
				return nil
			}
		}
		if _, err := jsCallRecover(func() js.Value {
			return cursor.Call("continue")
		}); err != nil {
			if u.setErr != nil {
				u.setErr(err)
			}
			cleanup()
			safeAbortJS(u.tx)
			return nil
		}
		return nil
	})
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		if u.setErr != nil {
			u.setErr(jsErr(req.Get("error")))
		}
		cleanup()
		safeAbortJS(u.tx)
		return nil
	})
	req.Set("onsuccess", onSuccess)
	req.Set("onerror", onError)
}
