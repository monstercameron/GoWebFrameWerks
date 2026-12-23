package rx

// remPrecedesDirty reports whether an untouched derived row precedes dirty entry d
// under (activeCmp, source index), preserving exact slices.SortStableFunc stability.
// The source index of remRow is looked up only on ties, under a short shared lock.
func remPrecedesDirty[K comparable, T any](
	remRow *keyedRow[K, T],
	d dirtyEntry[K, T],
	source *KeyedList[K, T],
	activeCmp func(a, b T) int,
) bool {
	c := activeCmp(remRow.val.val, d.val)
	if c != 0 {
		return c < 0
	}
	return source.sourceIndexOf(remRow.key) < d.srcIdx
}

// gallopSplitPoint returns the first index in remRows[lo:hi] that does NOT precede d,
// using exponential search + binary search in O(log(pos-lo+1)) comparisons.
func gallopSplitPoint[K comparable, T any](
	remRows []*keyedRow[K, T],
	lo, hi int,
	d dirtyEntry[K, T],
	source *KeyedList[K, T],
	activeCmp func(a, b T) int,
) int {
	if lo >= hi || !remPrecedesDirty(remRows[lo], d, source, activeCmp) {
		return lo
	}
	step := 1
	prev := lo
	cur := lo + step
	for cur < hi && remPrecedesDirty(remRows[cur], d, source, activeCmp) {
		prev = cur
		step <<= 1
		cur = lo + step
	}
	if cur > hi {
		cur = hi
	}
	l, r := prev+1, cur
	for l < r {
		mid := int(uint(l+r) >> 1)
		if remPrecedesDirty(remRows[mid], d, source, activeCmp) {
			l = mid + 1
		} else {
			r = mid
		}
	}
	return l
}

