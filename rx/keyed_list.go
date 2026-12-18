package rx

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type keyedRow[K comparable, T any] struct {
	list     *KeyedList[K, T]
	index    *Signal[int] // allocated lazily only if Index.Get(tracked) is called
	val      Signal[T]    // embedded inline: 0 extra heap alloc per row!
	key      K
	indexVal atomicInt64
}

// keyedRowIndex is a zero-allocation pointer-receiver Read[int] view of keyedRow.
type keyedRowIndex[K comparable, T any] keyedRow[K, T]

func (r *keyedRowIndex[K, T]) Get(t *Track) int {
	if t == nil || t == &untrackedSentinel || t.untracked {
		validateTrack(t)
		return int(r.indexVal.Load())
	}
	l := r.list
	l.mu.Lock()
	sig := r.index
	if sig == nil {
		sig = New(int(r.indexVal.Load()))
		r.index = sig
	}
	l.mu.Unlock()
	return sig.Get(t)
}

func (r *keyedRowIndex[K, T]) Peek() int {
	return int(r.indexVal.Load())
}

type indexSync[K comparable, T any] struct {
	row *keyedRow[K, T]
	sig *Signal[int]
}

func syncIndexSig[K comparable, T any](r *keyedRow[K, T], sig *Signal[int]) {
	checkMemoWrite()

	sig.mu.Lock()
	next := int(r.indexVal.Load())
	if sig.eq(sig.val, next) {
		sig.mu.Unlock()
		return
	}
	sig.val = next
	sig.ver.Add(1)

	var stackSubs [8]*compNode
	subs := stackSubs[:0]
	for e := sig.subsHead; e != nil; e = e.nextSub {
		subs = append(subs, e.comp)
	}
	sig.mu.Unlock()

	if devhook.Enabled && sig.devKey != "" {
		devhook.RecordCausal(devhook.CausalEvent{
			Kind:   "signal.set",
			Target: sig.devKey,
		})
	}

	notifySubscribers(subs)
}

// KeyedRow is an immutable snapshot of a row's key and reactive item/index readers
// used by list renderers such as h.For.
type KeyedRow[K comparable, T any] struct {
	Key   K
	Item  Read[T]
	Index Read[int]
}

type keyedListOp uint8

const (
	keyedListOpUpdate keyedListOp = iota + 1 // UpdateKey or same-key Set
	keyedListOpRemove                        // RemoveKey
	keyedListOpAppend                        // Append
	keyedListOpReset                         // SetAll, Clear, Prepend, InsertAt, MoveKey, Swap, key-changing Set
)

type keyedListEvent[K comparable] struct {
	op  keyedListOp
	key K
}

type keyedListHook[K comparable] struct {
	id uint64
	fn func(keyedListEvent[K])
}

// KeyedList is an ordered, keyed reactive collection with O(1) per-row updates
// and separate order/content versioning for glitch-free list reconciliation.
type KeyedList[K comparable, T any] struct {
	mu           rwMutex
	keyFn        func(T) K
	eq           func(a, b T) bool
	rows         []*keyedRow[K, T]
	byKey        map[K]int
	orderSig     *Signal[uint64]
	contentSig   *Signal[uint64]
	lenSig       *Signal[int]
	orderVer     uint64
	contentVer   uint64
	devKey       string
	hasHooks     atomicBool
	nextHookID   uint64
	derivedHooks []keyedListHook[K]
}

// NewKeyedList creates a KeyedList for comparable item types using == equality.
func NewKeyedList[K, T comparable](initial []T, keyFn func(T) K) *KeyedList[K, T] {
	return NewKeyedListEqual(initial, keyFn, func(a, b T) bool { return a == b })
}

// NewKeyedListEqual creates a KeyedList with a custom item equality predicate.
func NewKeyedListEqual[K comparable, T any](initial []T, keyFn func(T) K, eq func(a, b T) bool) *KeyedList[K, T] {
	if eq == nil {
		eq = func(_, _ T) bool { return false }
	}
	l := &KeyedList[K, T]{
		keyFn:      keyFn,
		eq:         eq,
		byKey:      make(map[K]int, len(initial)),
		orderSig:   New[uint64](0),
		contentSig: New[uint64](0),
		lenSig:     New[int](0),
	}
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
// without copying the list. Prefer ContentVersion(t) + At/PeekLen/PeekKey over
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
	l.mu.RUnlock()
	return r.val.Get(t), true
}

