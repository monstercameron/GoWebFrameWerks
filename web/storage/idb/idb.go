// Package idb provides a typed, zero-reflection IndexedDB client with
// schema migrations, non-yielding synchronous transaction chaining (Fut/Then),
// reactive version-change handling, serialized FIFO write queues, graceful
// in-memory fallback, and an in-memory simulator for native tests.
package idb

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const defaultBlockedTimeout = 5 * time.Second

var (
	// ErrInvalidName indicates an empty database or store name.
	ErrInvalidName = errors.New("idb: name must not be empty")
	// ErrInvalidMigration indicates migrations are not strictly ascending 1, 2, ... or have a nil Up func.
	ErrInvalidMigration = errors.New("idb: migrations must be strictly ascending 1, 2, ... with non-nil Up")
	// ErrNotFound indicates the requested record or store does not exist.
	ErrNotFound = errors.New("idb: not found")
	// ErrStoreExists indicates a store with the same name already exists.
	ErrStoreExists = errors.New("idb: store already exists")
	// ErrIndexExists indicates an index with the same name already exists.
	ErrIndexExists = errors.New("idb: index already exists")
	// ErrConstraint indicates a unique index constraint violation.
	ErrConstraint = errors.New("idb: constraint violation")
	// ErrClosed indicates the database or write queue has been closed.
	ErrClosed = errors.New("idb: database closed")
	// ErrBlocked indicates database upgrade was blocked beyond BlockedTimeout.
	ErrBlocked = errors.New("idb: open blocked timeout")
	// ErrNoCodec indicates no Codec[T] was provided for a custom type.
	ErrNoCodec = errors.New("idb: no codec configured for type")
	// ErrUnavailable indicates IndexedDB is unavailable in the current environment.
	ErrUnavailable = errors.New("idb: indexedDB unavailable")
	// ErrSecurity indicates IndexedDB access was blocked by security policy or private browsing.
	ErrSecurity = errors.New("idb: security error")
	// ErrVersion indicates the requested database version is lower than the existing persisted version.
	ErrVersion = errors.New("idb: version error")
)

// Codec encodes and decodes record values of type T without reflection.
type Codec[T any] interface {
	Encode(v T) ([]byte, error)
	Decode(data []byte) (T, error)
}

// StoreSchema defines an IndexedDB object store.
type StoreSchema struct {
	Name          string
	KeyPath       string
	AutoIncrement bool
}

// IndexSchema defines an IndexedDB secondary index on an object store.
type IndexSchema struct {
	Name    string
	KeyPath string
	Unique  bool
}

// Migration defines a single schema version step.
type Migration struct {
	Version int
	Up      func(u *Upgrader) error
}

// OpenOpts configures Open and OpenWithFallback.
type OpenOpts struct {
	Migrations     []Migration
	BlockedTimeout time.Duration
}

func (o OpenOpts) blockedTimeout() time.Duration {
	if o.BlockedTimeout <= 0 {
		return defaultBlockedTimeout
	}
	return o.BlockedTimeout
}

func validateMigrations(migs []Migration) error {
	for i, m := range migs {
		if m.Version != i+1 || m.Up == nil {
			return ErrInvalidMigration
		}
	}
	return nil
}

// migrationError wraps errors returned by user Migration.Up callbacks so
// OpenWithFallback never masks schema migration bugs as storage unavailability.
type migrationError struct {
	err error
}

func (e migrationError) Error() string { return e.err.Error() }
func (e migrationError) Unwrap() error { return e.err }

// browserOpenError marks browser IndexedDB open failures eligible for
// in-memory degradation in OpenWithFallback.
type browserOpenError struct {
	err error
}

func (e browserOpenError) Error() string { return e.err.Error() }
func (e browserOpenError) Unwrap() error { return e.err }

