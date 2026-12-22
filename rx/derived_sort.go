package rx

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
