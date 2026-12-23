package rx

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// Writable is a read-write reactive value source implemented by *Signal[T],
// *Store[T], *FieldSignal[T], *KeyedFieldSignal[T], and compatible wrappers.
type Writable[T any] interface {
	Read[T]
	Set(v T)
}

var (
	_ Writable[int] = (*Signal[int])(nil)
	_ Writable[int] = (*Store[int])(nil)
	_ Writable[int] = (*FieldSignal[int])(nil)
	_ Writable[int] = (*KeyedFieldSignal[int])(nil)
)

// Lens is a compile-time checked, zero-reflection accessor and mutator for
// field F within record T.
type Lens[T, F any] struct {
	get func(T) F
	set func(*T, F)
}

// NewLens creates a Lens targeting field F of record T.
func NewLens[T, F any](get func(T) F, set func(*T, F)) Lens[T, F] {
	return Lens[T, F]{
		get: get,
		set: set,
	}
}

// Get reads field F from record v. If the lens getter is nil, it returns the
// zero value of F.
func (l Lens[T, F]) Get(v T) F {
	if l.get == nil {
		var zero F
		return zero
	}
	return l.get(v)
}

// Set writes field F into *dst. If dst or the lens setter is nil, it is a no-op.
func (l Lens[T, F]) Set(dst *T, f F) {
	if dst == nil || l.set == nil {
		return
	}
	l.set(dst, f)
}

// ComposeLens composes an outer lens A->B with an inner lens B->C into a lens A->C.
func ComposeLens[A, B, C any](outer Lens[A, B], inner Lens[B, C]) Lens[A, C] {
	return Lens[A, C]{
		get: func(a A) C {
			return inner.Get(outer.Get(a))
		},
		set: func(a *A, c C) {
			if a == nil {
				return
			}
			b := outer.Get(*a)
			inner.Set(&b, c)
			outer.Set(a, b)
		},
	}
}

// finishCommitSignalLocked collects subscribers from head, unlocks mu, and records
// the devhook causal event when enabled. Kept non-generic so every Signal value type
// shares one copy.
//
//go:noinline
func finishCommitSignalLocked(mu *rwMutex, head *depEdge, devKey string, subs *[]*compNode) {
	for e := head; e != nil; e = e.nextSub {
		*subs = append(*subs, e.comp)
	}
	mu.Unlock()
	if devhook.Enabled && devKey != "" {
		devhook.RecordCausal(devhook.CausalEvent{
			Kind:   "signal.set",
			Target: devKey,
		})
	}
}

// commitSignal updates sig's value and version if next differs according to
// sig.eq, appending sig's subscribers to subs without flushing yet.
//
//go:noinline
func commitSignal[V any](sig *Signal[V], next V, subs *[]*compNode) bool {
	sig.mu.Lock()
	unlocked := false
	if !noLock {
		defer func() {
			if !unlocked {
				sig.mu.Unlock()
			}
		}()
	}
	if sig.eq(sig.val, next) {
		unlocked = true
		sig.mu.Unlock()
		return false
	}
	sig.val = next
	sig.ver.Add(1)
	unlocked = true
	finishCommitSignalLocked(&sig.mu, sig.subsHead, sig.devKey, subs)
	return true
}

// commitSignalForce unconditionally updates sig's value and version, appending
// sig's subscribers to subs without flushing yet.
//
//go:noinline
func commitSignalForce[V any](sig *Signal[V], next V, subs *[]*compNode) {
	sig.mu.Lock()
	sig.val = next
	sig.ver.Add(1)
	finishCommitSignalLocked(&sig.mu, sig.subsHead, sig.devKey, subs)
}

type storeHook struct {
	id   uint64
	sync func(subs *[]*compNode)
}

// storeCore holds the type-independent locking, version, hook registry, and
// devtools metadata of a Store so FieldSignal operations share one implementation.
type storeCore struct {
	mu         mutex
	ver        uint64
	hooks      []storeHook
	nextHookID uint64
	name       string
	devVal     func() any
}

//go:noinline
func (sc *storeCore) addHookLocked(sync func(subs *[]*compNode)) uint64 {
	sc.nextHookID++
	id := sc.nextHookID
	sc.hooks = append(sc.hooks, storeHook{id: id, sync: sync})
	return id
}

//go:noinline
func (sc *storeCore) removeHookLocked(hookID uint64) {
	for i, h := range sc.hooks {
		if h.id == hookID {
			copy(sc.hooks[i:], sc.hooks[i+1:])
			sc.hooks[len(sc.hooks)-1] = storeHook{}
			sc.hooks = sc.hooks[:len(sc.hooks)-1]
			break
		}
	}
}

