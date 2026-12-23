package rx

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// keyedListCore holds the type-independent locking, version counters, metadata
// signals, and hook bookkeeping of a KeyedList so bulk operations share one body.
type keyedListCore struct {
	mu         rwMutex
	valWriteMu rwMutex
	anyExposed atomicBool
	byKeyCap   int
	orderSig   *Signal[uint64]
	contentSig *Signal[uint64]
	lenSig     *Signal[int]
	orderVer   uint64
	contentVer uint64
	devKey     string
	hasHooks   atomicBool
	nextHookID uint64
}

//go:noinline
func (c *keyedListCore) initCore(capHint int) {
	c.byKeyCap = capHint
	c.orderSig = New[uint64](0)
	c.contentSig = New[uint64](0)
	c.lenSig = New[int](0)
}

//go:noinline
func (c *keyedListCore) finishVersionsLocked(orderChanged, contentChanged bool) (orderV, contentV uint64) {
	if orderChanged {
		c.orderVer++
		orderV = c.orderVer
	}
	if contentChanged {
		c.contentVer++
		contentV = c.contentVer
	}
	c.mu.Unlock()
	return orderV, contentV
}

//go:noinline
func (c *keyedListCore) publishVersions(setLen bool, newLen int, orderChanged, contentChanged bool, orderV, contentV uint64) {
	if setLen {
		c.lenSig.Set(newLen)
	}
	if orderChanged {
		c.orderSig.setChecked(orderV)
	}
	if contentChanged {
		c.contentSig.setChecked(contentV)
	}
}

//go:noinline
func (c *keyedListCore) panicDupKeyLocked() {
	c.mu.Unlock()
	panic(errcode.New(errcode.RXDupKey, "", nil))
}

// KeyedList is an ordered, keyed reactive collection with O(1) per-row updates
// and separate order/content versioning for glitch-free list reconciliation.
type KeyedList[K comparable, T any] struct {
	keyedListCore
	keyIndex[K]
	keyFn          func(T) K
	eq             func(a, b T) bool
	rows           []*keyedRow[K, T]
	rowsScratch    []*keyedRow[K, T]
	rowPool        []*keyedRow[K, T]
	poolDirty      bool // true when rowPool holds lazily-zeroed rows (still backed by source)
	updatesScratch []keyedRowUpdate[K, T]
	updateBuf      atomicPointer[T]
	derivedHooks   derivedHookList[K]
}

// NewKeyedList creates a KeyedList for comparable item types using == equality.
func NewKeyedList[K, T comparable](initial []T, keyFn func(T) K) *KeyedList[K, T] {
	return NewKeyedListEqual(initial, keyFn, equalComparable[T])
}

// NewKeyedListEqual creates a KeyedList with a custom item equality predicate.
func NewKeyedListEqual[K comparable, T any](initial []T, keyFn func(T) K, eq func(a, b T) bool) *KeyedList[K, T] {
	if eq == nil {
		eq = neverEqual[T]
	}
	l := &KeyedList[K, T]{
		keyIndex: keyIndex[K]{byKey: make(map[K]int, len(initial))},
		keyFn:    keyFn,
		eq:       eq,
	}
	l.initCore(len(initial))
	if len(initial) > 0 {
		l.SetAll(initial)
	}
	return l
}

// DevKey registers this KeyedList under key in internal/devhook when -tags fwdev is enabled.
func (l *KeyedList[K, T]) DevKey(key string) *KeyedList[K, T] {
	if devhook.Enabled && key != "" {
		l.devKey = key
	}
	return l
}

// OrderVersion reads the list's structural order version and subscribes t.
// Row value updates do not increment OrderVersion.
func (l *KeyedList[K, T]) OrderVersion(t *Track) uint64 {
	return l.orderSig.Get(t)
}

// ContentVersion reads the list's content version and subscribes t to both
// structural changes (insert/remove/move/replace) and in-place row value updates
// without copying the list. Prefer ContentVersion(t) + At/PeekLen/Peek over
// All(t) when watching large lists.
func (l *KeyedList[K, T]) ContentVersion(t *Track) uint64 {
	return l.contentSig.Get(t)
}

// All returns a snapshot of all items and subscribes t to both order and item-value changes.
func (l *KeyedList[K, T]) All(t *Track) []T {
	l.contentSig.Get(t)
	if devhook.Enabled {
		devhook.RecordListCopy(l.devKey, l.PeekLen())
	}
	return l.PeekAll()
}

// PeekAll returns a snapshot of all items without tracking dependencies.
func (l *KeyedList[K, T]) PeekAll() []T {
	l.mu.RLock()
	out := make([]T, len(l.rows))
	for i, r := range l.rows {
		out[i] = r.val.Peek()
	}
	l.mu.RUnlock()
	return out
}

// Len returns the current number of items and subscribes t to length changes.
func (l *KeyedList[K, T]) Len(t *Track) int {
	return l.lenSig.Get(t)
}

// PeekLen returns the current number of items without tracking dependencies.
func (l *KeyedList[K, T]) PeekLen() int {
	return l.lenSig.Peek()
}

