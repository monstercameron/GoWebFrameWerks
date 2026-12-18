//go:build js && wasm

package idb

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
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

func classifyJSOpenPanic(r any) error {
	var msg string
	switch v := r.(type) {
	case js.Error:
		msg = v.Error()
	case error:
		msg = v.Error()
	default:
		return ErrSecurity
	}
	if strings.Contains(msg, "VersionError") {
		return wrappedSentinel{sentinel: ErrVersion, detail: msg}
	}
	if strings.Contains(msg, "SecurityError") {
		return ErrSecurity
	}
	return browserOpenError{err: errors.New("idb: " + msg)}
}

// Open opens or upgrades the named IndexedDB database.
func Open(ctx context.Context, name string, opts OpenOpts) (*DB, error) {
	devhook.AssertNotInEventDispatch("idb.Open")
	if jsutil.InEventDispatch() {
		return nil, jsutil.ErrBlockingInEventHandler
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, ErrInvalidName
	}
	if err := validateMigrations(opts.Migrations); err != nil {
		return nil, err
	}

	idbGlobal, panicVal := jsutil.SafeGet(js.Global(), "indexedDB")
	if panicVal != nil {
		return nil, classifyJSOpenPanic(panicVal)
	}
	if idbGlobal.IsUndefined() || idbGlobal.IsNull() {
		return nil, ErrUnavailable
	}

	ver := len(opts.Migrations)
	var req js.Value
	var openCallErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				openCallErr = classifyJSOpenPanic(r)
			}
		}()
		if ver > 0 {
			req = idbGlobal.Call("open", name, ver)
		} else {
			req = idbGlobal.Call("open", name)
		}
	}()
	if openCallErr != nil {
		return nil, openCallErr
	}

	type openRes struct {
		db  js.Value
		err error
	}
	ch := make(chan openRes, 1)

	var onSuccess, onError, onUpgrade, onBlocked js.Func
	var upgradeErrMu sync.Mutex
	var upgradeErr error
	setUpgradeErr := func(err error) {
		if err == nil {
			return
		}
		upgradeErrMu.Lock()
		if upgradeErr == nil {
			upgradeErr = err
		}
		upgradeErrMu.Unlock()
	}

	var mu sync.Mutex
	var done bool
	var abandoned atomic.Bool
	var blockedTimer *time.Timer
	var cleanupOnce sync.Once
	finish := func(db js.Value, err error) bool {
		mu.Lock()
		defer mu.Unlock()
		if done {
			return false
		}
		done = true
		if blockedTimer != nil {
			blockedTimer.Stop()
		}
		ch <- openRes{db: db, err: err}
		return true
	}
	cleanup := func() {
		cleanupOnce.Do(func() {
			req.Set("onupgradeneeded", js.Null())
			req.Set("onblocked", js.Null())
			req.Set("onsuccess", js.Null())
			req.Set("onerror", js.Null())
			onUpgrade.Release()
			onBlocked.Release()
			onSuccess.Release()
			onError.Release()
		})
	}

	onUpgrade = js.FuncOf(func(_ js.Value, args []js.Value) any {
		tx := req.Get("transaction")
		if abandoned.Load() {
			safeAbortJS(tx)
			return nil
		}
		ev := args[0]
		oldVer := ev.Get("oldVersion").Int()
		jsDB := req.Get("result")
		up := &Upgrader{jsDB: jsDB, tx: tx, setErr: setUpgradeErr, abandoned: &abandoned}
		var runStep func(v int)
		runStep = func(v int) {
			for v < len(opts.Migrations) {
				if abandoned.Load() {
					safeAbortJS(tx)
					return
				}
				up.pending = nil
				if err := opts.Migrations[v].Up(up); err != nil {
					setUpgradeErr(err)
					safeAbortJS(tx)
					return
				}
				if abandoned.Load() {
					safeAbortJS(tx)
					return
				}
				if len(up.pending) > 0 {
					jobs := up.pending
					up.pending = nil
					nextV := v + 1
					up.runBackfills(jobs, func() {
						runStep(nextV)
					})
					return
				}
				v++
			}
		}
		runStep(oldVer)
		return nil
	})

	onBlocked = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		if abandoned.Load() {
			return nil
		}
		mu.Lock()
		if !done && blockedTimer == nil {
			blockedTimer = time.AfterFunc(opts.blockedTimeout(), func() {
				mu.Lock()
				if !done {
					abandoned.Store(true)
					done = true
					ch <- openRes{err: ErrBlocked}
				}
				mu.Unlock()
			})
		}
		mu.Unlock()
		return nil
	})

	onSuccess = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		dbVal := req.Get("result")
		cleanup()
		if abandoned.Load() || !finish(dbVal, nil) {
			safeCloseJS(dbVal)
		}
		return nil
	})

	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		cleanup()
		if abandoned.Load() {
			return nil
		}
		upgradeErrMu.Lock()
		uErr := upgradeErr
		upgradeErrMu.Unlock()
		if uErr != nil {
			finish(js.Undefined(), migrationError{err: uErr})
		} else {
			err := jsErr(req.Get("error"))
			if errors.Is(err, ErrVersion) {
				finish(js.Undefined(), err)
			} else {
				finish(js.Undefined(), browserOpenError{err: err})
			}
		}
		return nil
	})

	req.Set("onupgradeneeded", onUpgrade)
	req.Set("onblocked", onBlocked)
	req.Set("onsuccess", onSuccess)
	req.Set("onerror", onError)

	select {
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		db := &DB{
			name:     name,
			jsDB:     res.db,
			outdated: rx.New(false),
		}
		db.verCb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			_ = db.Close()
			db.outdated.Set(true)
			return nil
		})
		res.db.Set("onversionchange", db.verCb)
		return db, nil
	case <-ctx.Done():
		mu.Lock()
		wasDone := done
		if !done {
			abandoned.Store(true)
			done = true
			if blockedTimer != nil {
				blockedTimer.Stop()
			}
		}
		mu.Unlock()
		if wasDone {
			select {
			case res := <-ch:
				if res.err == nil {
					safeCloseJS(res.db)
				}
			default:
			}
		}
		return nil, ctx.Err()
	}
}

