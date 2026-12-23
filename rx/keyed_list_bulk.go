package rx

// setAllFromIndexed replaces the list contents directly from a snapshot of source rows
// (keys and values copied by snapshotRows) and an index slice (zero intermediate []T allocation). It preserves per-row signals
// for unchanged keys and performs same-key-set reorders with zero heap allocations.
// When valuesUnchanged is true, surviving existing rows skip value equality checks
// because the source ContentVersion has not changed since the last build.
func (l *KeyedList[K, T]) setAllFromIndexed(srcRows []srcSnapRow[K, T], indices []int, valuesUnchanged bool) {
	l.mu.Lock()
	unlock := func() {
		l.mu.Unlock()
	}
	// srcRows holds copies taken by snapshotRows, so no source lock is needed here.
	readSrc := func(sr srcSnapRow[K, T]) T {
		return sr.val
	}
	n := len(indices)
	oldLen := len(l.rows)

	// Fast path 0: empty target.
	if n == 0 {
		if oldLen == 0 {
			unlock()
			return
		}
		l.evictSliceLocked(l.rows, oldLen, valuesUnchanged)
		l.rows = l.rows[:0]
		if len(l.rowsScratch) > 0 {
			clear(l.rowsScratch)
			l.rowsScratch = l.rowsScratch[:0]
		}
		clear(l.byKey)
		l.orderVer++
		orderV := l.orderVer
		l.contentVer++
		contentV := l.contentVer
		unlock()

		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
		l.lenSig.Set(0)
		l.orderSig.setChecked(orderV)
		l.contentSig.setChecked(contentV)
		return
	}

	// Fast path A: prefix shrink or exact same key sequence in place (0 map allocs).
	if n <= oldLen {
		prefixMatch := true
		for i, srcIdx := range indices {
			if srcRows[srcIdx].key != l.rows[i].key {
				prefixMatch = false
				break
			}
		}
		if prefixMatch {
			updates := l.takeUpdatesScratchLocked()
			if !valuesUnchanged {
				for i, srcIdx := range indices {
					r := l.rows[i]
					item := readSrc(srcRows[srcIdx])
					if !l.eq(r.val.Peek(), item) {
						updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), val: item, hasVal: true})
					}
				}
			}
			orderChanged := n != oldLen
			if orderChanged {
				if n*2 < oldLen {
					clear(l.byKey)
					for i := range n {
						l.byKey[l.rows[i].key] = i
					}
				} else {
					for i := n; i < oldLen; i++ {
						delete(l.byKey, l.rows[i].key)
					}
				}
				l.evictSliceLocked(l.rows[n:oldLen], oldLen-n, valuesUnchanged)
				l.rows = l.rows[:n]
				if len(l.rowsScratch) > 0 {
					clear(l.rowsScratch)
					l.rowsScratch = l.rowsScratch[:0]
				}
			}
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
			unlock()

			for _, u := range updates {
				l.applyRowVal(u)
			}
			l.putUpdatesScratch(updates)
			if contentChanged {
				l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
			}
			if orderChanged {
				l.lenSig.Set(n)
				l.orderSig.setChecked(orderV)
			}
			if contentChanged {
				l.contentSig.setChecked(contentV)
			}
			return
		}
	}

	// Fast path B: empty -> populated (reuses pre-sized rows/byKey and rowPool when available).
	if oldLen == 0 {
		newRows := l.rows
		if cap(newRows) < n {
			newRows = make([]*keyedRow[K, T], n)
		} else {
			newRows = newRows[:n]
		}
		if l.byKey == nil || l.byKeyCap < n {
			l.byKey = make(map[K]int, n)
			l.byKeyCap = n
		} else if len(l.byKey) > 0 {
			clear(l.byKey)
		}
		fromPool := min(len(l.rowPool), n)
		needAlloc := n - fromPool
		var backing []keyedRow[K, T]
		if needAlloc > 0 {
			backing = make([]keyedRow[K, T], needAlloc)
		}
		poolBase := len(l.rowPool) - fromPool
		poolIdx := poolBase
		backIdx := 0
		for i, srcIdx := range indices {
			sr := srcRows[srcIdx]
			k := sr.key
			l.byKey[k] = i
			var r *keyedRow[K, T]
			if poolIdx < len(l.rowPool) {
				r = l.rowPool[poolIdx]
				l.rowPool[poolIdx] = nil
				poolIdx++
				r.val.ver.Store(0)
				r.val.devKey = ""
				if valuesUnchanged && r.list == l && r.key == k {
					r.indexVal.Store(int64(i))
					newRows[i] = r
					continue
				}
			} else {
				r = &backing[backIdx]
				backIdx++
			}
			r.list = l
			r.key = k
			r.val.val = readSrc(sr)
			r.val.eq = l.eq
			r.indexVal.Store(int64(i))
			newRows[i] = r
		}
		l.rowPool = l.rowPool[:poolBase]
		if len(l.rowPool) == 0 {
			l.poolDirty = false
		}
		l.rows = newRows
		l.orderVer++
		orderV := l.orderVer
		l.contentVer++
		contentV := l.contentVer
		unlock()

		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
		l.lenSig.Set(n)
		l.orderSig.setChecked(orderV)
		l.contentSig.setChecked(contentV)
		return
	}

	// Stage surviving *keyedRow pointers into double-buffered rowsScratch before mutating byKey.
	prevScratchLen := len(l.rowsScratch)
	newRows := l.rowsScratch
	if cap(newRows) < n {
		newRows = make([]*keyedRow[K, T], n)
		prevScratchLen = 0
	} else {
		newRows = newRows[:n]
	}
	newCount := 0
	for i, srcIdx := range indices {
		if oldIdx, existed := l.byKey[srcRows[srcIdx].key]; existed {
			newRows[i] = l.rows[oldIdx]
		} else {
			newRows[i] = nil
			newCount++
		}
	}

	updates := l.takeUpdatesScratchLocked()

	// Fast path C (HOT PATH): exact same-key-set permutation (sorting an existing list).
	// Zero map allocs, zero keyedRow allocs, zero slice allocs, zero clear() write barriers.
	if newCount == 0 && n == oldLen {
		if valuesUnchanged {
			for i, r := range newRows {
				l.byKey[r.key] = i
				if int(r.indexVal.Load()) != i {
					r.indexVal.Store(int64(i))
					if r.index != nil {
						updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), idxSig: r.index})
					}
				}
			}
		} else {
			for i, r := range newRows {
				l.byKey[r.key] = i
				idxChanged := int(r.indexVal.Load()) != i
				if idxChanged {
					r.indexVal.Store(int64(i))
				}
				item := readSrc(srcRows[indices[i]])
				valChanged := !l.eq(r.val.Peek(), item)
				var idxSig *Signal[int]
				if idxChanged {
					idxSig = r.index
				}
				if valChanged || idxSig != nil {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), val: item, hasVal: valChanged, idxSig: idxSig})
				}
			}
		}
		if prevScratchLen > n {
			clear(newRows[n:prevScratchLen])
		}
		oldRows := l.rows
		l.rows = newRows
		l.rowsScratch = oldRows
		l.orderVer++
		orderV := l.orderVer
		l.contentVer++
		contentV := l.contentVer
		unlock()

		for _, u := range updates {
			if u.idxSig != nil {
				syncIndexSig(&u.row.keyedRowCore, u.idxSig)
			}
			if u.hasVal {
				l.applyRowVal(u)
			}
		}
		l.putUpdatesScratch(updates)
		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
		l.orderSig.setChecked(orderV)
		l.contentSig.setChecked(contentV)
		return
	}

	// General path: key set changed (filter shrink/expand or key replacement).
	// Recycle evicted unexposed rows into l.rowPool before allocating any new backing rows
	// so filter swaps and ClearFilter reuse existing structs with zero heap allocation.
	oldRows := l.rows
	surviving := n - newCount
	evicted := len(oldRows) - surviving
	if evicted > 0 {
		for _, r := range newRows {
			if r != nil {
				if oldIdx := int(r.indexVal.Load()); oldIdx >= 0 && oldIdx < len(oldRows) && oldRows[oldIdx] == r {
					oldRows[oldIdx] = nil
				}
			}
		}
		l.evictSliceLocked(oldRows, evicted, valuesUnchanged)
	} else {
		clear(oldRows)
	}

	if l.byKey == nil || l.byKeyCap < n {
		l.byKey = make(map[K]int, n)
		l.byKeyCap = n
	} else if evicted > 0 {
		clear(l.byKey)
	}
	fromPool := min(len(l.rowPool), newCount)
	needAlloc := newCount - fromPool
	var backing []keyedRow[K, T]
	if needAlloc > 0 {
		backing = make([]keyedRow[K, T], needAlloc)
	}
	poolBase := len(l.rowPool) - fromPool
	poolIdx := poolBase
	backIdx := 0
	for i, srcIdx := range indices {
		sr := srcRows[srcIdx]
		k := sr.key
		l.byKey[k] = i
		r := newRows[i]
		if r != nil {
			idxChanged := int(r.indexVal.Load()) != i
			if idxChanged {
				r.indexVal.Store(int64(i))
			}
			if valuesUnchanged {
				if idxChanged && r.index != nil {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), idxSig: r.index})
				}
			} else {
				item := readSrc(sr)
				valChanged := !l.eq(r.val.Peek(), item)
				var idxSig *Signal[int]
				if idxChanged {
					idxSig = r.index
				}
				if valChanged || idxSig != nil {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), val: item, hasVal: valChanged, idxSig: idxSig})
				}
			}
		} else {
			if poolIdx < len(l.rowPool) {
				r = l.rowPool[poolIdx]
				l.rowPool[poolIdx] = nil
				poolIdx++
				r.val.ver.Store(0)
				r.val.devKey = ""
				if valuesUnchanged && r.list == l && r.key == k {
					r.indexVal.Store(int64(i))
					newRows[i] = r
					continue
				}
			} else {
				r = &backing[backIdx]
				backIdx++
			}
			r.list = l
			r.key = k
			r.val.val = readSrc(sr)
			r.val.eq = l.eq
			r.indexVal.Store(int64(i))
			newRows[i] = r
		}
	}
	l.rowPool = l.rowPool[:poolBase]
	if len(l.rowPool) == 0 {
		l.poolDirty = false
	}
	if prevScratchLen > n {
		clear(newRows[n:prevScratchLen])
	}
	l.rows = newRows
	l.rowsScratch = oldRows[:0]
	l.orderVer++
	orderV := l.orderVer
	l.contentVer++
	contentV := l.contentVer
	unlock()

	for _, u := range updates {
		if u.idxSig != nil {
			syncIndexSig(&u.row.keyedRowCore, u.idxSig)
		}
		if u.hasVal {
			l.applyRowVal(u)
		}
	}
	l.putUpdatesScratch(updates)
	l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	l.lenSig.Set(n)
	l.orderSig.setChecked(orderV)
	l.contentSig.setChecked(contentV)
}

