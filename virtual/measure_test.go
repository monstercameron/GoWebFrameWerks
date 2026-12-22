//go:build !js || !wasm

package virtual

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

// fakeBox is a scroll container that scrolls exactly as told.
type fakeBox struct {
	view.ElementHandle
	top, client, height float64
	writes              int
}

func (b *fakeBox) ScrollTop() float64    { return b.top }
func (b *fakeBox) ClientHeight() float64 { return b.client }
func (b *fakeBox) ScrollHeight() float64 { return b.height }
func (b *fakeBox) SetScrollTop(px float64) {
	b.top = px
	b.writes++
}

type measureRig struct {
	x      *measurer[int, int]
	list   *rx.KeyedList[int, int]
	box    *fakeBox
	mocks  *observers.Mocks
	owner  *rx.Owner
	rows   map[int]*h.ElRef
	owners map[int]*rx.Owner
	frames []func()
}

// newMeasureRig mounts a list of 100 rows of 50px in a 100px container, without
// a renderer: draw mounts the rows the layout asks for.
func newMeasureRig(t *testing.T, opts Options) *measureRig {
	t.Helper()
	r := &measureRig{
		mocks:  observers.NewMocks(),
		box:    &fakeBox{height: 5000},
		rows:   make(map[int]*h.ElRef),
		owners: make(map[int]*rx.Owner),
	}
	ctx, owner := rx.NewRootContext(observers.WithMocks(context.Background(), r.mocks))
	t.Cleanup(owner.Dispose)
	r.owner = owner
	r.list = rx.NewKeyedList(ascending(0, 100), func(v int) int { return v })
	opts.ItemHeight, opts.Height, opts.Overscan = 50, css.Px(100), 2
	container := new(h.ElRef)
	container.Bind(r.box)
	r.x = newMeasurer(ctx, r.list, opts, container)
	r.x.nextFrame = func(fn func()) { r.frames = append(r.frames, fn) }
	r.x.stop = func() { r.frames = nil }
	r.x.mount(ctx)
	r.draw(ctx)
	return r
}

func (r *measureRig) drawn() []int {
	var out []int
	for _, run := range r.x.drawn(rx.Untracked()).runs {
		for i := run.start; i < run.end; i++ {
			k, _ := r.list.PeekAt(i)
			out = append(out, k)
		}
	}
	return out
}

func (r *measureRig) draw(ctx context.Context) {
	want := r.drawn()
	for k, o := range r.owners {
		if !slices.Contains(want, k) {
			o.Dispose()
			delete(r.owners, k)
			delete(r.rows, k)
		}
	}
	for _, k := range want {
		if r.rows[k] == nil {
			r.owners[k] = r.owner.NewChild()
			r.rows[k] = new(h.ElRef)
			r.x.mountRow(rx.WithOwner(ctx, r.owners[k]), k, r.rows[k])
		}
	}
}

func (r *measureRig) measure(k int, px float64) {
	r.mocks.TriggerResize(r.rows[k], observers.SizeEntry{Width: 200, Height: px})
}

func TestMeasureCorrectsScrollWhenRowAboveChanges(t *testing.T) {
	r := newMeasureRig(t, Options{})
	r.box.top = 200
	r.x.onScroll(200)
	r.draw(r.x.ctx)
	if got, want := r.drawn(), ascending(2, 8); !slices.Equal(got, want) {
		t.Fatalf("drawn rows: got %v, want %v", got, want)
	}
	for k := range r.rows {
		r.measure(k, 50)
	}
	if r.box.writes != 0 {
		t.Fatalf("scroll writes for exact guesses: got %d, want 0", r.box.writes)
	}

	r.measure(3, 130)
	if r.box.top != 280 {
		t.Fatalf("scroll after a row above grew by 80: got %v, want 280", r.box.top)
	}
	r.measure(5, 90)
	if r.box.top != 280 {
		t.Fatalf("scroll after a visible row grew: got %v, want 280", r.box.top)
	}
	// Zero by zero is what a hidden element reports.
	r.mocks.TriggerResize(r.rows[3], observers.SizeEntry{})
	if r.box.top != 280 {
		t.Fatalf("scroll after the list was hidden: got %v, want 280", r.box.top)
	}
}

func TestMeasureDrawsMissingRowsInTheNextFrame(t *testing.T) {
	r := newMeasureRig(t, Options{})
	before := r.drawn()
	for _, k := range before {
		r.measure(k, 10)
	}
	if got := r.drawn(); !slices.Equal(got, before) {
		t.Fatalf("rows drawn inside the resize callback: got %v, want %v", got, before)
	}
	if len(r.frames) != 1 {
		t.Fatalf("requested frames: got %d, want 1", len(r.frames))
	}
	r.frames[0]()
	if got := r.drawn(); len(got) <= len(before) {
		t.Fatalf("rows after the frame: got %v, want more than %v", got, before)
	}
}

func TestMeasureKeepsRowsInUse(t *testing.T) {
	r := newMeasureRig(t, Options{})
	focused := r.rows[1]
	r.x.inUse = func(*h.ElRef) func(*h.ElRef) bool {
		if focused == nil {
			return nil
		}
		return func(row *h.ElRef) bool { return row == focused }
	}
	scroll := func(px float64) {
		r.box.top = px
		r.x.onScroll(px)
		r.draw(r.x.ctx)
	}
	scroll(2500)
	layout := r.x.layout(rx.Untracked())
	if got := r.drawn()[:2]; !slices.Equal(got, []int{1, 48}) {
		t.Fatalf("first drawn rows: got %v, want [1 48]", got)
	}
	if layout.before != 50 || layout.rows.gaps[48] != 48*50-100 {
		t.Fatalf("space around the kept row: got %v and %v, want 50 and 2300", layout.before, layout.rows.gaps[48])
	}
	focused = nil
	scroll(2600)
	if got := r.drawn()[0]; got != 50 {
		t.Fatalf("first drawn row without focus: got %d, want 50", got)
	}
}

func TestMeasureDisposal(t *testing.T) {
	r := newMeasureRig(t, Options{})
	r.x.scrollToRow(60)
	row := r.rows[0]
	r.measure(0, 10)
	r.owner.Dispose()
	if len(r.x.rows) != 0 || len(r.x.ids) != 0 || len(r.frames) != 0 {
		t.Fatalf("left after disposal: %d rows, %d ids, %d frames", len(r.x.rows), len(r.x.ids), len(r.frames))
	}
	writes := r.box.writes
	r.mocks.TriggerResize(row, observers.SizeEntry{Width: 1, Height: 999})
	r.list.Prepend(-1)
	if r.box.writes != writes {
		t.Fatal("a disposed list wrote the scroll offset")
	}
}

func TestStickToEndFollowsOnlyAtTheEnd(t *testing.T) {
	r := newMeasureRig(t, Options{StickToEnd: true})
	r.x.scrollToEnd()
	if r.box.top != 5000 {
		t.Fatalf("scroll: got %v, want the container's scroll height", r.box.top)
	}
	r.box.height = 5050
	r.list.Append(100)
	if r.box.top != 5050 {
		t.Fatalf("scroll after an append at the end: got %v, want 5050", r.box.top)
	}
	r.box.top = 3000
	r.x.onScroll(3000)
	r.box.height = 5100
	r.list.Append(101)
	if r.box.top != 3000 {
		t.Fatalf("scroll after an append further up: got %v, want 3000", r.box.top)
	}
}
