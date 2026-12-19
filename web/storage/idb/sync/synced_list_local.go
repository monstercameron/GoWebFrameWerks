package idbsync

import (
	"slices"
)

// compareHLCCausal compares the causal (WallMs, Logical) components of two HLCs
// without the NodeID tie-breaker so delete-vs-put ties break deterministically in
// favor of delete across all peers regardless of senderID ordering.
func compareHLCCausal(a, b HLC) int {
	if a.WallMs < b.WallMs {
		return -1
	}
	if a.WallMs > b.WallMs {
		return 1
	}
	if a.Logical < b.Logical {
		return -1
	}
	if a.Logical > b.Logical {
		return 1
	}
	return 0
}

func (s *SyncedList[K, T]) recordLocalPut(key K) HLC {
	ts := s.clock.Now()
	s.mu.Lock()
	s.versions[key] = ts
	s.mu.Unlock()
	return ts
}

func (s *SyncedList[K, T]) recordLocalPutMany(items []T) HLC {
	ts := s.clock.Now()
	s.mu.Lock()
	for _, item := range items {
		s.versions[s.keyFn(item)] = ts
	}
	s.mu.Unlock()
	return ts
}

func (s *SyncedList[K, T]) recordLocalDelete(key K) HLC {
	ts := s.clock.Now()
	s.mu.Lock()
	s.tombstones[key] = ts
	delete(s.versions, key)
	s.mu.Unlock()
	return ts
}

func (s *SyncedList[K, T]) recordLocalDeleteMany(keys []K) HLC {
	ts := s.clock.Now()
	s.mu.Lock()
	for _, k := range keys {
		s.tombstones[k] = ts
		delete(s.versions, k)
	}
	s.mu.Unlock()
	return ts
}

func (s *SyncedList[K, T]) recordLocalReplace(prevItems, nextItems []T) HLC {
	ts := s.clock.Now()
	nextKeys := make(map[K]struct{}, len(nextItems))
	for _, item := range nextItems {
		nextKeys[s.keyFn(item)] = struct{}{}
	}
	s.mu.Lock()
	for _, item := range prevItems {
		k := s.keyFn(item)
		if _, keep := nextKeys[k]; !keep {
			s.tombstones[k] = ts
			delete(s.versions, k)
		}
	}
	for k := range s.versions {
		if _, keep := nextKeys[k]; !keep {
			s.tombstones[k] = ts
			delete(s.versions, k)
		}
	}
	for k := range nextKeys {
		s.versions[k] = ts
	}
	s.mu.Unlock()
	return ts
}

func (s *SyncedList[K, T]) upsertLocalList(key K, item T) {
	if s.less == nil {
		if !s.list.UpdateKey(key, func(cur *T) { *cur = item }) {
			s.list.Append(item)
		}
		return
	}
	items := s.list.PeekAll()
	replaced := false
	for i := range items {
		if s.keyFn(items[i]) == key {
			items[i] = item
			replaced = true
			break
		}
	}
	if !replaced {
		items = append(items, item)
	}
	s.sortItems(items)
	s.list.SetAll(items)
}

func (s *SyncedList[K, T]) upsertManyLocalList(updates []T) {
	items := s.list.PeekAll()
	idxByKey := make(map[K]int, len(items)+len(updates))
	for i := range items {
		idxByKey[s.keyFn(items[i])] = i
	}
	for _, u := range updates {
		k := s.keyFn(u)
		if idx, exists := idxByKey[k]; exists {
			items[idx] = u
		} else {
			idxByKey[k] = len(items)
			items = append(items, u)
		}
	}
	s.sortItems(items)
	s.list.SetAll(items)
}

func (s *SyncedList[K, T]) sortItems(items []T) {
	if s.less == nil || len(items) < 2 {
		return
	}
	less := s.less
	slices.SortStableFunc(items, func(a, b T) int {
		if less(a, b) {
			return -1
		}
		if less(b, a) {
			return 1
		}
		return 0
	})
}
