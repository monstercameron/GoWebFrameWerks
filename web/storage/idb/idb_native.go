//go:build !js || !wasm

package idb

import (
	"context"
	"sort"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type managerCtxKey struct{}

// Manager is an isolated in-memory IndexedDB simulator for native tests.
type Manager struct {
	mu  sync.Mutex
	dbs map[string]*memDBData
}

type memDBData struct {
	mu      sync.RWMutex
	version int
	stores  map[string]*memStore
}

type memStore struct {
	schema  StoreSchema
	records map[string][]byte
	indexes map[string]*memIndex
}

type memIndex struct {
	schema  IndexSchema
	entries map[string][]string // indexKey -> []primaryKey
}

var defaultManager = NewMemoryManager()

// NewMemoryManager creates a new isolated in-memory IndexedDB Manager.
func NewMemoryManager() *Manager {
	return &Manager{
		dbs: make(map[string]*memDBData),
	}
}

// WithManager attaches an isolated Manager to ctx for Open calls.
func WithManager(ctx context.Context, m *Manager) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, managerCtxKey{}, m)
}

func managerFromContext(ctx context.Context) *Manager {
	if ctx != nil {
		if m, ok := ctx.Value(managerCtxKey{}).(*Manager); ok && m != nil {
			return m
		}
	}
	return defaultManager
}

func cloneStore(s *memStore) *memStore {
	cp := &memStore{
		schema:  s.schema,
		records: make(map[string][]byte, len(s.records)),
		indexes: make(map[string]*memIndex, len(s.indexes)),
	}
	for k, v := range s.records {
		b := make([]byte, len(v))
		copy(b, v)
		cp.records[k] = b
	}
	for name, idx := range s.indexes {
		idxCp := &memIndex{
			schema:  idx.schema,
			entries: make(map[string][]string, len(idx.entries)),
		}
		for ik, pks := range idx.entries {
			pksCp := make([]string, len(pks))
			copy(pksCp, pks)
			idxCp.entries[ik] = pksCp
		}
		cp.indexes[name] = idxCp
	}
	return cp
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
	if s.Name == "" {
		return ErrInvalidName
	}
	if _, exists := u.stores[s.Name]; exists {
		return ErrStoreExists
	}
	u.stores[s.Name] = &memStore{
		schema:  s,
		records: make(map[string][]byte),
		indexes: make(map[string]*memIndex),
	}
	return nil
}

// DeleteStore deletes an existing object store.
func (u *Upgrader) DeleteStore(name string) error {
	if _, exists := u.stores[name]; !exists {
		return ErrNotFound
	}
	delete(u.stores, name)
	return nil
}

// AddIndex creates a secondary index on store.
func (u *Upgrader) AddIndex(store string, idx IndexSchema) error {
	st, ok := u.stores[store]
	if !ok {
		return ErrNotFound
	}
	if idx.Name == "" {
		return ErrInvalidName
	}
	if _, exists := st.indexes[idx.Name]; exists {
		return ErrIndexExists
	}
	st.indexes[idx.Name] = &memIndex{
		schema:  idx,
		entries: make(map[string][]string),
	}
	return nil
}

// DeleteIndex removes a secondary index from store.
func (u *Upgrader) DeleteIndex(store, name string) error {
	st, ok := u.stores[store]
	if !ok {
		return ErrNotFound
	}
	if _, exists := st.indexes[name]; !exists {
		return ErrNotFound
	}
	delete(st.indexes, name)
	return nil
}

// Backfill iterates all records in store and updates or deletes them via fn.
// If fn returns (newVal, true, nil), the record is updated; if (_, false, nil), it is kept unchanged.
func (u *Upgrader) Backfill(store string, fn func(key string, val []byte) ([]byte, bool, error)) error {
	st, ok := u.stores[store]
	if !ok {
		return ErrNotFound
	}
	if fn == nil {
		return nil
	}
	keys := make([]string, 0, len(st.records))
	for k := range st.records {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		updated, changed, err := fn(k, st.records[k])
		if err != nil {
			return err
		}
		if changed {
			cp := make([]byte, len(updated))
			copy(cp, updated)
			st.records[k] = cp
		}
	}
	return nil
}

// Open opens or upgrades the named database in the context's Manager.
func Open(ctx context.Context, name string, opts OpenOpts) (*DB, error) {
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
	data, ok := mgr.dbs[name]
	if !ok {
		data = &memDBData{
			stores: make(map[string]*memStore),
		}
		mgr.dbs[name] = data
	}
	mgr.mu.Unlock()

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
				return nil, err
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

		staged := make(map[string]*memStore, len(db.data.stores))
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
	st, ok := tx.stores[store]
	if !ok {
		f.err = ErrNotFound
		return f
	}
	delete(st.records, key)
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
	st, ok := tx.stores[store]
	if !ok {
		f.err = ErrNotFound
		return f
	}
	idx, ok := st.indexes[indexName]
	if !ok {
		f.err = ErrNotFound
		return f
	}
	existing := idx.entries[indexKey]
	if idx.schema.Unique && len(existing) > 0 && existing[0] != primaryKey {
		f.err = ErrConstraint
		return f
	}
	for _, pk := range existing {
		if pk == primaryKey {
			f.done = true
			return f
		}
	}
	idx.entries[indexKey] = append(existing, primaryKey)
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
	st, ok := tx.stores[store]
	if !ok {
		f.err = ErrNotFound
		return f
	}
	idx, ok := st.indexes[indexName]
	if !ok {
		f.err = ErrNotFound
		return f
	}
	pks := idx.entries[indexKey]
	if len(pks) == 0 {
		f.err = ErrNotFound
		return f
	}
	return TxGet[T](tx, store, pks[0], codec...)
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