type setAllPlanKind uint8

const (
	setAllNoOp setAllPlanKind = iota
	setAllClear
	setAllPrefix
	setAllReplace
	setAllDupPanic
)

// setAllPlan is the type-independent execution plan produced by keyIndex[K].planSetAllLocked.
// For setAllReplace, plan[i] is the surviving old row index (>= 0) or -1 for a new row,
// and itemIdx[i] is the winning index in the caller's items slice.
type setAllPlan struct {
	kind         setAllPlanKind
	plan         []int
	itemIdx      []int
	newLen       int
	newCount     int
	orderChanged bool
	setLen       bool
}

type setAllKeyScratch[K comparable] struct {
	oldKeys []K
	newKeys []K
	outKeys []K
	plan    []int
	itemIdx []int
}

// keyIndex holds the key map and lazy SetAll planning scratch buffers parameterized
// only by K (not T). All KeyedLists sharing a key shape (e.g. int or string)
// share one compiled copy of the SetAll map, permutation, dedup, and rollback logic.
type keyIndex[K comparable] struct {
	byKey   map[K]int
	scratch *setAllKeyScratch[K]
}

//go:noinline
func (ki *keyIndex[K]) clearOutKeysLocked() {
	if s := ki.scratch; s != nil && len(s.outKeys) > 0 {
		clear(s.outKeys)
		s.outKeys = s.outKeys[:0]
	}
}