// GetKey returns the item for key k and subscribes t to that row's value.
func (l *KeyedList[K, T]) GetKey(t *Track, k K) (T, bool) {
	l.mu.RLock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.RUnlock()
		var zero T
		return zero, false
	}
	r := l.rows[idx]
	l.mu.RUnlock()
	return r.val.Get(t), true
}

// PeekKey returns the item for key k without tracking dependencies.
func (l *KeyedList[K, T]) PeekKey(k K) (T, bool) {
	l.mu.RLock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.RUnlock()
		var zero T
		return zero, false
	}
	r := l.rows[idx]
	l.mu.RUnlock()
	return r.val.Peek(), true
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
	for i, r := range l.rows {
		out[i] = KeyedRow[K, T]{
			Key:   r.key,
			Item:  &r.val,
			Index: (*keyedRowIndex[K, T])(r),
		}
	}
	l.mu.RUnlock()
	return out
}

func (l *KeyedList[K, T]) addDerivedHook(fn func(keyedListEvent[K])) func() {
	l.mu.Lock()
	l.nextHookID++
	id := l.nextHookID
	l.derivedHooks = append(l.derivedHooks, keyedListHook[K]{id: id, fn: fn})
	l.hasHooks.Store(true)
	l.mu.Unlock()
	return func() {
		l.removeDerivedHook(id)
	}
}

func (l *KeyedList[K, T]) removeDerivedHook(id uint64) {
	l.mu.Lock()
	for i, h := range l.derivedHooks {
		if h.id == id {
			copy(l.derivedHooks[i:], l.derivedHooks[i+1:])
			l.derivedHooks[len(l.derivedHooks)-1] = keyedListHook[K]{}
			l.derivedHooks = l.derivedHooks[:len(l.derivedHooks)-1]
			break
		}
	}
	l.hasHooks.Store(len(l.derivedHooks) > 0)
	l.mu.Unlock()
}

func (l *KeyedList[K, T]) emitDerived(ev keyedListEvent[K]) {
	if !l.hasHooks.Load() {
		return
	}
	l.mu.RLock()
	n := len(l.derivedHooks)
	if n == 0 {
		l.mu.RUnlock()
		return
	}
	if n == 1 {
		fn := l.derivedHooks[0].fn
		l.mu.RUnlock()
		fn(ev)
		return
	}
	var stack [4]func(keyedListEvent[K])
	fns := stack[:0]
	for _, h := range l.derivedHooks {
		fns = append(fns, h.fn)
	}
	l.mu.RUnlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// sortedNeighborCheck checks whether key k exists in l and whether item remains
// in sorted order relative to its immediate neighbors according to cmp.
// When cmp is nil, an existing key is always considered in order.
func (l *KeyedList[K, T]) sortedNeighborCheck(k K, item T, cmp func(a, b T) int) (idx int, inList bool, inOrder bool) {
	l.mu.RLock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.RUnlock()
		return -1, false, false
	}
	if cmp == nil {
		l.mu.RUnlock()
		return idx, true, true
	}
	n := len(l.rows)
	prevOK := idx == 0 || cmp(l.rows[idx-1].val.Peek(), item) <= 0
	nextOK := idx == n-1 || cmp(item, l.rows[idx+1].val.Peek()) <= 0
	l.mu.RUnlock()
	return idx, true, prevOK && nextOK
}

// findSortedInsertPos returns the upper-bound insertion index for item in a list
// sorted by cmp. When excludeIdx >= 0, that element is treated as logically removed,
// returning the target index suitable for MoveKey.
func (l *KeyedList[K, T]) findSortedInsertPos(cmp func(a, b T) int, item T, excludeIdx int) int {
	l.mu.RLock()
	n := len(l.rows)
	hi := n
	if excludeIdx >= 0 && excludeIdx < n {
		hi = n - 1
	}
	lo := 0
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		phys := mid
		if excludeIdx >= 0 && mid >= excludeIdx {
			phys = mid + 1
		}
		if cmp(l.rows[phys].val.Peek(), item) <= 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	l.mu.RUnlock()
	return lo
}

func (l *KeyedList[K, T]) bumpOrder() {
	l.mu.Lock()
	l.orderVer++
	v := l.orderVer
	l.mu.Unlock()
	l.orderSig.setChecked(v)
}