// mergeDirtyFromSource applies a deduplicated batch of dirty source keys into a
// sorted derived KeyedList in O(N + k log k) time (with galloping O(k log(N/k))
// comparisons when k << N), preserving exact slices.SortStableFunc stability over
// source order and reusing scratch/rowPool buffers for near-zero heap allocation.
//
// It runs in three phases so that no user callback (Filter, Compare, Equal) ever runs
// under a list lock, and so that nothing reads a source *keyedRow after the source lock
// is released. Phase 1 copies the dirty keys' values and positions under the source and
// derived locks. Phase 2 filters, sorts and merges the copies with no lock held. Phase 3
// applies the result under the derived lock. Phase 3 is skipped, and false returned, if
// the derived list was restructured between phases (the caller then rebuilds). A source
// change between phases is not lost: it queues its own flush.
func mergeDirtyFromSource[K comparable, T any, S any](
	derived *KeyedList[K, T],
	source *KeyedList[K, T],
	dirtyKeys []K,
	plainFilter func(T) bool,
	filter func(T, S) bool,
	st S,
	activeCmp func(a, b T) int,
	scratch *derivedScratch[K, T],
	disposed bool,
) bool {
	if len(dirtyKeys) == 0 {
		return true
	}

	dirtyBits, dirtyOldIdxs, dirtyList, dirtyAux, remRows, splits := scratch.takeMerge()
	var (
		updates        []keyedRowUpdate[K, T]
		orderChanged   bool
		contentChanged bool
		lenChanged     bool
		newLen         int
		orderV         uint64
		contentV       uint64
		oldLen         int
		oldOrderVer    uint64
	)

	// Phase 1: private copies under the source and derived read locks.
	func() {
		source.valWriteMu.Lock()
		defer source.valWriteMu.Unlock()
		source.mu.RLock()
		defer source.mu.RUnlock()
		derived.mu.RLock()
		defer derived.mu.RUnlock()

		oldLen = len(derived.rows)
		oldOrderVer = derived.orderVer
		wordCount := (oldLen + 63) >> 6
		if cap(dirtyBits) < wordCount {
			dirtyBits = make([]uint64, wordCount)
		} else {
			dirtyBits = dirtyBits[:wordCount]
		}
		dirtyOldIdxs = dirtyOldIdxs[:0]
		dirtyList = dirtyList[:0]

		for _, k := range dirtyKeys {
			e := dirtyEntry[K, T]{key: k}
			if oldIdx, ok := derived.byKey[k]; ok {
				dirtyBits[oldIdx>>6] |= 1 << (uint(oldIdx) & 63)
				dirtyOldIdxs = append(dirtyOldIdxs, oldIdx)
				e.derivedRow = derived.rows[oldIdx]
			}
			if srcIdx, ok := source.byKey[k]; ok {
				e.inSource = true
				e.srcIdx = srcIdx
				e.val = source.rows[srcIdx].val.val
			}
			dirtyList = append(dirtyList, e)
		}

		// Compact untouched derived rows into remRows using word-wise bitset scan.
		// Pre-size to oldLen so subsequent batches with fewer dirty keys never regrow remRows.
		if cap(remRows) < oldLen {
			remRows = make([]*keyedRow[K, T], 0, oldLen)
		} else {
			remRows = remRows[:0]
		}
		for w := range wordCount {
			bits := dirtyBits[w]
			base := w << 6
			end := base + 64
			if end > oldLen {
				end = oldLen
			}
			if bits == 0 {
				remRows = append(remRows, derived.rows[base:end]...)
				continue
			}
			for idx := base; idx < end; idx++ {
				if (bits & (1 << uint(idx-base))) == 0 {
					remRows = append(remRows, derived.rows[idx])
				}
			}
		}
		// Reset only the exact dirty words in O(k).
		for _, oldIdx := range dirtyOldIdxs {
			dirtyBits[oldIdx>>6] = 0
		}
	}()

	// Phase 2: user callbacks and sorting on the copies, with no lock held. Untouched
	// derived rows are owned by this derived list, which only its own serialized flush
	// restructures; phase 3 verifies that.
	nk := 0
	for i := range dirtyList {
		e := &dirtyList[i]
		keep := e.inSource
		if keep {
			if plainFilter != nil {
				keep = plainFilter(e.val)
			} else if filter != nil {
				keep = filter(e.val, st)
			}
		}
		e.keep = keep
		if keep {
			dirtyList[nk], dirtyList[i] = dirtyList[i], dirtyList[nk]
			nk++
		}
	}
	kept := dirtyList[:nk]
	dropped := dirtyList[nk:]

	// Sort only the surviving dirty entries in O(k log k) under (activeCmp, srcIdx).
	dirtyAux = sortDirtyEntries(kept, dirtyAux, activeCmp)

	newCount := 0
	for i := range kept {
		e := &kept[i]
		if e.derivedRow == nil {
			newCount++
			continue
		}
		e.changed = !derived.eq(e.derivedRow.val.val, e.val)
	}

	// splits[j] is the number of untouched rows preceding kept[j]. Use galloping binary
	// search when k << R, a linear walk otherwise.
	if cap(splits) < nk {
		splits = make([]int, nk)
	} else {
		splits = splits[:nk]
	}
	if nk*16 < len(remRows) {
		i := 0
		for j := range kept {
			i = gallopSplitPoint(remRows, i, len(remRows), kept[j], source, activeCmp)
			splits[j] = i
		}
	} else {
		i := 0
		for j := range kept {
			for i < len(remRows) && remPrecedesDirty(remRows[i], kept[j], source, activeCmp) {
				i++
			}
			splits[j] = i
		}
	}

	// Phase 3: apply under the derived lock.
	applied := func() bool {
		derived.valWriteMu.Lock()
		defer derived.valWriteMu.Unlock()
		derived.mu.Lock()
		defer derived.mu.Unlock()

		if derived.orderVer != oldOrderVer || len(derived.rows) != oldLen {
			return false
		}

		removedCount := 0
		for i := range dropped {
			e := &dropped[i]
			if e.derivedRow == nil {
				continue
			}
			delete(derived.byKey, e.key)
			derived.recycleRowLocked(e.derivedRow)
			removedCount++
		}

		newLen = len(remRows) + nk
		prevScratchLen := len(derived.rowsScratch)
		newRows := derived.rowsScratch
		if cap(newRows) < newLen {
			newRows = make([]*keyedRow[K, T], newLen)
			prevScratchLen = 0
		} else {
			newRows = newRows[:newLen]
		}

		fromPool := min(len(derived.rowPool), newCount)
		needAlloc := newCount - fromPool
		var backing []keyedRow[K, T]
		if needAlloc > 0 {
			backing = make([]keyedRow[K, T], needAlloc)
		}
		poolBase := len(derived.rowPool) - fromPool
		poolIdx := poolBase
		backIdx := 0

		updates = derived.takeUpdatesScratchLocked()
		materializeDirty := func(e *dirtyEntry[K, T]) *keyedRow[K, T] {
			r := e.derivedRow
			if r != nil {
				if e.changed {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), val: e.val, hasVal: true})
				}
				return r
			}
			if poolIdx < len(derived.rowPool) {
				r = derived.rowPool[poolIdx]
				derived.rowPool[poolIdx] = nil
				poolIdx++
				r.val.ver.Store(0)
				r.val.devKey = ""
			} else {
				r = &backing[backIdx]
				backIdx++
			}
			r.list = derived
			r.key = e.key
			r.val.val = e.val
			r.val.eq = derived.eq
			r.indexVal.Store(-1) // forces byKey insert & indexVal store below
			return r
		}

		// Interleave untouched rows and sorted dirty entries at the precomputed splits.
		i, out := 0, 0
		for j := range kept {
			if s := splits[j]; s > i {
				copy(newRows[out:], remRows[i:s])
				out += s - i
				i = s
			}
			newRows[out] = materializeDirty(&kept[j])
			out++
		}
		if i < len(remRows) {
			copy(newRows[out:], remRows[i:])
		}
		derived.rowPool = derived.rowPool[:poolBase]
		if len(derived.rowPool) == 0 {
			derived.poolDirty = false
		}

		// Update byKey & indexVal only for rows whose index changed or that are new.
		lenChanged = newLen != oldLen
		orderChanged = lenChanged
		if newLen > derived.byKeyCap {
			derived.byKeyCap = newLen
		}
		for pos, r := range newRows {
			if int(r.indexVal.Load()) != pos {
				orderChanged = true
				r.indexVal.Store(int64(pos))
				derived.byKey[r.key] = pos
				if r.index != nil {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, gen: r.generation.Load(), idxSig: r.index})
				}
			}
		}

		if prevScratchLen > newLen {
			clear(newRows[newLen:prevScratchLen])
		}
		oldRows := derived.rows
		derived.rows = newRows
		if newCount == 0 && removedCount == 0 {
			derived.rowsScratch = oldRows
		} else {
			if len(oldRows) > 0 {
				clear(oldRows)
			}
			derived.rowsScratch = oldRows[:0]
		}

		if orderChanged {
			derived.orderVer++
			orderV = derived.orderVer
		}
		contentChanged = orderChanged || len(updates) > 0
		if contentChanged {
			derived.contentVer++
			contentV = derived.contentVer
		}
		return true
	}()

	scratch.putMerge(dirtyBits, dirtyOldIdxs, dirtyList, dirtyAux, remRows, splits, disposed)
	if !applied {
		return false
	}

	for _, u := range updates {
		if u.idxSig != nil {
			syncIndexSig(&u.row.keyedRowCore, u.idxSig)
		}
		if u.hasVal {
			derived.applyRowVal(u)
		}
	}
	derived.putUpdatesScratch(updates)
	if contentChanged {
		derived.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
	}
	if lenChanged {
		derived.lenSig.Set(newLen)
	}
	if orderChanged {
		derived.orderSig.setChecked(orderV)
	}
	if contentChanged {
		derived.contentSig.setChecked(contentV)
	}
	return true
}
