package virtual

import (
	"context"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

var (
	measuredContainerStyle = css.Style(
		css.Position("relative"),
		css.RawDecl("overflow-y", "auto"),
		// The list corrects the scroll offset itself. With the browser's scroll
		// anchoring on as well, every correction would count twice.
		css.RawDecl("overflow-anchor", "none"),
	)

	// The padding stands for the rows that are not drawn above and below. The
	// drawn rows are in normal flow, so a wrong guess cannot make them overlap.
	measuredContentStyle = css.Style(
		css.RawDecl("display", "flow-root"),
		css.RawDecl("padding-top", "var(--fw-virt-before)"),
		css.RawDecl("padding-bottom", "var(--fw-virt-after)"),
	)

	// Every row gets its own box, so that margins inside it count as height.
	// The margin is the gap after a row that is kept drawn far from the window.
	measuredRowStyle = css.Style(
		css.RawDecl("display", "flow-root"),
		css.RawDecl("margin-top", "var(--fw-virt-gap)"),
	)
)

// measuredLayout is one immutable result of the model: which rows are drawn and
// the empty space around them.
type measuredLayout[K comparable] struct {
	rows          *drawnRows[K]
	before, after float64
}

// drawnRows is the part of a layout that the rows depend on. Layouts share it
// while it stays the same, so most updates change only the padding.
type drawnRows[K comparable] struct {
	runs []rowRun
	gaps map[K]float64 // the space above the first row of every run but the first
}

type measuredRow struct {
	ref *h.ElRef
	id  int // in the ResizeGroup
}

// measurer connects a measureModel to the page.
//
// The browser runs one frame in this order: scroll events, animation frames,
// layout, resize callbacks, paint. onScroll and onFrame draw rows before layout,
// and onResize corrects heights and scroll offset before paint, so no wrong
// state is ever painted. onResize never draws rows: the browser would paint them
// once before it reports their size. It asks for a frame instead.
type measurer[K comparable, T any] struct {
	ctx       context.Context
	list      *rx.KeyedList[K, T]
	guess     func(index int) float64
	container *h.ElRef
	group     *observers.ResizeGroup
	nextFrame func(fn func())
	stop      func() // cancels a pending nextFrame call
	inUse     func(container *h.ElRef) func(row *h.ElRef) bool
	revision  *rx.Signal[uint64]
	layout    rx.Getter[*measuredLayout[K]]
	drawn     rx.Getter[*drawnRows[K]]

	mu          sync.Mutex
	model       measureModel[K]
	order       uint64
	rev         uint64
	lastDrawn   *drawnRows[K]
	rows        map[K]*measuredRow
	ids         map[int]K
	containerID int
	start       float64 // offset asked for before the list was mounted
	mounted     bool
	disposed    bool
	adopting    bool // the page was scrolled before the list was mounted
	unwritten   bool // model.scroll differs from the page
	frameQueued bool
}

func newMeasurer[K comparable, T any](ctx context.Context, list *rx.KeyedList[K, T], opts Options, container *h.ElRef) *measurer[K, T] {
	overscan := opts.Overscan
	if overscan <= 0 {
		overscan = defaultOverscan
	}
	x := &measurer[K, T]{
		ctx:       ctx,
		list:      list,
		guess:     func(i int) float64 { return firstGuess(i, opts.ItemHeight, opts.ItemHeightFn) },
		container: container,
		inUse:     rowsInUse,
		revision:  rx.New[uint64](0),
		rows:      make(map[K]*measuredRow),
		ids:       make(map[int]K),
	}
	x.nextFrame, x.stop = newFrames()
	x.model.overscan = overscan
	x.model.viewport = initialViewport(opts)
	x.model.stick = opts.StickToEnd
	x.layout = x.evalLayout
	x.drawn = func(t *rx.Track) *drawnRows[K] { return x.layout(t).rows }
	if owner, ok := ownerFrom(ctx); ok {
		x.layout = rx.NewMemo(ctx, x.evalLayout).Get
		x.drawn = rx.NewMemo(ctx, x.drawn).Get
		owner.OnCleanup(x.dispose)
	}
	x.group = observers.ObserveResizeGroup(ctx, x.onResize)
	x.layout(rx.Untracked()) // A controller call needs the keys right away.
	return x
}

func ownerFrom(ctx context.Context) (*rx.Owner, bool) {
	if ctx == nil {
		return nil, false
	}
	o, ok := rx.OwnerFromContext(ctx)
	return o, ok && o != nil
}

func (x *measurer[K, T]) dispose() {
	x.mu.Lock()
	x.disposed = true
	x.mu.Unlock()
	x.stop()
}

// evalLayout brings the model up to date with the list's order. It runs in the
// same flush as the row reconciler, so both always see the same order.
func (x *measurer[K, T]) evalLayout(t *rx.Track) *measuredLayout[K] {
	x.revision.Get(t)
	order := x.list.OrderVersion(t)
	x.mu.Lock()
	stale := !x.model.synced || order != x.order
	old := x.model.keys
	x.mu.Unlock()

	if stale {
		// ItemHeightFn is the caller's code, so it runs outside the lock.
		change := diffOrder(old, x.list.Keys(rx.Untracked()), x.guess)
		used := x.usedRows()
		x.mu.Lock()
		if x.model.reorder(change) {
			x.unwritten = true
		}
		x.model.redraw(x.indexesLocked(used))
		x.order = order
		x.mu.Unlock()
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	m := &x.model
	rows := &drawnRows[K]{runs: m.runs()}
	for i := 1; i < len(rows.runs); i++ {
		if rows.gaps == nil {
			rows.gaps = make(map[K]float64, len(rows.runs)-1)
		}
		from := rows.runs[i].start
		rows.gaps[m.keys[from]] = m.offsets[from] - m.offsets[rows.runs[i-1].end]
	}
	if last := x.lastDrawn; last != nil && slices.Equal(last.runs, rows.runs) && maps.Equal(last.gaps, rows.gaps) {
		rows = last
	}
	x.lastDrawn = rows
	out := &measuredLayout[K]{rows: rows}
	if n := len(rows.runs); n > 0 {
		out.before = m.offsets[rows.runs[0].start]
		out.after = m.total() - m.offsets[rows.runs[n-1].end]
	}
	return out
}

// indexLocked returns the model's index of k, or -1.
func (x *measurer[K, T]) indexLocked(k K) int {
	if i := x.list.IndexOf(rx.Untracked(), k); i >= 0 && i < len(x.model.keys) && x.model.keys[i] == k {
		return i
	}
	return slices.Index(x.model.keys, k)
}

func (x *measurer[K, T]) indexesLocked(keys []K) []int {
	out := make([]int, 0, len(keys))
	for _, k := range keys {
		if i := x.indexLocked(k); i >= 0 {
			out = append(out, i)
		}
	}
	return out
}

// usedRows returns the drawn rows that hold the focus or selected text.
func (x *measurer[K, T]) usedRows() []K {
	used := x.inUse(x.container)
	if used == nil {
		return nil
	}
	x.mu.Lock()
	keys := make([]K, 0, len(x.rows))
	refs := make([]*h.ElRef, 0, len(x.rows))
	for k, r := range x.rows {
		keys = append(keys, k)
		refs = append(refs, r.ref)
	}
	x.mu.Unlock()
	var out []K
	for i, ref := range refs {
		if used(ref) {
			out = append(out, keys[i])
		}
	}
	return out
}

// publish makes the page follow the model.
func (x *measurer[K, T]) publish() {
	x.mu.Lock()
	if x.disposed {
		x.mu.Unlock()
		return
	}
	x.rev++
	rev := x.rev
	x.mu.Unlock()
	x.revision.Set(rev)
}

// mount starts measuring. ctx is the container's scope.
func (x *measurer[K, T]) mount(ctx context.Context) {
	viewport := readClientHeight(x.container)
	scroll := x.container.ScrollTop()
	id := x.group.Observe(x.container)

	x.mu.Lock()
	m := &x.model
	x.mounted = true
	x.containerID = id
	if viewport > 0 {
		m.viewport = viewport
	}
	target, ok := x.start, x.start > 0
	if m.aim != aimNone {
		target, ok = m.goal()
	}
	switch {
	case ok:
		m.scroll = target
		x.unwritten = true
		m.redraw(nil)
	case scroll > 0 && id != 0:
		// The reader scrolled the server's page before the client ran. The page
		// shows real heights and the model has only guesses, so measure first.
		m.scroll = scroll
		x.adopting = true
	default:
		m.scroll = scroll
		m.redraw(nil)
	}
	x.mu.Unlock()
	x.publish()

	if _, ok := ownerFrom(ctx); ok {
		rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
			x.layout(t)
			// The offset is valid only once the new padding is on the page.
			rx.AfterCommit(ctx, x.writeScroll)
		})
	}
}