func (sc *storeCore) runHooksLocked(skipID uint64, subs *[]*compNode) {
	for _, h := range sc.hooks {
		if h.id != skipID {
			h.sync(subs)
		}
	}
}

// Store holds a structured reactive record T with fine-grained field lenses.
// Whole-record updates fan out to registered FieldSignals with per-field
// equality checks so only changed fields notify their subscribers, and all
// affected signals flush atomically without glitches.
type Store[T any] struct {
	storeCore
	val   T
	eq    func(a, b T) bool
	whole *Signal[T]
}

// NewStore creates a Store initialized with initial. Whole-record Set calls
// always notify whole-store subscribers, while registered FieldSignals filter
// notifications using their own field equality predicates.
func NewStore[T any](initial T) *Store[T] {
	return NewStoreEqual(initial, nil)
}

// NewStoreEqual creates a Store with a custom whole-record equality predicate.
func NewStoreEqual[T any](initial T, eq func(T, T) bool) *Store[T] {
	s := &Store[T]{
		val:   initial,
		eq:    eq,
		whole: NewEqual(initial, eq),
	}
	if devhook.Enabled {
		s.devVal = func() any { return s.val }
	}
	return s
}

// Get reads the whole store record and subscribes t to whole-record updates.
func (s *Store[T]) Get(t *Track) T {
	if s == nil {
		validateTrack(t)
		var zero T
		return zero
	}
	return s.whole.Get(t)
}

// IsNil reports whether s is a nil pointer. A binder that receives s as an
// rx.Writable asks this so a typed nil counts as no binding.
func (s *Store[T]) IsNil() bool { return s == nil }

// Peek reads the current store record without tracking dependencies.
func (s *Store[T]) Peek() T {
	if s == nil {
		var zero T
		return zero
	}
	return s.whole.Peek()
}

func (s *Store[T]) applyWholeLocked(next T, subs []*compNode) []*compNode {
	s.val = next
	s.ver++
	commitSignalForce(s.whole, next, &subs)
	s.runHooksLocked(0, &subs)
	return subs
}

// Set replaces the whole store record and fans out to registered field signals.
// Only fields whose values actually changed notify their subscribers, and all
// resulting updates flush together atomically.
func (s *Store[T]) Set(next T) {
	if s == nil {
		return
	}
	checkMemoWrite()

	var stackSubs [8]*compNode
	s.mu.Lock()
	unlocked := false
	if !noLock {
		defer func() {
			if !unlocked {
				s.mu.Unlock()
			}
		}()
	}
	if s.eq != nil && s.eq(s.val, next) {
		unlocked = true
		s.mu.Unlock()
		return
	}
	subs := s.applyWholeLocked(next, stackSubs[:0])
	var devName string
	if devhook.Enabled {
		devName = s.name
	}
	unlocked = true
	s.mu.Unlock()

	if devhook.Enabled && devName != "" {
		devhook.RecordStoreMutation(devName, "set", next)
	}
	notifySubscribers(subs)
}

// Update copies the current record, runs fn(&cur) without holding the store
// lock, and commits the result using an optimistic version check (retrying if
// the store changed concurrently or re-entrantly).
func (s *Store[T]) Update(fn func(*T)) {
	if s == nil || fn == nil {
		return
	}
	checkMemoWrite()

	var stackSubs [8]*compNode
	for {
		s.mu.Lock()
		next := s.val
		ver := s.ver
		s.mu.Unlock()

		fn(&next)

		var (
			subs    []*compNode
			retried bool
			changed bool
			devName string
		)
		func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.ver != ver {
				retried = true
				return
			}
			if s.eq != nil && s.eq(s.val, next) {
				return
			}
			subs = s.applyWholeLocked(next, stackSubs[:0])
			if devhook.Enabled {
				devName = s.name
			}
			changed = true
		}()
		if retried {
			continue
		}
		if changed {
			if devhook.Enabled && devName != "" {
				devhook.RecordStoreMutation(devName, "update", next)
			}
			notifySubscribers(subs)
		}
		return
	}
}

type fieldUpdateStatus uint8

const (
	fieldUpdateOK fieldUpdateStatus = iota
	fieldUpdateDead
	fieldUpdateRetry
)

// fieldCore holds the type-independent write, update-retry, scope-lifecycle, and
// disposal state of a FieldSignal so every (Store[T], F) pair shares one body.
type fieldCore struct {
	store    *storeCore
	sigVer   *atomicUint64
	hookID   uint64
	disposed bool
	scopeMu  mutex
	scopeEnd bool
	stopCtx  func() bool
}

