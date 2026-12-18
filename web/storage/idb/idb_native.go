//go:build !js || !wasm

package idb

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type managerCtxKey struct{}

// Manager is an isolated in-memory IndexedDB simulator for native tests.
type Manager struct {
	mu       sync.Mutex
	dbs      map[string]*memDBData
	fallback map[string]*memDBData
	openErr  error
}

var defaultManager = NewMemoryManager()

// NewMemoryManager creates a new isolated in-memory IndexedDB Manager.
func NewMemoryManager() *Manager {
	return &Manager{
		dbs:      make(map[string]*memDBData),
		fallback: make(map[string]*memDBData),
	}
}

// WithManager attaches an isolated Manager to ctx for Open calls.
func WithManager(ctx context.Context, m *Manager) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, managerCtxKey{}, m)
}

// SetOpenError injects a simulated Open error (e.g. ErrUnavailable or ErrSecurity)
// on m so native tests can deterministically exercise OpenWithFallback degradation.
// Pass nil to clear.
func (m *Manager) SetOpenError(err error) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.openErr = err
	m.mu.Unlock()
}

func managerFromContext(ctx context.Context) *Manager {
	if ctx != nil {
		if m, ok := ctx.Value(managerCtxKey{}).(*Manager); ok && m != nil {
			return m
		}
	}
	return defaultManager
}

// DB represents an opened IndexedDB database.
type DB struct {
	name     string
	data     *memDBData
	outdated *rx.Signal[bool]
	mu       sync.Mutex
	closed   bool
}

// Upgrader provides schema mutation operations during database migrations.
type Upgrader struct {
	stores map[string]*memStore
}

// CreateStore creates a new object store.
func (u *Upgrader) CreateStore(s StoreSchema) error {
	return memCreateStore(u.stores, s)
}

// DeleteStore deletes an existing object store.
func (u *Upgrader) DeleteStore(name string) error {
	return memDeleteStore(u.stores, name)
}

// AddIndex creates a secondary index on store.
func (u *Upgrader) AddIndex(store string, idx IndexSchema) error {
	return memAddIndex(u.stores, store, idx)
}

// DeleteIndex removes a secondary index from store.
func (u *Upgrader) DeleteIndex(store, name string) error {
	return memDeleteIndex(u.stores, store, name)
}

// Backfill iterates all records in store and updates or deletes them via fn.
// If fn returns (newVal, true, nil), the record is updated; if (_, false, nil), it is kept unchanged.
func (u *Upgrader) Backfill(store string, fn func(key string, val []byte) ([]byte, bool, error)) error {
	return memBackfill(u.stores, store, fn)
}

func openMemDB(data *memDBData, name string, opts OpenOpts) (*DB, error) {
	data.mu.Lock()
	defer data.mu.Unlock()

	targetVer := len(opts.Migrations)
	if targetVer > data.version {
		staged := make(map[string]*memStore, len(data.stores))
		for k, s := range data.stores {
			staged[k] = cloneStore(s)
		}
		up := &Upgrader{stores: staged}
		for v := data.version; v < targetVer; v++ {
			if err := opts.Migrations[v].Up(up); err != nil {
				return nil, migrationError{err: err}
			}
		}
		data.stores = staged
		data.version = targetVer
	}

	return &DB{
		name:     name,
		data:     data,
		outdated: rx.New(false),
	}, nil
}

// Open opens or upgrades the named database in the context's Manager.
func Open(ctx context.Context, name string, opts OpenOpts) (*DB, error) {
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
	_ = opts.blockedTimeout()

	mgr := managerFromContext(ctx)
	mgr.mu.Lock()
	if mgr.openErr != nil {
		err := mgr.openErr
		mgr.mu.Unlock()
		return nil, err
	}
	data, ok := mgr.dbs[name]
	if !ok {
		data = &memDBData{
			stores: make(map[string]*memStore),
		}
		mgr.dbs[name] = data
	}
	mgr.mu.Unlock()

	return openMemDB(data, name, opts)
}