func (l *KeyedList[K, T]) bumpContent() {
	l.mu.Lock()
	l.contentVer++
	v := l.contentVer
	l.mu.Unlock()
	l.contentSig.setChecked(v)
}

// SetAll replaces the list contents while preserving per-row signals for unchanged keys.
func (l *KeyedList[K, T]) SetAll(items []T) {
	type rowUpdate struct {
		row    *keyedRow[K, T]
		val    T
		hasVal bool
		idxSig *Signal[int]
	}

	l.mu.Lock()

	// Fast path A: prefix shrink or exact same key sequence in place (0 map allocs!).
	if len(items) > 0 && len(items) <= len(l.rows) {
		prefixMatch := true
		for i, item := range items {
			if l.keyFn(item) != l.rows[i].key {
				prefixMatch = false
				break
			}
		}
		if prefixMatch {
			var updates []rowUpdate
			for i, item := range items {
				r := l.rows[i]
				if !l.eq(r.val.Peek(), item) {
					updates = append(updates, rowUpdate{row: r, val: item, hasVal: true})
				}
			}
			orderChanged := len(items) != len(l.rows)
			if orderChanged {
				for i := len(items); i < len(l.rows); i++ {
					delete(l.byKey, l.rows[i].key)
					l.rows[i] = nil
				}
				l.rows = l.rows[:len(items)]
			}
			newLen := len(l.rows)
			var orderV, contentV uint64
			if orderChanged {
				l.orderVer++
				orderV = l.orderVer
			}
			contentChanged := orderChanged || len(updates) > 0
			if contentChanged {
				l.contentVer++
				contentV = l.contentVer
			}
			l.mu.Unlock()

			for _, u := range updates {
				u.row.val.Set(u.val)
			}
			if contentChanged {
				l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
			}
			if orderChanged {
				l.lenSig.Set(newLen)
				l.orderSig.setChecked(orderV)
			}
			if contentChanged {
				l.contentSig.setChecked(contentV)
			}
			return
		}
	}

	// Fast path B: empty -> populated (0 old-map lookups!).
	if len(l.rows) == 0 && len(items) > 0 {
		newRows := make([]*keyedRow[K, T], 0, len(items))
		newByKey := make(map[K]int, len(items))
		backing := make([]keyedRow[K, T], len(items))
		backIdx := 0
		for _, item := range items {
			k := l.keyFn(item)
			if dupIdx, exists := newByKey[k]; exists {
				if !isProduction {
					l.mu.Unlock()
					panic(errcode.New(errcode.RXDupKey, "", nil))
				}
				newRows[dupIdx].val.val = item
				continue
			}
			idx := len(newRows)
			newByKey[k] = idx
			r := &backing[backIdx]
			backIdx++
			r.list = l
			r.key = k
			r.val.val = item
			r.val.eq = l.eq
			r.indexVal.Store(int64(idx))
			newRows = append(newRows, r)
		}
		newLen := len(newRows)
		l.rows = newRows
		l.byKey = newByKey
		l.orderVer++
		orderV := l.orderVer
		l.contentVer++
		contentV := l.contentVer
		l.mu.Unlock()

		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
		l.lenSig.Set(newLen)
		l.orderSig.setChecked(orderV)
		l.contentSig.setChecked(contentV)
		return
	}

	newRows := make([]*keyedRow[K, T], 0, len(items))
	newByKey := make(map[K]int, len(items))
	// Single contiguous backing allocation for newly created rows (eliminates N heap allocs!).
	var backing []keyedRow[K, T]
	backIdx := 0
	var updates []rowUpdate

	for _, item := range items {
		k := l.keyFn(item)
		if dupIdx, exists := newByKey[k]; exists {
			if !isProduction {
				l.mu.Unlock()
				panic(errcode.New(errcode.RXDupKey, "", nil))
			}
			// Production: dedupe last-wins without mutating existing rows or calling Set under l.mu.
			r := newRows[dupIdx]
			if _, existed := l.byKey[k]; !existed {
				r.val.val = item
				continue
			}
			found := false
			for ui := range updates {
				if updates[ui].row == r {
					updates[ui].val = item
					updates[ui].hasVal = true
					found = true
					break
				}
			}
			if !found && !l.eq(r.val.Peek(), item) {
				updates = append(updates, rowUpdate{row: r, val: item, hasVal: true})
			}
			continue
		}

		idx := len(newRows)
		newByKey[k] = idx
		if oldIdx, existed := l.byKey[k]; existed {
			r := l.rows[oldIdx]
			newRows = append(newRows, r)
			idxChanged := int(r.indexVal.Load()) != idx
			if idxChanged {
				r.indexVal.Store(int64(idx))
			}
			valChanged := !l.eq(r.val.Peek(), item)
			var idxSig *Signal[int]
			if idxChanged {
				idxSig = r.index
			}
			if valChanged || idxSig != nil {
				updates = append(updates, rowUpdate{row: r, val: item, hasVal: valChanged, idxSig: idxSig})
			}
		} else {
			if backing == nil {
				backing = make([]keyedRow[K, T], len(items)-idx)
			}
			r := &backing[backIdx]
			backIdx++
			r.list = l
			r.key = k
			r.val.val = item
			r.val.eq = l.eq
			r.indexVal.Store(int64(idx))
			newRows = append(newRows, r)
		}
	}

	orderChanged := len(newRows) != len(l.rows)
	if !orderChanged {
		for i := range newRows {
			if newRows[i].key != l.rows[i].key {
				orderChanged = true
				break
			}
		}
	}
	contentChanged := orderChanged || len(updates) > 0
	newLen := len(newRows)
	l.rows = newRows
	l.byKey = newByKey
	var orderV, contentV uint64
	if orderChanged {
		l.orderVer++
		orderV = l.orderVer
	}
	if contentChanged {
		l.contentVer++
		contentV = l.contentVer
	}
	l.mu.Unlock()

	for _, u := range updates {
		if u.idxSig != nil {
			syncIndexSig(u.row, u.idxSig)
		}
		if u.hasVal {
			u.row.val.Set(u.val)
		}
	}
	if contentChanged {
		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	}
	l.lenSig.Set(newLen)
	if orderChanged {
		l.orderSig.setChecked(orderV)
	}
	if contentChanged {
		l.contentSig.setChecked(contentV)
	}
}