//go:noinline
func (fc *fieldCore) beginWrite() (uint64, bool) {
	checkMemoWrite()
	fc.store.mu.Lock()
	if fc.disposed {
		fc.store.mu.Unlock()
		return 0, false
	}
	return fc.store.ver, true
}

//go:noinline
func (fc *fieldCore) finishWrite(prevVer uint64, subs *[]*compNode, committed *bool, kind string) {
	if !*committed {
		fc.store.mu.Unlock()
		return
	}
	var (
		devName string
		devNext any
	)
	if devhook.Enabled && fc.store.ver != prevVer && fc.store.name != "" {
		devName = fc.store.name
		if fc.store.devVal != nil {
			devNext = fc.store.devVal()
		}
	}
	fc.store.mu.Unlock()
	if devhook.Enabled && devName != "" {
		devhook.RecordStoreMutation(devName, kind, devNext)
	}
	notifySubscribers(*subs)
}

//go:noinline
func (fc *fieldCore) beginUpdateRead() (uint64, bool) {
	fc.store.mu.Lock()
	if fc.disposed {
		fc.store.mu.Unlock()
		return 0, false
	}
	return fc.sigVer.Load(), true
}

//go:noinline
func (fc *fieldCore) beginUpdateCommit(fieldVer uint64) (uint64, fieldUpdateStatus) {
	fc.store.mu.Lock()
	if fc.disposed {
		fc.store.mu.Unlock()
		return 0, fieldUpdateDead
	}
	if fc.sigVer.Load() != fieldVer {
		fc.store.mu.Unlock()
		return 0, fieldUpdateRetry
	}
	return fc.store.ver, fieldUpdateOK
}

//go:noinline
func (fc *fieldCore) dispose() {
	fc.scopeMu.Lock()
	if fc.scopeEnd {
		fc.scopeMu.Unlock()
		return
	}
	fc.scopeEnd = true
	sc := fc.stopCtx
	fc.stopCtx = nil
	fc.scopeMu.Unlock()

	fc.store.mu.Lock()
	if !fc.disposed {
		fc.disposed = true
		fc.store.removeHookLocked(fc.hookID)
	}
	fc.store.mu.Unlock()

	if sc != nil {
		sc()
	}
}

//go:noinline
func (fc *fieldCore) attachScope(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	owner, hasOwner := OwnerFromContext(ctx)
	if hasOwner {
		owner.OnCleanup(fc.dispose)
	}
	if ctx.Done() != nil {
		sc := context.AfterFunc(ctx, fc.dispose)
		fc.scopeMu.Lock()
		if fc.scopeEnd {
			fc.scopeMu.Unlock()
			sc()
			return
		}
		fc.stopCtx = sc
		fc.scopeMu.Unlock()
	}
	if ctx.Err() != nil || (hasOwner && owner.Disposed()) {
		fc.dispose()
	}
}

//go:noinline
func isFieldScopeDead(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if ctx.Err() != nil {
		return true
	}
	owner, hasOwner := OwnerFromContext(ctx)
	return hasOwner && owner.Disposed()
}

func equalComparable[T comparable](a, b T) bool {
	return a == b
}

func neverEqual[T any](_, _ T) bool {
	return false
}

// FieldSignal is a fine-grained reactive read-write handle focused on a single
// field F of a Store. It implements Writable[F] and Read[F].
type FieldSignal[F any] struct {
	sig   *Signal[F]
	core  *fieldCore
	apply func(v F, subs []*compNode) []*compNode
	dead  bool
}

// Field creates a fine-grained FieldSignal on s using lens with == equality.
// For short-lived components bound to a long-lived Store, prefer FieldScoped or
// call Dispose when the FieldSignal is no longer needed.
func Field[T any, F comparable](s *Store[T], lens Lens[T, F]) *FieldSignal[F] {
	return FieldEqual(s, lens, equalComparable[F])
}

// FieldScoped creates a fine-grained FieldSignal on s using lens with ==
// equality whose store hook is automatically detached when ctx's Owner disposes
// or ctx is cancelled.
func FieldScoped[T any, F comparable](ctx context.Context, s *Store[T], lens Lens[T, F]) *FieldSignal[F] {
	return FieldEqualScoped(ctx, s, lens, equalComparable[F])
}