func isFallbackOpenError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, ErrInvalidName) ||
		errors.Is(err, ErrInvalidMigration) ||
		errors.Is(err, ErrVersion) {
		return false
	}
	if strings.Contains(err.Error(), "VersionError") {
		return false
	}
	var migErr migrationError
	if errors.As(err, &migErr) {
		return false
	}
	if errors.Is(err, ErrUnavailable) ||
		errors.Is(err, ErrBlocked) ||
		errors.Is(err, ErrSecurity) {
		return true
	}
	var openErr browserOpenError
	if errors.As(err, &openErr) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "SecurityError") ||
		strings.Contains(msg, "InvalidStateError") ||
		strings.Contains(msg, "UnknownError") ||
		strings.Contains(msg, "private") ||
		strings.Contains(msg, "blocked")
}

func encodeValue[T any](v T, codecs []Codec[T]) ([]byte, error) {
	if len(codecs) > 0 && codecs[0] != nil {
		return codecs[0].Encode(v)
	}
	switch x := any(v).(type) {
	case []byte:
		cp := make([]byte, len(x))
		copy(cp, x)
		return cp, nil
	case string:
		return []byte(x), nil
	case int:
		return strconv.AppendInt(nil, int64(x), 10), nil
	case int64:
		return strconv.AppendInt(nil, x, 10), nil
	case float64:
		return strconv.AppendFloat(nil, x, 'g', -1, 64), nil
	case bool:
		return strconv.AppendBool(nil, x), nil
	default:
		return nil, ErrNoCodec
	}
}

func decodeValue[T any](data []byte, codecs []Codec[T]) (T, error) {
	var zero T
	if len(codecs) > 0 && codecs[0] != nil {
		return codecs[0].Decode(data)
	}
	switch any(zero).(type) {
	case []byte:
		cp := make([]byte, len(data))
		copy(cp, data)
		return any(cp).(T), nil
	case string:
		return any(string(data)).(T), nil
	case int:
		n, err := strconv.Atoi(string(data))
		if err != nil {
			return zero, err
		}
		return any(n).(T), nil
	case int64:
		n, err := strconv.ParseInt(string(data), 10, 64)
		if err != nil {
			return zero, err
		}
		return any(n).(T), nil
	case float64:
		f, err := strconv.ParseFloat(string(data), 64)
		if err != nil {
			return zero, err
		}
		return any(f).(T), nil
	case bool:
		b, err := strconv.ParseBool(string(data))
		if err != nil {
			return zero, err
		}
		return any(b).(T), nil
	default:
		return zero, ErrNoCodec
	}
}

// --- Pure-Go in-memory engine shared by native tests and Wasm private-browsing fallback ---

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

func memCreateStore(stores map[string]*memStore, s StoreSchema) error {
	if s.Name == "" {
		return ErrInvalidName
	}
	if _, exists := stores[s.Name]; exists {
		return ErrStoreExists
	}
	stores[s.Name] = &memStore{
		schema:  s,
		records: make(map[string][]byte),
		indexes: make(map[string]*memIndex),
	}
	return nil
}

func memDeleteStore(stores map[string]*memStore, name string) error {
	if _, exists := stores[name]; !exists {
		return ErrNotFound
	}
	delete(stores, name)
	return nil
}

