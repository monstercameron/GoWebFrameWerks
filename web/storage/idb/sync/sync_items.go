package idbsync

import (
	"cmp"
	"errors"
	"runtime"
	"slices"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func (e *Engine[T]) encodeItem(v T) ([]byte, error) {
	if len(e.codecs) > 0 && e.codecs[0] != nil {
		return e.codecs[0].Encode(v)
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
		return nil, idb.ErrNoCodec
	}
}

func (e *Engine[T]) decodeItem(data []byte) (T, error) {
	var zero T
	if len(e.codecs) > 0 && e.codecs[0] != nil {
		return e.codecs[0].Decode(data)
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
		return zero, idb.ErrNoCodec
	}
}

func (e *Engine[T]) statusForError(err error) SyncStatus {
	if errors.Is(err, ErrOffline) {
		return StatusOffline
	}
	if e.isOffline != nil && e.isOffline(err) {
		return StatusOffline
	}
	return StatusError
}

func (e *Engine[T]) sortItems(items []T) {
	if len(items) <= 1 {
		return
	}
	if e.less != nil {
		slices.SortStableFunc(items, func(a, b T) int {
			if e.less(a, b) {
				return -1
			}
			if e.less(b, a) {
				return 1
			}
			return 0
		})
		return
	}
	slices.SortStableFunc(items, func(a, b T) int {
		return cmp.Compare(e.keyFn(a), e.keyFn(b))
	})
}

func (e *Engine[T]) upsertListItem(id string, item T) {
	if e.less == nil {
		if !e.list.UpdateKey(id, func(cur *T) { *cur = item }) {
			e.list.Append(item)
		}
		return
	}
	cur := e.list.PeekAll()
	replaced := false
	for i := range cur {
		if e.keyFn(cur[i]) == id {
			cur[i] = item
			replaced = true
			break
		}
	}
	if !replaced {
		cur = append(cur, item)
	}
	e.sortItems(cur)
	e.list.SetAll(cur)
}

func (e *Engine[T]) notifyPeers(msg string) {
	e.mu.Lock()
	closed := e.closed
	bus := e.bus
	e.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post([]byte(msg))
}

func (e *Engine[T]) onPeerMessage() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.reloadDirty = true
	if e.reloadRunning {
		e.mu.Unlock()
		return
	}
	e.reloadRunning = true
	e.mu.Unlock()

	drain := func() {
		for {
			e.mu.Lock()
			if e.closed || !e.reloadDirty {
				e.reloadRunning = false
				e.reloadDirty = false
				e.mu.Unlock()
				return
			}
			e.reloadDirty = false
			e.mu.Unlock()

			_ = e.Load(e.ctx)
		}
	}

	// On js/wasm, BroadcastChannel onmessage executes inside a js.FuncOf
	// callback where blocking on an IndexedDB transaction channel would deadlock
	// the JS event loop, so coalesce reloads onto a goroutine.
	if runtime.GOOS == "js" {
		go drain()
		return
	}

	// On native builds, in-memory IDB ReadTx is synchronous and lock-safe,
	// yielding deterministic cross-tab convergence while still draining any
	// peer notifications that arrive while a Load is in flight.
	drain()
}
