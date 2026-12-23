package rx

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// keyedRowCore holds the type-independent index, exposure, and generation state
// of a keyedRow so index-syncing and row-update helpers compile once.
type keyedRowCore struct {
	index         *Signal[int] // allocated lazily only if Index.Get(tracked) is called
	indexVal      atomicInt64
	exposed       atomicBool // true once any tracked read or handle observed this row
	handleExposed atomicBool // true once RowRead/RowsSnapshot handed out direct Read handles
	// generation counts removals of this row. UpdateKey captures it under l.mu and
	// rechecks it before writing, so a row removed (and maybe pooled and reused) while
	// the user callback ran is never written again. Bumped only by recycleRowLocked.
	generation atomicUint64
}

//go:noinline
func (rc *keyedRowCore) setIndexIfChanged(idx int) *Signal[int] {
	if int(rc.indexVal.Load()) == idx {
		return nil
	}
	rc.indexVal.Store(int64(idx))
	return rc.index
}

//go:noinline
func (rc *keyedRowCore) getIndex(mu *rwMutex, t *Track) int {
	if t == nil || t == &untrackedSentinel || t.untracked {
		validateTrack(t)
		return int(rc.indexVal.Load())
	}
	mu.Lock()
	sig := rc.index
	if sig == nil {
		sig = New(int(rc.indexVal.Load()))
		rc.index = sig
	}
	mu.Unlock()
	return sig.Get(t)
}

// keyedRow locking protocol: l.mu protects row identity (key, list, index
// pointer, pool membership) and the payload of rows that may be recycled.
// A row that has not been exposed can be zeroed and handed to a different key as
// soon as l.mu is write-locked, so every reader of an unexposed row MUST look it
// up and copy its value (or index) before releasing l.mu. Rows that escaped the
// lock (exposed/handleExposed) are never reused, so their holders may keep
// reading through the signal's own mutex.
type keyedRow[K comparable, T any] struct {
	keyedRowCore
	list *KeyedList[K, T]
	val  Signal[T] // embedded inline: 0 extra heap alloc per row!
	key  K
}

// keyedRowIndex is a zero-allocation pointer-receiver Read[int] view of keyedRow.
type keyedRowIndex[K comparable, T any] keyedRow[K, T]

func (r *keyedRowIndex[K, T]) Get(t *Track) int {
	return r.keyedRowCore.getIndex(&r.list.mu, t)
}

func (r *keyedRowIndex[K, T]) Peek() int {
	return int(r.indexVal.Load())
}

type indexSync struct {
	row *keyedRowCore
	sig *Signal[int]
}

//go:noinline
func syncIndexSig(r *keyedRowCore, sig *Signal[int]) {
	checkMemoWrite()

	sig.mu.Lock()
	next := int(r.indexVal.Load())
	if sig.eq(sig.val, next) {
		sig.mu.Unlock()
		return
	}
	sig.val = next
	sig.ver.Add(1)
	notifyAfterSet(&sig.mu, sig.subsHead, sig.devKey)
}

//go:noinline
func syncIndexSigs(syncs []indexSync) {
	for _, s := range syncs {
		syncIndexSig(s.row, s.sig)
	}
}

// KeyedRow is an immutable snapshot of a row's key and reactive item/index readers
// used by list renderers such as h.For.
type KeyedRow[K comparable, T any] struct {
	Key   K
	Item  Read[T]
	Index Read[int]
}

type keyedListOp uint8

const (
	keyedListOpUpdate keyedListOp = iota + 1 // UpdateKey or same-key Set
	keyedListOpRemove                        // RemoveKey
	keyedListOpAppend                        // Append
	keyedListOpReset                         // SetAll, Clear, Prepend, InsertAt, MoveKey, Swap, key-changing Set
)

type keyedListEvent[K comparable] struct {
	op  keyedListOp
	key K
}

type keyedListHook[K comparable] struct {
	id uint64
	fn func(keyedListEvent[K])
}

// derivedHookList is parameterized only by K (not T), so all KeyedLists that share
// a key type share one compiled copy of add/remove/emit.
type derivedHookList[K comparable] struct {
	hooks []keyedListHook[K]
}

//go:noinline
func (d *derivedHookList[K]) add(c *keyedListCore, fn func(keyedListEvent[K])) func() {
	c.mu.Lock()
	c.nextHookID++
	id := c.nextHookID
	d.hooks = append(d.hooks, keyedListHook[K]{id: id, fn: fn})
	c.hasHooks.Store(true)
	c.mu.Unlock()
	return func() {
		d.remove(c, id)
	}
}