// OpenWithFallback calls Open and, if IndexedDB is unavailable or blocked by
// private-browsing/security errors, opens a pure-Go in-memory fallback *DB
// running the exact same migrations and returns (db, true, nil).
func OpenWithFallback(ctx context.Context, name string, opts OpenOpts) (db *DB, degraded bool, err error) {
	db, err = Open(ctx, name, opts)
	if err == nil {
		return db, false, nil
	}
	if !isFallbackOpenError(err) {
		return nil, false, err
	}

	wasmFallbackMu.Lock()
	data, ok := wasmFallbackDBs[name]
	if !ok {
		data = &memDBData{
			stores: make(map[string]*memStore),
		}
		wasmFallbackDBs[name] = data
	}
	wasmFallbackMu.Unlock()

	data.mu.Lock()
	defer data.mu.Unlock()

	targetVer := len(opts.Migrations)
	if targetVer > data.version {
		staged := make(map[string]*memStore, len(data.stores))
		for k, s := range data.stores {
			staged[k] = cloneStore(s)
		}
		up := &Upgrader{memStores: staged}
		for v := data.version; v < targetVer; v++ {
			if err := opts.Migrations[v].Up(up); err != nil {
				return nil, false, migrationError{err: err}
			}
		}
		data.stores = staged
		data.version = targetVer
	}

	return &DB{
		name:     name,
		mem:      data,
		outdated: rx.New(false),
	}, true, nil
}

// Close closes the IndexedDB connection (or degraded in-memory handle).
func (db *DB) Close() error {
	if db == nil {
		return nil
	}
	db.mu.Lock()
	if db.closed {
		db.mu.Unlock()
		return nil
	}
	db.closed = true
	isMem := db.mem != nil
	jsDB := db.jsDB
	verCb := db.verCb
	db.mu.Unlock()

	if isMem {
		return nil
	}
	if !jsDB.IsUndefined() && !jsDB.IsNull() {
		jsDB.Set("onversionchange", js.Null())
		jsDB.Call("close")
	}
	if verCb.Truthy() {
		verCb.Release()
	}
	return nil
}

// TriggerVersionChange closes a degraded in-memory DB and flips VersionOutdated;
// on real browser IDB connections, versionchange events come from the browser.
func (db *DB) TriggerVersionChange() {
	if db == nil {
		return
	}
	if db.mem != nil {
		_ = db.Close()
		db.outdated.Set(true)
	}
}