// OpenWithFallback calls Open and, if IndexedDB is unavailable or blocked by
// private-browsing/security errors, degrades gracefully to an in-memory DB
// running the exact same migrations and returns (db, true, nil).
func OpenWithFallback(ctx context.Context, name string, opts OpenOpts) (db *DB, degraded bool, err error) {
	db, err = Open(ctx, name, opts)
	if err == nil {
		return db, false, nil
	}
	if !isFallbackOpenError(err) {
		return nil, false, err
	}

	mgr := managerFromContext(ctx)
	mgr.mu.Lock()
	if mgr.fallback == nil {
		mgr.fallback = make(map[string]*memDBData)
	}
	data, ok := mgr.fallback[name]
	if !ok {
		data = &memDBData{
			stores: make(map[string]*memStore),
		}
		mgr.fallback[name] = data
	}
	mgr.mu.Unlock()

	db, err = openMemDB(data, name, opts)
	if err != nil {
		return nil, false, err
	}
	return db, true, nil
}

// Close closes the database handle.
func (db *DB) Close() error {
	if db == nil {
		return nil
	}
	db.mu.Lock()
	db.closed = true
	db.mu.Unlock()
	return nil
}

// TriggerVersionChange simulates an IndexedDB versionchange event on native
// builds, closing the DB and flipping VersionOutdated() to true.
func (db *DB) TriggerVersionChange() {
	if db == nil {
		return
	}
	_ = db.Close()
	db.outdated.Set(true)
}

// Tx represents an active IndexedDB transaction.
type Tx struct {
	writable bool
	stores   map[string]*memStore
	allowed  map[string]struct{}
	err      error
	tasks    []func()
}

func (tx *Tx) enqueue(fn func()) {
	tx.tasks = append(tx.tasks, fn)
}

func (tx *Tx) drain() error {
	for i := 0; i < len(tx.tasks); i++ {
		if tx.err != nil {
			return tx.err
		}
		tx.tasks[i]()
	}
	return tx.err
}

// Fut represents the pending result of an operation inside a Tx.
type Fut[T any] struct {
	val  T
	err  error
	done bool
}

func (f *Fut[T]) immediateErr() error {
	return f.err
}

func (f *Fut[T]) then(tx *Tx, fn func(T) error) {
	tx.enqueue(func() {
		if f.err != nil {
			tx.err = f.err
			return
		}
		if err := fn(f.val); err != nil {
			tx.err = err
		}
	})
}

func (db *DB) runTx(ctx context.Context, writable bool, stores []string, fn func(tx *Tx) error) error {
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
	db.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if fn == nil {
		return nil
	}

	allowed := make(map[string]struct{}, len(stores))
	for _, s := range stores {
		allowed[s] = struct{}{}
	}

	if writable {
		db.data.mu.Lock()
		defer db.data.mu.Unlock()

		staged := make(map[string]*memStore, len(stores))
		for _, name := range stores {
			st, ok := db.data.stores[name]
			if !ok {
				return ErrNotFound
			}
			staged[name] = cloneStore(st)
		}
		tx := &Tx{writable: true, stores: staged, allowed: allowed}
		if err := fn(tx); err != nil {
			return err
		}
		if err := tx.drain(); err != nil {
			return err
		}
		for name, st := range staged {
			db.data.stores[name] = st
		}
		return nil
	}

	db.data.mu.RLock()
	defer db.data.mu.RUnlock()

	view := make(map[string]*memStore, len(stores))
	for _, name := range stores {
		st, ok := db.data.stores[name]
		if !ok {
			return ErrNotFound
		}
		view[name] = st
	}
	tx := &Tx{writable: false, stores: view, allowed: allowed}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.drain()
}

// ReadTx executes fn inside a read-only transaction over stores.
func (db *DB) ReadTx(ctx context.Context, stores []string, fn func(tx *Tx) error) error {
	return db.runTx(ctx, false, stores, fn)
}

