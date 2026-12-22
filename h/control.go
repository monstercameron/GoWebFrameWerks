package h

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// If lazily mounts then(ctx) when when(t) is true and disposes it when false.
//
// The callback receives the renderer's context, not the context the page built
// the node with. Wrap the node in h.WithContext to pass the page's values (see
// WithContext).
func If(when rx.Getter[bool], then func(ctx context.Context) Node) Node {
	return IfElse(when, then, nil)
}

// IfElse lazily mounts then(ctx) when when(t) is true or otherwise(ctx) when false.
//
// The callback receives the renderer's context, not the context the page built
// the node with. Wrap the node in h.WithContext to pass the page's values (see
// WithContext).
func IfElse(when rx.Getter[bool], then, otherwise func(ctx context.Context) Node) Node {
	if when == nil {
		if otherwise == nil {
			return None()
		}
		return &view.CondNode{
			When:      func(view.TrackToken) bool { return false },
			Otherwise: devcomp.Branch("else", otherwise, otherwise),
		}
	}
	if devhook.Enabled {
		c := devcomp.NewCond("if", then, then, otherwise)
		c.When = func(tok view.TrackToken) bool {
			c.Wrap()
			return when(toTrack(tok))
		}
		return &c.CondNode
	}
	return &view.CondNode{
		When:      func(tok view.TrackToken) bool { return when(toTrack(tok)) },
		Then:      then,
		Otherwise: otherwise,
	}
}

// Unless lazily mounts then(ctx) when when(t) is false.
//
// The callback receives the renderer's context, not the context the page built
// the node with. Wrap the node in h.WithContext to pass the page's values (see
// WithContext).
func Unless(when rx.Getter[bool], then func(ctx context.Context) Node) Node {
	if when == nil {
		return &view.CondNode{
			When: func(view.TrackToken) bool { return true },
			Then: devcomp.Branch("unless", then, then),
		}
	}
	if devhook.Enabled {
		c := devcomp.NewCond("unless", then, then, nil)
		c.When = func(tok view.TrackToken) bool {
			c.Wrap()
			return !when(toTrack(tok))
		}
		return &c.CondNode
	}
	return &view.CondNode{
		When: func(tok view.TrackToken) bool { return !when(toTrack(tok)) },
		Then: then,
	}
}

type maybeRead[T any] struct {
	val  rx.Getter[*T]
	last atomic.Pointer[T]
}

func (m *maybeRead[T]) Get(t *rx.Track) T {
	if p := m.val(t); p != nil {
		cp := *p
		m.last.Store(&cp)
		return cp
	}
	if p := m.last.Load(); p != nil {
		return *p
	}
	var zero T
	return zero
}

func (m *maybeRead[T]) Peek() T {
	return m.Get(rx.Untracked())
}

// Maybe mounts render(ctx, v) only on nil <-> non-nil transitions of val(t),
// preserving DOM identity and focus across non-nil value updates.
func Maybe[T any](val rx.Getter[*T], render func(ctx context.Context, v rx.Read[T]) Node) Node {
	if val == nil || render == nil {
		return None()
	}
	mr := &maybeRead[T]{val: val}
	present := func(tok view.TrackToken) bool {
		p := val(toTrack(tok))
		if p != nil {
			cp := *p
			mr.last.Store(&cp)
			return true
		}
		return false
	}
	branch := func(ctx context.Context) Node {
		return render(ctx, mr)
	}
	if devhook.Enabled {
		c := devcomp.NewCond("if", render, branch, nil)
		c.When = func(tok view.TrackToken) bool {
			c.Wrap()
			return present(tok)
		}
		return &c.CondNode
	}
	return &view.CondNode{When: present, Then: branch}
}

// CaseBranch represents one branch in a Switch control-flow node.
type CaseBranch[T comparable] struct {
	vals      []T
	isDefault bool
	render    func(ctx context.Context) Node
}

// Case matches when target equals val.
func Case[T comparable](val T, render func(ctx context.Context) Node) CaseBranch[T] {
	return CaseBranch[T]{
		vals:   []T{val},
		render: render,
	}
}

// CaseAny matches when target equals any value in vals.
func CaseAny[T comparable](vals []T, render func(ctx context.Context) Node) CaseBranch[T] {
	cp := make([]T, len(vals))
	copy(cp, vals)
	return CaseBranch[T]{
		vals:   cp,
		render: render,
	}
}

// Default matches when no preceding Case or CaseAny branch matched.
func Default[T comparable](render func(ctx context.Context) Node) CaseBranch[T] {
	return CaseBranch[T]{
		isDefault: true,
		render:    render,
	}
}