// Tx wraps an active browser IDBTransaction (or degraded in-memory transaction)
// for non-yielding Fut/Then chaining.
type Tx struct {
	jsTx      js.Value
	writable  bool
	isMem     bool
	memStores map[string]*memStore
	memErr    error
	memTasks  []func()
	mu        sync.Mutex
	aborted   bool
	done      bool
	abortErr  error
}

func (tx *Tx) memEnqueue(fn func()) {
	tx.memTasks = append(tx.memTasks, fn)
}

func (tx *Tx) memDrain() error {
	for i := 0; i < len(tx.memTasks); i++ {
		if tx.memErr != nil {
			return tx.memErr
		}
		tx.memTasks[i]()
	}
	return tx.memErr
}

func (tx *Tx) setAbortErrIfUnset(err error) {
	if tx == nil || err == nil {
		return
	}
	tx.mu.Lock()
	if tx.abortErr == nil {
		tx.abortErr = err
	}
	tx.mu.Unlock()
}

func (tx *Tx) safeAbort() {
	if tx == nil || tx.isMem {
		return
	}
	tx.mu.Lock()
	if tx.aborted || tx.done || tx.jsTx.IsUndefined() || tx.jsTx.IsNull() {
		tx.mu.Unlock()
		return
	}
	tx.aborted = true
	jsTx := tx.jsTx
	tx.mu.Unlock()

	safeAbortJS(jsTx)
}

func safeAbortJS(tx js.Value) {
	if tx.IsUndefined() || tx.IsNull() {
		return
	}
	defer func() {
		_ = recover()
	}()
	tx.Call("abort")
}

func safeCloseJS(db js.Value) {
	if db.IsUndefined() || db.IsNull() {
		return
	}
	defer func() {
		_ = recover()
	}()
	db.Call("close")
}

// Fut wraps a pending IDBRequest inside an active Tx.
type Fut[T any] struct {
	req      js.Value
	decode   func(js.Value) (T, error)
	preErr   error
	syncDone bool
	syncVal  T
}

func (f *Fut[T]) immediateErr() error {
	return f.preErr
}

func (f *Fut[T]) then(tx *Tx, fn func(T) error) {
	if tx.isMem {
		tx.memEnqueue(func() {
			if f.preErr != nil {
				tx.memErr = f.preErr
				return
			}
			if err := fn(f.syncVal); err != nil {
				tx.memErr = err
			}
		})
		return
	}
	if f.preErr != nil {
		tx.setAbortErrIfUnset(f.preErr)
		tx.safeAbort()
		return
	}
	if f.syncDone {
		if err := fn(f.syncVal); err != nil {
			tx.setAbortErrIfUnset(err)
			tx.safeAbort()
		}
		return
	}
	var onSuccess, onError js.Func
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			f.req.Set("onsuccess", js.Null())
			f.req.Set("onerror", js.Null())
			onSuccess.Release()
			onError.Release()
		})
	}
	onSuccess = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		cleanup()
		val, err := f.decode(f.req.Get("result"))
		if err != nil {
			tx.setAbortErrIfUnset(err)
			tx.safeAbort()
			return nil
		}
		if err := fn(val); err != nil {
			tx.setAbortErrIfUnset(err)
			tx.safeAbort()
		}
		return nil
	})
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		cleanup()
		tx.setAbortErrIfUnset(jsErr(f.req.Get("error")))
		tx.safeAbort()
		return nil
	})
	f.req.Set("onsuccess", onSuccess)
	f.req.Set("onerror", onError)
}

func (db *DB) runMemTx(writable bool, stores []string, fn func(tx *Tx) error) error {
	if writable {
		db.mem.mu.Lock()
		defer db.mem.mu.Unlock()

		staged := make(map[string]*memStore, len(stores))
		for _, name := range stores {
			st, ok := db.mem.stores[name]
			if !ok {
				return ErrNotFound
			}
			staged[name] = cloneStore(st)
		}
		tx := &Tx{writable: true, isMem: true, memStores: staged}
		if err := fn(tx); err != nil {
			return err
		}
		if err := tx.memDrain(); err != nil {
			return err
		}
		for name, st := range staged {
			db.mem.stores[name] = st
		}
		return nil
	}

	db.mem.mu.RLock()
	defer db.mem.mu.RUnlock()

	view := make(map[string]*memStore, len(stores))
	for _, name := range stores {
		st, ok := db.mem.stores[name]
		if !ok {
			return ErrNotFound
		}
		view[name] = st
	}
	tx := &Tx{writable: false, isMem: true, memStores: view}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.memDrain()
}