func memAddIndex(stores map[string]*memStore, store string, idx IndexSchema) error {
	st, ok := stores[store]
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

func memDeleteIndex(stores map[string]*memStore, store, name string) error {
	st, ok := stores[store]
	if !ok {
		return ErrNotFound
	}
	if _, exists := st.indexes[name]; !exists {
		return ErrNotFound
	}
	delete(st.indexes, name)
	return nil
}

func memBackfill(stores map[string]*memStore, store string, fn func(key string, val []byte) ([]byte, bool, error)) error {
	st, ok := stores[store]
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

func memGetAllKeys(stores map[string]*memStore, store string) ([]string, error) {
	st, ok := stores[store]
	if !ok {
		return nil, ErrNotFound
	}
	keys := make([]string, 0, len(st.records))
	for k := range st.records {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys, nil
}

func memGetAll[T any](stores map[string]*memStore, store string, codecs []Codec[T]) ([]T, error) {
	st, ok := stores[store]
	if !ok {
		return nil, ErrNotFound
	}
	keys := make([]string, 0, len(st.records))
	for k := range st.records {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]T, 0, len(keys))
	for _, k := range keys {
		val, err := decodeValue(st.records[k], codecs)
		if err != nil {
			return nil, err
		}
		out = append(out, val)
	}
	return out, nil
}

func memPutIndex(stores map[string]*memStore, store, indexName, indexKey, primaryKey string) error {
	st, ok := stores[store]
	if !ok {
		return ErrNotFound
	}
	idx, ok := st.indexes[indexName]
	if !ok {
		return ErrNotFound
	}
	existing := idx.entries[indexKey]
	if idx.schema.Unique && len(existing) > 0 && existing[0] != primaryKey {
		return ErrConstraint
	}
	for _, pk := range existing {
		if pk == primaryKey {
			return nil
		}
	}
	idx.entries[indexKey] = append(existing, primaryKey)
	return nil
}

func memLookupIndex(stores map[string]*memStore, store, indexName, indexKey string) (string, error) {
	st, ok := stores[store]
	if !ok {
		return "", ErrNotFound
	}
	idx, ok := st.indexes[indexName]
	if !ok {
		return "", ErrNotFound
	}
	pks := idx.entries[indexKey]
	if len(pks) == 0 {
		return "", ErrNotFound
	}
	return pks[0], nil
}

func memDelete(stores map[string]*memStore, store, key string) error {
	st, ok := stores[store]
	if !ok {
		return ErrNotFound
	}
	delete(st.records, key)
	for _, idx := range st.indexes {
		for ik, pks := range idx.entries {
			n := 0
			for _, pk := range pks {
				if pk != key {
					pks[n] = pk
					n++
				}
			}
			if n == 0 {
				delete(idx.entries, ik)
			} else if n < len(pks) {
				clear(pks[n:])
				idx.entries[ik] = pks[:n]
			}
		}
	}
	return nil
}

// IsVersionOutdated reports whether another tab has triggered a versionchange
// event on this database, and subscribes t.
func (db *DB) IsVersionOutdated(t *rx.Track) bool {
	return db.outdated.Get(t)
}

// Then chains fn onto f inside tx without yielding to the browser event loop,
// preventing TransactionInactiveError on js/wasm.
func Then[T any](tx *Tx, f *Fut[T], fn func(T) error) {
	if tx == nil || f == nil || fn == nil {
		return
	}
	f.then(tx, fn)
}

// Count schedules a record count of store inside tx without yielding to the event loop.
func Count(tx *Tx, store string) *Fut[int] {
	return TxCount(tx, store)
}

// Get retrieves a single record by key in a read transaction.
func Get[T any](ctx context.Context, db *DB, store, key string, codec ...Codec[T]) (T, bool, error) {
	var out T
	var found bool
	if db == nil {
		return out, false, ErrClosed
	}
	err := db.ReadTx(ctx, []string{store}, func(tx *Tx) error {
		f := TxGet[T](tx, store, key, codec...)
		Then(tx, f, func(v T) error {
			out = v
			found = true
			return nil
		})
		return nil
	})
	if errors.Is(err, ErrNotFound) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	return out, found, nil
}

// Put writes a single record by key in a write transaction.
func Put[T any](ctx context.Context, db *DB, store, key string, val T, codec ...Codec[T]) error {
	if db == nil {
		return ErrClosed
	}
	return db.WriteTx(ctx, []string{store}, func(tx *Tx) error {
		f := TxPut[T](tx, store, key, val, codec...)
		Then(tx, f, func(_ struct{}) error { return nil })
		return nil
	})
}

// Delete removes a single record by key in a write transaction.
func Delete(ctx context.Context, db *DB, store, key string) error {
	if db == nil {
		return ErrClosed
	}
	return db.WriteTx(ctx, []string{store}, func(tx *Tx) error {
		f := TxDelete(tx, store, key)
		Then(tx, f, func(_ struct{}) error { return nil })
		return nil
	})
}