// FieldEqualScoped creates a fine-grained FieldSignal on s using lens and a
// custom equality predicate eq whose store hook is automatically detached when
// ctx's Owner disposes or ctx is cancelled.
//
//go:noinline
func FieldEqualScoped[T, F any](ctx context.Context, s *Store[T], lens Lens[T, F], eq func(F, F) bool) *FieldSignal[F] {
	if s == nil {
		return FieldEqual(s, lens, eq)
	}
	if isFieldScopeDead(ctx) {
		s.mu.Lock()
		if !noLock {
			defer s.mu.Unlock()
		}
		return &FieldSignal[F]{
			sig:  NewEqual(lens.Get(s.val), eq),
			dead: true,
		}
	}
	fs := FieldEqual(s, lens, eq)
	fs.core.attachScope(ctx)
	return fs
}

// FieldEqual creates a fine-grained FieldSignal on s using lens and a custom
// equality predicate eq.
//
//go:noinline
func FieldEqual[T, F any](s *Store[T], lens Lens[T, F], eq func(F, F) bool) *FieldSignal[F] {
	if s == nil {
		var zero F
		return &FieldSignal[F]{
			sig: NewEqual(zero, eq),
		}
	}

	hasEq := eq != nil
	s.mu.Lock()
	if !noLock {
		defer s.mu.Unlock()
	}
	sig := NewEqual(lens.Get(s.val), eq)
	fc := &fieldCore{
		store:  &s.storeCore,
		sigVer: &sig.ver,
	}
	fc.hookID = s.addHookLocked(func(subs *[]*compNode) {
		commitSignal(sig, lens.Get(s.val), subs)
	})
	return &FieldSignal[F]{
		sig:  sig,
		core: fc,
		apply: func(v F, subs []*compNode) []*compNode {
			if lens.set == nil {
				return subs
			}
			curField := sig.Peek()
			if hasEq && eq(curField, v) {
				return subs
			}
			next := s.val
			lens.Set(&next, v)
			actual := v
			if lens.get != nil {
				actual = lens.Get(next)
				if hasEq && eq(curField, actual) {
					return subs
				}
			}
			s.val = next
			s.ver++
			commitSignalForce(sig, actual, &subs)
			commitSignalForce(s.whole, next, &subs)
			s.runHooksLocked(fc.hookID, &subs)
			return subs
		},
	}
}

// Get reads this field's current value and subscribes t only to this field.
func (f *FieldSignal[F]) Get(t *Track) F {
	if f == nil || f.sig == nil {
		validateTrack(t)
		var zero F
		return zero
	}
	return f.sig.Get(t)
}

// IsNil reports whether f is a nil pointer. A binder that receives f as an
// rx.Writable asks this so a typed nil counts as no binding.
func (f *FieldSignal[F]) IsNil() bool { return f == nil }

// Peek reads this field's current value without tracking dependencies.
func (f *FieldSignal[F]) Peek() F {
	if f == nil || f.sig == nil {
		var zero F
		return zero
	}
	return f.sig.Peek()
}

// Set updates only this field in the backing store, notifying this field's
// subscribers and whole-store subscribers without notifying unrelated fields.
func (f *FieldSignal[F]) Set(v F) {
	if f == nil || f.dead {
		return
	}
	if f.core == nil {
		if f.sig != nil {
			f.sig.Set(v)
		}
		return
	}
	var stackSubs [8]*compNode
	subs := stackSubs[:0]
	prevVer, ok := f.core.beginWrite()
	if !ok {
		return
	}
	committed := false
	if noLock {
		subs = f.apply(v, subs)
		committed = true
		f.core.finishWrite(prevVer, &subs, &committed, "field.set")
		return
	}
	defer f.core.finishWrite(prevVer, &subs, &committed, "field.set")
	subs = f.apply(v, subs)
	committed = true
}

// Update computes the next field value from the current field value and commits it.
func (f *FieldSignal[F]) Update(fn func(F) F) {
	if f == nil || fn == nil || f.dead {
		return
	}
	if f.core == nil {
		if f.sig != nil {
			f.sig.Update(fn)
		}
		return
	}
	checkMemoWrite()
	var (
		nextVal F
		prevVer uint64
	)
	for {
		fieldVer, ok := f.core.beginUpdateRead()
		if !ok {
			return
		}
		cur := f.sig.Peek()
		f.core.store.mu.Unlock()

		nextVal = fn(cur)

		var status fieldUpdateStatus
		prevVer, status = f.core.beginUpdateCommit(fieldVer)
		if status == fieldUpdateDead {
			return
		}
		if status == fieldUpdateOK {
			break
		}
	}
	var stackSubs [8]*compNode
	subs := stackSubs[:0]
	committed := false
	if noLock {
		subs = f.apply(nextVal, subs)
		committed = true
		f.core.finishWrite(prevVer, &subs, &committed, "field.update")
		return
	}
	defer f.core.finishWrite(prevVer, &subs, &committed, "field.update")
	subs = f.apply(nextVal, subs)
	committed = true
}