func (db *DB) runTx(ctx context.Context, mode string, writable bool, stores []string, fn func(tx *Tx) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if db == nil {
		return ErrClosed
	}
	db.mu.Lock()
	closed := db.closed
	mem := db.mem
	jsDB := db.jsDB
	db.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if fn == nil {
		return nil
	}
	if mem != nil {
		return db.runMemTx(writable, stores, fn)
	}

	devhook.AssertNotInEventDispatch("idb.runTx")
	if jsutil.InEventDispatch() {
		return jsutil.ErrBlockingInEventHandler
	}

	arr := js.Global().Get("Array").New(len(stores))
	for i, s := range stores {
		arr.SetIndex(i, s)
	}
	jsTx, err := jsCallRecover(func() js.Value {
		return jsDB.Call("transaction", arr, mode)
	})
	if err != nil {
		return err
	}
	tx := &Tx{jsTx: jsTx, writable: writable}

	ch := make(chan error, 1)
	var onComplete, onAbort, onError js.Func
	var once sync.Once
	finish := func(err error) {
		once.Do(func() { ch <- err })
	}
	cleanup := func() {
		jsTx.Set("oncomplete", js.Null())
		jsTx.Set("onabort", js.Null())
		jsTx.Set("onerror", js.Null())
		onComplete.Release()
		onAbort.Release()
		onError.Release()
	}

	onComplete = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		tx.mu.Lock()
		tx.done = true
		tx.mu.Unlock()
		finish(nil)
		return nil
	})
	onAbort = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		tx.mu.Lock()
		tx.done = true
		err := tx.abortErr
		tx.mu.Unlock()
		if err != nil {
			finish(err)
			return nil
		}
		finish(jsErr(jsTx.Get("error")))
		return nil
	})
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		tx.setAbortErrIfUnset(jsErr(jsTx.Get("error")))
		return nil
	})

	jsTx.Set("oncomplete", onComplete)
	jsTx.Set("onabort", onAbort)
	jsTx.Set("onerror", onError)

	if err := fn(tx); err != nil {
		tx.setAbortErrIfUnset(err)
		tx.safeAbort()
	}

	select {
	case err := <-ch:
		cleanup()
		return err
	case <-ctx.Done():
		tx.setAbortErrIfUnset(ctx.Err())
		tx.safeAbort()
		go func() {
			<-ch
			cleanup()
		}()
		return ctx.Err()
	}
}

// ReadTx executes fn inside a readonly IDBTransaction.
func (db *DB) ReadTx(ctx context.Context, stores []string, fn func(tx *Tx) error) error {
	return db.runTx(ctx, "readonly", false, stores, fn)
}

// WriteTx executes fn inside a readwrite IDBTransaction.
func (db *DB) WriteTx(ctx context.Context, stores []string, fn func(tx *Tx) error) error {
	return db.runTx(ctx, "readwrite", true, stores, fn)
}

// TxGet schedules a record lookup by key inside tx.
func TxGet[T any](tx *Tx, store, key string, codec ...Codec[T]) *Fut[T] {
	if tx == nil {
		return &Fut[T]{preErr: ErrClosed}
	}
	if tx.isMem {
		st, ok := tx.memStores[store]
		if !ok {
			return &Fut[T]{preErr: ErrNotFound}
		}
		raw, exists := st.records[key]
		if !exists {
			return &Fut[T]{preErr: ErrNotFound}
		}
		val, err := decodeValue(raw, codec)
		if err != nil {
			return &Fut[T]{preErr: err}
		}
		return &Fut[T]{syncDone: true, syncVal: val}
	}
	req, err := jsCallRecover(func() js.Value {
		os := tx.jsTx.Call("objectStore", store)
		return os.Call("get", key)
	})
	if err != nil {
		return &Fut[T]{preErr: err}
	}
	return &Fut[T]{
		req: req,
		decode: func(res js.Value) (T, error) {
			var zero T
			if res.IsUndefined() || res.IsNull() {
				return zero, ErrNotFound
			}
			return decodeValue(jsToBytes(res), codec)
		},
	}
}

