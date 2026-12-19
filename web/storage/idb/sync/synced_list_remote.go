package idbsync

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

// Wire protocol:
//   - Legacy v1: "SL:<op>", senderID, payloads... (accepted for backwards compatibility)
//   - Tombstone-aware v2: "SL2:<op>", senderID, hlcString, payloads... (emitted by SyncedList)
func (s *SyncedList[K, T]) onMessage(data []byte) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return
	}
	fields, ok := decodeFields(data)
	if !ok || len(fields) < 2 {
		return
	}
	// Suppress self-originated echoes even on transports that echo to sender.
	if fields[1] == s.senderID {
		return
	}

	op := fields[0]
	var (
		ts         HLC
		hasTS      bool
		payloadIdx = 2
	)
	switch op {
	case "SL2:put", "SL2:putm", "SL2:del", "SL2:delm", "SL2:repl":
		if len(fields) < 3 {
			return
		}
		parsed, ok := ParseHLC(fields[2])
		if !ok {
			return
		}
		ts = parsed
		hasTS = true
		payloadIdx = 3
		s.clock.Receive(ts)
	}

	switch op {
	case "SL:put", "SL2:put":
		if len(fields) <= payloadIdx {
			return
		}
		item, err := decodeSyncedItem(s.codec, []byte(fields[payloadIdx]))
		if err != nil {
			s.errSig.Set(err)
			return
		}
		s.applyRemotePut(item, ts, hasTS)
	case "SL:putm", "SL2:putm":
		items := make([]T, 0, len(fields)-payloadIdx)
		for _, raw := range fields[payloadIdx:] {
			item, err := decodeSyncedItem(s.codec, []byte(raw))
			if err != nil {
				s.errSig.Set(err)
				return
			}
			items = append(items, item)
		}
		s.applyRemotePutMany(items, ts, hasTS)
	case "SL:del", "SL2:del":
		if len(fields) <= payloadIdx {
			return
		}
		key, err := s.decodeKey(fields[payloadIdx])
		if err != nil {
			s.errSig.Set(err)
			return
		}
		s.applyRemoteDelete(key, ts, hasTS)
	case "SL:delm", "SL2:delm":
		keys := make([]K, 0, len(fields)-payloadIdx)
		for _, raw := range fields[payloadIdx:] {
			key, err := s.decodeKey(raw)
			if err != nil {
				s.errSig.Set(err)
				return
			}
			keys = append(keys, key)
		}
		s.applyRemoteDeleteMany(keys, ts, hasTS)
	case "SL:repl", "SL2:repl":
		items := make([]T, 0, len(fields)-payloadIdx)
		for _, raw := range fields[payloadIdx:] {
			item, err := decodeSyncedItem(s.codec, []byte(raw))
			if err != nil {
				s.errSig.Set(err)
				return
			}
			items = append(items, item)
		}
		s.applyRemoteReplace(items, ts, hasTS)
	}
}

func (s *SyncedList[K, T]) allowRemotePutLocked(key K, ts HLC, hasTS bool) bool {
	if tomb, hasTomb := s.tombstones[key]; hasTomb {
		if !hasTS || compareHLCCausal(ts, tomb) <= 0 {
			return false
		}
	}
	if hasTS {
		if cur, hasVer := s.versions[key]; !hasVer || ts.After(cur) {
			s.versions[key] = ts
		}
	}
	return true
}

func (s *SyncedList[K, T]) allowRemoteDeleteLocked(key K, ts HLC, hasTS bool) bool {
	effectiveTS := ts
	if !hasTS {
		effectiveTS = s.clock.Now()
	}
	if prev, hasTomb := s.tombstones[key]; !hasTomb || effectiveTS.After(prev) {
		s.tombstones[key] = effectiveTS
	}
	if hasTS {
		if ver, hasVer := s.versions[key]; hasVer && compareHLCCausal(ts, ver) < 0 {
			return false
		}
	}
	delete(s.versions, key)
	return true
}

func (s *SyncedList[K, T]) applyRemotePut(remote T, ts HLC, hasTS bool) {
	key := s.keyFn(remote)
	s.mu.Lock()
	allow := s.allowRemotePutLocked(key, ts, hasTS)
	s.mu.Unlock()
	if !allow {
		return
	}

	resolved := remote
	if local, exists := s.list.Peek(key); exists {
		resolved = s.onConflict(local, remote)
	}
	s.upsertLocalList(key, resolved)
	storeKey := s.encodeKey(key)
	s.queue.Enqueue(func(qctx context.Context) error {
		return idb.Put[T](qctx, s.db, s.store, storeKey, resolved, s.codecs...)
	})
}

