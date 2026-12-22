//go:build js && wasm

package idb

import (
	"errors"
	"syscall/js"
)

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

// TxByIndex looks up a record via a secondary index inside tx.
func TxByIndex[T any](tx *Tx, store, indexName, indexKey string, codec ...Codec[T]) *Fut[T] {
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

// AllKeys reads all keys from store inside tx without yielding to the event loop.
func AllKeys(tx *Tx, store string) *Fut[[]string] {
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

// All reads and decodes all records from store inside tx without yielding to the event loop.
func All[T any](tx *Tx, store string, codecs ...Codec[T]) *Fut[[]T] {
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
