package rx

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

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
		if newLen > l.byKeyCap {
			l.byKeyCap = newLen
		}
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
	if newLen > l.byKeyCap {
		l.byKeyCap = newLen
	}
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
	if newLen > l.byKeyCap {
		l.byKeyCap = newLen
	}
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	l.mu.Unlock()

	for _, s := range indexSyncs {
		syncIndexSig(s.row, s.sig)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.lenSig.Set(newLen)
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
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
	if newLen > l.byKeyCap {
		l.byKeyCap = newLen
	}
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	l.mu.Unlock()

	for _, s := range indexSyncs {
		syncIndexSig(s.row, s.sig)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.lenSig.Set(newLen)
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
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
		l.setRowVal(r, item)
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
		l.setRowVal(r, item)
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
	nr := &keyedRow[K, T]{
		list: l,
		key:  newKey,
		val:  Signal[T]{val: item, eq: l.eq},
	}
	nr.indexVal.Store(int64(idx))
	l.rows[idx] = nr
	l.byKey[newKey] = idx
	if len(l.rowsScratch) > 0 {
		clear(l.rowsScratch)
		l.rowsScratch = l.rowsScratch[:0]
	}
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	l.mu.Unlock()

	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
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

	buf := l.updateBuf.Swap(nil)
	if buf == nil {
		buf = new(T)
	}

	for {
		r.val.mu.RLock()
		cur := r.val.val
		ver := r.val.ver.Load()
		r.val.mu.RUnlock()

		*buf = cur
		fn(buf)
		next := *buf

		l.valWriteMu.RLock()
		r.val.mu.Lock()
		if r.val.ver.Load() != ver {
			r.val.mu.Unlock()
			l.valWriteMu.RUnlock()
			continue
		}
		if l.eq(cur, next) {
			r.val.mu.Unlock()
			l.valWriteMu.RUnlock()
			var zero T
			*buf = zero
			l.updateBuf.Store(buf)
			return true
		}
		r.val.val = next
		r.val.ver.Add(1)
		head := r.val.subsHead
		if head == nil {
			r.val.mu.Unlock()
			l.valWriteMu.RUnlock()
			var zero T
			*buf = zero
			l.updateBuf.Store(buf)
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
			l.valWriteMu.RUnlock()
			var zero T
			*buf = zero
			l.updateBuf.Store(buf)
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
		l.valWriteMu.RUnlock()
		var zero T
		*buf = zero
		l.updateBuf.Store(buf)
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
	removedVal := removed.val.Peek()
	delete(l.byKey, k)
	copy(l.rows[idx:], l.rows[idx+1:])
	l.rows[len(l.rows)-1] = nil
	l.rows = l.rows[:len(l.rows)-1]
	l.recycleRowLocked(removed)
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
	if len(l.rowsScratch) > 0 {
		clear(l.rowsScratch)
		l.rowsScratch = l.rowsScratch[:0]
	}
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	l.mu.Unlock()

	for _, s := range indexSyncs {
		syncIndexSig(s.row, s.sig)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpRemove, key: k})
	l.lenSig.Set(newLen)
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
	return removedVal, true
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
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	l.mu.Unlock()

	for _, s := range indexSyncs {
		syncIndexSig(s.row, s.sig)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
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
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	l.mu.Unlock()

	if sigi != nil {
		syncIndexSig(ri, sigi)
	}
	if sigj != nil {
		syncIndexSig(rj, sigj)
	}
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
	return true
}

// Clear removes all items from the list.
func (l *KeyedList[K, T]) Clear() {
	l.mu.Lock()
	if len(l.rows) == 0 {
		if len(l.rowPool) > 0 {
			clear(l.rowPool)
			l.rowPool = nil
		}
		if len(l.updatesScratch) > 0 {
			clear(l.updatesScratch)
			l.updatesScratch = nil
		}
		l.mu.Unlock()
		l.updateBuf.Swap(nil)
		return
	}
	clear(l.rows)
	l.rows = nil
	if len(l.rowsScratch) > 0 {
		clear(l.rowsScratch)
	}
	l.rowsScratch = nil
	if len(l.rowPool) > 0 {
		clear(l.rowPool)
		l.rowPool = nil
	}
	l.poolDirty = false
	if len(l.updatesScratch) > 0 {
		clear(l.updatesScratch)
		l.updatesScratch = nil
	}
	l.byKey = make(map[K]int)
	l.byKeyCap = 0
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	l.mu.Unlock()
	l.updateBuf.Swap(nil)

	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.lenSig.Set(0)
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
}
