package rx

// dirtyEntry is one dirty source key. It holds a private copy of the source value taken
// under the source lock, never the source's *keyedRow: a removed source row can be
// zeroed and pooled for another key as soon as that lock is released, and Filter,
// Compare and Equal run after it is.
type dirtyEntry[K comparable, T any] struct {
	key        K
	val        T
	derivedRow *keyedRow[K, T]
	srcIdx     int
	inSource   bool
	keep       bool
	changed    bool
}

type derivedScratch[K comparable, T any] struct {
	mu           mutex
	srcRows      []srcSnapRow[K, T]
	snapVer      uint64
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
	splits       []int
}

func (s *derivedScratch[K, T]) take() (
	rows []srcSnapRow[K, T],
	ver uint64,
	idx []int,
	aux []int,
	fullOrder []int,
	fullSnapVer uint64,
	hasFullOrder bool,
) {
	s.mu.Lock()
	rows, ver = s.srcRows, s.snapVer
	idx, aux = s.idx, s.aux
	fullOrder, fullSnapVer, hasFullOrder = s.fullOrder, s.fullSnapVer, s.hasFullOrder
	s.srcRows = nil
	s.snapVer = 0
	s.idx = nil
	s.aux = nil
	s.fullOrder = nil
	s.fullSnapVer = 0
	s.hasFullOrder = false
	s.mu.Unlock()
	return rows, ver, idx, aux, fullOrder, fullSnapVer, hasFullOrder
}

func (s *derivedScratch[K, T]) put(
	rows []srcSnapRow[K, T],
	ver uint64,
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
	// Snapshot values are cleared before the buffer is parked so the scratch never keeps
	// a removed payload reachable. The next snapshot overwrites the whole buffer anyway.
	if len(rows) > 0 {
		clear(rows)
	}
	s.mu.Lock()
	if cap(rows) >= cap(s.srcRows) {
		s.srcRows = rows
		s.snapVer = ver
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
	splits []int,
) {
	s.mu.Lock()
	dirtyBits = s.dirtyBits
	dirtyOldIdxs = s.dirtyOldIdxs
	dirtyList = s.dirtyList
	dirtyAux = s.dirtyAux
	remRows = s.remRows
	splits = s.splits
	s.dirtyBits = nil
	s.dirtyOldIdxs = nil
	s.dirtyList = nil
	s.dirtyAux = nil
	s.remRows = nil
	s.splits = nil
	s.mu.Unlock()
	return dirtyBits, dirtyOldIdxs, dirtyList, dirtyAux, remRows, splits
}

func (s *derivedScratch[K, T]) putMerge(
	dirtyBits []uint64,
	dirtyOldIdxs []int,
	dirtyList []dirtyEntry[K, T],
	dirtyAux []dirtyEntry[K, T],
	remRows []*keyedRow[K, T],
	splits []int,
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
	splits = splits[:0]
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
	if cap(splits) > cap(s.splits) {
		s.splits = splits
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
	s.splits = nil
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
	srcRows []srcSnapRow[K, T],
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
	prevVal := srcRows[prevIdx].val
	for i := 1; i < n; i++ {
		curIdx := order[i]
		curVal := srcRows[curIdx].val
		c := activeCmp(prevVal, curVal)
		if c > 0 || (c == 0 && prevIdx > curIdx) {
			return false
		}
		prevIdx = curIdx
		prevVal = curVal
	}
	return true
}

// sortIndicesStable stably sorts idx in-place using activeCmp against srcRows[i].val.
// It reuses a pointer-free aux []int merge buffer (noscan span, zero GC write barriers)
// to achieve O(N log N) merges without slices.SortStableFunc's in-place symMerge rotations
// or per-comparison wrapper closure overhead, and caches left/right values across merge
// steps to halve random pointer-chased loads of T.
func sortIndicesStable[K comparable, T any](
	srcRows []srcSnapRow[K, T],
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
			keyVal := srcRows[key].val
			j := i - 1
			if activeCmp(srcRows[idx[j]].val, keyVal) <= 0 {
				continue
			}
			idx[j+1] = idx[j]
			for j--; j >= lo && activeCmp(srcRows[idx[j]].val, keyVal) > 0; j-- {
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
		if activeCmp(srcRows[idx[mid-1]].val, srcRows[idx[mid]].val) > 0 {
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
			if activeCmp(srcRows[src[mid-1]].val, srcRows[src[mid]].val) <= 0 {
				copy(dst[lo:hi], src[lo:hi])
				continue
			}
			i, j, k := lo, mid, lo
			lVal := srcRows[src[i]].val
			rVal := srcRows[src[j]].val
			for {
				if activeCmp(lVal, rVal) <= 0 {
					dst[k] = src[i]
					k++
					i++
					if i == mid {
						copy(dst[k:hi], src[j:hi])
						break
					}
					lVal = srcRows[src[i]].val
				} else {
					dst[k] = src[j]
					k++
					j++
					if j == hi {
						copy(dst[k:hi], src[i:mid])
						break
					}
					rVal = srcRows[src[j]].val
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
	c := activeCmp(a.val, b.val)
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

// sourceIndexOf returns the position of k in l, or -1 when k is absent. It takes l.mu
// shared only for the map lookup so user comparators can call it lock-free around it.
func (l *KeyedList[K, T]) sourceIndexOf(k K) int {
	l.mu.RLock()
	i, ok := l.byKey[k]
	l.mu.RUnlock()
	if !ok {
		return -1
	}
	return i
}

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
			syncIndexSig(u.row, u.idxSig)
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