//go:noinline
func (d *derivedHookList[K]) remove(c *keyedListCore, id uint64) {
	c.mu.Lock()
	for i, h := range d.hooks {
		if h.id == id {
			copy(d.hooks[i:], d.hooks[i+1:])
			d.hooks[len(d.hooks)-1] = keyedListHook[K]{}
			d.hooks = d.hooks[:len(d.hooks)-1]
			break
		}
	}
	c.hasHooks.Store(len(d.hooks) > 0)
	c.mu.Unlock()
}

//go:noinline
func (d *derivedHookList[K]) emit(c *keyedListCore, ev keyedListEvent[K]) {
	if !c.hasHooks.Load() {
		return
	}
	c.mu.RLock()
	n := len(d.hooks)
	if n == 0 {
		c.mu.RUnlock()
		return
	}
	if n == 1 {
		fn := d.hooks[0].fn
		c.mu.RUnlock()
		fn(ev)
		return
	}
	var stack [4]func(keyedListEvent[K])
	fns := stack[:0]
	for _, h := range d.hooks {
		fns = append(fns, h.fn)
	}
	c.mu.RUnlock()
	for _, fn := range fns {
		fn(ev)
	}
}

type keyedRowUpdate[K comparable, T any] struct {
	row *keyedRow[K, T]
	// gen is row.generation captured under l.mu when the update was collected. The
	// apply phase runs after l.mu is released, so it writes only if the row is still live.
	gen    uint64
	val    T
	hasVal bool
	idxSig *Signal[int]
}

func (l *KeyedList[K, T]) addDerivedHook(fn func(keyedListEvent[K])) func() {
	return l.derivedHooks.add(&l.keyedListCore, fn)
}

func (l *KeyedList[K, T]) emitDerived(ev keyedListEvent[K]) {
	if !l.hasHooks.Load() {
		return
	}
	l.derivedHooks.emit(&l.keyedListCore, ev)
}

// sortedNeighborCheck checks whether key k exists in l and whether item remains
// in sorted order relative to its immediate neighbors according to cmp.
// When cmp is nil, an existing key is always considered in order.
func (l *KeyedList[K, T]) sortedNeighborCheck(k K, item T, cmp func(a, b T) int) (idx int, inList bool, inOrder bool) {
	l.mu.RLock()
	idx, ok := l.byKey[k]
	if !ok {
		l.mu.RUnlock()
		return -1, false, false
	}
	if cmp == nil {
		l.mu.RUnlock()
		return idx, true, true
	}
	n := len(l.rows)
	prevOK := idx == 0 || cmp(l.rows[idx-1].val.Peek(), item) <= 0
	nextOK := idx == n-1 || cmp(item, l.rows[idx+1].val.Peek()) <= 0
	l.mu.RUnlock()
	return idx, true, prevOK && nextOK
}

// findSortedInsertPos returns the upper-bound insertion index for item in a list
// sorted by cmp. When excludeIdx >= 0, that element is treated as logically removed,
// returning the target index suitable for MoveKey.
func (l *KeyedList[K, T]) findSortedInsertPos(cmp func(a, b T) int, item T, excludeIdx int) int {
	l.mu.RLock()
	n := len(l.rows)
	hi := n
	if excludeIdx >= 0 && excludeIdx < n {
		hi = n - 1
	}
	lo := 0
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		phys := mid
		if excludeIdx >= 0 && mid >= excludeIdx {
			phys = mid + 1
		}
		if cmp(l.rows[phys].val.Peek(), item) <= 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	l.mu.RUnlock()
	return lo
}

// srcSnapRow is a private copy of one row's key and value taken by snapshotRows.
// Derived rebuilds filter, sort and copy from these copies and never from *keyedRow:
// a row that leaves the source list can be zeroed and pooled for another key as soon
// as the source lock is released, so a pointer read after that point races with reuse.
type srcSnapRow[K comparable, T any] struct {
	key K
	val T
}

// snapshotRows copies every row's key and value into dst (reusing dst's backing array
// when capacity suffices). It holds valWriteMu exclusively, which excludes setRowVal
// and UpdateKey writers, and l.mu shared, which excludes recycling and reuse of rows
// (both happen under l.mu for writing). Filter, Compare and other user code run only
// after the locks are released, against the copies. The copy is O(N) per rebuild.
func (l *KeyedList[K, T]) snapshotRows(dst []srcSnapRow[K, T]) ([]srcSnapRow[K, T], uint64) {
	l.valWriteMu.Lock()
	l.mu.RLock()
	ver := l.orderVer
	n := len(l.rows)
	oldLen := len(dst)
	if cap(dst) < n {
		dst = make([]srcSnapRow[K, T], n)
		oldLen = 0
	} else {
		dst = dst[:n]
	}
	for i, r := range l.rows {
		dst[i] = srcSnapRow[K, T]{key: r.key, val: r.val.val}
	}
	l.mu.RUnlock()
	l.valWriteMu.Unlock()
	if oldLen > n {
		clear(dst[n:oldLen])
	}
	return dst, ver
}

