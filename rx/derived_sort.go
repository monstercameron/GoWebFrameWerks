package rx

type dirtyEntry[K comparable, T any] struct {
	srcRow     *keyedRow[K, T]
	derivedRow *keyedRow[K, T]
	srcIdx     int
}

type derivedScratch[K comparable, T any] struct {
	mu           mutex
	srcRows      []*keyedRow[K, T]
	snapVer      uint64
	hasSnap      bool
	idx          []int
	aux          []int
	fullOrder    []int
	fullSnapVer  uint64
	hasFullOrder bool

	// Reusable scratch for O(N + k log k) partial sorted flush merges.
	dirtyBits    []uint64
	dirtyOldIdxs []int
	dirtyList    []dirtyEntry[K, T]
	dirtyAux     []dirtyEntry[K, T]
	remRows      []*keyedRow[K, T]
}

func (s *derivedScratch[K, T]) take() (
	rows []*keyedRow[K, T],
	ver uint64,
	has bool,
	idx []int,
	aux []int,
	fullOrder []int,
	fullSnapVer uint64,
	hasFullOrder bool,
) {
	s.mu.Lock()
	rows, ver, has = s.srcRows, s.snapVer, s.hasSnap
	idx, aux = s.idx, s.aux
	fullOrder, fullSnapVer, hasFullOrder = s.fullOrder, s.fullSnapVer, s.hasFullOrder
	s.srcRows = nil
	s.snapVer = 0
	s.hasSnap = false
	s.idx = nil
	s.aux = nil
	s.fullOrder = nil
	s.fullSnapVer = 0
	s.hasFullOrder = false
	s.mu.Unlock()
	return rows, ver, has, idx, aux, fullOrder, fullSnapVer, hasFullOrder
}

func (s *derivedScratch[K, T]) put(
	rows []*keyedRow[K, T],
	ver uint64,
	has bool,
	idx, aux, fullOrder []int,
	fullSnapVer uint64,
	hasFullOrder bool,
	disposed bool,
) {
	if disposed {
		if len(rows) > 0 {
			clear(rows)
		}
		return
	}
	idx = idx[:0]
	aux = aux[:0]
	s.mu.Lock()
	if cap(rows) >= cap(s.srcRows) {
		if len(s.srcRows) > 0 {
			clear(s.srcRows)
		}
		s.srcRows = rows
		s.snapVer = ver
		s.hasSnap = has
	} else if len(rows) > 0 {
		clear(rows)
	}
	if cap(idx) > cap(s.idx) {
		s.idx = idx
	}
	if cap(aux) > cap(s.aux) {
		s.aux = aux
	}
	if hasFullOrder && cap(fullOrder) >= cap(s.fullOrder) {
		s.fullOrder = fullOrder
		s.fullSnapVer = fullSnapVer
		s.hasFullOrder = true
	} else if cap(fullOrder) > cap(s.fullOrder) && !s.hasFullOrder {
		s.fullOrder = fullOrder[:0]
		s.fullSnapVer = 0
		s.hasFullOrder = false
	}
	s.mu.Unlock()
}

func (s *derivedScratch[K, T]) takeMerge() (
	dirtyBits []uint64,
	dirtyOldIdxs []int,
	dirtyList []dirtyEntry[K, T],
	dirtyAux []dirtyEntry[K, T],
	remRows []*keyedRow[K, T],
) {
	s.mu.Lock()
	dirtyBits = s.dirtyBits
	dirtyOldIdxs = s.dirtyOldIdxs
	dirtyList = s.dirtyList
	dirtyAux = s.dirtyAux
	remRows = s.remRows
	s.dirtyBits = nil
	s.dirtyOldIdxs = nil
	s.dirtyList = nil
	s.dirtyAux = nil
	s.remRows = nil
	s.mu.Unlock()
	return dirtyBits, dirtyOldIdxs, dirtyList, dirtyAux, remRows
}

func (s *derivedScratch[K, T]) putMerge(
	dirtyBits []uint64,
	dirtyOldIdxs []int,
	dirtyList []dirtyEntry[K, T],
	dirtyAux []dirtyEntry[K, T],
	remRows []*keyedRow[K, T],
	disposed bool,
) {
	if len(dirtyList) > 0 {
		clear(dirtyList)
	}
	if len(dirtyAux) > 0 {
		clear(dirtyAux)
	}
	if len(remRows) > 0 {
		clear(remRows)
	}
	if disposed {
		return
	}
	dirtyOldIdxs = dirtyOldIdxs[:0]
	dirtyList = dirtyList[:0]
	dirtyAux = dirtyAux[:0]
	remRows = remRows[:0]
	s.mu.Lock()
	if cap(dirtyBits) > cap(s.dirtyBits) {
		s.dirtyBits = dirtyBits
	}
	if cap(dirtyOldIdxs) > cap(s.dirtyOldIdxs) {
		s.dirtyOldIdxs = dirtyOldIdxs
	}
	if cap(dirtyList) > cap(s.dirtyList) {
		s.dirtyList = dirtyList
	}
	if cap(dirtyAux) > cap(s.dirtyAux) {
		s.dirtyAux = dirtyAux
	}
	if cap(remRows) > cap(s.remRows) {
		s.remRows = remRows
	}
	s.mu.Unlock()
}

