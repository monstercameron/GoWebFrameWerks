// Package virtual provides windowed list virtualization for large rx.KeyedList
// collections using web/observers.ObserveResize and strict-CSP-safe css.BindPx.
package virtual

import (
	"context"
	"math"
	"strconv"
	"strings"
	"sync"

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

// ScrollController provides programmatic scrolling (ScrollToIndex, ScrollToTop,
// ScrollToEnd, ScrollToOffset) for a virtual.List instance.
type ScrollController struct {
	mu      sync.Mutex
	targets scrollTargets
}

// scrollTargets holds the scroll functions of one list.
type scrollTargets struct {
	offset func(px float64)
	row    func(index int)
	end    func()
}

// NewScrollController creates an unbound ScrollController to pass in Options.Controller.
func NewScrollController() *ScrollController {
	return &ScrollController{}
}

func (c *ScrollController) bind(targets scrollTargets) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.targets = targets
	c.mu.Unlock()
}

func (c *ScrollController) unbind() {
	c.bind(scrollTargets{})
}

func (c *ScrollController) bound() scrollTargets {
	if c == nil {
		return scrollTargets{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.targets
}

// bindController binds c until the Owner of ctx is disposed.
func bindController(ctx context.Context, c *ScrollController, targets scrollTargets) {
	if c == nil {
		return
	}
	c.bind(targets)
	if ctx == nil {
		return
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(c.unbind)
	}
}

// ScrollToOffset scrolls the bound virtual.List to the given pixel offset.
func (c *ScrollController) ScrollToOffset(px float64) {
	if c == nil {
		return
	}
	if px < 0 || math.IsNaN(px) || math.IsInf(px, 0) {
		px = 0
	}
	if fn := c.bound().offset; fn != nil {
		fn(px)
	}
}

// ScrollToTop scrolls the bound virtual.List back to the top (offset 0).
func (c *ScrollController) ScrollToTop() {
	c.ScrollToOffset(0)
}

// ScrollToEnd scrolls the bound virtual.List to its last row. With
// Options.Measure it stays at the end while the rows there are measured.
func (c *ScrollController) ScrollToEnd() {
	if fn := c.bound().end; fn != nil {
		fn()
	}
}

// ScrollToIndex scrolls the bound virtual.List so row index appears at the top
// of the viewport. Works for both fixed-height and variable-height lists. With
// Options.Measure the row stays at the top while the rows around it are measured.
func (c *ScrollController) ScrollToIndex(index int) {
	if c == nil {
		return
	}
	if index < 0 {
		index = 0
	}
	if fn := c.bound().row; fn != nil {
		fn(index)
	}
}

// Options configures windowed list virtualization in List.
type Options struct {
	// ItemHeight is the fixed height in pixels of each rendered row.
	// When ItemHeightFn is set, ItemHeight also serves as the fallback height
	// if ItemHeightFn returns <= 0, NaN, or Inf.
	ItemHeight float64
	// Overscan is the number of extra rows to render above and below the
	// visible viewport. Values <= 0 default to 5.
	Overscan int
	// ViewportHeight is an optional initial fallback viewport height in pixels used
	// before web/observers.ObserveResize reports the container height (primarily for
	// fluid containers such as Height: css.Percent(100) or CSS grid sizing). When
	// Height is a pixel length (e.g. css.Px(500)) and ViewportHeight is 0, List
	// automatically derives ViewportHeight from Height so you only need to set Height.
	ViewportHeight float64
	// Height, when non-empty, applies css.Height(Height) directly to the scroll
	// container so callers do not need wrapper grid/flex sizing tricks. Pixel lengths
	// (e.g. css.Px(500)) also initialize the initial viewport range height when
	// ViewportHeight is 0.
	Height css.Length
	// ContainerItems are additional items (h.ID, h.Data, tw.Class, css.Style,
	// h.Aria, h.Role, etc.) appended directly to the scroll container element.
	ContainerItems []h.Item
	// ItemHeightFn optionally computes a variable height in pixels for row
	// index. When nil, List uses the O(1) fixed-height ItemHeight fast path.
	// Values <= 0, NaN, or Inf fall back to ItemHeight.
	ItemHeightFn func(index int) float64
	// Controller optionally binds a ScrollController for imperative
	// ScrollToIndex / ScrollToTop / ScrollToOffset calls.
	Controller *ScrollController
	// ContainerRef optionally receives the scroll container element. List
	// observes the element through this ref, so a caller that passes the same
	// ref to a testkit or observer can target the container it resizes. When
	// nil, List uses an internal ref.
	ContainerRef *h.ElRef
	// Measure is for rows whose height is only known once they are drawn, such
	// as chat messages or cards with pictures. ItemHeightFn and ItemHeight are
	// then only the first guess for a row. The list measures every row it draws
	// and corrects the scroll offset before the browser paints, so the rows the
	// reader sees stay in place when rows above them turn out taller or shorter,
	// or are added or removed. The row with the focus and rows with selected text
	// stay drawn when they are scrolled out of view. Each row is wrapped in a div.
	Measure bool
	// StickToEnd keeps a list with Measure at its end while content is added or
	// grows there, for chats and logs. It stops when the reader scrolls up and
	// starts again when they are back at the end. A list that is empty or fits
	// its container is at its end. A longer one starts at the top: call
	// Controller.ScrollToEnd to open it at the end. It has no effect without
	// Measure.
	StickToEnd bool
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

// ComputeVariableRange computes the visible row window [Start:End], top
// translation offset, and total scrollable height for a variable-height
// virtualized list using O(log N) binary search over prefix-sum offsets.
//
// offsets must have length totalCount+1 with offsets[0] == 0 and
// offsets[i+1] == offsets[i] + height(i) for each row i in [0, totalCount).
func ComputeVariableRange(scrollTop, viewportHeight float64, offsets []float64, overscan int) Range {
	totalCount := len(offsets) - 1
	if totalCount <= 0 {
		return Range{}
	}
	totalHeight := offsets[totalCount]
	if totalHeight <= 0 || math.IsNaN(totalHeight) || math.IsInf(totalHeight, 0) {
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

	maxScroll := math.Max(0, totalHeight-viewportHeight)
	if scrollTop > maxScroll {
		scrollTop = maxScroll
	}

	// firstVisible is the smallest row index i in [0, totalCount] such that
	// offsets[i+1] > scrollTop (i.e. row i extends past the top of the viewport).
	lo, hi := 0, totalCount
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if offsets[mid+1] <= scrollTop {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	firstVisible := lo

	// endVisible is the smallest index i in [0, totalCount] such that
	// offsets[i] >= scrollTop + viewportHeight.
	viewBottom := scrollTop + viewportHeight
	lo, hi = 0, totalCount
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if offsets[mid] < viewBottom {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	endVisible := lo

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
		OffsetTop:   offsets[start],
		TotalHeight: totalHeight,
	}
}

func buildVariableOffsets(n int, fallback float64, fn func(index int) float64) []float64 {
	if n <= 0 {
		return nil
	}
	fallbackValid := fallback > 0 && !math.IsNaN(fallback) && !math.IsInf(fallback, 0)
	offsets := make([]float64, n+1)
	var sum float64
	for i := 0; i < n; i++ {
		rowH := fn(i)
		if rowH <= 0 || math.IsNaN(rowH) || math.IsInf(rowH, 0) {
			if fallbackValid {
				rowH = fallback
			} else {
				rowH = 0
			}
		}
		sum += rowH
		offsets[i+1] = sum
	}
	return offsets
}

// initialViewport returns the viewport height to assume before the container is
// measured.
func initialViewport(opts Options) float64 {
	px := opts.ViewportHeight
	if px < 0 || math.IsNaN(px) || math.IsInf(px, 0) {
		px = 0
	}
	if px == 0 && opts.Height != "" {
		px = parsePxLength(string(opts.Height))
	}
	return px
}

type listState struct {
	scrollTop      *rx.Signal[float64]
	viewportHeight *rx.Signal[float64]
	itemHeight     float64
	overscan       int
	rangeAt        func(t *rx.Track) Range
	offsetForIndex func(index int) float64
}

func newListState[K comparable, T any](ctx context.Context, list *rx.KeyedList[K, T], opts Options) *listState {
	overscan := opts.Overscan
	if overscan <= 0 {
		overscan = defaultOverscan
	}

	st := &listState{
		scrollTop:      rx.New(0.0),
		viewportHeight: rx.New(initialViewport(opts)),
		itemHeight:     opts.ItemHeight,
		overscan:       overscan,
	}

	var evalRange func(t *rx.Track) Range
	if opts.ItemHeightFn == nil {
		st.offsetForIndex = func(index int) float64 {
			if index <= 0 || st.itemHeight <= 0 || math.IsNaN(st.itemHeight) || math.IsInf(st.itemHeight, 0) {
				return 0
			}
			n := list.PeekLen()
			if n <= 0 {
				return 0
			}
			if index >= n {
				index = n - 1
			}
			return float64(index) * st.itemHeight
		}
		evalRange = func(t *rx.Track) Range {
			return ComputeRange(
				st.scrollTop.Get(t),
				st.viewportHeight.Get(t),
				st.itemHeight,
				list.Len(t),
				st.overscan,
			)
		}
	} else {
		itemHeightFn := opts.ItemHeightFn
		fallbackHeight := st.itemHeight
		var (
			cacheMu      sync.Mutex
			cacheValid   bool
			cacheVer     uint64
			cacheLen     int
			cacheOffsets []float64
		)
		evalOffsets := func(t *rx.Track) []float64 {
			ver := list.OrderVersion(t)
			n := list.Len(t)
			cacheMu.Lock()
			if cacheValid && cacheVer == ver && cacheLen == n {
				out := cacheOffsets
				cacheMu.Unlock()
				return out
			}
			cacheMu.Unlock()

			offsets := buildVariableOffsets(n, fallbackHeight, itemHeightFn)

			cacheMu.Lock()
			cacheVer = ver
			cacheLen = n
			cacheOffsets = offsets
			cacheValid = true
			cacheMu.Unlock()
			return offsets
		}

		offsetsAt := evalOffsets
		if ctx != nil {
			if _, ok := rx.OwnerFromContext(ctx); ok {
				offsetsMemo := rx.NewMemoEqual(ctx, nil, evalOffsets)
				offsetsAt = offsetsMemo.Get
			}
		}

		st.offsetForIndex = func(index int) float64 {
			if index <= 0 {
				return 0
			}
			offsets := offsetsAt(rx.Untracked())
			if len(offsets) <= 1 {
				return 0
			}
			maxIdx := len(offsets) - 2
			if index > maxIdx {
				index = maxIdx
			}
			return offsets[index]
		}

		evalRange = func(t *rx.Track) Range {
			return ComputeVariableRange(
				st.scrollTop.Get(t),
				st.viewportHeight.Get(t),
				offsetsAt(t),
				st.overscan,
			)
		}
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
// css.BindPx custom properties. With Options.Measure the rows are in normal flow
// and their heights are measured as they are drawn.
func List[K comparable, T any](
	ctx context.Context,
	list *rx.KeyedList[K, T],
	opts Options,
	render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) h.Node,
) h.Node {
	if list == nil || render == nil {
		return h.None()
	}

	containerRef := opts.ContainerRef
	if containerRef == nil {
		containerRef = new(h.ElRef)
	}
	if opts.Measure {
		return measuredList(ctx, list, opts, containerRef, render)
	}
	st := newListState(ctx, list, opts)
	scrollTo := func(px float64) {
		if px < 0 || math.IsNaN(px) || math.IsInf(px, 0) {
			px = 0
		}
		st.scrollTop.Set(px)
		writeScrollTop(containerRef, px)
	}
	bindController(ctx, opts.Controller, scrollTargets{
		offset: scrollTo,
		row:    func(index int) { scrollTo(st.offsetForIndex(index)) },
		end: func() {
			total := st.rangeAt(rx.Untracked()).TotalHeight
			scrollTo(math.Max(0, total-st.viewportHeight.Peek()))
		},
	})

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
			r := st.rangeAt(tr)
			visible := list.RowsRangeSnapshot(tr, r.Start, r.End)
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

	containerItems := make([]h.Item, 0, 6+len(opts.ContainerItems))
	containerItems = append(containerItems, containerStyle)
	if opts.Height != "" {
		containerItems = append(containerItems, css.Height(opts.Height))
	}
	containerItems = append(containerItems,
		h.Ref(containerRef),
		h.On("scroll", func(ev h.Event) {
			st.scrollTop.Set(readScrollTop(ev, containerRef))
		}, h.Passive()),
		h.OnMount(func(mountCtx context.Context, _ *h.ElRef) {
			if ch := readClientHeight(containerRef); ch > 0 {
				st.viewportHeight.Set(ch)
			}
			sizeRead := observers.ObserveResize(mountCtx, observeTarget(containerRef))
			if mountCtx != nil {
				if _, ok := rx.OwnerFromContext(mountCtx); ok {
					rx.Effect(mountCtx, func(_ context.Context, t *rx.Track) {
						sz := sizeRead(t)
						if sz.Height > 0 {
							st.viewportHeight.Set(sz.Height)
						}
					})
				}
			}
		}),
	)
	if len(opts.ContainerItems) > 0 {
		containerItems = append(containerItems, opts.ContainerItems...)
	}
	containerItems = append(containerItems,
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
	return h.Div(containerItems...)
}

func parsePxLength(s string) float64 {
	s = strings.TrimSpace(s)
	if len(s) < 3 || !strings.HasSuffix(s, "px") {
		return 0
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s[:len(s)-2]), 64)
	if err != nil || v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}