// WriteTx executes fn inside a read-write transaction over stores, rolling back
// all mutations if fn or any chained Then callback returns an error.
func (db *DB) WriteTx(ctx context.Context, stores []string, fn func(tx *Tx) error) error {
	return db.runTx(ctx, true, stores, fn)
}

// TxGet schedules a record lookup by key inside tx.
func TxGet[T any](tx *Tx, store, key string, codec ...Codec[T]) *Fut[T] {
	f := &Fut[T]{}
	if tx == nil {
		f.err = ErrClosed
		return f
	}
	st, ok := tx.stores[store]
	if !ok {
		f.err = ErrNotFound
		return f
	}
	raw, exists := st.records[key]
	if !exists {
		f.err = ErrNotFound
		return f
	}
	val, err := decodeValue(raw, codec)
	if err != nil {
		f.err = err
		return f
	}
	f.val = val
	f.done = true
	return f
}

// TxPut schedules a record write inside tx.
func TxPut[T any](tx *Tx, store, key string, val T, codec ...Codec[T]) *Fut[struct{}] {
	f := &Fut[struct{}]{}
	if tx == nil || !tx.writable {
		f.err = ErrClosed
		return f
	}
	st, ok := tx.stores[store]
	if !ok {
		f.err = ErrNotFound
		return f
	}
	enc, err := encodeValue(val, codec)
	if err != nil {
		f.err = err
		return f
	}
	st.records[key] = enc
	f.done = true
	return f
}

// TxDelete schedules a record deletion by key inside tx.
func TxDelete(tx *Tx, store, key string) *Fut[struct{}] {
	f := &Fut[struct{}]{}
	if tx == nil || !tx.writable {
		f.err = ErrClosed
		return f
	}
	if err := memDelete(tx.stores, store, key); err != nil {
		f.err = err
		return f
	}
	f.done = true
	return f
}

// TxPutIndex associates an indexKey with primaryKey in store's index inside tx.
func TxPutIndex(tx *Tx, store, indexName, indexKey, primaryKey string) *Fut[struct{}] {
	f := &Fut[struct{}]{}
	if tx == nil || !tx.writable {
		f.err = ErrClosed
		return f
	}
	if err := memPutIndex(tx.stores, store, indexName, indexKey, primaryKey); err != nil {
		f.err = err
		return f
	}
	f.done = true
	return f
}

// TxGetByIndex looks up a record via a secondary index inside tx.
func TxGetByIndex[T any](tx *Tx, store, indexName, indexKey string, codec ...Codec[T]) *Fut[T] {
	f := &Fut[T]{}
	if tx == nil {
		f.err = ErrClosed
		return f
	}
	pk, err := memLookupIndex(tx.stores, store, indexName, indexKey)
	if err != nil {
		f.err = err
		return f
	}
	return TxGet[T](tx, store, pk, codec...)
}

// TxCount counts records in store inside tx.
func TxCount(tx *Tx, store string) *Fut[int] {
	f := &Fut[int]{}
	if tx == nil {
		f.err = ErrClosed
		return f
	}
	st, ok := tx.stores[store]
	if !ok {
		f.err = ErrNotFound
		return f
	}
	f.val = len(st.records)
	f.done = true
	return f
}

// GetAllKeys reads all keys from store inside tx in ascending lexicographical order
// without yielding to the event loop.
func GetAllKeys(tx *Tx, store string) *Fut[[]string] {
	f := &Fut[[]string]{}
	if tx == nil {
		f.err = ErrClosed
		return f
	}
	keys, err := memGetAllKeys(tx.stores, store)
	if err != nil {
		f.err = err
		return f
	}
	f.val = keys
	f.done = true
	return f
}

// GetAll reads and decodes all records from store inside tx ordered by ascending key
// without yielding to the event loop.
func GetAll[T any](tx *Tx, store string, codecs ...Codec[T]) *Fut[[]T] {
	f := &Fut[[]T]{}
	if tx == nil {
		f.err = ErrClosed
		return f
	}
	vals, err := memGetAll(tx.stores, store, codecs)
	if err != nil {
		f.err = err
		return f
	}
	f.val = vals
	f.done = true
	return f
}