// TxPut schedules a record write inside tx.
func TxPut[T any](tx *Tx, store, key string, val T, codec ...Codec[T]) *Fut[struct{}] {
	if tx == nil || !tx.writable {
		return &Fut[struct{}]{preErr: ErrClosed}
	}
	enc, err := encodeValue(val, codec)
	if err != nil {
		return &Fut[struct{}]{preErr: err}
	}
	if tx.isMem {
		st, ok := tx.memStores[store]
		if !ok {
			return &Fut[struct{}]{preErr: ErrNotFound}
		}
		st.records[key] = enc
		return &Fut[struct{}]{syncDone: true}
	}
	req, err := jsCallRecover(func() js.Value {
		os := tx.jsTx.Call("objectStore", store)
		return os.Call("put", bytesToJS(enc), key)
	})
	if err != nil {
		return &Fut[struct{}]{preErr: err}
	}
	return &Fut[struct{}]{
		req:    req,
		decode: func(_ js.Value) (struct{}, error) { return struct{}{}, nil },
	}
}

// TxDelete schedules a record deletion by key inside tx.
func TxDelete(tx *Tx, store, key string) *Fut[struct{}] {
	if tx == nil || !tx.writable {
		return &Fut[struct{}]{preErr: ErrClosed}
	}
	if tx.isMem {
		if err := memDelete(tx.memStores, store, key); err != nil {
			return &Fut[struct{}]{preErr: err}
		}
		return &Fut[struct{}]{syncDone: true}
	}
	req, err := jsCallRecover(func() js.Value {
		os := tx.jsTx.Call("objectStore", store)
		return os.Call("delete", key)
	})
	if err != nil {
		return &Fut[struct{}]{preErr: err}
	}
	return &Fut[struct{}]{
		req:    req,
		decode: func(_ js.Value) (struct{}, error) { return struct{}{}, nil },
	}
}

// TxPutIndex is a no-op on real browser IDB (where indexes are automatic)
// and updates the in-memory index when running in degraded fallback mode.
func TxPutIndex(tx *Tx, store, indexName, indexKey, primaryKey string) *Fut[struct{}] {
	if tx == nil || !tx.writable {
		return &Fut[struct{}]{preErr: ErrClosed}
	}
	if tx.isMem {
		if err := memPutIndex(tx.memStores, store, indexName, indexKey, primaryKey); err != nil {
			return &Fut[struct{}]{preErr: err}
		}
		return &Fut[struct{}]{syncDone: true}
	}
	return &Fut[struct{}]{syncDone: true}
}

// TxGetByIndex looks up a record via a secondary index inside tx.
func TxGetByIndex[T any](tx *Tx, store, indexName, indexKey string, codec ...Codec[T]) *Fut[T] {
	if tx == nil {
		return &Fut[T]{preErr: ErrClosed}
	}
	if tx.isMem {
		pk, err := memLookupIndex(tx.memStores, store, indexName, indexKey)
		if err != nil {
			return &Fut[T]{preErr: err}
		}
		return TxGet[T](tx, store, pk, codec...)
	}
	req, err := jsCallRecover(func() js.Value {
		os := tx.jsTx.Call("objectStore", store)
		idx := os.Call("index", indexName)
		return idx.Call("get", indexKey)
	})
	if err != nil {
		return &Fut[T]{preErr: err}
	}
	return &Fut[T]{
		req: req,
		decode: func(res js.Value) (T, error) {
			var zero T
			if res.IsUndefined() || res.IsNull() {
				return zero, ErrNotFound
			}
			return decodeValue(jsToBytes(res), codec)
		},
	}
}

// TxCount counts records in store inside tx.
func TxCount(tx *Tx, store string) *Fut[int] {
	if tx == nil {
		return &Fut[int]{preErr: ErrClosed}
	}
	if tx.isMem {
		st, ok := tx.memStores[store]
		if !ok {
			return &Fut[int]{preErr: ErrNotFound}
		}
		return &Fut[int]{syncDone: true, syncVal: len(st.records)}
	}
	req, err := jsCallRecover(func() js.Value {
		os := tx.jsTx.Call("objectStore", store)
		return os.Call("count")
	})
	if err != nil {
		return &Fut[int]{preErr: err}
	}
	return &Fut[int]{
		req:    req,
		decode: func(res js.Value) (int, error) { return res.Int(), nil },
	}
}