func (s *derivedScratch[K, T]) dispose() {
	s.mu.Lock()
	rows := s.srcRows
	remRows := s.remRows
	dirtyList := s.dirtyList
	dirtyAux := s.dirtyAux
	s.srcRows = nil
	s.snapVer = 0
	s.hasSnap = false
	s.idx = nil
	s.aux = nil
	s.fullOrder = nil
	s.fullSnapVer = 0
	s.hasFullOrder = false
	s.dirtyBits = nil
	s.dirtyOldIdxs = nil
	s.dirtyList = nil
	s.dirtyAux = nil
	s.remRows = nil
	s.mu.Unlock()
	if len(rows) > 0 {
		clear(rows)
	}
	if len(remRows) > 0 {
		clear(remRows)
	}
	if len(dirtyList) > 0 {
		clear(dirtyList)
	}
	if len(dirtyAux) > 0 {
		clear(dirtyAux)
	}
}

// isStableSortedOrder checks in one O(N) pass whether order is the unique stable-sorted
// permutation of [0..len(srcRows)-1] under activeCmp (breaking ties by ascending source
// index). When this returns true, order is guaranteed identical to slices.SortStableFunc.
func isStableSortedOrder[K comparable, T any](
	srcRows []*keyedRow[K, T],
	order []int,
	activeCmp func(a, b T) int,
) bool {
	n := len(order)
	if n != len(srcRows) {
		return false
	}
	if n <= 1 {
		return true
	}
	prevIdx := order[0]
	prevVal := srcRows[prevIdx].val.val
	for i := 1; i < n; i++ {
		curIdx := order[i]
		curVal := srcRows[curIdx].val.val
		c := activeCmp(prevVal, curVal)
		if c > 0 || (c == 0 && prevIdx > curIdx) {
			return false
		}
		prevIdx = curIdx
		prevVal = curVal
	}
	return true
}

// sortIndicesStable stably sorts idx in-place using activeCmp against srcRows[i].val.val.
// It reuses a pointer-free aux []int merge buffer (noscan span, zero GC write barriers)
// to achieve O(N log N) merges without slices.SortStableFunc's in-place symMerge rotations
// or per-comparison wrapper closure overhead, and caches left/right values across merge
// steps to halve random pointer-chased loads of T.
func sortIndicesStable[K comparable, T any](
	srcRows []*keyedRow[K, T],
	idx []int,
	aux []int,
	activeCmp func(a, b T) int,
) []int {
	n := len(idx)
	if n <= 1 {
		return aux
	}

	const blockSize = 24
	for lo := 0; lo < n; lo += blockSize {
		hi := lo + blockSize
		if hi > n {
			hi = n
		}
		for i := lo + 1; i < hi; i++ {
			key := idx[i]
			keyVal := srcRows[key].val.val
			j := i - 1
			if activeCmp(srcRows[idx[j]].val.val, keyVal) <= 0 {
				continue
			}
			idx[j+1] = idx[j]
			for j--; j >= lo && activeCmp(srcRows[idx[j]].val.val, keyVal) > 0; j-- {
				idx[j+1] = idx[j]
			}
			idx[j+1] = key
		}
	}
	if n <= blockSize {
		return aux
	}

	alreadySorted := true
	for mid := blockSize; mid < n; mid += blockSize {
		if activeCmp(srcRows[idx[mid-1]].val.val, srcRows[idx[mid]].val.val) > 0 {
			alreadySorted = false
			break
		}
	}
	if alreadySorted {
		return aux
	}

	if cap(aux) < n {
		aux = make([]int, n)
	} else {
		aux = aux[:n]
	}

	src, dst := idx, aux
	for width := blockSize; width < n; width <<= 1 {
		step := width << 1
		for lo := 0; lo < n; lo += step {
			mid := lo + width
			if mid >= n {
				copy(dst[lo:n], src[lo:n])
				break
			}
			hi := lo + step
			if hi > n {
				hi = n
			}
			if activeCmp(srcRows[src[mid-1]].val.val, srcRows[src[mid]].val.val) <= 0 {
				copy(dst[lo:hi], src[lo:hi])
				continue
			}
			i, j, k := lo, mid, lo
			lVal := srcRows[src[i]].val.val
			rVal := srcRows[src[j]].val.val
			for {
				if activeCmp(lVal, rVal) <= 0 {
					dst[k] = src[i]
					k++
					i++
					if i == mid {
						copy(dst[k:hi], src[j:hi])
						break
					}
					lVal = srcRows[src[i]].val.val
				} else {
					dst[k] = src[j]
					k++
					j++
					if j == hi {
						copy(dst[k:hi], src[i:mid])
						break
					}
					rVal = srcRows[src[j]].val.val
				}
			}
		}
		src, dst = dst, src
	}

	if &src[0] != &idx[0] {
		copy(idx, src)
	}
	return aux
}

