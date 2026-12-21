//go:build fwdev

package devhook

import (
	"slices"
)

// SetOwnerDOMHooks overrides the DOM owner registry hooks (e.g. a JS WeakMap on wasm).
func SetOwnerDOMHooks(reg func(el any, meta OwnerMeta), unreg func(el any), lookup func(el any) (OwnerMeta, bool)) {
	mu.Lock()
	ownerRegHook = reg
	ownerUnregHook = unreg
	ownerLookupHook = lookup
	mu.Unlock()
}

func cloneOwnerMeta(meta OwnerMeta) OwnerMeta {
	if len(meta.Signals) > 0 {
		cp := make([]string, len(meta.Signals))
		copy(cp, meta.Signals)
		meta.Signals = cp
	}
	return meta
}

// RegisterOwnerDOM associates reactive owner metadata with a DOM element.
func RegisterOwnerDOM(el any, meta OwnerMeta) {
	if el == nil {
		return
	}
	cloned := cloneOwnerMeta(meta)
	mu.RLock()
	fn := ownerRegHook
	mu.RUnlock()
	if fn != nil {
		fn(el, cloned)
		return
	}
	if safeOwnerSet(el, cloned) && cloned.ID != 0 {
		RecordOwnerCreate(cloned.ID, cloned.ParentID, cloned.Name)
	}
}

// UnregisterOwnerDOM removes reactive owner metadata associated with a DOM element.
func UnregisterOwnerDOM(el any) {
	if el == nil {
		return
	}
	mu.RLock()
	fn := ownerUnregHook
	mu.RUnlock()
	if fn != nil {
		fn(el)
		return
	}
	if ownerID := safeOwnerDelete(el); ownerID != 0 {
		RecordOwnerDispose(ownerID)
	}
}

// LookupOwnerDOM looks up reactive owner metadata associated with a DOM element.
func LookupOwnerDOM(el any) (OwnerMeta, bool) {
	if el == nil {
		return OwnerMeta{}, false
	}
	mu.RLock()
	fn := ownerLookupHook
	mu.RUnlock()
	if fn != nil {
		meta, ok := fn(el)
		if !ok {
			return OwnerMeta{}, false
		}
		return cloneOwnerMeta(meta), true
	}
	meta, ok := safeOwnerLookup(el)
	if !ok {
		return OwnerMeta{}, false
	}
	return cloneOwnerMeta(meta), true
}

func safeOwnerSet(el any, meta OwnerMeta) (stored bool) {
	defer func() {
		if recover() != nil {
			stored = false
		}
	}()
	mu.Lock()
	defer mu.Unlock()
	ownerDOM[el] = meta
	return true
}

func safeOwnerDelete(el any) (ownerID uint64) {
	defer func() {
		if recover() != nil {
			ownerID = 0
		}
	}()
	mu.Lock()
	defer mu.Unlock()
	if meta, ok := ownerDOM[el]; ok {
		ownerID = meta.ID
	}
	delete(ownerDOM, el)
	return ownerID
}

func safeOwnerLookup(el any) (meta OwnerMeta, ok bool) {
	defer func() {
		if recover() != nil {
			meta = OwnerMeta{}
			ok = false
		}
	}()
	mu.RLock()
	defer mu.RUnlock()
	meta, ok = ownerDOM[el]
	return meta, ok
}

// RecordOwnerCreate registers or updates a live reactive owner in the lifetime inspector.
func RecordOwnerCreate(ownerID, parentID uint64, label string) {
	if ownerID == 0 {
		return
	}
	nowMS := int64(NowMs())
	ownerLifeMu.Lock()
	if existing, ok := ownerLives[ownerID]; ok {
		if parentID != 0 {
			existing.parentID = parentID
		}
		if label != "" {
			existing.label = label
		}
		ownerLifeMu.Unlock()
		return
	}
	if len(ownerLives) >= maxTrackedOwners {
		ownerLifeMu.Unlock()
		return
	}
	ownerLives[ownerID] = &ownerLifetimeEntry{
		ownerID:     ownerID,
		parentID:    parentID,
		label:       label,
		createdAtMS: nowMS,
	}
	ownerLifeMu.Unlock()
}