// GetAllKeys reads all keys from store inside tx without yielding to the event loop.
func GetAllKeys(tx *Tx, store string) *Fut[[]string] {
	if tx == nil {
		return &Fut[[]string]{preErr: ErrClosed}
	}
	if tx.isMem {
		keys, err := memGetAllKeys(tx.memStores, store)
		if err != nil {
			return &Fut[[]string]{preErr: err}
		}
		return &Fut[[]string]{syncDone: true, syncVal: keys}
	}
	req, err := jsCallRecover(func() js.Value {
		os := tx.jsTx.Call("objectStore", store)
		return os.Call("getAllKeys")
	})
	if err != nil {
		return &Fut[[]string]{preErr: err}
	}
	return &Fut[[]string]{
		req: req,
		decode: func(res js.Value) ([]string, error) {
			if res.IsUndefined() || res.IsNull() {
				return make([]string, 0), nil
			}
			n := res.Length()
			out := make([]string, n)
			for i := 0; i < n; i++ {
				out[i] = res.Index(i).String()
			}
			return out, nil
		},
	}
}

// GetAll reads and decodes all records from store inside tx without yielding to the event loop.
func GetAll[T any](tx *Tx, store string, codecs ...Codec[T]) *Fut[[]T] {
	if tx == nil {
		return &Fut[[]T]{preErr: ErrClosed}
	}
	if tx.isMem {
		vals, err := memGetAll(tx.memStores, store, codecs)
		if err != nil {
			return &Fut[[]T]{preErr: err}
		}
		return &Fut[[]T]{syncDone: true, syncVal: vals}
	}
	req, err := jsCallRecover(func() js.Value {
		os := tx.jsTx.Call("objectStore", store)
		return os.Call("getAll")
	})
	if err != nil {
		return &Fut[[]T]{preErr: err}
	}
	return &Fut[[]T]{
		req: req,
		decode: func(res js.Value) ([]T, error) {
			if res.IsUndefined() || res.IsNull() {
				return make([]T, 0), nil
			}
			n := res.Length()
			out := make([]T, 0, n)
			for i := 0; i < n; i++ {
				v, err := decodeValue(jsToBytes(res.Index(i)), codecs)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			return out, nil
		},
	}
}

func bytesToJS(b []byte) js.Value {
	u8 := js.Global().Get("Uint8Array").New(len(b))
	if len(b) > 0 {
		js.CopyBytesToJS(u8, b)
	}
	return u8
}

func jsToBytes(v js.Value) []byte {
	if v.Type() == js.TypeString {
		return []byte(v.String())
	}
	u8 := js.Global().Get("Uint8Array").New(v)
	out := make([]byte, u8.Get("byteLength").Int())
	if len(out) > 0 {
		js.CopyBytesToGo(out, u8)
	}
	return out
}

type wrappedSentinel struct {
	sentinel error
	detail   string
}

func (e wrappedSentinel) Error() string {
	if e.detail == "" {
		return e.sentinel.Error()
	}
	return e.sentinel.Error() + ": " + e.detail
}

func (e wrappedSentinel) Unwrap() error { return e.sentinel }

func jsErr(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("idb: transaction aborted")
	}
	var name, detail string
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		if n := v.Get("name"); n.Type() == js.TypeString {
			name = n.String()
		}
		if m := v.Get("message"); m.Type() == js.TypeString {
			detail = m.String()
		}
	}
	switch name {
	case "VersionError":
		return wrappedSentinel{sentinel: ErrVersion, detail: detail}
	case "SecurityError":
		return wrappedSentinel{sentinel: ErrSecurity, detail: detail}
	case "ConstraintError":
		return wrappedSentinel{sentinel: ErrConstraint, detail: detail}
	}
	if name != "" && detail != "" {
		return errors.New("idb: " + name + ": " + detail)
	}
	if detail != "" {
		return errors.New("idb: " + detail)
	}
	if name != "" {
		return errors.New("idb: " + name)
	}
	return errors.New("idb: " + v.String())
}
