package rx

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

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
				syncIndexSig(u.row, u.idxSig)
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
			syncIndexSig(u.row, u.idxSig)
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

// SetAll replaces the list contents while preserving per-row signals for unchanged keys.
func (l *KeyedList[K, T]) SetAll(items []T) {
	l.mu.Lock()
	n := len(items)
	oldLen := len(l.rows)

	// Fast path 0: empty target.
	if n == 0 {
		if oldLen == 0 {
			l.mu.Unlock()
			return
		}
		clear(l.rows)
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
		l.mu.Unlock()

		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
		l.lenSig.Set(0)
		l.orderSig.setChecked(orderV)
		l.contentSig.setChecked(contentV)
		return
	}

	// Fast path A: prefix shrink or exact same key sequence in place (0 map allocs!).
	if n <= oldLen {
		prefixMatch := true
		for i, item := range items {
			if l.keyFn(item) != l.rows[i].key {
				prefixMatch = false
				break
			}
		}
		if prefixMatch {
			var updates []keyedRowUpdate[K, T]
			for i, item := range items {
				r := l.rows[i]
				if !l.eq(r.val.Peek(), item) {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), val: item, hasVal: true})
				}
			}
			orderChanged := n != oldLen
			if orderChanged {
				for i := n; i < oldLen; i++ {
					delete(l.byKey, l.rows[i].key)
				}
				clear(l.rows[n:oldLen])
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
			l.mu.Unlock()

			for _, u := range updates {
				l.applyRowVal(u)
			}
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

	// Fast path B: empty -> populated (0 old-map lookups!).
	if oldLen == 0 {
		newRows := l.rows[:0]
		if cap(newRows) < n {
			newRows = make([]*keyedRow[K, T], 0, n)
		}
		if l.byKey == nil || l.byKeyCap < n {
			l.byKey = make(map[K]int, n)
			l.byKeyCap = n
		} else if len(l.byKey) > 0 {
			clear(l.byKey)
		}
		backing := make([]keyedRow[K, T], n)
		backIdx := 0
		for _, item := range items {
			k := l.keyFn(item)
			if dupIdx, exists := l.byKey[k]; exists {
				if !isProduction {
					clear(l.byKey)
					clear(newRows)
					l.mu.Unlock()
					panic(errcode.New(errcode.RXDupKey, "", nil))
				}
				newRows[dupIdx].val.val = item
				continue
			}
			idx := len(newRows)
			l.byKey[k] = idx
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

	// Fast path C: exact same-key-set permutation (0 map allocs, 0 keyedRow allocs, 0 slice allocs!).
	if n == oldLen {
		prevScratchLen := len(l.rowsScratch)
		newRows := l.rowsScratch
		if cap(newRows) < n {
			newRows = make([]*keyedRow[K, T], n)
			prevScratchLen = 0
		} else {
			newRows = newRows[:n]
		}
		samePerm := true
		dupFound := false
		marked := 0
		for i, item := range items {
			k := l.keyFn(item)
			oldIdx, existed := l.byKey[k]
			if !existed {
				samePerm = false
				break
			}
			if oldIdx < 0 {
				samePerm = false
				dupFound = true
				break
			}
			l.byKey[k] = ^oldIdx
			newRows[i] = l.rows[oldIdx]
			marked = i + 1
		}
		if samePerm {
			var updates []keyedRowUpdate[K, T]
			for i, r := range newRows {
				l.byKey[r.key] = i
				idxChanged := int(r.indexVal.Load()) != i
				if idxChanged {
					r.indexVal.Store(int64(i))
				}
				item := items[i]
				valChanged := !l.eq(r.val.Peek(), item)
				var idxSig *Signal[int]
				if idxChanged {
					idxSig = r.index
				}
				if valChanged || idxSig != nil {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), val: item, hasVal: valChanged, idxSig: idxSig})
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
			l.mu.Unlock()

			for _, u := range updates {
				if u.idxSig != nil {
					syncIndexSig(u.row, u.idxSig)
				}
				if u.hasVal {
					u.row.val.Set(u.val)
				}
			}
			l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
			l.orderSig.setChecked(orderV)
			l.contentSig.setChecked(contentV)
			return
		}
		for j := 0; j < marked; j++ {
			k := newRows[j].key
			l.byKey[k] = ^l.byKey[k]
		}
		clearEnd := marked
		if prevScratchLen > clearEnd {
			clearEnd = prevScratchLen
		}
		clear(newRows[:clearEnd])
		l.rowsScratch = newRows[:0]
		if dupFound && !isProduction {
			l.mu.Unlock()
			panic(errcode.New(errcode.RXDupKey, "", nil))
		}
	}

	// General path: stage surviving rows into rowsScratch, then reuse l.byKey via clear().
	prevScratchLen := len(l.rowsScratch)
	stagedRows := l.rowsScratch
	if cap(stagedRows) < n {
		stagedRows = make([]*keyedRow[K, T], n)
		prevScratchLen = 0
	} else {
		stagedRows = stagedRows[:n]
	}
	newCount := 0
	for i, item := range items {
		if oldIdx, existed := l.byKey[l.keyFn(item)]; existed {
			stagedRows[i] = l.rows[oldIdx]
		} else {
			stagedRows[i] = nil
			newCount++
		}
	}
	if l.byKey == nil || l.byKeyCap < n {
		l.byKey = make(map[K]int, n)
		l.byKeyCap = n
	} else {
		clear(l.byKey)
	}

	var backing []keyedRow[K, T]
	if newCount > 0 {
		backing = make([]keyedRow[K, T], newCount)
	}
	backIdx := 0
	outRows := stagedRows[:0]
	var updates []keyedRowUpdate[K, T]

	for i, item := range items {
		k := l.keyFn(item)
		staged := stagedRows[i]
		if dupIdx, exists := l.byKey[k]; exists {
			if !isProduction {
				clear(l.byKey)
				for j, or := range l.rows {
					l.byKey[or.key] = j
					or.indexVal.Store(int64(j))
				}
				clearEnd := n
				if prevScratchLen > clearEnd {
					clearEnd = prevScratchLen
				}
				clear(stagedRows[:clearEnd])
				l.rowsScratch = stagedRows[:0]
				l.mu.Unlock()
				panic(errcode.New(errcode.RXDupKey, "", nil))
			}
			// Production: dedupe last-wins without mutating existing rows or calling Set under l.mu.
			r := outRows[dupIdx]
			if staged == nil {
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
				updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), val: item, hasVal: true})
			}
			continue
		}

		idx := len(outRows)
		l.byKey[k] = idx
		if staged != nil {
			outRows = append(outRows, staged)
			idxChanged := int(staged.indexVal.Load()) != idx
			if idxChanged {
				staged.indexVal.Store(int64(idx))
			}
			valChanged := !l.eq(staged.val.Peek(), item)
			var idxSig *Signal[int]
			if idxChanged {
				idxSig = staged.index
			}
			if valChanged || idxSig != nil {
				updates = append(updates, keyedRowUpdate[K, T]{row: staged, gen: staged.generation.Load(), val: item, hasVal: valChanged, idxSig: idxSig})
			}
		} else {
			r := &backing[backIdx]
			backIdx++
			r.list = l
			r.key = k
			r.val.val = item
			r.val.eq = l.eq
			r.indexVal.Store(int64(idx))
			outRows = append(outRows, r)
		}
	}

	orderChanged := len(outRows) != len(l.rows)
	if !orderChanged {
		for i := range outRows {
			if outRows[i].key != l.rows[i].key {
				orderChanged = true
				break
			}
		}
	}
	clearEnd := n
	if prevScratchLen > clearEnd {
		clearEnd = prevScratchLen
	}
	if len(outRows) < clearEnd {
		clear(stagedRows[len(outRows):clearEnd])
	}
	contentChanged := orderChanged || len(updates) > 0
	newLen := len(outRows)
	oldRows := l.rows
	clear(oldRows)
	l.rows = outRows
	l.rowsScratch = oldRows[:0]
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