// Switch lazily mounts the first matching branch for target(t).
//
// The callback receives the renderer's context, not the context the page built
// the node with. Wrap the node in h.WithContext to pass the page's values (see
// WithContext).
func Switch[T comparable](target rx.Getter[T], branches ...CaseBranch[T]) Node {
	if target == nil || len(branches) == 0 {
		return None()
	}
	cp := make([]CaseBranch[T], len(branches))
	copy(cp, branches)
	for i := range cp {
		cp[i].render = devcomp.Branch("switch", cp[i].render, cp[i].render)
	}
	return &view.SwitchNode{
		Eval: func(tok view.TrackToken) (int, func(context.Context) Node) {
			v := target(toTrack(tok))
			defaultIdx := -1
			var defaultRender func(context.Context) Node
			for i := range cp {
				b := &cp[i]
				if b.isDefault {
					if defaultIdx < 0 {
						defaultIdx = i
						defaultRender = b.render
					}
					continue
				}
				for _, candidate := range b.vals {
					if v == candidate {
						return i, b.render
					}
				}
			}
			return defaultIdx, defaultRender
		},
	}
}

// KeyString converts a comparable key k to a string without using reflect or fmt.
// Custom key types should implement interface{ KeyString() string } or interface{ String() string }.
func KeyString[K comparable](k K) string {
	s, _ := formatKey(k)
	return s
}

func formatKey[K comparable](k K) (string, bool) {
	switch v := any(k).(type) {
	case string:
		return v, true
	case int:
		return strconv.Itoa(v), true
	case int64:
		return strconv.FormatInt(v, 10), true
	case int32:
		return strconv.FormatInt(int64(v), 10), true
	case int16:
		return strconv.FormatInt(int64(v), 10), true
	case int8:
		return strconv.FormatInt(int64(v), 10), true
	case uint:
		return strconv.FormatUint(uint64(v), 10), true
	case uint64:
		return strconv.FormatUint(v, 10), true
	case uint32:
		return strconv.FormatUint(uint64(v), 10), true
	case uint16:
		return strconv.FormatUint(uint64(v), 10), true
	case uint8:
		return strconv.FormatUint(uint64(v), 10), true
	case uintptr:
		return strconv.FormatUint(uint64(v), 10), true
	case bool:
		if v {
			return "true", true
		}
		return "false", true
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64), true
	case float32:
		return strconv.FormatFloat(float64(v), 'g', -1, 32), true
	case interface{ KeyString() string }:
		return v.KeyString(), true
	case interface{ String() string }:
		return v.String(), true
	default:
		return "", false
	}
}

// keyInterner gives keys that formatKey cannot print (defined types such as
// `type UserID int`, or structs) a stable string id for one h.For or h.ForSlice
// call. Ids are keyed by the key value itself, so no reflection or fmt is
// needed and row identity follows the key, not the position.
//
// The table is owned by a single list and guarded by mu; it is never shared
// across lists, so it adds no package-level state.
type keyInterner[K comparable] struct {
	mu   sync.Mutex
	ids  map[K]string
	next int
}

// keyFor returns the DOM key string for k, interning it when formatKey cannot
// format it.
func (ki *keyInterner[K]) keyFor(k K) string {
	if s, ok := formatKey(k); ok {
		return s
	}
	ki.mu.Lock()
	defer ki.mu.Unlock()
	if s, ok := ki.ids[k]; ok {
		return s
	}
	if ki.ids == nil {
		ki.ids = make(map[K]string)
	}
	ki.next++
	s := "__fw_k_" + strconv.Itoa(ki.next)
	ki.ids[k] = s
	return s
}

// trim drops ids of keys that are no longer live once the table has grown well
// past the live set. live yields every key of the current snapshot; ids of those
// keys are kept, so the identity of rows that stay on screen is unchanged.
func (ki *keyInterner[K]) trim(n int, live func(yield func(K))) {
	ki.mu.Lock()
	defer ki.mu.Unlock()
	if len(ki.ids) <= 2*n+64 {
		return
	}
	kept := make(map[K]string, n)
	live(func(k K) {
		if s, ok := ki.ids[k]; ok {
			kept[k] = s
		}
	})
	ki.ids = kept
}

type forKeyedCursor[K comparable, T any] struct {
	snap   []rx.KeyedRow[K, T]
	render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) Node
	keys   *keyInterner[K]
	dev    *devcomp.Fn // nil outside -tags fwdev
}

func (c *forKeyedCursor[K, T]) Len() int {
	return len(c.snap)
}

func (c *forKeyedCursor[K, T]) Key(i int) string {
	switch s := any(&c.snap[i].Key).(type) {
	case *int:
		return strconv.Itoa(*s)
	case *string:
		return *s
	case *int64:
		return strconv.FormatInt(*s, 10)
	case *uint:
		return strconv.FormatUint(uint64(*s), 10)
	case *uint64:
		return strconv.FormatUint(*s, 10)
	}
	return c.keys.keyFor(c.snap[i].Key)
}

