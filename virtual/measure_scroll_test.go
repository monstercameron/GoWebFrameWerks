//go:build !js || !wasm

package virtual

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

func TestMeasuredScrollController(t *testing.T) {
	for _, stick := range []bool{false, true} {
		r := newMeasureRig(t, Options{StickToEnd: stick})
		first := func() int { r.draw(context.Background()); return r.drawn()[0] }
		r.x.scrollToRow(60)
		if got := r.drawn(); !slices.Contains(got, 60) {
			t.Errorf("stick %v: ScrollToIndex(60) drew %v", stick, got)
		}
		r.x.scrollToRow(1000)
		if got := r.drawn(); !slices.Contains(got, 99) {
			t.Errorf("stick %v: an index past the end drew %v", stick, got)
		}
		r.x.scrollToOffset(0)
		if got := first(); got != 0 {
			t.Errorf("stick %v: offset 0 starts at row %d", stick, got)
		}
		r.x.scrollToEnd()
		if got := r.drawn(); !slices.Contains(got, 99) {
			t.Errorf("stick %v: ScrollToEnd drew %v", stick, got)
		}
	}
}

// unmounted returns a measurer of n rows whose container is not mounted yet.
func unmounted(t *testing.T, ctx context.Context, n int, box *fakeBox) *measurer[int, int] {
	t.Helper()
	container := new(h.ElRef)
	container.Bind(box)
	list := rx.NewKeyedList(ascending(0, n), func(v int) int { return v })
	return newMeasurer(ctx, list, Options{ItemHeight: 50, Height: css.Px(100)}, container)
}

func TestMeasuredScrollBeforeMount(t *testing.T) {
	for name, tc := range map[string]struct {
		call func(x *measurer[int, int])
		want int
	}{
		"offset": {func(x *measurer[int, int]) { x.scrollToOffset(1000) }, 20},
		"row":    {func(x *measurer[int, int]) { x.scrollToRow(30) }, 30},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			x := unmounted(t, ctx, 100, &fakeBox{height: 5000})
			tc.call(x)
			x.mount(ctx)
			if run := x.model.visible(); run.start != tc.want {
				t.Errorf("the first visible row is %d, want %d", run.start, tc.want)
			}
		})
	}
}

// A reader who scrolled the server's page before the client ran stays there.
func TestMeasuredListAdoptsAScrolledPage(t *testing.T) {
	mocks := observers.NewMocks()
	ctx, owner := rx.NewRootContext(observers.WithMocks(context.Background(), mocks))
	defer owner.Dispose()
	box := &fakeBox{top: 2000, height: 5000}
	x := unmounted(t, ctx, 100, box)
	x.mount(ctx)
	if box.top != 2000 || x.model.scroll != 2000 {
		t.Fatalf("mounting moved the page to %v, the model is at %v", box.top, x.model.scroll)
	}
	mocks.TriggerResize(x.container, observers.SizeEntry{Width: 200, Height: 400})
	if x.model.viewport != 400 {
		t.Errorf("viewport = %v after the container became 400px high", x.model.viewport)
	}
	if run := x.model.visible(); run.start != 40 || run.end != 48 {
		t.Errorf("visible rows = %+v, want 40 to 48", run)
	}
}

func TestMeasuredListAfterDisposal(t *testing.T) {
	r := newMeasureRig(t, Options{})
	r.owner.Dispose()
	rev, writes := r.x.rev, r.box.writes
	r.x.scrollToRow(50)
	r.x.onResize([]observers.ResizeGroupEntry{{ID: 1, Size: observers.SizeEntry{Height: 90}}})
	if r.x.rev != rev || r.box.writes != writes {
		t.Error("a disposed list still updates the page")
	}
}

func TestMeasurerWithoutOwnerOrRows(t *testing.T) {
	x := unmounted(t, context.Background(), 0, &fakeBox{})
	x.mount(context.Background())
	x.mountRow(context.Background(), 1, new(h.ElRef))
	x.scrollToRow(3)
	x.scrollToEnd()
	if got := x.model.total(); got != 0 {
		t.Errorf("an empty list is %vpx high", got)
	}
	if owner, ok := ownerFrom(nil); ok || owner != nil {
		t.Error("a nil context has an owner")
	}
}

func TestMeasuredAimAtRemovedRow(t *testing.T) {
	r := newMeasureRig(t, Options{})
	r.x.scrollToRow(60)
	r.list.SetAll(ascending(0, 50))
	if run := r.x.drawn(rx.Untracked()).runs; len(run) == 0 || run[len(run)-1].end > 50 {
		t.Errorf("drew %+v of 50 rows", run)
	}
}

func TestNilTableParts(t *testing.T) {
	if got := (*TableSort)(nil).State(rx.Untracked()); got != (TableSortState{}) {
		t.Errorf("nil TableSort: %+v", got)
	}
	if start, end := (*Paginator)(nil).SliceRange(rx.Untracked()); start != 0 || end != 0 {
		t.Errorf("nil Paginator: %d to %d", start, end)
	}
}