func (s *SyncedList[K, T]) applyRemotePutMany(remotes []T, ts HLC, hasTS bool) {
	if len(remotes) == 0 {
		return
	}
	allowed := make([]T, 0, len(remotes))
	s.mu.Lock()
	for _, remote := range remotes {
		if s.allowRemotePutLocked(s.keyFn(remote), ts, hasTS) {
			allowed = append(allowed, remote)
		}
	}
	s.mu.Unlock()
	if len(allowed) == 0 {
		return
	}

	resolved := make([]T, len(allowed))
	for i, remote := range allowed {
		key := s.keyFn(remote)
		if local, exists := s.list.Peek(key); exists {
			resolved[i] = s.onConflict(local, remote)
		} else {
			resolved[i] = remote
		}
	}
	s.upsertManyLocalList(resolved)
	s.queue.Enqueue(func(qctx context.Context) error {
		return s.db.WriteTx(qctx, []string{s.store}, func(tx *idb.Tx) error {
			for _, item := range resolved {
				f := idb.TxPut[T](tx, s.store, s.encodeKey(s.keyFn(item)), item, s.codecs...)
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			return nil
		})
	})
}

func (s *SyncedList[K, T]) applyRemoteDelete(key K, ts HLC, hasTS bool) {
	s.mu.Lock()
	allow := s.allowRemoteDeleteLocked(key, ts, hasTS)
	s.mu.Unlock()
	if !allow {
		return
	}

	s.list.RemoveKey(key)
	storeKey := s.encodeKey(key)
	s.queue.Enqueue(func(qctx context.Context) error {
		return idb.Delete(qctx, s.db, s.store, storeKey)
	})
}

func (s *SyncedList[K, T]) applyRemoteDeleteMany(keys []K, ts HLC, hasTS bool) {
	if len(keys) == 0 {
		return
	}
	effectiveKeys := make([]K, 0, len(keys))
	s.mu.Lock()
	for _, k := range keys {
		if s.allowRemoteDeleteLocked(k, ts, hasTS) {
			effectiveKeys = append(effectiveKeys, k)
		}
	}
	s.mu.Unlock()
	if len(effectiveKeys) == 0 {
		return
	}

	removeSet := make(map[K]struct{}, len(effectiveKeys))
	for _, k := range effectiveKeys {
		removeSet[k] = struct{}{}
	}
	current := s.list.PeekAll()
	next := make([]T, 0, len(current))
	for _, item := range current {
		if _, drop := removeSet[s.keyFn(item)]; !drop {
			next = append(next, item)
		}
	}
	s.list.SetAll(next)
	s.queue.Enqueue(func(qctx context.Context) error {
		return s.db.WriteTx(qctx, []string{s.store}, func(tx *idb.Tx) error {
			for _, k := range effectiveKeys {
				f := idb.TxDelete(tx, s.store, s.encodeKey(k))
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			return nil
		})
	})
}

func (s *SyncedList[K, T]) applyRemoteReplace(remotes []T, ts HLC, hasTS bool) {
	current := s.list.PeekAll()
	nextKeys := make(map[K]struct{}, len(remotes))
	allowedRemotes := make([]T, 0, len(remotes))
	var removedKeys []K
	keptLocal := make([]T, 0)

	s.mu.Lock()
	for _, remote := range remotes {
		key := s.keyFn(remote)
		nextKeys[key] = struct{}{}
		if s.allowRemotePutLocked(key, ts, hasTS) {
			allowedRemotes = append(allowedRemotes, remote)
		}
	}
	for _, item := range current {
		k := s.keyFn(item)
		if _, inRemote := nextKeys[k]; !inRemote {
			if s.allowRemoteDeleteLocked(k, ts, hasTS) {
				removedKeys = append(removedKeys, k)
			} else {
				keptLocal = append(keptLocal, item)
			}
		}
	}
	s.mu.Unlock()

	resolvedRemotes := make([]T, 0, len(allowedRemotes))
	for _, remote := range allowedRemotes {
		key := s.keyFn(remote)
		if local, exists := s.list.Peek(key); exists {
			resolvedRemotes = append(resolvedRemotes, s.onConflict(local, remote))
		} else {
			resolvedRemotes = append(resolvedRemotes, remote)
		}
	}
	resolved := make([]T, 0, len(resolvedRemotes)+len(keptLocal))
	resolved = append(resolved, resolvedRemotes...)
	resolved = append(resolved, keptLocal...)

	s.sortItems(resolved)
	s.list.SetAll(resolved)
	s.queue.Enqueue(func(qctx context.Context) error {
		return s.db.WriteTx(qctx, []string{s.store}, func(tx *idb.Tx) error {
			for _, k := range removedKeys {
				f := idb.TxDelete(tx, s.store, s.encodeKey(k))
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			for _, item := range resolvedRemotes {
				f := idb.TxPut[T](tx, s.store, s.encodeKey(s.keyFn(item)), item, s.codecs...)
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			return nil
		})
	})
}
