//go:build js && wasm

package idb

import (
	"context"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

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

	devhook.AssertNotInEventDispatch(ctx, "idb.runTx")
	if jsutil.InEventDispatch(ctx) {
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