// Append adds items to the end of the list.
func (l *KeyedList[K, T]) Append(items ...T) {
	if len(items) == 0 {
		return
	}
	l.mu.Lock()
	if isProduction {
		if need := len(l.rows) + len(items); cap(l.rows) < need {
			grown := make([]*keyedRow[K, T], len(l.rows), need)
			copy(grown, l.rows)
			l.rows = grown
		}
		backing := make([]keyedRow[K, T], len(items))
		backIdx := 0
		added := 0
		var addedKeys []K
		trackHooks := l.hasHooks.Load()
		if trackHooks {
			addedKeys = make([]K, 0, len(items))
		}
		for _, item := range items {
			k := l.keyFn(item)
			if _, exists := l.byKey[k]; exists {
				continue
			}
			idx := len(l.rows)
			r := &backing[backIdx]
			backIdx++
			r.list = l
			r.key = k
			r.val.val = item
			r.val.eq = l.eq
			r.indexVal.Store(int64(idx))
			l.rows = append(l.rows, r)
			l.byKey[k] = idx
			if trackHooks {
				addedKeys = append(addedKeys, k)
			}
			added++
		}
		if added == 0 {
			l.mu.Unlock()
			return
		}
		newLen := len(l.rows)
		l.orderVer++
		orderV := l.orderVer
		l.contentVer++
		contentV := l.contentVer
		l.mu.Unlock()

		if trackHooks {
			for _, k := range addedKeys {
				l.emitDerived(keyedListEvent[K]{op: keyedListOpAppend, key: k})
			}
		}
		l.lenSig.Set(newLen)
		l.orderSig.setChecked(orderV)
		l.contentSig.setChecked(contentV)
		return
	}
	toAdd := make([]*keyedRow[K, T], 0, len(items))
	backing := make([]keyedRow[K, T], len(items))
	backIdx := 0
	var seen map[K]struct{}
	if len(items) > 1 {
		seen = make(map[K]struct{}, len(items))
	}
	baseIdx := len(l.rows)
	for _, item := range items {
		k := l.keyFn(item)
		if seen != nil {
			if _, dup := seen[k]; dup {
				if !isProduction {
					l.mu.Unlock()
					panic(errcode.New(errcode.RXDupKey, "", nil))
				}
				continue
			}
		}
		if _, exists := l.byKey[k]; exists {
			if !isProduction {
				l.mu.Unlock()
				panic(errcode.New(errcode.RXDupKey, "", nil))
			}
			continue
		}
		if seen != nil {
			seen[k] = struct{}{}
		}
		r := &backing[backIdx]
		backIdx++
		r.list = l
		r.key = k
		r.val.val = item
		r.val.eq = l.eq
		r.indexVal.Store(int64(baseIdx + len(toAdd)))
		toAdd = append(toAdd, r)
	}
	if len(toAdd) == 0 {
		l.mu.Unlock()
		return
	}
	if need := len(l.rows) + len(toAdd); cap(l.rows) < need {
		grown := make([]*keyedRow[K, T], len(l.rows), need)
		copy(grown, l.rows)
		l.rows = grown
	}
	for _, r := range toAdd {
		idx := len(l.rows)
		l.rows = append(l.rows, r)
		l.byKey[r.key] = idx
	}
	newLen := len(l.rows)
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	l.mu.Unlock()

	if l.hasHooks.Load() {
		for _, r := range toAdd {
			l.emitDerived(keyedListEvent[K]{op: keyedListOpAppend, key: r.key})
		}
	}
	l.lenSig.Set(newLen)
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
}