// dirtyEntryLess reports whether a strictly precedes b under (activeCmp, srcIdx).
func dirtyEntryLess[K comparable, T any](a, b dirtyEntry[K, T], activeCmp func(x, y T) int) bool {
	c := activeCmp(a.srcRow.val.val, b.srcRow.val.val)
	if c != 0 {
		return c < 0
	}
	return a.srcIdx < b.srcIdx
}

// sortDirtyEntries sorts entries in-place under the strict total order (activeCmp, srcIdx)
// so duplicates always appear in ascending source index order, matching slices.SortStableFunc.
func sortDirtyEntries[K comparable, T any](
	entries []dirtyEntry[K, T],
	aux []dirtyEntry[K, T],
	activeCmp func(a, b T) int,
) []dirtyEntry[K, T] {
	n := len(entries)
	if n <= 1 {
		return aux
	}

	const blockSize = 24
	for lo := 0; lo < n; lo += blockSize {
		hi := lo + blockSize
		if hi > n {
			hi = n
		}
		for i := lo + 1; i < hi; i++ {
			key := entries[i]
			j := i - 1
			if !dirtyEntryLess(key, entries[j], activeCmp) {
				continue
			}
			entries[j+1] = entries[j]
			for j--; j >= lo && dirtyEntryLess(key, entries[j], activeCmp); j-- {
				entries[j+1] = entries[j]
			}
			entries[j+1] = key
		}
	}
	if n <= blockSize {
		return aux
	}

	alreadySorted := true
	for mid := blockSize; mid < n; mid += blockSize {
		if dirtyEntryLess(entries[mid], entries[mid-1], activeCmp) {
			alreadySorted = false
			break
		}
	}
	if alreadySorted {
		return aux
	}

	if cap(aux) < n {
		aux = make([]dirtyEntry[K, T], n)
	} else {
		aux = aux[:n]
	}

	src, dst := entries, aux
	for width := blockSize; width < n; width <<= 1 {
		step := width << 1
		for lo := 0; lo < n; lo += step {
			mid := lo + width
			if mid >= n {
				copy(dst[lo:n], src[lo:n])
				break
			}
			hi := lo + step
			if hi > n {
				hi = n
			}
			if !dirtyEntryLess(src[mid], src[mid-1], activeCmp) {
				copy(dst[lo:hi], src[lo:hi])
				continue
			}
			i, j, k := lo, mid, lo
			for {
				if !dirtyEntryLess(src[j], src[i], activeCmp) {
					dst[k] = src[i]
					k++
					i++
					if i == mid {
						copy(dst[k:hi], src[j:hi])
						break
					}
				} else {
					dst[k] = src[j]
					k++
					j++
					if j == hi {
						copy(dst[k:hi], src[i:mid])
						break
					}
				}
			}
		}
		src, dst = dst, src
	}

	if &src[0] != &entries[0] {
		copy(entries, src)
	}
	return aux
}

// remPrecedesDirty reports whether an untouched derived row precedes dirty entry d
// under (activeCmp, source index), preserving exact slices.SortStableFunc stability.
func remPrecedesDirty[K comparable, T any](
	remRow *keyedRow[K, T],
	d dirtyEntry[K, T],
	srcByKey map[K]int,
	activeCmp func(a, b T) int,
) bool {
	c := activeCmp(remRow.val.val, d.srcRow.val.val)
	if c != 0 {
		return c < 0
	}
	return srcByKey[remRow.key] < d.srcIdx
}

