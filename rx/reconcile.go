package rx

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// ReconcileStats summarizes the diff applied by Reconcile or ReconcileEqual.
type ReconcileStats struct {
	Unchanged int
	Updated   int
	Inserted  int
	Removed   int
	Reordered bool
}

// Reconcile diffs fresh against list by key inside a single reactive Batch using ==
// equality. Unchanged rows keep their existing row identity and emit zero row-signal
// notifications; changed rows update in-place; added/removed/reordered keys update
// list order with minimal allocations.
func Reconcile[K comparable, T comparable](ctx context.Context, list *KeyedList[K, T], fresh []T) ReconcileStats {
	return ReconcileEqual(ctx, list, fresh, func(a, b T) bool { return a == b })
}

// ReconcileEqual diffs fresh against list by key inside a single reactive Batch using
// eq to detect unchanged rows. If eq is nil, the list's configured equality predicate
// is used.
func ReconcileEqual[K comparable, T any](
	ctx context.Context,
	list *KeyedList[K, T],
	fresh []T,
	eq func(a, b T) bool,
) ReconcileStats {
	if list == nil {
		return ReconcileStats{}
	}
	if eq == nil {
		if list.eq != nil {
			eq = list.eq
		} else {
			eq = func(_, _ T) bool { return false }
		}
	}
	var stats ReconcileStats
	Batch(ctx, func() {
		stats = reconcileKeyedList(list, fresh, eq)
	})
	return stats
}

// setRowValForce updates r.val unconditionally after the caller already verified
// inequality with the custom reconcile equality predicate.
func (l *KeyedList[K, T]) setRowValForce(r *keyedRow[K, T], next T) {
	checkMemoWrite()

	l.valWriteMu.RLock()
	r.val.mu.Lock()
	r.val.val = next
	r.val.ver.Add(1)
	head := r.val.subsHead
	if head == nil {
		r.val.mu.Unlock()
		l.valWriteMu.RUnlock()
		if devhook.Enabled && r.val.devKey != "" {
			devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: r.val.devKey})
		}
		return
	}
	if head.nextSub == nil {
		c := head.comp
		r.val.mu.Unlock()
		l.valWriteMu.RUnlock()
		if devhook.Enabled && r.val.devKey != "" {
			devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: r.val.devKey})
		}
		notifySingleSub(c)
		return
	}
	var stackSubs [8]*compNode
	subs := stackSubs[:0]
	for e := head; e != nil; e = e.nextSub {
		subs = append(subs, e.comp)
	}
	r.val.mu.Unlock()
	l.valWriteMu.RUnlock()
	if devhook.Enabled && r.val.devKey != "" {
		devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: r.val.devKey})
	}
	notifySubscribers(subs)
}

