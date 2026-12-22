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
	devhook.AssertNotInEventDispatch(ctx, "idb.Open")
	if jsutil.InEventDispatch(ctx) {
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