// Prepend adds items to the beginning of the list.
func (l *KeyedList[K, T]) Prepend(items ...T) {
	if len(items) == 0 {
		return
	}
	l.mu.Lock()
	prefix := make([]*keyedRow[K, T], 0, len(items))
	backing := make([]keyedRow[K, T], len(items))
	backIdx := 0
	seen := make(map[K]struct{}, len(items))
	for _, item := range items {
		k := l.keyFn(item)
		if _, dup := seen[k]; dup {
			if !isProduction {
				l.mu.Unlock()
				panic(errcode.New(errcode.RXDupKey, "", nil))
			}
			continue
		}
		if _, exists := l.byKey[k]; exists {
			if !isProduction {
				l.mu.Unlock()
				panic(errcode.New(errcode.RXDupKey, "", nil))
			}
			continue
		}
		seen[k] = struct{}{}
		r := &backing[backIdx]
		backIdx++
		r.list = l
		r.key = k
		r.val.val = item
		r.val.eq = l.eq
		r.indexVal.Store(int64(len(prefix)))
		prefix = append(prefix, r)
	}
	if len(prefix) == 0 {
		l.mu.Unlock()
		return
	}
	combined := make([]*keyedRow[K, T], 0, len(prefix)+len(l.rows))
	combined = append(combined, prefix...)
	combined = append(combined, l.rows...)
	var indexSyncs []indexSync[K, T]
	for i, r := range combined {
		l.byKey[r.key] = i
		if i >= len(prefix) {
			r.indexVal.Store(int64(i))
			if r.index != nil {
				indexSyncs = append(indexSyncs, indexSync[K, T]{row: r, sig: r.index})
			}
		}
	}
	l.rows = combined
	newLen := len(combined)
	l.mu.Unlock()

	for _, s := range indexSyncs {
		syncIndexSig(s.row, s.sig)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.lenSig.Set(newLen)
	l.bumpOrder()
	l.bumpContent()
}

// InsertAt inserts item at idx (clamped to [0, len]).
func (l *KeyedList[K, T]) InsertAt(idx int, item T) {
	l.mu.Lock()
	k := l.keyFn(item)
	if _, exists := l.byKey[k]; exists {
		if !isProduction {
			l.mu.Unlock()
			panic(errcode.New(errcode.RXDupKey, "", nil))
		}
		l.mu.Unlock()
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx > len(l.rows) {
		idx = len(l.rows)
	}
	r := &keyedRow[K, T]{
		list: l,
		key:  k,
		val:  Signal[T]{val: item, eq: l.eq},
	}
	r.indexVal.Store(int64(idx))
	l.rows = append(l.rows, nil)
	copy(l.rows[idx+1:], l.rows[idx:])
	l.rows[idx] = r
	var indexSyncs []indexSync[K, T]
	for i := idx; i < len(l.rows); i++ {
		sr := l.rows[i]
		l.byKey[sr.key] = i
		if i > idx {
			sr.indexVal.Store(int64(i))
			if sr.index != nil {
				indexSyncs = append(indexSyncs, indexSync[K, T]{row: sr, sig: sr.index})
			}
		}
	}
	newLen := len(l.rows)
	l.mu.Unlock()

	for _, s := range indexSyncs {
		syncIndexSig(s.row, s.sig)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.lenSig.Set(newLen)
	l.bumpOrder()
	l.bumpContent()
}

// Insert is an alias for InsertAt.
//
// Deprecated: Use InsertAt. Retained for v1.x compatibility; scheduled for removal in v2.
func (l *KeyedList[K, T]) Insert(idx int, item T) {
	l.InsertAt(idx, item)
}

// Set replaces the item at idx in O(1) without triggering order notifications if the key is unchanged.
// If item's key differs from the current row's key, the key index is updated atomically and both
// OrderVersion and ContentVersion are incremented.
func (l *KeyedList[K, T]) Set(idx int, item T) bool {
	newKey := l.keyFn(item)

	l.mu.RLock()
	if idx < 0 || idx >= len(l.rows) {
		l.mu.RUnlock()
		return false
	}
	r := l.rows[idx]
	sameKey := r.key == newKey
	l.mu.RUnlock()

	if sameKey {
		old := r.val.Peek()
		if l.eq(old, item) {
			return true
		}
		r.val.Set(item)
		l.emitDerived(keyedListEvent[K]{op: keyedListOpUpdate, key: newKey})
		l.bumpContent()
		return true
	}

	l.mu.Lock()
	if idx < 0 || idx >= len(l.rows) {
		l.mu.Unlock()
		return false
	}
	r = l.rows[idx]
	if r.key == newKey {
		l.mu.Unlock()
		old := r.val.Peek()
		if l.eq(old, item) {
			return true
		}
		r.val.Set(item)
		l.emitDerived(keyedListEvent[K]{op: keyedListOpUpdate, key: newKey})
		l.bumpContent()
		return true
	}
	if _, exists := l.byKey[newKey]; exists {
		l.mu.Unlock()
		if !isProduction {
			panic(errcode.New(errcode.RXDupKey, "", nil))
		}
		return false
	}
	delete(l.byKey, r.key)
	r.key = newKey
	l.byKey[newKey] = idx
	l.mu.Unlock()

	r.val.Set(item)
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.bumpOrder()
	l.bumpContent()
	return true
}

// UpdateKey updates the item for key k in O(1) without triggering order notifications.
// It copies the current value before passing &cur to fn so equality checks work reliably,
// and retries via version check if a concurrent writer modifies the row while fn runs.
func (l *KeyedList[K, T]) UpdateKey(k K, fn func(*T)) bool {
	if fn == nil {
		return false
	}
	l.mu.RLock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.RUnlock()
		return false
	}
	r := l.rows[idx]
	l.mu.RUnlock()

	checkMemoWrite()

	for {
		r.val.mu.RLock()
		cur := r.val.val
		ver := r.val.ver.Load()
		r.val.mu.RUnlock()

		next := cur
		fn(&next)

		r.val.mu.Lock()
		if r.val.ver.Load() != ver {
			r.val.mu.Unlock()
			continue
		}
		if l.eq(cur, next) {
			r.val.mu.Unlock()
			return true
		}
		r.val.val = next
		r.val.ver.Add(1)
		head := r.val.subsHead
		if head == nil {
			r.val.mu.Unlock()
			if devhook.Enabled && r.val.devKey != "" {
				devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: r.val.devKey})
			}
			l.emitDerived(keyedListEvent[K]{op: keyedListOpUpdate, key: k})
			l.bumpContent()
			return true
		}
		if head.nextSub == nil {
			c := head.comp
			r.val.mu.Unlock()
			if devhook.Enabled && r.val.devKey != "" {
				devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: r.val.devKey})
			}
			notifySingleSub(c)
			l.emitDerived(keyedListEvent[K]{op: keyedListOpUpdate, key: k})
			l.bumpContent()
			return true
		}
		var stackSubs [8]*compNode
		subs := stackSubs[:0]
		for e := head; e != nil; e = e.nextSub {
			subs = append(subs, e.comp)
		}
		r.val.mu.Unlock()
		if devhook.Enabled && r.val.devKey != "" {
			devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: r.val.devKey})
		}
		notifySubscribers(subs)
		l.emitDerived(keyedListEvent[K]{op: keyedListOpUpdate, key: k})
		l.bumpContent()
		return true
	}
}