// At returns the item at idx and subscribes t to that row's value.
func (l *KeyedList[K, T]) At(t *Track, idx int) (T, bool) {
	l.mu.RLock()
	if idx < 0 || idx >= len(l.rows) {
		l.mu.RUnlock()
		var zero T
		return zero, false
	}
	r := l.rows[idx]
	if t == &untrackedSentinel || (t != nil && t.untracked) {
		// Untracked: the row is not exposed, so it may be recycled the moment
		// l.mu is released. Copy the value first. Tracked (and nil/stale, which
		// panic in Get) reads mark the row exposed, so it is never reused and
		// Get may run outside l.mu without holding the lock across a panic.
		v := r.val.Peek()
		l.mu.RUnlock()
		return v, true
	}
	if t != nil {
		r.exposed.Store(true)
		l.anyExposed.Store(true)
	}
	l.mu.RUnlock()
	return r.val.Get(t), true
}

// PeekAt returns the item at idx without tracking dependencies (untracked
// counterpart to At, symmetric with Peek/Get and PeekLen/Len).
func (l *KeyedList[K, T]) PeekAt(idx int) (T, bool) {
	l.mu.RLock()
	if idx < 0 || idx >= len(l.rows) {
		l.mu.RUnlock()
		var zero T
		return zero, false
	}
	v := l.rows[idx].val.Peek()
	l.mu.RUnlock()
	return v, true
}

// Get returns the item for key k and subscribes t to that row's value.
func (l *KeyedList[K, T]) Get(t *Track, k K) (T, bool) {
	l.mu.RLock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.RUnlock()
		var zero T
		return zero, false
	}
	r := l.rows[idx]
	if t == &untrackedSentinel || (t != nil && t.untracked) {
		// Untracked: the row is not exposed, so it may be recycled the moment
		// l.mu is released. Copy the value first. Tracked (and nil/stale, which
		// panic in Get) reads mark the row exposed, so it is never reused and
		// Get may run outside l.mu without holding the lock across a panic.
		v := r.val.Peek()
		l.mu.RUnlock()
		return v, true
	}
	if t != nil {
		r.exposed.Store(true)
		l.anyExposed.Store(true)
	}
	l.mu.RUnlock()
	return r.val.Get(t), true
}

// Peek returns the item for key k without tracking dependencies.
func (l *KeyedList[K, T]) Peek(k K) (T, bool) {
	l.mu.RLock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.RUnlock()
		var zero T
		return zero, false
	}
	v := l.rows[idx].val.Peek()
	l.mu.RUnlock()
	return v, true
}

// IndexOf returns the current index of key k and subscribes t to that row's index signal.
func (l *KeyedList[K, T]) IndexOf(t *Track, k K) int {
	l.mu.RLock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.RUnlock()
		return -1
	}
	r := l.rows[idx]
	if t == &untrackedSentinel || (t != nil && t.untracked) {
		n := int(r.indexVal.Load())
		l.mu.RUnlock()
		return n
	}
	if t != nil {
		r.exposed.Store(true)
		l.anyExposed.Store(true)
	}
	l.mu.RUnlock()
	return (*keyedRowIndex[K, T])(r).Get(t)
}

// RowRead returns the per-row item and index readers for key k.
func (l *KeyedList[K, T]) RowRead(k K) (Read[T], Read[int], bool) {
	l.mu.RLock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.RUnlock()
		return nil, nil, false
	}
	r := l.rows[idx]
	r.exposed.Store(true)
	r.handleExposed.Store(true)
	l.anyExposed.Store(true)
	l.mu.RUnlock()
	return &r.val, (*keyedRowIndex[K, T])(r), true
}

// Keys returns the current slice of keys and subscribes t to structural order changes.
func (l *KeyedList[K, T]) Keys(t *Track) []K {
	l.orderSig.Get(t)
	l.mu.RLock()
	out := make([]K, len(l.rows))
	for i, r := range l.rows {
		out[i] = r.key
	}
	l.mu.RUnlock()
	return out
}

// RowsSnapshot returns reactive KeyedRow descriptors and subscribes t to structural order changes.
func (l *KeyedList[K, T]) RowsSnapshot(t *Track) []KeyedRow[K, T] {
	l.orderSig.Get(t)
	l.mu.RLock()
	out := make([]KeyedRow[K, T], len(l.rows))
	if len(l.rows) > 0 {
		l.anyExposed.Store(true)
	}
	for i, r := range l.rows {
		r.exposed.Store(true)
		r.handleExposed.Store(true)
		out[i] = KeyedRow[K, T]{
			Key:   r.key,
			Item:  &r.val,
			Index: (*keyedRowIndex[K, T])(r),
		}
	}
	l.mu.RUnlock()
	return out
}

// RowsRangeSnapshot returns rows in the clamped half-open range [start, end).
// The order dependency and selected row handles are captured under the list lock.
func (l *KeyedList[K, T]) RowsRangeSnapshot(t *Track, start, end int) []KeyedRow[K, T] {
	l.orderSig.Get(t)
	l.mu.RLock()
	start = min(max(start, 0), len(l.rows))
	end = min(max(end, start), len(l.rows))
	out := make([]KeyedRow[K, T], end-start)
	for i, r := range l.rows[start:end] {
		r.exposed.Store(true)
		r.handleExposed.Store(true)
		out[i] = KeyedRow[K, T]{Key: r.key, Item: &r.val, Index: (*keyedRowIndex[K, T])(r)}
	}
	if len(out) > 0 {
		l.anyExposed.Store(true)
	}
	l.mu.RUnlock()
	return out
}