// Dispose detaches this FieldSignal's hook from its backing Store and releases
// any associated context/cleanup registration. Subsequent Set/Update calls on a
// disposed FieldSignal are no-ops. Safe to call multiple times or on a nil receiver.
func (f *FieldSignal[F]) Dispose() {
	if f == nil || f.core == nil {
		return
	}
	f.core.dispose()
}

// KeyedFieldSignal focuses a Lens onto whichever row in a KeyedList is selected
// by a reactive key Getter. Reads are memoized with field equality when an Owner
// is present in ctx so edits to unrelated fields on the same row do not
// re-trigger subscribers. It implements Writable[F] and Read[F].
type KeyedFieldSignal[F any] struct {
	memo   *Memo[F]
	read   func(t *Track) F
	peek   func() F
	write  func(v F)
	update func(fn func(F) F)
}

// KeyedField focuses lens onto the currently selected row in list using == equality.
func KeyedField[K comparable, T any, F comparable](
	ctx context.Context,
	list *KeyedList[K, T],
	key Getter[K],
	lens Lens[T, F],
) *KeyedFieldSignal[F] {
	return KeyedFieldEqual(ctx, list, key, lens, equalComparable[F])
}

// KeyedFieldEqual focuses lens onto the currently selected row in list with a
// custom field equality predicate eq.
func KeyedFieldEqual[K comparable, T, F any](
	ctx context.Context,
	list *KeyedList[K, T],
	key Getter[K],
	lens Lens[T, F],
	eq func(F, F) bool,
) *KeyedFieldSignal[F] {
	if list == nil || key == nil {
		return &KeyedFieldSignal[F]{}
	}

	readFn := func(t *Track) F {
		_ = list.OrderVersion(t)
		k := key(t)
		row, ok := list.Get(t, k)
		if !ok {
			var zero F
			return zero
		}
		return lens.Get(row)
	}

	peekFn := func() F {
		k := key(Untracked())
		row, ok := list.Peek(k)
		if !ok {
			var zero F
			return zero
		}
		return lens.Get(row)
	}

	writeFn := func(v F) {
		checkMemoWrite()
		k := key(Untracked())
		list.UpdateKey(k, func(row *T) {
			lens.Set(row, v)
		})
	}

	updateFn := func(fn func(F) F) {
		if fn == nil {
			return
		}
		checkMemoWrite()
		k := key(Untracked())
		list.UpdateKey(k, func(row *T) {
			lens.Set(row, fn(lens.Get(*row)))
		})
	}

	var memo *Memo[F]
	if _, hasOwner := OwnerFromContext(ctx); hasOwner {
		memo = NewMemoEqual(ctx, eq, readFn)
	}

	return &KeyedFieldSignal[F]{
		memo:   memo,
		read:   readFn,
		peek:   peekFn,
		write:  writeFn,
		update: updateFn,
	}
}

// Get reads the focused field of the currently selected row and subscribes t.
// If the selected key is missing, it returns the zero value of F.
func (kf *KeyedFieldSignal[F]) Get(t *Track) F {
	if kf == nil {
		validateTrack(t)
		var zero F
		return zero
	}
	if kf.memo != nil {
		return kf.memo.Get(t)
	}
	if kf.read != nil {
		return kf.read(t)
	}
	validateTrack(t)
	var zero F
	return zero
}

// IsNil reports whether kf is a nil pointer. A binder that receives kf as an
// rx.Writable asks this so a typed nil counts as no binding.
func (kf *KeyedFieldSignal[F]) IsNil() bool { return kf == nil }

// Peek reads the focused field of the currently selected row without tracking.
// If the selected key is missing, it returns the zero value of F.
func (kf *KeyedFieldSignal[F]) Peek() F {
	if kf == nil || kf.peek == nil {
		var zero F
		return zero
	}
	return kf.peek()
}

// Set updates the focused field on the currently selected row via list.UpdateKey.
// If the selected key is missing, it is a safe no-op.
func (kf *KeyedFieldSignal[F]) Set(v F) {
	if kf == nil || kf.write == nil {
		return
	}
	kf.write(v)
}

// Update computes the next field value from the currently selected row's field
// value and writes it back via list.UpdateKey. If the selected key is missing,
// it is a safe no-op.
func (kf *KeyedFieldSignal[F]) Update(fn func(F) F) {
	if kf == nil || fn == nil || kf.update == nil {
		return
	}
	kf.update(fn)
}