// RecordOwnerCleanup increments the live cleanup count for ownerID and appends non-empty
// labels up to maxOwnerCleanupLabels. If ownerID is not yet registered, it is auto-created.
func RecordOwnerCleanup(ownerID uint64, label string) {
	if ownerID == 0 {
		return
	}
	nowMS := int64(NowMs())
	ownerLifeMu.Lock()
	entry, ok := ownerLives[ownerID]
	if !ok {
		if len(ownerLives) >= maxTrackedOwners {
			ownerLifeMu.Unlock()
			return
		}
		entry = &ownerLifetimeEntry{
			ownerID:     ownerID,
			createdAtMS: nowMS,
		}
		ownerLives[ownerID] = entry
	}
	entry.cleanupCount++
	if label != "" && len(entry.cleanupLabels) < maxOwnerCleanupLabels {
		entry.cleanupLabels = append(entry.cleanupLabels, label)
	}
	ownerLifeMu.Unlock()
}

// RecordOwnerDispose removes a disposed reactive owner and its cleanup records.
func RecordOwnerDispose(ownerID uint64) {
	if ownerID == 0 {
		return
	}
	ownerLifeMu.Lock()
	delete(ownerLives, ownerID)
	ownerLifeMu.Unlock()
	forgetComponent(ownerID)
}

func isCleanupLeakSuspect(count int, parentID uint64, siblingCounts []int) bool {
	if count >= leakCleanupThreshold {
		return true
	}
	if parentID == 0 || count < siblingLeakMinCount || len(siblingCounts) < 2 {
		return false
	}
	otherSum := 0
	otherCount := 0
	skippedSelf := false
	for _, sc := range siblingCounts {
		if !skippedSelf && sc == count {
			skippedSelf = true
			continue
		}
		otherSum += sc
		otherCount++
	}
	if otherCount == 0 {
		return false
	}
	otherAvg := float64(otherSum) / float64(otherCount)
	return float64(count) >= siblingLeakMultiplier*otherAvg && (count-int(otherAvg)) >= siblingLeakMinDelta
}

// OwnerLifetimes returns a sorted snapshot of all currently live reactive owners with
// age, cleanup counts/labels, direct child counts, and leak-suspect flags.
func OwnerLifetimes() []OwnerLifetimeInfo {
	nowMS := int64(NowMs())
	ownerLifeMu.Lock()
	if len(ownerLives) == 0 {
		ownerLifeMu.Unlock()
		return nil
	}
	childCounts := make(map[uint64]int, len(ownerLives))
	siblingCounts := make(map[uint64][]int, len(ownerLives))
	raw := make([]ownerLifetimeEntry, 0, len(ownerLives))
	for _, e := range ownerLives {
		cp := ownerLifetimeEntry{
			ownerID:      e.ownerID,
			parentID:     e.parentID,
			label:        e.label,
			createdAtMS:  e.createdAtMS,
			cleanupCount: e.cleanupCount,
		}
		if len(e.cleanupLabels) > 0 {
			cp.cleanupLabels = make([]string, len(e.cleanupLabels))
			copy(cp.cleanupLabels, e.cleanupLabels)
		}
		raw = append(raw, cp)
		if e.parentID != 0 {
			childCounts[e.parentID]++
			siblingCounts[e.parentID] = append(siblingCounts[e.parentID], e.cleanupCount)
		}
	}
	ownerLifeMu.Unlock()

	out := make([]OwnerLifetimeInfo, len(raw))
	for i, e := range raw {
		age := nowMS - e.createdAtMS
		if age < 0 {
			age = 0
		}
		out[i] = OwnerLifetimeInfo{
			OwnerID:       e.ownerID,
			ParentID:      e.parentID,
			Label:         e.label,
			CreatedAtMS:   e.createdAtMS,
			AgeMS:         age,
			CleanupCount:  e.cleanupCount,
			CleanupLabels: e.cleanupLabels,
			ChildCount:    childCounts[e.ownerID],
			LeakSuspect:   isCleanupLeakSuspect(e.cleanupCount, e.parentID, siblingCounts[e.parentID]),
		}
	}

	slices.SortFunc(out, func(a, b OwnerLifetimeInfo) int {
		if a.LeakSuspect != b.LeakSuspect {
			if a.LeakSuspect {
				return -1
			}
			return 1
		}
		if a.CleanupCount > b.CleanupCount {
			return -1
		}
		if a.CleanupCount < b.CleanupCount {
			return 1
		}
		if a.AgeMS > b.AgeMS {
			return -1
		}
		if a.AgeMS < b.AgeMS {
			return 1
		}
		if a.OwnerID < b.OwnerID {
			return -1
		}
		if a.OwnerID > b.OwnerID {
			return 1
		}
		return 0
	})
	return out
}

// ResetOwnerLifetimes clears all tracked owner lifetime entries.
func ResetOwnerLifetimes() {
	ownerLifeMu.Lock()
	clear(ownerLives)
	ownerLifeMu.Unlock()
}
