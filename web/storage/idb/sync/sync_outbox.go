package idbsync

import (
	"bytes"
	"context"
	"errors"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

type outboxReconcile[T any] struct {
	id        string
	seq       uint64
	drop      bool
	resolved  T
	updatedAt int64
}

func pushedDeleteIDs[T any](entries []outboxEntry[T]) map[string]struct{} {
	var ids map[string]struct{}
	for _, entry := range entries {
		if entry.mut.Kind == OpDelete && entry.mut.ID != "" {
			if ids == nil {
				ids = make(map[string]struct{})
			}
			ids[entry.mut.ID] = struct{}{}
		}
	}
	return ids
}

func (e *Engine[T]) recordMutation(m Mutation[T]) int {
	return e.recordMutationSeq(e.nextSeq(), m)
}

func (e *Engine[T]) nextSeq() uint64 {
	e.mu.Lock()
	e.seq++
	s := e.seq
	e.mu.Unlock()
	return s
}

func (e *Engine[T]) recordMutationSeq(seq uint64, m Mutation[T]) int {
	e.mu.Lock()
	entry := outboxEntry[T]{seq: seq, mut: m}
	if idx, exists := e.outboxIdx[m.ID]; exists {
		if seq >= e.outbox[idx].seq {
			e.outbox[idx] = entry
		}
	} else {
		e.outboxIdx[m.ID] = len(e.outbox)
		e.outbox = append(e.outbox, entry)
	}
	n := len(e.outbox)
	e.mu.Unlock()
	return n
}

func (e *Engine[T]) snapshotOutbox() []outboxEntry[T] {
	e.mu.Lock()
	if len(e.outbox) == 0 {
		e.mu.Unlock()
		return nil
	}
	snap := make([]outboxEntry[T], len(e.outbox))
	copy(snap, e.outbox)
	e.mu.Unlock()
	return snap
}

func (e *Engine[T]) clearPushed(pushed []outboxEntry[T]) int {
	pushedSeq := make(map[string]uint64, len(pushed))
	for _, entry := range pushed {
		pushedSeq[entry.mut.ID] = entry.seq
	}

	e.mu.Lock()
	kept := e.outbox[:0]
	newIdx := make(map[string]int, len(e.outbox))
	for _, entry := range e.outbox {
		if seq, ok := pushedSeq[entry.mut.ID]; ok && entry.seq <= seq {
			continue
		}
		newIdx[entry.mut.ID] = len(kept)
		kept = append(kept, entry)
	}
	clear(e.outbox[len(kept):])
	e.outbox = kept
	e.outboxIdx = newIdx
	n := len(e.outbox)
	e.mu.Unlock()
	return n
}

func (e *Engine[T]) reconcileOutbox(reconciles []outboxReconcile[T]) int {
	byID := make(map[string]outboxReconcile[T], len(reconciles))
	for _, rec := range reconciles {
		byID[rec.id] = rec
	}

	e.mu.Lock()
	kept := e.outbox[:0]
	newIdx := make(map[string]int, len(e.outbox))
	for _, entry := range e.outbox {
		if rec, ok := byID[entry.mut.ID]; ok && entry.seq == rec.seq {
			if rec.drop {
				continue
			}
			entry.mut.Value = rec.resolved
			entry.mut.UpdatedAt = rec.updatedAt
		}
		newIdx[entry.mut.ID] = len(kept)
		kept = append(kept, entry)
	}
	clear(e.outbox[len(kept):])
	e.outbox = kept
	e.outboxIdx = newIdx
	n := len(e.outbox)
	e.mu.Unlock()
	return n
}

func (e *Engine[T]) dirtyOutboxKeys() (puts map[string]uint64, deletes map[string]uint64) {
	e.mu.Lock()
	if len(e.outbox) == 0 {
		e.mu.Unlock()
		return nil, nil
	}
	puts = make(map[string]uint64, len(e.outbox))
	deletes = make(map[string]uint64)
	for _, entry := range e.outbox {
		if entry.mut.Kind == OpPut {
			puts[entry.mut.ID] = entry.seq
		} else if entry.mut.Kind == OpDelete {
			deletes[entry.mut.ID] = entry.seq
		}
	}
	e.mu.Unlock()
	return puts, deletes
}

func (e *Engine[T]) itemsEqual(a, b T) bool {
	if e.eq != nil {
		return e.eq(a, b)
	}
	ea, errA := e.encodeItem(a)
	eb, errB := e.encodeItem(b)
	if errA == nil && errB == nil {
		return bytes.Equal(ea, eb)
	}
	return false
}

func (e *Engine[T]) dataAndMetaStores() []string {
	if e.metaStore == "" || e.metaStore == e.store {
		return []string{e.store}
	}
	return []string{e.store, e.metaStore}
}

func (e *Engine[T]) metaPrefix() string {
	return "__fw_sync_meta__:" + strconv.Itoa(len(e.store)) + ":" + e.store + ":"
}

func (e *Engine[T]) cursorKey() string {
	return e.metaPrefix() + "cursor"
}

func (e *Engine[T]) outboxPrefix() string {
	return e.metaPrefix() + "outbox:"
}

func (e *Engine[T]) outboxKey(id string) string {
	return e.outboxPrefix() + id
}

const (
	outboxEntryVersion byte = 1
	outboxHeaderSize        = 1 + 1 + 8 + 8 + 4
)

func (e *Engine[T]) encodeOutboxEntry(entry outboxEntry[T]) ([]byte, error) {
	var valBytes []byte
	if entry.mut.Kind == OpPut {
		var err error
		valBytes, err = e.encodeItem(entry.mut.Value)
		if err != nil {
			return nil, err
		}
	}
	idLen := len(entry.mut.ID)
	buf := make([]byte, outboxHeaderSize+idLen+len(valBytes))
	buf[0] = outboxEntryVersion
	buf[1] = byte(entry.mut.Kind)
	putBEUint64(buf[2:10], entry.seq)
	putBEUint64(buf[10:18], uint64(entry.mut.UpdatedAt))
	putBEUint32(buf[18:22], uint32(idLen))
	copy(buf[22:22+idLen], entry.mut.ID)
	copy(buf[22+idLen:], valBytes)
	return buf, nil
}

func (e *Engine[T]) decodeOutboxEntry(raw []byte) (outboxEntry[T], error) {
	var zero outboxEntry[T]
	if len(raw) < outboxHeaderSize || raw[0] != outboxEntryVersion {
		return zero, errors.New("idb/sync: corrupt outbox entry")
	}
	kind := OpKind(raw[1])
	if kind != OpPut && kind != OpDelete {
		return zero, errors.New("idb/sync: corrupt outbox op kind")
	}
	seq := getBEUint64(raw[2:10])
	updatedAt := int64(getBEUint64(raw[10:18]))
	idLen := int(getBEUint32(raw[18:22]))
	// Guard against int overflow on 32-bit targets and untrusted header lengths.
	if idLen < 0 || idLen > len(raw)-outboxHeaderSize {
		return zero, errors.New("idb/sync: truncated outbox entry")
	}
	id := string(raw[22 : 22+idLen])
	var val T
	if kind == OpPut {
		var err error
		val, err = e.decodeItem(raw[22+idLen:])
		if err != nil {
			return zero, err
		}
	}
	return outboxEntry[T]{
		seq: seq,
		mut: Mutation[T]{
			Kind:      kind,
			ID:        id,
			Value:     val,
			UpdatedAt: updatedAt,
		},
	}, nil
}

func decodeOutboxSeq(raw []byte) (uint64, bool) {
	if len(raw) < outboxHeaderSize || raw[0] != outboxEntryVersion {
		return 0, false
	}
	return getBEUint64(raw[2:10]), true
}

func putBEUint64(b []byte, v uint64) {
	_ = b[7]
	b[0] = byte(v >> 56)
	b[1] = byte(v >> 48)
	b[2] = byte(v >> 40)
	b[3] = byte(v >> 32)
	b[4] = byte(v >> 24)
	b[5] = byte(v >> 16)
	b[6] = byte(v >> 8)
	b[7] = byte(v)
}

func getBEUint64(b []byte) uint64 {
	_ = b[7]
	return uint64(b[7]) | uint64(b[6])<<8 | uint64(b[5])<<16 | uint64(b[4])<<24 |
		uint64(b[3])<<32 | uint64(b[2])<<40 | uint64(b[1])<<48 | uint64(b[0])<<56
}

func putBEUint32(b []byte, v uint32) {
	_ = b[3]
	b[0] = byte(v >> 24)
	b[1] = byte(v >> 16)
	b[2] = byte(v >> 8)
	b[3] = byte(v)
}

func getBEUint32(b []byte) uint32 {
	_ = b[3]
	return uint32(b[3]) | uint32(b[2])<<8 | uint32(b[1])<<16 | uint32(b[0])<<24
}

func (e *Engine[T]) deletePersistedOutbox(ctx context.Context, pushed []outboxEntry[T]) error {
	pushedByKey := make(map[string]uint64, len(pushed))
	for _, entry := range pushed {
		pushedByKey[e.outboxKey(entry.mut.ID)] = entry.seq
	}
	return e.db.WriteTx(ctx, []string{e.metaStore}, func(tx *idb.Tx) error {
		kf := idb.AllKeys(tx, e.metaStore)
		idb.Then(tx, kf, func(keys []string) error {
			for _, k := range keys {
				pushedSeq, ok := pushedByKey[k]
				if !ok {
					continue
				}
				key := k
				maxSeq := pushedSeq
				gf := idb.TxGet[[]byte](tx, e.metaStore, key)
				idb.Then(tx, gf, func(raw []byte) error {
					if storedSeq, valid := decodeOutboxSeq(raw); !valid || storedSeq <= maxSeq {
						df := idb.TxDelete(tx, e.metaStore, key)
						idb.Then(tx, df, func(_ struct{}) error { return nil })
					}
					return nil
				})
			}
			return nil
		})
		return nil
	})
}
