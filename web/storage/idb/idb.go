// Package idb provides a typed, zero-reflection IndexedDB client with
// schema migrations, non-yielding synchronous transaction chaining (Fut/Then),
// reactive version-change handling, and an in-memory simulator for native tests.
package idb

import (
	"context"
	"errors"
	"strconv"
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
	// ErrClosed indicates the database has been closed.
	ErrClosed = errors.New("idb: database closed")
	// ErrBlocked indicates database upgrade was blocked beyond BlockedTimeout.
	ErrBlocked = errors.New("idb: open blocked timeout")
	// ErrNoCodec indicates no Codec[T] was provided for a custom type.
	ErrNoCodec = errors.New("idb: no codec configured for type")
	// ErrUnavailable indicates IndexedDB is unavailable in the current environment.
	ErrUnavailable = errors.New("idb: indexedDB unavailable")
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

// OpenOpts configures Open.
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

// VersionOutdated returns a reactive signal that flips to true when another
// tab triggers a versionchange event on this database.
func (db *DB) VersionOutdated() rx.Read[bool] {
	return db.outdated
}

// Then chains fn onto f inside tx without yielding to the browser event loop,
// preventing TransactionInactiveError on js/wasm.
func Then[T any](tx *Tx, f *Fut[T], fn func(T) error) {
	if tx == nil || f == nil || fn == nil {
		return
	}
	f.then(tx, fn)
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
