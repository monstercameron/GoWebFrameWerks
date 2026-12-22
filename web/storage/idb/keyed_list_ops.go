package idb

type pendingOp[T any] struct {
	seq           uint64
	insertSeq     uint64
	deleted       bool
	item          T
	prevItem      T
	hadPrev       bool
	prevCommitSeq uint64
}

type lessSorter[T any] struct {
	items []T
	less  func(a, b T) bool
}

func (s *lessSorter[T]) Len() int           { return len(s.items) }
func (s *lessSorter[T]) Less(i, j int) bool { return s.less(s.items[i], s.items[j]) }
func (s *lessSorter[T]) Swap(i, j int)      { s.items[i], s.items[j] = s.items[j], s.items[i] }

type pendingSeqSorter[T any] []pendingOp[T]

func (s pendingSeqSorter[T]) Len() int           { return len(s) }
func (s pendingSeqSorter[T]) Less(i, j int) bool { return s[i].insertSeq < s[j].insertSeq }
func (s pendingSeqSorter[T]) Swap(i, j int)      { s[i], s[j] = s[j], s[i] }

type listOpKind uint8

const (
	listOpPut listOpKind = iota
	listOpDelete
	listOpPutMany
	listOpDeleteMany
	listOpRollbackBatch
	listOpReplaceAll
)

type listOp[K comparable, T any] struct {
	kind  listOpKind
	key   K
	item  T
	keys  []K
	items []T

	// Pre-populated when already built during batch deduplication, or lazily
	// populated under core.mu when a concurrent/re-entrant mutation inspects
	// in-flight listOps while core.publishing is true.
	keySet  map[K]struct{}
	itemIdx map[K]int
}

func (op *listOp[K, T]) hasKey(key K) bool {
	if len(op.keys) == 0 {
		return false
	}
	if len(op.keys) == 1 {
		return op.keys[0] == key
	}
	if op.keySet == nil {
		op.keySet = buildKeySet(op.keys)
	}
	_, ok := op.keySet[key]
	return ok
}

func (op *listOp[K, T]) findItem(key K, keyFn func(T) K) (T, bool) {
	var zero T
	if len(op.items) == 0 {
		return zero, false
	}
	if op.itemIdx == nil {
		op.itemIdx = buildItemIndex(op.items, keyFn)
	}
	if idx, ok := op.itemIdx[key]; ok {
		return op.items[idx], true
	}
	return zero, false
}

func (op *listOp[K, T]) lookup(key K, keyFn func(T) K) (T, bool, bool) {
	var zero T
	switch op.kind {
	case listOpPut:
		if op.key == key {
			return op.item, true, true
		}
	case listOpDelete:
		if op.key == key {
			return zero, false, true
		}
	case listOpPutMany:
		if item, ok := op.findItem(key, keyFn); ok {
			return item, true, true
		}
	case listOpDeleteMany:
		if op.hasKey(key) {
			return zero, false, true
		}
	case listOpRollbackBatch:
		if op.hasKey(key) {
			return zero, false, true
		}
		if item, ok := op.findItem(key, keyFn); ok {
			return item, true, true
		}
	case listOpReplaceAll:
		if item, ok := op.findItem(key, keyFn); ok {
			return item, true, true
		}
		return zero, false, true
	}
	return zero, false, false
}

func buildKeySet[K comparable](keys []K) map[K]struct{} {
	set := make(map[K]struct{}, len(keys))
	for _, k := range keys {
		set[k] = struct{}{}
	}
	return set
}

func buildItemIndex[K comparable, T any](items []T, keyFn func(T) K) map[K]int {
	idx := make(map[K]int, len(items))
	for i, item := range items {
		idx[keyFn(item)] = i
	}
	return idx
}