// gallopSplitPoint returns the first index in remRows[lo:hi] that does NOT precede d,
// using exponential search + binary search in O(log(pos-lo+1)) comparisons.
func gallopSplitPoint[K comparable, T any](
	remRows []*keyedRow[K, T],
	lo, hi int,
	d dirtyEntry[K, T],
	srcByKey map[K]int,
	activeCmp func(a, b T) int,
) int {
	if lo >= hi || !remPrecedesDirty(remRows[lo], d, srcByKey, activeCmp) {
		return lo
	}
	step := 1
	prev := lo
	cur := lo + step
	for cur < hi && remPrecedesDirty(remRows[cur], d, srcByKey, activeCmp) {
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
		if remPrecedesDirty(remRows[mid], d, srcByKey, activeCmp) {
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
) {
	if len(dirtyKeys) == 0 {
		return
	}

	dirtyBits, dirtyOldIdxs, dirtyList, dirtyAux, remRows := scratch.takeMerge()
	var (
		updates        []keyedRowUpdate[K, T]
		orderChanged   bool
		contentChanged bool
		lenChanged     bool
		newLen         int
		orderV         uint64
		contentV       uint64
	)

	func() {
		source.valWriteMu.Lock()
		defer source.valWriteMu.Unlock()
		source.mu.RLock()
		defer source.mu.RUnlock()
		derived.valWriteMu.Lock()
		defer derived.valWriteMu.Unlock()
		derived.mu.Lock()
		defer derived.mu.Unlock()

		oldLen := len(derived.rows)
		wordCount := (oldLen + 63) >> 6
		if cap(dirtyBits) < wordCount {
			dirtyBits = make([]uint64, wordCount)
		} else {
			dirtyBits = dirtyBits[:wordCount]
		}
		dirtyOldIdxs = dirtyOldIdxs[:0]
		dirtyList = dirtyList[:0]

		newCount := 0
		removedCount := 0
		for _, k := range dirtyKeys {
			oldIdx, wasInDerived := derived.byKey[k]
			if wasInDerived {
				dirtyBits[oldIdx>>6] |= 1 << (uint(oldIdx) & 63)
				dirtyOldIdxs = append(dirtyOldIdxs, oldIdx)
			}
			srcIdx, inSource := source.byKey[k]
			keep := inSource
			var sr *keyedRow[K, T]
			if keep {
				sr = source.rows[srcIdx]
				if plainFilter != nil {
					keep = plainFilter(sr.val.val)
				} else if filter != nil {
					keep = filter(sr.val.val, st)
				}
			}
			if keep {
				var dr *keyedRow[K, T]
				if wasInDerived {
					dr = derived.rows[oldIdx]
				} else {
					newCount++
				}
				dirtyList = append(dirtyList, dirtyEntry[K, T]{
					srcRow:     sr,
					derivedRow: dr,
					srcIdx:     srcIdx,
				})
			} else if wasInDerived {
				delete(derived.byKey, k)
				derived.recycleRowLocked(derived.rows[oldIdx])
				removedCount++
			}
		}

		// Sort only the surviving dirty entries in O(k log k) under (activeCmp, srcIdx).
		dirtyAux = sortDirtyEntries(dirtyList, dirtyAux, activeCmp)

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

		newLen = len(remRows) + len(dirtyList)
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
		materializeDirty := func(e dirtyEntry[K, T]) *keyedRow[K, T] {
			r := e.derivedRow
			if r != nil {
				item := e.srcRow.val.val
				if !derived.eq(r.val.val, item) {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, val: item, hasVal: true})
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
			r.key = e.srcRow.key
			r.val.val = e.srcRow.val.val
			r.val.eq = derived.eq
			r.indexVal.Store(-1) // forces byKey insert & indexVal store below
			return r
		}

		// Merge untouched remRows and sorted dirtyList into newRows.
		// Use galloping binary search when k << R, linear merge otherwise.
		if len(dirtyList) == 0 {
			copy(newRows, remRows)
		} else if len(remRows) == 0 {
			for j, e := range dirtyList {
				newRows[j] = materializeDirty(e)
			}
		} else if len(dirtyList)*16 < len(remRows) {
			i, out := 0, 0
			for _, e := range dirtyList {
				split := gallopSplitPoint(remRows, i, len(remRows), e, source.byKey, activeCmp)
				if split > i {
					copy(newRows[out:], remRows[i:split])
					out += split - i
					i = split
				}
				newRows[out] = materializeDirty(e)
				out++
			}
			if i < len(remRows) {
				copy(newRows[out:], remRows[i:])
			}
		} else {
			i, j, out := 0, 0, 0
			for i < len(remRows) && j < len(dirtyList) {
				if remPrecedesDirty(remRows[i], dirtyList[j], source.byKey, activeCmp) {
					newRows[out] = remRows[i]
					i++
				} else {
					newRows[out] = materializeDirty(dirtyList[j])
					j++
				}
				out++
			}
			if i < len(remRows) {
				copy(newRows[out:], remRows[i:])
			}
			for j < len(dirtyList) {
				newRows[out] = materializeDirty(dirtyList[j])
				j++
				out++
			}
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
					updates = append(updates, keyedRowUpdate[K, T]{row: r, idxSig: r.index})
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
	}()

	scratch.putMerge(dirtyBits, dirtyOldIdxs, dirtyList, dirtyAux, remRows, disposed)

	for _, u := range updates {
		if u.idxSig != nil {
			syncIndexSig(u.row, u.idxSig)
		}
		if u.hasVal {
			derived.setRowVal(u.row, u.val)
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
}