func reconcileKeyedList[K comparable, T any](
	l *KeyedList[K, T],
	fresh []T,
	eq func(a, b T) bool,
) ReconcileStats {
	l.mu.Lock()
	muHeld := true
	unlock := func() {
		muHeld = false
		l.mu.Unlock()
	}
	defer func() {
		if muHeld {
			l.mu.Unlock()
		}
	}()
	n := len(fresh)
	oldLen := len(l.rows)
	var stats ReconcileStats

	// Fast path 0: empty target.
	if n == 0 {
		if oldLen == 0 {
			unlock()
			return stats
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
		unlock()

		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
		l.lenSig.Set(0)
		l.orderSig.setChecked(orderV)
		l.contentSig.setChecked(contentV)
		stats.Removed = oldLen
		return stats
	}

	// Fast path A: exact key sequence match or prefix shrink in place (0 map/row allocs).
	if n <= oldLen {
		prefixMatch := true
		for i, item := range fresh {
			if l.keyFn(item) != l.rows[i].key {
				prefixMatch = false
				break
			}
		}
		if prefixMatch {
			var updates []keyedRowUpdate[K, T]
			for i, item := range fresh {
				r := l.rows[i]
				if eq(r.val.Peek(), item) {
					stats.Unchanged++
				} else {
					stats.Updated++
					updates = append(updates, keyedRowUpdate[K, T]{row: r, val: item, hasVal: true})
				}
			}
			stats.Removed = oldLen - n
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
			unlock()

			for _, u := range updates {
				l.setRowValForce(u.row, u.val)
			}
			if orderChanged {
				l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
				l.lenSig.Set(n)
				l.orderSig.setChecked(orderV)
			} else if len(updates) > 0 {
				for _, u := range updates {
					l.emitDerived(keyedListEvent[K]{op: keyedListOpUpdate, key: u.row.key})
				}
			}
			if contentChanged {
				l.contentSig.setChecked(contentV)
			}
			return stats
		}
	}

	// Fast path B: empty -> populated (1 contiguous slab allocation).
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
		for _, item := range fresh {
			k := l.keyFn(item)
			if dupIdx, exists := l.byKey[k]; exists {
				if !isProduction {
					clear(l.byKey)
					clear(newRows)
					unlock()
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
		unlock()

		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
		l.lenSig.Set(newLen)
		l.orderSig.setChecked(orderV)
		l.contentSig.setChecked(contentV)
		stats.Inserted = newLen
		return stats
	}

	// Fast path C: exact same-key-set permutation (0 map allocs, 0 row allocs, 0 slice allocs).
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
		reordered := false
		lastOldIdx := -1
		marked := 0
		for i, item := range fresh {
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
			if oldIdx < lastOldIdx {
				reordered = true
			} else {
				lastOldIdx = oldIdx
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
				item := fresh[i]
				valChanged := !eq(r.val.Peek(), item)
				if valChanged {
					stats.Updated++
				} else {
					stats.Unchanged++
				}
				var idxSig *Signal[int]
				if idxChanged {
					idxSig = r.index
				}
				if valChanged || idxSig != nil {
					updates = append(updates, keyedRowUpdate[K, T]{row: r, val: item, hasVal: valChanged, idxSig: idxSig})
				}
			}
			stats.Reordered = reordered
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
					l.setRowValForce(u.row, u.val)
				}
			}
			l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
			l.orderSig.setChecked(orderV)
			l.contentSig.setChecked(contentV)
			return stats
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
			unlock()
			panic(errcode.New(errcode.RXDupKey, "", nil))
		}
	}

	// General path: inserts, removes, and/or reorders.
	// Stage surviving rows into rowsScratch, then reuse l.byKey via clear().
	prevScratchLen := len(l.rowsScratch)
	stagedRows := l.rowsScratch
	if cap(stagedRows) < n {
		stagedRows = make([]*keyedRow[K, T], n)
		prevScratchLen = 0
	} else {
		stagedRows = stagedRows[:n]
	}
	newCount := 0
	for i, item := range fresh {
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
	lastSurvivingOldIdx := -1
	surviving := 0

	for i, item := range fresh {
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
				unlock()
				panic(errcode.New(errcode.RXDupKey, "", nil))
			}
			// Production: dedupe last-wins without mutating surviving signals under l.mu.
			r := outRows[dupIdx]
			if staged == nil {
				r.val.val = item
				continue
			}
			oldVal := r.val.Peek()
			nowEqual := eq(oldVal, item)
			foundIdx := -1
			for ui := range updates {
				if updates[ui].row == r {
					foundIdx = ui
					break
				}
			}
			if foundIdx >= 0 {
				wasChanged := updates[foundIdx].hasVal
				if nowEqual {
					if wasChanged {
						updates[foundIdx].hasVal = false
						stats.Updated--
						stats.Unchanged++
					}
				} else {
					updates[foundIdx].val = item
					if !wasChanged {
						updates[foundIdx].hasVal = true
						stats.Unchanged--
						stats.Updated++
					}
				}
			} else if !nowEqual {
				updates = append(updates, keyedRowUpdate[K, T]{row: r, val: item, hasVal: true})
				stats.Unchanged--
				stats.Updated++
			}
			continue
		}

		idx := len(outRows)
		l.byKey[k] = idx
		if staged != nil {
			oldIdx := int(staged.indexVal.Load())
			if oldIdx < lastSurvivingOldIdx {
				stats.Reordered = true
			} else {
				lastSurvivingOldIdx = oldIdx
			}
			surviving++
			outRows = append(outRows, staged)
			idxChanged := oldIdx != idx
			if idxChanged {
				staged.indexVal.Store(int64(idx))
			}
			valChanged := !eq(staged.val.Peek(), item)
			if valChanged {
				stats.Updated++
			} else {
				stats.Unchanged++
			}
			var idxSig *Signal[int]
			if idxChanged {
				idxSig = staged.index
			}
			if valChanged || idxSig != nil {
				updates = append(updates, keyedRowUpdate[K, T]{row: staged, val: item, hasVal: valChanged, idxSig: idxSig})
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

	newLen := len(outRows)
	stats.Inserted = newLen - surviving
	stats.Removed = oldLen - surviving

	orderChanged := newLen != oldLen || stats.Inserted > 0 || stats.Removed > 0 || stats.Reordered
	clearEnd := n
	if prevScratchLen > clearEnd {
		clearEnd = prevScratchLen
	}
	if newLen < clearEnd {
		clear(stagedRows[newLen:clearEnd])
	}
	contentChanged := orderChanged || stats.Updated > 0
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
	unlock()

	for _, u := range updates {
		if u.idxSig != nil {
			syncIndexSig(u.row, u.idxSig)
		}
		if u.hasVal {
			l.setRowValForce(u.row, u.val)
		}
	}
	if orderChanged {
		l.emitDerived(keyedListEvent[K]{op: keyedListOpReset})
		l.lenSig.Set(newLen)
		l.orderSig.setChecked(orderV)
	} else if stats.Updated > 0 {
		for _, u := range updates {
			if u.hasVal {
				l.emitDerived(keyedListEvent[K]{op: keyedListOpUpdate, key: u.row.key})
			}
		}
	}
	if contentChanged {
		l.contentSig.setChecked(contentV)
	}
	return stats
}