// setRowValIfGen writes next into r only while r is still the row generation gen
// was captured from under l.mu. A caller that releases l.mu between looking up r and
// writing it must use this form: a concurrent removal may already have pooled r for a
// different key. It reports false, and writes nothing, when r was removed.
func (l *KeyedList[K, T]) setRowValIfGen(r *keyedRow[K, T], gen uint64, next T) bool {
	return l.storeRowVal(r, gen, false, next)
}

// applyRowVal and applyRowValForce write an update collected under l.mu by a bulk or
// reconcile operation. They run after l.mu is released, so a row removed in between is
// skipped: its removal already settled the key, and the row may be pooled for reuse.
// applyRowVal skips the write when next equals the stored value; applyRowValForce
// always writes and notifies, as reconcile needs when its own predicate found a change.
func (l *KeyedList[K, T]) applyRowVal(u keyedRowUpdate[K, T]) {
	_ = l.storeRowVal(u.row, u.gen, false, u.val)
}

func (l *KeyedList[K, T]) applyRowValForce(u keyedRowUpdate[K, T]) {
	_ = l.storeRowVal(u.row, u.gen, true, u.val)
}

// notifyAfterRowValSet releases sigMu and valWriteMu (held by the caller with
// the new row value already stored) and notifies subscribers linked from head.
// Kept non-generic so every KeyedList type shares one copy.
//
//go:noinline
func notifyAfterRowValSet(valWriteMu, sigMu *rwMutex, head *depEdge, devKey string) {
	if head == nil {
		sigMu.Unlock()
		valWriteMu.RUnlock()
		if devhook.Enabled && devKey != "" {
			devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: devKey})
		}
		return
	}
	if head.nextSub == nil {
		c := head.comp
		sigMu.Unlock()
		valWriteMu.RUnlock()
		if devhook.Enabled && devKey != "" {
			devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: devKey})
		}
		notifySingleSub(c)
		return
	}
	var stackSubs [8]*compNode
	subs := stackSubs[:0]
	for e := head; e != nil; e = e.nextSub {
		subs = append(subs, e.comp)
	}
	sigMu.Unlock()
	valWriteMu.RUnlock()
	if devhook.Enabled && devKey != "" {
		devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: devKey})
	}
	notifySubscribers(subs)
}

// storeRowVal is the shared writer. It verifies the generation under r.val.mu, the same
// protocol UpdateKey uses, and reports false without writing when r was removed. When
// skipEq is set the value is written even if it equals the stored one. Subscribers are
// notified after every lock is released.
//
//go:noinline
func (l *KeyedList[K, T]) storeRowVal(r *keyedRow[K, T], gen uint64, skipEq bool, next T) bool {
	checkMemoWrite()

	l.valWriteMu.RLock()
	r.val.mu.Lock()
	if r.generation.Load() != gen {
		r.val.mu.Unlock()
		l.valWriteMu.RUnlock()
		return false
	}
	if !skipEq && r.val.eq(r.val.val, next) {
		r.val.mu.Unlock()
		l.valWriteMu.RUnlock()
		return true
	}
	r.val.val = next
	r.val.ver.Add(1)
	notifyAfterRowValSet(&l.valWriteMu, &r.val.mu, r.val.subsHead, r.val.devKey)
	return true
}

func (l *KeyedList[K, T]) bumpContent() {
	l.mu.Lock()
	l.contentVer++
	v := l.contentVer
	l.mu.Unlock()
	l.contentSig.setChecked(v)
}

const maxUpdatesScratchCap = 4096