func (c *forKeyedCursor[K, T]) Render(i int, rowCtx context.Context) Node {
	r := &c.snap[i]
	if devhook.Enabled {
		id := devcomp.Enter(rowCtx, c.dev, c.Key(i), true)
		return devcomp.Exit(id, c.render(rowCtx, r.Item, r.Index))
	}
	return c.render(rowCtx, r.Item, r.Index)
}

// For renders a keyed list using LIS minimal DOM moves. Structural order
// changes subscribe to list.OrderVersion via list.RowsSnapshot so per-row
// value updates do not re-run the list.
//
// Render may run more than once for a row while the list first mounts; keep side
// effects owner-scoped (they are disposed with the discarded attempt).
//
// K may be any comparable type. Keys with a printable form (primitives and
// types with KeyString or String) use that text; any other key, such as a
// struct, is interned to a stable per-list marker, so no key method is needed.
//
// The callback receives the renderer's context, not the context the page built
// the node with. Wrap the node in h.WithContext to pass the page's values (see
// WithContext).
func For[K comparable, T any](list *rx.KeyedList[K, T], render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) Node) Node {
	return forKeyed(list, render, devcomp.New("for-row", render))
}

// forKeyed implements For. fi names the function the application wrote, which
// differs from render when a helper such as ForEach adapts it.
func forKeyed[K comparable, T any](list *rx.KeyedList[K, T], render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) Node, fi *devcomp.Fn) Node {
	if list == nil || render == nil {
		return None()
	}
	keys := &keyInterner[K]{}
	return &view.ForNode{
		Rows: func(tok view.TrackToken) []view.ForRow {
			snap := list.RowsSnapshot(toTrack(tok))
			rows := make([]view.ForRow, len(snap))
			for i := range snap {
				r := snap[i]
				rowKey := keys.keyFor(r.Key)
				rows[i] = view.ForRow{
					Key: rowKey,
					Render: func(rowCtx context.Context) Node {
						if devhook.Enabled {
							id := devcomp.Enter(rowCtx, fi, rowKey, true)
							return devcomp.Exit(id, render(rowCtx, r.Item, r.Index))
						}
						return render(rowCtx, r.Item, r.Index)
					},
				}
			}
			keys.trim(len(snap), func(yield func(K)) {
				for i := range snap {
					yield(snap[i].Key)
				}
			})
			return rows
		},
		RowsFast: func(tok view.TrackToken) view.ForCursor {
			snap := list.RowsSnapshot(toTrack(tok))
			keys.trim(len(snap), func(yield func(K)) {
				for i := range snap {
					yield(snap[i].Key)
				}
			})
			return &forKeyedCursor[K, T]{
				snap:   snap,
				render: render,
				keys:   keys,
				dev:    fi,
			}
		},
	}
}

type sliceRow[T any] struct {
	val *rx.Signal[T]
	idx *rx.Signal[int]
}

type sliceRowPending[K comparable, T any] struct {
	key     K
	sr      *sliceRow[T]
	srcIdx  int
	existed bool
}

