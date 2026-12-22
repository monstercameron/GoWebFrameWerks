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