func (x *measurer[K, T]) mountRow(ctx context.Context, k K, ref *h.ElRef) {
	id := x.group.Observe(ref)
	r := &measuredRow{ref: ref, id: id}
	x.mu.Lock()
	x.rows[k] = r
	if id != 0 {
		x.ids[id] = k
	}
	x.mu.Unlock()
	owner, ok := ownerFrom(ctx)
	if !ok {
		return
	}
	owner.OnCleanup(func() {
		x.group.Unobserve(id)
		x.mu.Lock()
		defer x.mu.Unlock()
		delete(x.ids, id)
		if x.rows[k] != r {
			return
		}
		delete(x.rows, k)
		if i := x.indexLocked(k); i >= 0 {
			// Its height can change unseen from now on. Keep the last one as
			// the guess, and measure again when the row is drawn again.
			x.model.live[i] = false
		}
	})
}

// writeScroll moves the page to the model's scroll offset.
func (x *measurer[K, T]) writeScroll() {
	x.mu.Lock()
	m := &x.model
	if !x.unwritten || !x.mounted || x.disposed {
		x.mu.Unlock()
		return
	}
	x.unwritten = false
	want := m.scroll
	toEnd := m.aim == aimEnd || (m.stick && m.atEnd)
	x.mu.Unlock()

	if toEnd {
		// The container can have padding of its own, which the model does not see.
		want = math.Max(want, x.container.ScrollHeight())
	}
	x.container.SetScrollTop(want)
	// The browser clamps and rounds. Go on from what the page really shows.
	got := x.container.ScrollTop()

	x.mu.Lock()
	m.scroll = got
	m.settleAim()
	x.mu.Unlock()
	x.requestFrame()
}

