package column

import (
	"cmp"
	"slices"
)

// FilterIndices appends every row index in [0, t.PeekLen()) satisfying pred to
// dst[:0] and returns the resulting slice. Reusing a sufficiently sized dst
// performs zero heap allocations.
func FilterIndices(t *Table, dst []int, pred func(row int) bool) []int {
	dst = dst[:0]
	if t == nil || pred == nil {
		return dst
	}
	n := t.rows
	for i := range n {
		if pred(i) {
			dst = append(dst, i)
		}
	}
	return dst
}

// SortIndicesByInt sorts row indices in place by the values in col using
// slices.SortFunc (zero reflection).
func SortIndicesByInt(col *IntCol, indices []int, asc bool) {
	if col == nil || len(indices) <= 1 {
		return
	}
	data := col.data
	n := len(data)
	if asc {
		slices.SortFunc(indices, func(a, b int) int {
			var va, vb int64
			if a >= 0 && a < n {
				va = data[a]
			}
			if b >= 0 && b < n {
				vb = data[b]
			}
			return cmp.Compare(va, vb)
		})
		return
	}
	slices.SortFunc(indices, func(a, b int) int {
		var va, vb int64
		if a >= 0 && a < n {
			va = data[a]
		}
		if b >= 0 && b < n {
			vb = data[b]
		}
		return cmp.Compare(vb, va)
	})
}

// SortIndicesByFloat sorts row indices in place by the values in col using
// slices.SortFunc (zero reflection). NaN values follow cmp.Compare ordering.
func SortIndicesByFloat(col *FloatCol, indices []int, asc bool) {
	if col == nil || len(indices) <= 1 {
		return
	}
	data := col.data
	n := len(data)
	if asc {
		slices.SortFunc(indices, func(a, b int) int {
			var va, vb float64
			if a >= 0 && a < n {
				va = data[a]
			}
			if b >= 0 && b < n {
				vb = data[b]
			}
			return cmp.Compare(va, vb)
		})
		return
	}
	slices.SortFunc(indices, func(a, b int) int {
		var va, vb float64
		if a >= 0 && a < n {
			va = data[a]
		}
		if b >= 0 && b < n {
			vb = data[b]
		}
		return cmp.Compare(vb, va)
	})
}

// SortIndicesByDict sorts row indices in place by the interned string values
// in col using slices.SortFunc (zero reflection). Equal interned IDs are
// resolved in O(1) without reading the string pool.
func SortIndicesByDict(col *DictCol, indices []int, asc bool) {
	if col == nil || len(indices) <= 1 {
		return
	}
	data := col.data
	pool := col.pool
	n := len(data)
	if asc {
		slices.SortFunc(indices, func(a, b int) int {
			var ida, idb uint32
			if a >= 0 && a < n {
				ida = data[a]
			}
			if b >= 0 && b < n {
				idb = data[b]
			}
			if ida == idb {
				return 0
			}
			return cmp.Compare(pool.String(ida), pool.String(idb))
		})
		return
	}
	slices.SortFunc(indices, func(a, b int) int {
		var ida, idb uint32
		if a >= 0 && a < n {
			ida = data[a]
		}
		if b >= 0 && b < n {
			idb = data[b]
		}
		if ida == idb {
			return 0
		}
		return cmp.Compare(pool.String(idb), pool.String(ida))
	})
}

// SumInt returns the sum of col values for all in-bounds row indices.
func SumInt(col *IntCol, indices []int) int64 {
	if col == nil {
		return 0
	}
	data := col.data
	n := len(data)
	var sum int64
	for _, row := range indices {
		if row >= 0 && row < n {
			sum += data[row]
		}
	}
	return sum
}

// SumFloat returns the sum of col values for all in-bounds row indices.
func SumFloat(col *FloatCol, indices []int) float64 {
	if col == nil {
		return 0
	}
	data := col.data
	n := len(data)
	var sum float64
	for _, row := range indices {
		if row >= 0 && row < n {
			sum += data[row]
		}
	}
	return sum
}
