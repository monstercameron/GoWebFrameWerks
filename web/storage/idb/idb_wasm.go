//go:build js && wasm

package idb

import (
	"context"
	"errors"
	"sync"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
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

// DB represents an opened browser IndexedDB database.
type DB struct {
	name     string
	jsDB     js.Value
	outdated *rx.Signal[bool]
	mu       sync.Mutex
	closed   bool
	verCb    js.Func
}

// Upgrader provides schema mutation operations during IDBOpenDBRequest.onupgradeneeded.
type Upgrader struct {
	jsDB   js.Value
	tx     js.Value
	setErr func(error)
}

// CreateStore creates an object store on the upgrading database.
func (u *Upgrader) CreateStore(s StoreSchema) error {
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
	u.jsDB.Call("createObjectStore", s.Name, opts)
	return nil
}

// DeleteStore deletes an object store from the upgrading database.
func (u *Upgrader) DeleteStore(name string) error {
	u.jsDB.Call("deleteObjectStore", name)
	return nil
}

// AddIndex creates a secondary index on store during upgrade.
func (u *Upgrader) AddIndex(store string, idx IndexSchema) error {
	if idx.Name == "" {
		return ErrInvalidName
	}
	os := u.tx.Call("objectStore", store)
	opts := js.Global().Get("Object").New()
	opts.Set("unique", idx.Unique)
	kp := idx.KeyPath
	if kp == "" {
		kp = idx.Name
	}
	os.Call("createIndex", idx.Name, kp, opts)
	return nil
}

// DeleteIndex deletes a secondary index from store during upgrade.
func (u *Upgrader) DeleteIndex(store, name string) error {
	os := u.tx.Call("objectStore", store)
	os.Call("deleteIndex", name)
	return nil
}

// Backfill iterates records in store using an IDB cursor inside the upgrade transaction.
func (u *Upgrader) Backfill(store string, fn func(key string, val []byte) ([]byte, bool, error)) error {
	if fn == nil {
		return nil
	}
	os := u.tx.Call("objectStore", store)
	req := os.Call("openCursor")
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
	onSuccess = js.FuncOf(func(_ js.Value, args []js.Value) any {
		cursor := req.Get("result")
		if cursor.IsNull() || cursor.IsUndefined() {
			cleanup()
			return nil
		}
		key := cursor.Get("key").String()
		valBytes := jsToBytes(cursor.Get("value"))
		updated, changed, err := fn(key, valBytes)
		if err != nil {
			if u.setErr != nil {
				u.setErr(err)
			}
			cleanup()
			safeAbortJS(u.tx)
			return nil
		}
		if changed {
			cursor.Call("update", bytesToJS(updated))
		}
		cursor.Call("continue")
		return nil
	})
	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		if u.setErr != nil {
			u.setErr(jsErr(req.Get("error")))
		}
		cleanup()
		return nil
	})
	req.Set("onsuccess", onSuccess)
	req.Set("onerror", onError)
	return nil
}

// Open opens or upgrades the named IndexedDB database.
func Open(ctx context.Context, name string, opts OpenOpts) (*DB, error) {
	devhook.AssertNotInEventDispatch("idb.Open")
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, ErrInvalidName
	}
	if err := validateMigrations(opts.Migrations); err != nil {
		return nil, err
	}
	idbGlobal := js.Global().Get("indexedDB")
	if idbGlobal.IsUndefined() || idbGlobal.IsNull() {
		return nil, ErrUnavailable
	}

	ver := len(opts.Migrations)
	var req js.Value
	if ver > 0 {
		req = idbGlobal.Call("open", name, ver)
	} else {
		req = idbGlobal.Call("open", name)
	}

	type openRes struct {
		db  js.Value
		err error
	}
	ch := make(chan openRes, 1)
	settledCh := make(chan struct{})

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
	var blockedTimer *time.Timer
	var settleOnce sync.Once
	settle := func() {
		settleOnce.Do(func() {
			close(settledCh)
		})
	}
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
		req.Set("onupgradeneeded", js.Null())
		req.Set("onblocked", js.Null())
		req.Set("onsuccess", js.Null())
		req.Set("onerror", js.Null())
		onUpgrade.Release()
		onBlocked.Release()
		onSuccess.Release()
		onError.Release()
	}

	onUpgrade = js.FuncOf(func(_ js.Value, args []js.Value) any {
		ev := args[0]
		oldVer := ev.Get("oldVersion").Int()
		jsDB := req.Get("result")
		tx := req.Get("transaction")
		up := &Upgrader{jsDB: jsDB, tx: tx, setErr: setUpgradeErr}
		for v := oldVer; v < len(opts.Migrations); v++ {
			if err := opts.Migrations[v].Up(up); err != nil {
				setUpgradeErr(err)
				safeAbortJS(tx)
				return nil
			}
		}
		return nil
	})

	onBlocked = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		mu.Lock()
		if !done && blockedTimer == nil {
			blockedTimer = time.AfterFunc(opts.blockedTimeout(), func() {
				finish(js.Undefined(), ErrBlocked)
			})
		}
		mu.Unlock()
		return nil
	})

	onSuccess = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		dbVal := req.Get("result")
		if !finish(dbVal, nil) {
			if !dbVal.IsUndefined() && !dbVal.IsNull() {
				dbVal.Call("close")
			}
		}
		settle()
		return nil
	})

	onError = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		upgradeErrMu.Lock()
		uErr := upgradeErr
		upgradeErrMu.Unlock()
		if uErr != nil {
			finish(js.Undefined(), uErr)
		} else {
			finish(js.Undefined(), jsErr(req.Get("error")))
		}
		settle()
		return nil
	})

	req.Set("onupgradeneeded", onUpgrade)
	req.Set("onblocked", onBlocked)
	req.Set("onsuccess", onSuccess)
	req.Set("onerror", onError)

	select {
	case res := <-ch:
		if res.err != nil {
			go func() {
				<-settledCh
				cleanup()
			}()
			return nil, res.err
		}
		<-settledCh
		cleanup()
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
			done = true
			if blockedTimer != nil {
				blockedTimer.Stop()
			}
		}
		mu.Unlock()
		if wasDone {
			select {
			case res := <-ch:
				if res.err == nil && !res.db.IsUndefined() && !res.db.IsNull() {
					res.db.Call("close")
				}
			default:
			}
		}
		go func() {
			<-settledCh
			cleanup()
		}()
		return nil, ctx.Err()
	}
}