// onScroll follows the reader.
func (x *measurer[K, T]) onScroll(scroll float64) {
	stick := x.model.stick // never changes
	atMax := stick && x.atMax(scroll)
	used := x.usedRows()

	x.mu.Lock()
	m := &x.model
	if math.Abs(scroll-m.scroll) > 1 {
		m.aim = aimNone
	}
	switch {
	case atMax:
		m.atEnd = true
	case scroll < m.scroll-0.5:
		// Only moving up leaves the end. Content that grew since the last
		// correction also puts the offset short of the end.
		m.atEnd = false
	}
	m.scroll = scroll
	changed := !x.adopting && m.redraw(x.indexesLocked(used))
	x.mu.Unlock()
	if changed {
		x.publish()
	}
}

// atMax reports whether scroll is the end of the page's scroll range.
// scrollHeight and clientHeight are rounded, so it allows for two pixels.
func (x *measurer[K, T]) atMax(scroll float64) bool {
	return scroll >= x.container.ScrollHeight()-x.container.ClientHeight()-2
}

// onResize takes the sizes the browser reports between layout and paint.
func (x *measurer[K, T]) onResize(changes []observers.ResizeGroupEntry) {
	scroll := x.container.ScrollTop()
	atMax := x.atMax(scroll)
	viewport := readClientHeight(x.container)

	x.mu.Lock()
	if x.disposed || !x.mounted {
		x.mu.Unlock()
		return
	}
	m := &x.model
	sizes := make([]rowSize, 0, len(changes))
	newViewport := m.viewport
	for _, c := range changes {
		if c.Size == (observers.SizeEntry{}) {
			continue // Hidden with display:none, which says nothing about the row.
		}
		if c.ID == x.containerID {
			newViewport = c.Size.Height
			if viewport > 0 {
				newViewport = viewport
			}
			continue
		}
		if k, ok := x.ids[c.ID]; ok {
			if i := x.indexLocked(k); i >= 0 {
				sizes = append(sizes, rowSize{index: i, height: c.Size.Height})
			}
		}
	}
	if len(sizes) == 0 && newViewport == m.viewport {
		x.mu.Unlock()
		return
	}
	// New rows that are shorter than their guess can shorten the page so far that
	// the browser moved the reader up in this layout. Undo that. Any other
	// difference is a scroll whose event has not arrived yet.
	if clamped := scroll < m.scroll && atMax; !clamped {
		m.scroll = scroll
	}
	if x.adopting {
		m.atEnd = m.stick && atMax
	}
	m.resize(sizes, newViewport, !x.adopting)
	x.adopting = false
	x.unwritten = m.scroll != scroll
	if !x.unwritten {
		m.settleAim()
	}
	x.mu.Unlock()

	x.publish()
	x.requestFrame()
}