//go:noinline
func (ki *keyIndex[K]) releaseKeyScratchLocked() {
	if s := ki.scratch; s != nil {
		clear(s.oldKeys)
		clear(s.newKeys)
		clear(s.outKeys)
		ki.scratch = nil
	}
}

//go:noinline
func (ki *keyIndex[K]) prepKeysLocked(oldLen, n int) (oldKeys, newKeys []K) {
	s := ki.scratch
	if s == nil {
		s = &setAllKeyScratch[K]{}
		ki.scratch = s
	}
	if oldLen > 0 {
		if cap(s.oldKeys) < oldLen {
			s.oldKeys = make([]K, oldLen)
		} else {
			s.oldKeys = s.oldKeys[:oldLen]
		}
		oldKeys = s.oldKeys
	}
	if n > 0 {
		if cap(s.newKeys) < n {
			s.newKeys = make([]K, n)
		} else {
			s.newKeys = s.newKeys[:n]
		}
		newKeys = s.newKeys
	}
	return oldKeys, newKeys
}

//go:noinline
func (ki *keyIndex[K]) planSetAllLocked(c *keyedListCore, oldKeys, newKeys []K) setAllPlan {
	oldLen := len(oldKeys)
	n := len(newKeys)
	s := ki.scratch

	// Fast path 0: empty target.
	if n == 0 {
		if oldLen == 0 {
			return setAllPlan{kind: setAllNoOp}
		}
		clear(ki.byKey)
		if s != nil {
			clear(s.oldKeys)
			s.oldKeys = s.oldKeys[:0]
			clear(s.newKeys)
			s.newKeys = s.newKeys[:0]
			clear(s.outKeys)
			s.outKeys = s.outKeys[:0]
		}
		return setAllPlan{
			kind:         setAllClear,
			orderChanged: true,
			setLen:       true,
		}
	}

	// Fast path A: prefix shrink or exact same key sequence in place (0 map allocs).
	if n <= oldLen {
		prefixMatch := true
		for i, k := range newKeys {
			if k != oldKeys[i] {
				prefixMatch = false
				break
			}
		}
		if prefixMatch {
			orderChanged := n != oldLen
			if orderChanged {
				for i := n; i < oldLen; i++ {
					delete(ki.byKey, oldKeys[i])
				}
			}
			clear(oldKeys)
			clear(newKeys)
			return setAllPlan{
				kind:         setAllPrefix,
				newLen:       n,
				orderChanged: orderChanged,
				setLen:       orderChanged,
			}
		}
	}

	// Ensure non-generic plan and itemIdx scratch slices have capacity >= n.
	if cap(s.plan) < n {
		s.plan = make([]int, n)
	}
	plan := s.plan[:n]
	if cap(s.itemIdx) < n {
		s.itemIdx = make([]int, n)
	}
	itemIdx := s.itemIdx[:n]

	// Stage surviving indices from byKey.
	newCount := n
	hasDup := false
	if oldLen > 0 {
		newCount = 0
		for i, k := range newKeys {
			if oldIdx, existed := ki.byKey[k]; existed {
				if oldIdx < 0 {
					hasDup = true
					plan[i] = ^oldIdx
				} else {
					ki.byKey[k] = ^oldIdx
					plan[i] = oldIdx
				}
			} else {
				plan[i] = -1
				newCount++
			}
		}
	} else {
		for i := range n {
			plan[i] = -1
		}
	}

	// Fast path C: exact same-key-set permutation (0 map allocs, 0 row allocs, 0 slice allocs).
	if oldLen > 0 && n == oldLen && newCount == 0 && !hasDup {
		for i, k := range newKeys {
			ki.byKey[k] = i
			itemIdx[i] = i
		}
		clear(oldKeys)
		clear(newKeys)
		return setAllPlan{
			kind:         setAllReplace,
			plan:         plan,
			itemIdx:      itemIdx,
			newLen:       n,
			orderChanged: true,
		}
	}

	// General path (also handles oldLen == 0 with 0 old-map lookups).
	if ki.byKey == nil || c.byKeyCap < n {
		ki.byKey = make(map[K]int, n)
		c.byKeyCap = n
	} else if len(ki.byKey) > 0 {
		clear(ki.byKey)
	}
	if cap(s.outKeys) < n {
		s.outKeys = make([]K, 0, n)
	}
	outKeys := s.outKeys[:0]
	uniqueNew := 0

	for i, k := range newKeys {
		staged := plan[i]
		if dupIdx, exists := ki.byKey[k]; exists {
			if !isProduction {
				clear(ki.byKey)
				for j, ok := range oldKeys {
					ki.byKey[ok] = j
				}
				clear(oldKeys)
				clear(newKeys)
				clear(outKeys)
				s.outKeys = outKeys[:0]
				return setAllPlan{kind: setAllDupPanic}
			}
			// Production: last-wins deduplication overwrites the winning item index.
			itemIdx[dupIdx] = i
			continue
		}
		outIdx := len(outKeys)
		ki.byKey[k] = outIdx
		outKeys = append(outKeys, k)
		plan[outIdx] = staged
		itemIdx[outIdx] = i
		if staged < 0 {
			uniqueNew++
		}
	}

	newLen := len(outKeys)
	orderChanged := newLen != oldLen
	if !orderChanged {
		for i := range newLen {
			if plan[i] != i {
				orderChanged = true
				break
			}
		}
	}
	s.outKeys = outKeys
	clear(oldKeys)
	clear(newKeys)
	return setAllPlan{
		kind:         setAllReplace,
		plan:         plan[:newLen],
		itemIdx:      itemIdx[:newLen],
		newLen:       newLen,
		newCount:     uniqueNew,
		orderChanged: orderChanged,
		setLen:       true,
	}
}