// Close closes the IndexedDB connection.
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
	jsDB := db.jsDB
	verCb := db.verCb
	db.mu.Unlock()

	if !jsDB.IsUndefined() && !jsDB.IsNull() {
		jsDB.Set("onversionchange", js.Null())
		jsDB.Call("close")
	}
	if verCb.Truthy() {
		verCb.Release()
	}
	return nil
}

// TriggerVersionChange is a no-op on js/wasm (real versionchange events come from the browser).
func (db *DB) TriggerVersionChange() {}

// Tx wraps an active browser IDBTransaction for non-yielding Fut/Then chaining.
type Tx struct {
	jsTx     js.Value
	writable bool
	mu       sync.Mutex
	aborted  bool
	done     bool
	abortErr error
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
	if tx == nil {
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

// Fut wraps a pending IDBRequest inside an active Tx.
type Fut[T any] struct {
	req      js.Value
	decode   func(js.Value) (T, error)
	preErr   error
	syncDone bool
	syncVal  T
}

func (f *Fut[T]) then(tx *Tx, fn func(T) error) {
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

func (db *DB) runTx(ctx context.Context, mode string, writable bool, stores []string, fn func(tx *Tx) error) error {
	devhook.AssertNotInEventDispatch("idb.runTx")
	if err := ctx.Err(); err != nil {
		return err
	}
	if db == nil {
		return ErrClosed
	}
	db.mu.Lock()
	closed := db.closed
	jsDB := db.jsDB
	db.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if fn == nil {
		return nil
	}

	arr := js.Global().Get("Array").New(len(stores))
	for i, s := range stores {
		arr.SetIndex(i, s)
	}
	jsTx := jsDB.Call("transaction", arr, mode)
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
	os := tx.jsTx.Call("objectStore", store)
	req := os.Call("get", key)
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
	os := tx.jsTx.Call("objectStore", store)
	req := os.Call("put", bytesToJS(enc), key)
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
	os := tx.jsTx.Call("objectStore", store)
	req := os.Call("delete", key)
	return &Fut[struct{}]{
		req:    req,
		decode: func(_ js.Value) (struct{}, error) { return struct{}{}, nil },
	}
}

// TxPutIndex is a no-op on js/wasm where IndexedDB maintains indexes automatically.
func TxPutIndex(tx *Tx, _, _, _, _ string) *Fut[struct{}] {
	if tx == nil || !tx.writable {
		return &Fut[struct{}]{preErr: ErrClosed}
	}
	return &Fut[struct{}]{syncDone: true}
}

// TxGetByIndex looks up a record via a secondary index inside tx.
func TxGetByIndex[T any](tx *Tx, store, indexName, indexKey string, codec ...Codec[T]) *Fut[T] {
	if tx == nil {
		return &Fut[T]{preErr: ErrClosed}
	}
	os := tx.jsTx.Call("objectStore", store)
	idx := os.Call("index", indexName)
	req := idx.Call("get", indexKey)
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
	os := tx.jsTx.Call("objectStore", store)
	req := os.Call("count")
	return &Fut[int]{
		req:    req,
		decode: func(res js.Value) (int, error) { return res.Int(), nil },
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

func jsErr(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("idb: transaction aborted")
	}
	msg := v.Get("message")
	if msg.Type() == js.TypeString && msg.String() != "" {
		return errors.New("idb: " + msg.String())
	}
	return errors.New("idb: " + v.String())
}