// requestFrame draws the missing rows in the next animation frame, if any.
func (x *measurer[K, T]) requestFrame() {
	x.mu.Lock()
	if x.disposed || x.frameQueued || x.model.wanted() == x.model.window {
		x.mu.Unlock()
		return
	}
	x.frameQueued = true
	x.mu.Unlock()
	x.nextFrame(x.onFrame)
}

func (x *measurer[K, T]) onFrame() {
	used := x.usedRows()
	x.mu.Lock()
	x.frameQueued = false
	changed := x.model.redraw(x.indexesLocked(used))
	x.mu.Unlock()
	if changed {
		x.publish()
	}
}

// jump runs a ScrollController call. set changes the model's target.
func (x *measurer[K, T]) jump(set func(m *measureModel[K])) {
	used := x.usedRows()
	x.mu.Lock()
	m := &x.model
	m.aim, m.atEnd = aimNone, false
	set(m)
	if !x.mounted {
		x.mu.Unlock()
		return
	}
	if px, ok := m.goal(); ok {
		m.scroll = px
	}
	m.redraw(x.indexesLocked(used))
	x.unwritten = true
	x.mu.Unlock()
	x.publish()
}

func (x *measurer[K, T]) scrollToOffset(px float64) {
	x.jump(func(m *measureModel[K]) {
		if !x.mounted {
			x.start = px
			return
		}
		m.scroll = px
	})
}

func (x *measurer[K, T]) scrollToRow(index int) {
	x.jump(func(m *measureModel[K]) {
		if n := len(m.keys); n > 0 {
			m.aim, m.aimKey = aimRow, m.keys[min(index, n-1)]
		}
	})
}

func (x *measurer[K, T]) scrollToEnd() {
	x.jump(func(m *measureModel[K]) { m.aim, m.atEnd = aimEnd, m.stick })
}

// measuredList is List with Options.Measure.
func measuredList[K comparable, T any](
	ctx context.Context,
	list *rx.KeyedList[K, T],
	opts Options,
	container *h.ElRef,
	render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) h.Node,
) h.Node {
	x := newMeasurer(ctx, list, opts, container)
	bindController(ctx, opts.Controller, scrollTargets{
		offset: x.scrollToOffset,
		row:    x.scrollToRow,
		end:    x.scrollToEnd,
	})

	rows := &view.ForNode{
		Rows: func(tok view.TrackToken) []view.ForRow {
			tr, ok := tok.(*rx.Track)
			if !ok || tr == nil {
				tr = rx.Untracked()
			}
			var out []view.ForRow
			for _, run := range x.drawn(tr).runs {
				for _, row := range list.RowsRangeSnapshot(tr, run.start, run.end) {
					out = append(out, view.ForRow{
						Key: h.KeyString(row.Key),
						Render: func(rowCtx context.Context) h.Node {
							ref := new(h.ElRef)
							return h.Div(
								measuredRowStyle,
								h.Ref(ref),
								css.BindPx("--fw-virt-gap", func(t *rx.Track) float64 { return x.drawn(t).gaps[row.Key] }),
								h.OnMount(func(mountCtx context.Context, _ *h.ElRef) { x.mountRow(mountCtx, row.Key, ref) }),
								render(rowCtx, row.Item, row.Index),
							)
						},
					})
				}
			}
			return out
		},
	}

	items := make([]h.Item, 0, 6+len(opts.ContainerItems))
	items = append(items, measuredContainerStyle)
	if opts.Height != "" {
		items = append(items, css.Height(opts.Height))
	}
	items = append(items,
		h.Ref(container),
		h.On("scroll", func(ev h.Event) { x.onScroll(readScrollTop(ev, container)) }, h.Passive()),
		h.OnMount(func(mountCtx context.Context, _ *h.ElRef) { x.mount(mountCtx) }),
	)
	items = append(items, opts.ContainerItems...)
	items = append(items, h.Div(
		measuredContentStyle,
		css.BindPx("--fw-virt-before", func(t *rx.Track) float64 { return x.layout(t).before }),
		css.BindPx("--fw-virt-after", func(t *rx.Track) float64 { return x.layout(t).after }),
		rows,
	))
	return h.Div(items...)
}