// UpdateByKey is an alias for UpdateKey.
//
// Deprecated: Use UpdateKey. Retained for v1.x compatibility; scheduled for removal in v2.
func (l *KeyedList[K, T]) UpdateByKey(k K, fn func(*T)) bool {
	return l.UpdateKey(k, fn)
}

// RemoveKey removes the item with key k and returns it.
func (l *KeyedList[K, T]) RemoveKey(k K) (T, bool) {
	l.mu.Lock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.Unlock()
		var zero T
		return zero, false
	}
	removed := l.rows[idx]
	delete(l.byKey, k)
	copy(l.rows[idx:], l.rows[idx+1:])
	l.rows[len(l.rows)-1] = nil
	l.rows = l.rows[:len(l.rows)-1]
	var indexSyncs []indexSync[K, T]
	for i := idx; i < len(l.rows); i++ {
		sr := l.rows[i]
		l.byKey[sr.key] = i
		sr.indexVal.Store(int64(i))
		if sr.index != nil {
			indexSyncs = append(indexSyncs, indexSync[K, T]{row: sr, sig: sr.index})
		}
	}
	newLen := len(l.rows)
	l.mu.Unlock()

	for _, s := range indexSyncs {
		syncIndexSig(s.row, s.sig)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpRemove, key: k})
	l.lenSig.Set(newLen)
	l.bumpOrder()
	l.bumpContent()
	return removed.val.Peek(), true
}