// ForSlice renders a keyed reactive slice using LIS minimal DOM moves and
// per-row item/index signals.
//
// Render may run more than once for a row while the list first mounts; keep side
// effects owner-scoped (they are disposed with the discarded attempt).
//
// K may be any comparable type; keys without a printable form are interned as
// described on For.
//
// The callback receives the renderer's context, not the context the page built
// the node with. Wrap the node in h.WithContext to pass the page's values (see
// WithContext).
func ForSlice[K comparable, T any](items rx.Getter[[]T], key func(T) K, eq func(T, T) bool, render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) Node) Node {
	if items == nil || key == nil || render == nil {
		return None()
	}
	fi := devcomp.New("for-row", render)
	var (
		mu     sync.Mutex
		rowMap = make(map[K]*sliceRow[T])
		keys   keyInterner[K]
	)
	return &view.ForNode{
		Rows: func(tok view.TrackToken) []view.ForRow {
			cur := items(toTrack(tok))
			if len(cur) == 0 {
				mu.Lock()
				clear(rowMap)
				mu.Unlock()
				return make([]view.ForRow, 0)
			}

			// Validate every key and reject duplicates before acquiring mu or
			// mutating any row signal so a duplicate/unstringable key panic
			// never leaves partial mutations and user callbacks never run under mu.
			nextMap := make(map[K]*sliceRow[T], len(cur))
			rows := make([]view.ForRow, 0, len(cur))
			var stackPending [8]sliceRowPending[K, T]
			var pending []sliceRowPending[K, T]
			if len(cur) <= len(stackPending) {
				pending = stackPending[:0]
			} else {
				pending = make([]sliceRowPending[K, T], 0, len(cur))
			}
			for i, item := range cur {
				k := key(item)
				if _, dup := nextMap[k]; dup {
					if !isProduction {
						panic(errcode.New(errcode.RXDupKey, "duplicate key in h.ForSlice", nil))
					}
					// Production dedupe is last-wins (spec.md): the first position of
					// the key is kept and renders the last occurrence, as rx.KeyedList
					// does. The scan runs only on duplicates, never on the unique path.
					for j := range pending {
						if pending[j].key == k {
							pending[j].srcIdx = i
							break
						}
					}
					continue
				}
				keyStr := keys.keyFor(k)
				nextMap[k] = nil
				rows = append(rows, view.ForRow{Key: keyStr})
				pending = append(pending, sliceRowPending[K, T]{
					key:    k,
					srcIdx: i,
				})
			}

			// Commit rowMap atomically under mu without calling any signal setters.
			mu.Lock()
			for i := range pending {
				k := pending[i].key
				if sr, existed := rowMap[k]; existed {
					pending[i].sr = sr
					pending[i].existed = true
					nextMap[k] = sr
				} else {
					srcIdx := pending[i].srcIdx
					sr = &sliceRow[T]{
						val: rx.NewEqual(cur[srcIdx], eq),
						idx: rx.New(srcIdx),
					}
					pending[i].sr = sr
					nextMap[k] = sr
				}
			}
			rowMap = nextMap
			mu.Unlock()
			keys.trim(len(nextMap), func(yield func(K)) {
				for k := range nextMap {
					yield(k)
				}
			})

			// Run signal setters outside mu so re-entrant Rows() calls from
			// synchronous subscribers cannot deadlock.
			for i := range pending {
				p := &pending[i]
				sr := p.sr
				if p.existed {
					sr.idx.Set(p.srcIdx)
					sr.val.Set(cur[p.srcIdx])
				}
				rowKey := rows[i].Key
				rows[i].Render = func(rowCtx context.Context) Node {
					if devhook.Enabled {
						id := devcomp.Enter(rowCtx, fi, rowKey, true)
						return devcomp.Exit(id, render(rowCtx, sr.val, sr.idx))
					}
					return render(rowCtx, sr.val, sr.idx)
				}
			}
			return rows
		},
	}
}

type awaitRead[T any] struct {
	res      *rx.Resource[T]
	fallback T
}

func (a awaitRead[T]) Get(t *rx.Track) T {
	if v, ok := a.res.Data(t); ok {
		return v
	}
	return a.fallback
}

func (a awaitRead[T]) Peek() T {
	if v, ok := a.res.PeekData(); ok {
		return v
	}
	return a.fallback
}

// Await coordinates with the nearest enclosing Suspense boundary and executes
// render only once res has resolved with a value.
func Await[T any](res *rx.Resource[T], render func(ctx context.Context, v rx.Read[T]) Node) Node {
	if res == nil || render == nil {
		return None()
	}
	fi := devcomp.New("await", render)
	return &view.AwaitNode{
		Poll: func(ctx context.Context, tok view.TrackToken) (bool, error, Node) {
			t := toTrack(tok)
			if err := res.Err(t); err != nil {
				return false, err, nil
			}
			val, ok := res.Data(t)
			if !ok {
				return false, nil, nil
			}
			if devhook.Enabled {
				id := devcomp.Enter(ctx, fi, "", false)
				return true, nil, devcomp.Exit(id, render(ctx, awaitRead[T]{res: res, fallback: val}))
			}
			return true, nil, render(ctx, awaitRead[T]{res: res, fallback: val})
		},
	}
}

// Suspense renders fallback while any descendant Await node is pending.
func Suspense(fallback Node, child func(ctx context.Context) Node) Node {
	if fallback == nil {
		fallback = None()
	}
	return &view.SuspenseNode{
		Fallback: fallback,
		Child:    devcomp.Branch("suspense", child, child),
	}
}

// ErrorBoundary catches panics and escalated errors from its child Owner subtree
// and renders fallback(err, reset).
func ErrorBoundary(fallback func(err error, reset func()) Node, child func(ctx context.Context) Node) Node {
	return &view.ErrorBoundaryNode{
		Fallback: fallback,
		Child:    devcomp.Branch("boundary", child, child),
	}
}

// Portal renders child into targetSelector on CSR (or an app.PortalSlot on SSR).
func Portal(targetSelector string, child func(ctx context.Context) Node) Node {
	return &view.PortalNode{
		TargetSelector: targetSelector,
		Child:          devcomp.Branch("portal", child, child),
	}
}