// SetAll replaces the list contents while preserving per-row signals for unchanged keys.
func (l *KeyedList[K, T]) SetAll(items []T) {
	l.mu.Lock()
	n := len(items)
	oldLen := len(l.rows)
	if n == 0 && oldLen == 0 {
		l.mu.Unlock()
		return
	}
	oldKeys, newKeys := l.prepKeysLocked(oldLen, n)
	for i, r := range l.rows {
		oldKeys[i] = r.key
	}
	for i := range items {
		newKeys[i] = l.keyFn(items[i])
	}
	res := l.planSetAllLocked(&l.keyedListCore, oldKeys, newKeys)
	if res.kind == setAllDupPanic {
		l.panicDupKeyLocked()
	}

	var updates []keyedRowUpdate[K, T]
	switch res.kind {
	case setAllClear:
		clear(l.rows)
		l.rows = l.rows[:0]
		clear(l.rowsScratch)
		l.rowsScratch = l.rowsScratch[:0]

	case setAllPrefix:
		for i, item := range items {
			r := l.rows[i]
			if !l.eq(r.val.Peek(), item) {
				updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), val: item, hasVal: true})
			}
		}
		if res.orderChanged {
			clear(l.rows[n:])
			l.rows = l.rows[:n]
			clear(l.rowsScratch)
			l.rowsScratch = l.rowsScratch[:0]
		}

	case setAllReplace:
		prevScratchLen := len(l.rowsScratch)
		outRows := l.rowsScratch
		if cap(outRows) < res.newLen {
			outRows = make([]*keyedRow[K, T], res.newLen)
			prevScratchLen = 0
		} else {
			outRows = outRows[:res.newLen]
		}
		var backing []keyedRow[K, T]
		if res.newCount > 0 {
			backing = make([]keyedRow[K, T], res.newCount)
		}
		backIdx := 0
		for i := range res.newLen {
			item := items[res.itemIdx[i]]
			if oldIdx := res.plan[i]; oldIdx >= 0 {
				r := l.rows[oldIdx]
				outRows[i] = r
				idxSig := r.setIndexIfChanged(i)
				valChanged := !l.eq(r.val.Peek(), item)
				if valChanged || idxSig != nil {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), val: item, hasVal: valChanged, idxSig: idxSig})
				}
			} else {
				r := &backing[backIdx]
				backIdx++
				r.list = l
				r.key = l.scratch.outKeys[i]
				r.val.val = item
				r.val.eq = l.eq
				r.indexVal.Store(int64(i))
				outRows[i] = r
			}
		}
		if prevScratchLen > res.newLen {
			clear(outRows[res.newLen:prevScratchLen])
		}
		l.clearOutKeysLocked()
		oldRows := l.rows
		clear(oldRows)
		l.rows = outRows
		l.rowsScratch = oldRows[:0]
	}

	contentChanged := res.orderChanged || len(updates) > 0
	orderV, contentV := l.finishVersionsLocked(res.orderChanged, contentChanged)
	for _, u := range updates {
		if u.idxSig != nil {
			syncIndexSig(&u.row.keyedRowCore, u.idxSig)
		}
		if u.hasVal {
			l.storeRowVal(u.row, u.gen, false, u.val)
		}
	}
	if contentChanged {
		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	}
	l.publishVersions(res.setLen, res.newLen, res.orderChanged, contentChanged, orderV, contentV)
}
