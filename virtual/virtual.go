// Package virtual provides windowed list virtualization for large rx.KeyedList
// collections using web/observers.ObserveResize and strict-CSP-safe css.BindPx.
package virtual

import (
	"context"
	"math"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

const defaultOverscan = 5

var (
	containerStyle = css.Style(
		css.Position("relative"),
		css.RawDecl("overflow-y", "auto"),
	)

	spacerStyle = css.Style(
		css.Position("relative"),
		css.WidthFull(),
		css.Height(css.Var("--fw-virt-total")),
	)

	windowStyle = css.Style(
		css.Position("absolute"),
		css.Top(css.Zero),
		css.Left(css.Zero),
		css.Right(css.Zero),
		css.Transform("translateY(var(--fw-virt-offset))"),
	)
)

// Options configures windowed list virtualization in List.
type Options struct {
	// ItemHeight is the fixed height in pixels of each rendered row.
	ItemHeight float64
	// Overscan is the number of extra rows to render above and below the
	// visible viewport. Values <= 0 default to 5.
	Overscan int
	// ViewportHeight is the initial fallback viewport height in pixels used
	// before web/observers.ObserveResize reports the container height.
	ViewportHeight float64
}

// Range describes the half-open visible slice [Start:End] and pixel offsets
// for a virtualized list.
type Range struct {
	Start       int
	End         int
	OffsetTop   float64
	TotalHeight float64
}

// ComputeRange computes the visible row window [Start:End], top translation
// offset, and total scrollable height for a fixed-height virtualized list.
func ComputeRange(scrollTop, viewportHeight, itemHeight float64, totalCount, overscan int) Range {
	if totalCount <= 0 || itemHeight <= 0 || math.IsNaN(itemHeight) || math.IsInf(itemHeight, 0) {
		return Range{}
	}
	if scrollTop < 0 || math.IsNaN(scrollTop) || math.IsInf(scrollTop, 0) {
		scrollTop = 0
	}
	if viewportHeight < 0 || math.IsNaN(viewportHeight) || math.IsInf(viewportHeight, 0) {
		viewportHeight = 0
	}
	if overscan < 0 {
		overscan = 0
	}

	totalHeight := float64(totalCount) * itemHeight
	maxScroll := math.Max(0, totalHeight-viewportHeight)
	if scrollTop > maxScroll {
		scrollTop = maxScroll
	}
	firstVisible := int(math.Floor(scrollTop / itemHeight))
	if firstVisible < 0 {
		firstVisible = 0
	}
	if firstVisible > totalCount {
		firstVisible = totalCount
	}

	endVisible := int(math.Ceil((scrollTop + viewportHeight) / itemHeight))
	if endVisible < 0 {
		endVisible = 0
	}
	if endVisible > totalCount {
		endVisible = totalCount
	}

	start := firstVisible - overscan
	if start < 0 {
		start = 0
	}
	end := endVisible + overscan
	if end > totalCount {
		end = totalCount
	}
	if start > end {
		start = end
	}

	return Range{
		Start:       start,
		End:         end,
		OffsetTop:   float64(start) * itemHeight,
		TotalHeight: totalHeight,
	}
}

type listState struct {
	scrollTop      *rx.Signal[float64]
	viewportHeight *rx.Signal[float64]
	itemHeight     float64
	overscan       int
	rangeAt        func(t *rx.Track) Range
}

func newListState[K comparable, T any](ctx context.Context, list *rx.KeyedList[K, T], opts Options) *listState {
	overscan := opts.Overscan
	if overscan <= 0 {
		overscan = defaultOverscan
	}
	initVH := opts.ViewportHeight
	if initVH < 0 || math.IsNaN(initVH) || math.IsInf(initVH, 0) {
		initVH = 0
	}

	st := &listState{
		scrollTop:      rx.New(0.0),
		viewportHeight: rx.New(initVH),
		itemHeight:     opts.ItemHeight,
		overscan:       overscan,
	}

	evalRange := func(t *rx.Track) Range {
		return ComputeRange(
			st.scrollTop.Get(t),
			st.viewportHeight.Get(t),
			st.itemHeight,
			list.Len(t),
			st.overscan,
		)
	}

	if ctx != nil {
		if _, ok := rx.OwnerFromContext(ctx); ok {
			memo := rx.NewMemo(ctx, evalRange)
			st.rangeAt = memo.Get
			return st
		}
	}
	st.rangeAt = evalRange
	return st
}

// List renders only the visible window [Start:End] (plus overscan) of list
// inside a scrollable container, tracking container resize via
// web/observers.ObserveResize and updating layout offsets via strict-CSP-safe
// css.BindPx custom properties.
func List[K comparable, T any](
	ctx context.Context,
	list *rx.KeyedList[K, T],
	opts Options,
	render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) h.Node,
) h.Node {
	if list == nil || render == nil {
		return h.None()
	}

	st := newListState(ctx, list, opts)
	var containerRef h.ElRef

	totalHeight := func(t *rx.Track) float64 {
		return st.rangeAt(t).TotalHeight
	}
	offsetTop := func(t *rx.Track) float64 {
		return st.rangeAt(t).OffsetTop
	}

	windowRows := &view.ForNode{
		Rows: func(tok view.TrackToken) []view.ForRow {
			tr, ok := tok.(*rx.Track)
			if !ok || tr == nil {
				tr = rx.Untracked()
			}
			snap := list.RowsSnapshot(tr)
			r := st.rangeAt(tr)

			start := min(max(r.Start, 0), len(snap))
			end := min(max(r.End, start), len(snap))

			visible := snap[start:end]
			rows := make([]view.ForRow, len(visible))
			for i := range visible {
				row := visible[i]
				rows[i] = view.ForRow{
					Key: h.KeyString(row.Key),
					Render: func(rowCtx context.Context) h.Node {
						return render(rowCtx, row.Item, row.Index)
					},
				}
			}
			return rows
		},
	}

	return h.Div(
		containerStyle,
		h.Ref(&containerRef),
		h.On("scroll", func(ev h.Event) {
			st.scrollTop.Set(readScrollTop(ev, &containerRef))
		}, h.Passive()),
		h.OnMount(func(mountCtx context.Context, el *h.ElRef) {
			if ch := readClientHeight(el); ch > 0 {
				st.viewportHeight.Set(ch)
			}
			sizeRead := observers.ObserveResize(mountCtx, observeTarget(el))
			if mountCtx != nil {
				if _, ok := rx.OwnerFromContext(mountCtx); ok {
					rx.Effect(mountCtx, func(_ context.Context, t *rx.Track) {
						sz := sizeRead.Get(t)
						if sz.Height > 0 {
							st.viewportHeight.Set(sz.Height)
						}
					})
				}
			}
		}),
		h.Div(
			spacerStyle,
			css.BindPx("--fw-virt-total", totalHeight),
			h.Div(
				windowStyle,
				css.BindPx("--fw-virt-offset", offsetTop),
				windowRows,
			),
		),
	)
}