// recycleRowLocked returns an unexposed, subscriber-free row to l.rowPool with its
// payload zeroed so no references leak. Any row ever exposed via RowRead, RowsSnapshot,
// or tracked At/Get/IndexOf is never recycled so disposed/evicted rows can never be
// resurrected with stale owners or signal subscribers.
//
// The pooled path writes r.val.val without r.val.mu: it is safe only because the
// caller holds l.mu for writing and no reader can hold an unexposed row past l.mu
// (see keyedRow). Do not add lookups that read r.val after l.mu.RUnlock.
func (l *KeyedList[K, T]) recycleRowLocked(r *keyedRow[K, T]) {
	if r == nil {
		return
	}
	r.generation.Add(1)
	if r.exposed.Load() || r.index != nil || r.val.subsHead != nil {
		// Never recycle an exposed row. If no direct Read handle was handed out
		// (tracked At/Get/IndexOf only), clear the payload and lazy index pointer
		// so a shared backing slab cannot retain evicted user payloads or index signals.
		if !r.handleExposed.Load() {
			var zeroT T
			r.val.mu.Lock()
			r.val.val = zeroT
			r.val.mu.Unlock()
			r.index = nil
		}
		return
	}
	var zeroK K
	var zeroT T
	r.list = nil
	r.key = zeroK
	r.val.val = zeroT
	r.val.ver.Store(0)
	r.val.devKey = ""
	r.indexVal.Store(0)
	l.rowPool = append(l.rowPool, r)
}

// recycleRowLazyLocked parks an unexposed, subscriber-free row in l.rowPool without
// eagerly zeroing r.val.val. Used only when source.ContentVersion is unchanged (so
// every evicted value is already live in source); fields are overwritten on reuse or
// scrubbed on the first source mutation via scrubRowPool, and dropped on releasePool.
func (l *KeyedList[K, T]) recycleRowLazyLocked(r *keyedRow[K, T]) {
	if r == nil {
		return
	}
	if r.exposed.Load() || r.index != nil || r.val.subsHead != nil {
		if !r.handleExposed.Load() {
			var zeroT T
			r.val.mu.Lock()
			r.val.val = zeroT
			r.val.mu.Unlock()
			r.index = nil
		}
		return
	}
	l.rowPool = append(l.rowPool, r)
	l.poolDirty = true
}

// evictSliceLocked recycles all non-nil rows in slice into l.rowPool and clears slice.
// Uses bulk append without per-row zeroing when valuesUnchanged && !anyExposed.
func (l *KeyedList[K, T]) evictSliceLocked(rows []*keyedRow[K, T], countHint int, valuesUnchanged bool) {
	if len(rows) == 0 {
		return
	}
	if need := len(l.rowPool) + countHint; cap(l.rowPool) < need {
		grown := make([]*keyedRow[K, T], len(l.rowPool), need)
		copy(grown, l.rowPool)
		l.rowPool = grown
	}
	if valuesUnchanged && !l.anyExposed.Load() && countHint == len(rows) {
		l.rowPool = append(l.rowPool, rows...)
		l.poolDirty = true
		clear(rows)
		return
	}
	if valuesUnchanged {
		for i, r := range rows {
			if r != nil {
				l.recycleRowLazyLocked(r)
				rows[i] = nil
			}
		}
		return
	}
	for i, r := range rows {
		if r != nil {
			l.recycleRowLocked(r)
			rows[i] = nil
		}
	}
}

// scrubRowPool zeroes retained payloads on lazily-pooled rows so no evicted user
// value can outlive a source mutation or deletion. O(1) no-op when poolDirty is false.
func (l *KeyedList[K, T]) scrubRowPool() {
	l.mu.Lock()
	if !l.poolDirty {
		l.mu.Unlock()
		return
	}
	var zeroK K
	var zeroT T
	for _, r := range l.rowPool {
		r.list = nil
		r.key = zeroK
		r.val.val = zeroT
		r.val.ver.Store(0)
		r.val.devKey = ""
		r.indexVal.Store(0)
	}
	l.poolDirty = false
	l.mu.Unlock()
}

func (l *KeyedList[K, T]) takeUpdatesScratchLocked() []keyedRowUpdate[K, T] {
	u := l.updatesScratch
	l.updatesScratch = nil
	return u[:0]
}

func (l *KeyedList[K, T]) putUpdatesScratch(updates []keyedRowUpdate[K, T]) {
	if len(updates) > 0 {
		clear(updates)
	}
	if cap(updates) == 0 || cap(updates) > maxUpdatesScratchCap {
		return
	}
	updates = updates[:0]
	l.mu.Lock()
	if cap(updates) > cap(l.updatesScratch) {
		l.updatesScratch = updates
	}
	l.mu.Unlock()
}

// releasePool frees pooled row structs and transient scratch buffers so disposed
// derived lists retain zero idle memory.
func (l *KeyedList[K, T]) releasePool() {
	l.mu.Lock()
	if len(l.rowPool) > 0 {
		clear(l.rowPool)
		l.rowPool = nil
	}
	l.poolDirty = false
	if len(l.updatesScratch) > 0 {
		clear(l.updatesScratch)
		l.updatesScratch = nil
	}
	l.releaseKeyScratchLocked()
	l.mu.Unlock()
	l.updateBuf.Swap(nil)
}