// RemoveByKey is an alias for RemoveKey.
//
// Deprecated: Use RemoveKey. Retained for v1.x compatibility; scheduled for removal in v2.
func (l *KeyedList[K, T]) RemoveByKey(k K) (T, bool) {
	return l.RemoveKey(k)
}

// MoveKey moves the item with key k to toIdx (clamped to [0, len-1]).
func (l *KeyedList[K, T]) MoveKey(k K, toIdx int) bool {
	l.mu.Lock()
	fromIdx, ok := l.byKey[k]
	if !ok || len(l.rows) == 0 {
		l.mu.Unlock()
		return false
	}
	if toIdx < 0 {
		toIdx = 0
	}
	if toIdx >= len(l.rows) {
		toIdx = len(l.rows) - 1
	}
	if fromIdx == toIdx {
		l.mu.Unlock()
		return true
	}

	r := l.rows[fromIdx]
	if fromIdx < toIdx {
		copy(l.rows[fromIdx:toIdx], l.rows[fromIdx+1:toIdx+1])
	} else {
		copy(l.rows[toIdx+1:fromIdx+1], l.rows[toIdx:fromIdx])
	}
	l.rows[toIdx] = r

	lo, hi := fromIdx, toIdx
	if lo > hi {
		lo, hi = hi, lo
	}
	var indexSyncs []indexSync[K, T]
	for i := lo; i <= hi; i++ {
		mr := l.rows[i]
		l.byKey[mr.key] = i
		mr.indexVal.Store(int64(i))
		if mr.index != nil {
			indexSyncs = append(indexSyncs, indexSync[K, T]{row: mr, sig: mr.index})
		}
	}
	l.mu.Unlock()

	for _, s := range indexSyncs {
		syncIndexSig(s.row, s.sig)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.bumpOrder()
	l.bumpContent()
	return true
}

// Swap exchanges the items at indices i and j.
func (l *KeyedList[K, T]) Swap(i, j int) bool {
	l.mu.Lock()
	if i < 0 || i >= len(l.rows) || j < 0 || j >= len(l.rows) {
		l.mu.Unlock()
		return false
	}
	if i == j {
		l.mu.Unlock()
		return true
	}
	ri, rj := l.rows[i], l.rows[j]
	l.rows[i], l.rows[j] = rj, ri
	l.byKey[ri.key] = j
	l.byKey[rj.key] = i
	ri.indexVal.Store(int64(j))
	rj.indexVal.Store(int64(i))
	sigi, sigj := ri.index, rj.index
	l.mu.Unlock()

	if sigi != nil {
		syncIndexSig(ri, sigi)
	}
	if sigj != nil {
		syncIndexSig(rj, sigj)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.bumpOrder()
	l.bumpContent()
	return true
}

// Clear removes all items from the list.
func (l *KeyedList[K, T]) Clear() {
	l.mu.Lock()
	if len(l.rows) == 0 {
		l.mu.Unlock()
		return
	}
	l.rows = nil
	l.byKey = make(map[K]int)
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	l.mu.Unlock()

	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.lenSig.Set(0)
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
}
