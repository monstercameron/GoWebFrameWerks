// Package enterprisegrid implements Example 09: a 1,000-row live telemetry
// and order-book grid demonstrating O(1) KeyedList cell updates, O(1) Selector
// row highlighting, LIS keyed reconciliation, ErrorBoundary panic containment
// with reset(), and Portal/PortalSlot inspector drawers.
package enterprisegrid

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// DefaultRowCount is the initial number of rows in the enterprise order-book grid.
const DefaultRowCount = 1000

// GridRow represents one telemetry / order-book row in the live grid.
type GridRow struct {
	ID        int
	Symbol    string
	Side      string
	Price     float64
	Size      int
	SpreadBps float64
	LatencyUs int
	Status    string
}

// GridModel holds the reactive state for the 1,000-row grid, selection,
// filtering, and isolated widget fault injection.
type GridModel struct {
	Rows         *rx.KeyedList[int, GridRow]
	SelectedID   *rx.Signal[int]
	IsSelected   *rx.Selector[int]
	FilterSide   *rx.Signal[string]
	TickCount    *rx.Signal[int]
	FaultyWidget *rx.Signal[bool]

	rt       *rx.Runtime
	allRows  []GridRow
	tickStep int
}

var (
	symbols = [...]string{"NVDA", "AAPL", "MSFT", "GOOG", "AMZN", "META", "TSLA", "AVGO", "AMD", "NFLX"}
	sides   = [...]string{"BID", "ASK"}
	statii  = [...]string{"ACTIVE", "ACTIVE", "ACTIVE", "THROTTLED"}
)

func buildInitialRows(count int) []GridRow {
	rows := make([]GridRow, count)
	for i := range count {
		id := i + 1
		sym := symbols[i%len(symbols)] + "-" + pad4(id)
		side := sides[i%2]
		price := 100.0 + float64((i*7)%500)*0.25
		size := 10 + ((i * 13) % 900)
		spread := 0.5 + float64((i*3)%40)*0.1
		lat := 12 + ((i * 17) % 180)
		status := statii[i%len(statii)]
		rows[i] = GridRow{
			ID:        id,
			Symbol:    sym,
			Side:      side,
			Price:     price,
			Size:      size,
			SpreadBps: spread,
			LatencyUs: lat,
			Status:    status,
		}
	}
	return rows
}

func pad4(n int) string {
	s := strconv.Itoa(n)
	switch len(s) {
	case 1:
		return "000" + s
	case 2:
		return "00" + s
	case 3:
		return "0" + s
	default:
		return s
	}
}

// NewGridModel constructs a 1,000-row GridModel bound to ctx's reactive Owner.
func NewGridModel(ctx context.Context) *GridModel {
	rt, _ := rx.RuntimeFromContext(ctx)
	initial := buildInitialRows(DefaultRowCount)
	selectedID := rx.New(-1)
	m := &GridModel{
		Rows:         rx.NewKeyedList(initial, func(r GridRow) int { return r.ID }),
		SelectedID:   selectedID,
		IsSelected:   rx.NewSelector(ctx, selectedID.Get),
		FilterSide:   rx.New("ALL"),
		TickCount:    rx.New(0),
		FaultyWidget: rx.New(false),
		rt:           rt,
		allRows:      initial,
	}
	return m
}

// SelectRow selects row id for O(1) highlight and inspector drawer display.
func (m *GridModel) SelectRow(id int) {
	if m == nil {
		return
	}
	if m.SelectedID.Peek() == id {
		m.SelectedID.Set(-1)
		return
	}
	m.SelectedID.Set(id)
}

// ClearSelection closes the inspector drawer and clears the active row highlight.
func (m *GridModel) ClearSelection() {
	if m == nil {
		return
	}
	m.SelectedID.Set(-1)
}

// UpdateCell updates a single row's price and size in O(1) without triggering
// structural list reconciliation.
func (m *GridModel) UpdateCell(id int, price float64, size int) bool {
	if m == nil {
		return false
	}
	if id >= 1 && id <= len(m.allRows) {
		m.allRows[id-1].Price = price
		m.allRows[id-1].Size = size
	}
	return m.Rows.UpdateKey(id, func(r *GridRow) {
		r.Price = price
		r.Size = size
	})
}

// TickBatch applies updates deterministic O(1) cell mutations in bounded reactive
// batches (chunked so each flush stays well under rx's per-flush iteration cap).
func (m *GridModel) TickBatch(updates int) {
	if m == nil || updates <= 0 {
		return
	}
	n := len(m.allRows)
	if n == 0 {
		return
	}
	m.tickStep++
	step := m.tickStep
	const chunkSize = 20
	for start := 0; start < updates; start += chunkSize {
		end := start + chunkSize
		if end > updates {
			end = updates
		}
		isLast := end == updates
		m.rt.Batch(func() {
			for i := start; i < end; i++ {
				idx := (step*37 + i*19) % n
				id := m.allRows[idx].ID
				delta := float64(((step+i)%7)-3) * 0.05
				nextPrice := m.allRows[idx].Price + delta
				if nextPrice < 1.0 {
					nextPrice = 100.0
				}
				nextSize := 10 + ((m.allRows[idx].Size + step + i*11) % 950)
				nextLat := 10 + ((m.allRows[idx].LatencyUs + step + i*5) % 200)
				m.allRows[idx].Price = nextPrice
				m.allRows[idx].Size = nextSize
				m.allRows[idx].LatencyUs = nextLat
				m.Rows.UpdateKey(id, func(r *GridRow) {
					r.Price = nextPrice
					r.Size = nextSize
					r.LatencyUs = nextLat
				})
			}
			if isLast {
				m.TickCount.Update(func(v int) int { return v + 1 })
			}
		})
	}
}

// SwapTopBottom exchanges the first and last visible rows to exercise h.For LIS moves.
func (m *GridModel) SwapTopBottom() bool {
	if m == nil {
		return false
	}
	n := m.Rows.PeekLen()
	if n < 2 {
		return false
	}
	return m.Rows.Swap(0, n-1)
}

// SetFilter filters visible rows by side ("ALL", "BID", or "ASK") via KeyedList.SetAll.
func (m *GridModel) SetFilter(side string) {
	if m == nil {
		return
	}
	if side != "BID" && side != "ASK" {
		side = "ALL"
	}
	m.rt.Batch(func() {
		m.FilterSide.Set(side)
		if side == "ALL" {
			m.Rows.SetAll(m.allRows)
			return
		}
		filtered := make([]GridRow, 0, len(m.allRows)/2)
		for _, r := range m.allRows {
			if r.Side == side {
				filtered = append(filtered, r)
			}
		}
		m.Rows.SetAll(filtered)
	})
}

// TriggerWidgetPanic sets FaultyWidget to true so the isolated ErrorBoundary panel panics.
func (m *GridModel) TriggerWidgetPanic() {
	if m == nil {
		return
	}
	m.FaultyWidget.Set(true)
}

// ResetWidget clears the injected fault state.
func (m *GridModel) ResetWidget() {
	if m == nil {
		return
	}
	m.FaultyWidget.Set(false)
}

var (
	pageStyle = css.Style(
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.FontSans(),
		css.MinHeightScreen(),
		css.Padding(css.Var("--space-lg")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
	)
	headerStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
		css.Padding(css.Var("--space-md")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
	)
	headerActionsStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
	)
	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("var(--fg-strong)"),
		css.Margin(css.Zero),
	)
	subtitleStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
		css.Margin(css.Zero),
	)
	badgeStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border-strong)"),
	)
	toolbarStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
		css.ItemsCenter(),
	)
	btnStyle = css.Style(
		css.Bg("var(--surface-alt)"),
		css.Color("var(--fg)"),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-sm")),
		css.FontSizeXS(),
		css.FontMedium(),
		css.Border("1px solid var(--border-strong)"),
		css.CursorPointer(),
		css.Hover(css.Bg("var(--surface-hover)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
	)
	btnDangerStyle = css.Style(
		css.Bg("var(--danger-bg)"),
		css.Color("var(--danger-fg)"),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-sm")),
		css.FontSizeXS(),
		css.FontMedium(),
		css.Border("1px solid var(--danger)"),
		css.CursorPointer(),
		css.Hover(css.Bg("var(--danger-hover)")),
		css.FocusVisible(css.Outline("2px solid var(--danger)")),
	)
	meterCardStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
		css.Padding(css.Var("--space-sm")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
	)
	meterHeaderStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.FontSizeXS(),
		css.Color("var(--muted)"),
	)
	meterTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(8)),
		css.RadiusFull(),
		css.Bg("var(--surface-alt)"),
		css.Border("1px solid var(--border)"),
		css.Overflow("hidden"),
	)
	meterFillStyle = css.Style(
		css.HeightFull(),
		css.Width(css.Var("--grid-activity")),
		css.Bg("var(--accent)"),
		css.RadiusFull(),
	)
	mainLayoutStyle = css.Style(
		css.DisplayGrid(),
		css.Gap(css.Var("--space-md")),
		css.RawDecl("grid-template-columns", "minmax(0,1fr) 300px"),
		css.ItemsStart(),
	)
	tableWrapStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--border)"),
		css.Height(css.Vh(72)),
		css.Overflow("auto"),
	)
	tableStyle = css.Style(
		css.WidthFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.RawDecl("border-collapse", "collapse"),
	)
	thStyle = css.Style(
		css.Bg("var(--surface-alt)"),
		css.Color("var(--muted)"),
		css.TextAlign("left"),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-sm")),
		css.FontSemibold(),
		css.Position("sticky"),
		css.Top(css.Zero),
		css.Border("1px solid var(--border)"),
	)
	rowStyle = css.Style(
		css.CursorPointer(),
		css.Hover(css.Bg("var(--surface-hover)")),
	)
	cellStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Border("1px solid var(--border)"),
		css.RawDecl("font-variant-numeric", "tabular-nums"),
		css.WhiteSpace("nowrap"),
	)
	widgetCardStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Padding(css.Var("--space-md")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--border)"),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
	)
	errorCardStyle = css.Style(
		css.Bg("var(--danger-bg)"),
		css.Color("var(--danger-fg)"),
		css.Padding(css.Var("--space-md")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--danger)"),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
	)
	drawerStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Color("var(--fg-strong)"),
		css.Padding(css.Var("--space-lg")),
		css.Width(css.Px(340)),
		css.Position("fixed"),
		css.Top(css.Zero),
		css.Right(css.Zero),
		css.Bottom(css.Zero),
		css.Border("1px solid var(--border-strong)"),
		css.ZIndex(50),
		css.Shadow("-8px 0 24px rgba(0, 0, 0, 0.45)"),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
	)
)

// DocumentShell is a custom app.DocumentFunc that declares app.PortalSlot("modal-root")
// for the inspector drawer portal.
func DocumentShell(_ context.Context, s app.DocumentSlots) h.Node {
	lang := s.Lang
	if lang == "" {
		lang = "en"
	}
	dir := s.Dir
	if dir == "" {
		dir = "ltr"
	}
	return h.Html(
		h.Lang(lang),
		h.Dir(dir),
		h.Head(
			h.Meta(h.Charset("utf-8")),
			h.Meta(h.Name("viewport"), h.Content("width=device-width, initial-scale=1")),
			s.Head,
			s.Preloads,
			s.Styles,
		),
		h.Body(
			s.Body,
			app.PortalSlot("modal-root"),
			s.BootScripts,
		),
	)
}

// View renders the complete 1,000-row enterprise grid, isolated ErrorBoundary widget,
// and Portal inspector drawer.
func View(ctx context.Context, m *GridModel) h.Node {
	theme := rx.New("dark")
	reducedMotion := anim.MotionPreference(ctx)

	throughputSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		visibleRatio := float64(m.Rows.Len(t)) / float64(DefaultRowCount) * 40.0
		tickBoost := float64(m.TickCount.Get(t)%12) * 5.0
		selBoost := 0.0
		if m.SelectedID.Get(t) > 0 {
			selBoost = 15.0
		}
		total := visibleRatio + tickBoost + selBoost
		if total > 100.0 {
			return 100.0
		}
		if total < 10.0 {
			return 10.0
		}
		return total
	})

	drawerTransition := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateX(28px)"},
			{"opacity": "1", "transform": "translateX(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateX(0px)"},
			{"opacity": "0", "transform": "translateX(28px)"},
		},
		Duration: 200 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	return h.Div(
		pageStyle,
		h.BindAttr("data-theme", theme.Get),
		head.Title("Enterprise 1,000-Row Live Grid | GoWebFrameWerks"),
		h.Header(
			headerStyle,
			h.Div(
				h.H1(titleStyle, h.Text("Enterprise 1,000-Row Order Book")),
				h.P(
					subtitleStyle,
					h.Text("Rows: "),
					h.Span(h.TestID("visible-count"), h.BindInt(m.Rows.Len)),
					h.Text(" | Ticks: "),
					h.Span(h.TestID("tick-count"), h.BindInt(m.TickCount.Get)),
					h.Text(" | Filter: "),
					h.Span(h.TestID("active-filter"), h.BindText(m.FilterSide.Get)),
				),
			),
			h.Div(
				headerActionsStyle,
				h.Span(
					badgeStyle,
					h.BindText(func(t *rx.Track) string {
						if reducedMotion.Get(t) {
							return "motion: reduced"
						}
						return "motion: full"
					}),
				),
				h.Button(
					btnStyle,
					h.Type("button"),
					h.OnClick(func(_ h.Event) {
						theme.Update(func(cur string) string {
							if cur == "dark" {
								return "light"
							}
							return "dark"
						})
					}),
					h.BindText(func(t *rx.Track) string {
						if theme.Get(t) == "dark" {
							return "Theme: Dark"
						}
						return "Theme: Light"
					}),
				),
			),
		),
		h.Div(
			toolbarStyle,
			h.Button(
				btnStyle,
				h.TestID("btn-tick"),
				h.Text("Batch Tick (50)"),
				h.OnClick(func(_ h.Event) { m.TickBatch(50) }),
			),
			h.Button(
				btnStyle,
				h.TestID("btn-swap"),
				h.Text("Swap Top/Bottom"),
				h.OnClick(func(_ h.Event) { m.SwapTopBottom() }),
			),
			h.Button(
				btnStyle,
				h.TestID("btn-filter-all"),
				css.When(func(t *rx.Track) bool { return m.FilterSide.Get(t) == "ALL" }, css.BorderColor("var(--accent)"), css.Bg("var(--accent-bg)")),
				h.Text("All"),
				h.OnClick(func(_ h.Event) { m.SetFilter("ALL") }),
			),
			h.Button(
				btnStyle,
				h.TestID("btn-filter-bid"),
				css.When(func(t *rx.Track) bool { return m.FilterSide.Get(t) == "BID" }, css.BorderColor("var(--accent)"), css.Bg("var(--accent-bg)")),
				h.Text("BID"),
				h.OnClick(func(_ h.Event) { m.SetFilter("BID") }),
			),
			h.Button(
				btnStyle,
				h.TestID("btn-filter-ask"),
				css.When(func(t *rx.Track) bool { return m.FilterSide.Get(t) == "ASK" }, css.BorderColor("var(--accent)"), css.Bg("var(--accent-bg)")),
				h.Text("ASK"),
				h.OnClick(func(_ h.Event) { m.SetFilter("ASK") }),
			),
			h.Button(
				btnDangerStyle,
				h.TestID("btn-panic"),
				h.Text("Inject Widget Panic"),
				h.OnClick(func(_ h.Event) { m.TriggerWidgetPanic() }),
			),
		),
		h.Div(
			meterCardStyle,
			h.Div(
				meterHeaderStyle,
				h.Span(h.Text("Live Throughput & Selection Load")),
				h.Span(
					h.TestID("throughput-pct"),
					h.BindText(func(t *rx.Track) string {
						return strconv.Itoa(int(throughputSpring.Get(t))) + "%"
					}),
				),
			),
			h.Div(
				meterTrackStyle,
				h.Div(
					meterFillStyle,
					css.When(func(t *rx.Track) bool { return m.SelectedID.Get(t) > 0 }, css.Bg("var(--success)")),
					css.BindPercent("--grid-activity", throughputSpring.Get),
				),
			),
		),
		h.Div(
			mainLayoutStyle,
			renderGridTable(m),
			renderIsolatedWidget(m),
		),
		h.Portal("#modal-root", func(_ context.Context) h.Node {
			return anim.Presence(
				func(t *rx.Track) bool { return m.SelectedID.Get(t) > 0 },
				drawerTransition,
				func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
					return renderInspectorDrawer(m, phase)
				},
			)
		}),
	)
}

func renderGridTable(m *GridModel) h.Node {
	return h.Div(
		tableWrapStyle,
		h.TestID("grid-container"),
		h.Table(
			tableStyle,
			h.Thead(
				h.Tr(
					h.Th(thStyle, h.Text("ID")),
					h.Th(thStyle, h.Text("Symbol")),
					h.Th(thStyle, h.Text("Side")),
					h.Th(thStyle, h.Text("Price")),
					h.Th(thStyle, h.Text("Size")),
					h.Th(thStyle, h.Text("Spread (bps)")),
					h.Th(thStyle, h.Text("Latency (us)")),
					h.Th(thStyle, h.Text("Status")),
				),
			),
			h.Tbody(
				h.For(m.Rows, func(_ context.Context, item rx.Read[GridRow], _ rx.Read[int]) h.Node {
					initial := item.Peek()
					rowID := initial.ID
					return h.Tr(
						rowStyle,
						h.Data("row-id", strconv.Itoa(rowID)),
						css.When(func(t *rx.Track) bool {
							return m.IsSelected.Is(t, rowID)
						}, css.Bg("var(--accent-bg)"), css.Color("var(--fg-strong)")),
						h.BindAttr("aria-selected", func(t *rx.Track) string {
							if m.IsSelected.Is(t, rowID) {
								return "true"
							}
							return "false"
						}),
						h.OnClick(func(_ h.Event) {
							m.SelectRow(rowID)
						}),
						h.Td(cellStyle, h.Int(rowID)),
						h.Td(cellStyle, h.Text(initial.Symbol)),
						h.Td(cellStyle, h.Text(initial.Side)),
						h.Td(cellStyle, h.Data("cell", "price"), h.BindText(func(t *rx.Track) string {
							return strconv.FormatFloat(item.Get(t).Price, 'f', 2, 64)
						})),
						h.Td(cellStyle, h.Data("cell", "size"), h.BindInt(func(t *rx.Track) int {
							return item.Get(t).Size
						})),
						h.Td(cellStyle, h.Float(initial.SpreadBps, 1)),
						h.Td(cellStyle, h.Data("cell", "latency"), h.BindInt(func(t *rx.Track) int {
							return item.Get(t).LatencyUs
						})),
						h.Td(cellStyle, h.Text(initial.Status)),
					)
				}),
			),
		),
	)
}

func renderIsolatedWidget(m *GridModel) h.Node {
	faultTransition := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(-6px)"},
			{"opacity": "1", "transform": "translateY(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px)"},
			{"opacity": "0", "transform": "translateY(-6px)"},
		},
		Duration: 180 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	return h.Aside(
		h.TestID("telemetry-aside"),
		h.ErrorBoundary(func(err error, reset func()) h.Node {
			return anim.Presence(
				func(*rx.Track) bool { return true },
				faultTransition,
				func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
					return h.Div(
						errorCardStyle,
						h.TestID("widget-error"),
						h.H2(h.Text("Telemetry Widget Fault")),
						h.P(h.Text(err.Error())),
						h.Button(
							btnStyle,
							h.TestID("btn-reset-widget"),
							h.Text("Reset Widget"),
							h.OnClick(func(_ h.Event) {
								m.ResetWidget()
								reset()
							}),
						),
					)
				},
			)
		}, func(widgetCtx context.Context) h.Node {
			if m.FaultyWidget.Peek() {
				panic("telemetry feed corrupted")
			}
			rx.Watch(widgetCtx, func(t *rx.Track) {
				if m.FaultyWidget.Get(t) {
					if owner, ok := rx.OwnerFromContext(widgetCtx); ok && owner != nil {
						owner.ReportError(&app.PanicError{Value: "telemetry feed corrupted"})
					}
				}
			})
			return h.Div(
				widgetCardStyle,
				h.TestID("widget-healthy"),
				h.H2(h.Text("Feed Health")),
				h.P(
					h.Text("Status: "),
					h.Text("NOMINAL"),
				),
				h.P(
					h.Text("Batches processed: "),
					h.BindInt(m.TickCount.Get),
				),
			)
		}),
	)
}

func renderInspectorDrawer(m *GridModel, phase rx.Read[anim.Phase]) h.Node {
	return h.Div(
		drawerStyle,
		h.TestID("inspector-drawer"),
		h.Role("dialog"),
		h.Aria("label", "Row Inspector"),
		h.H2(h.Text("Row Inspector")),
		h.Span(
			badgeStyle,
			h.BindText(func(t *rx.Track) string {
				return "phase: " + phase.Get(t).String()
			}),
		),
		h.P(
			h.Text("Row ID: "),
			h.BindInt(m.SelectedID.Get),
		),
		h.P(
			h.Text("Details: "),
			h.BindText(func(t *rx.Track) string {
				id := m.SelectedID.Get(t)
				row, ok := m.Rows.GetKey(t, id)
				if !ok {
					return "Not in current filter"
				}
				return row.Symbol + " (" + row.Side + ") @ " +
					strconv.FormatFloat(row.Price, 'f', 2, 64) +
					" x " + strconv.Itoa(row.Size)
			}),
		),
		h.Button(
			btnStyle,
			h.TestID("btn-close-drawer"),
			h.Text("Close Inspector"),
			h.OnClick(func(_ h.Event) { m.ClearSelection() }),
		),
	)
}

// NewApp constructs the Enterprise 1,000-Row Live Grid application.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		model := NewGridModel(ctx)
		return View(ctx, model)
	})
	return app.New(
		mux,
		app.WithDocument(DocumentShell),
		app.WithGlobalCSS(
			css.Reset(css.BoxSizing("border-box")),
			css.RootVars(
				css.VarDecl{Name: "--bg", Value: "#f8fafc"},
				css.VarDecl{Name: "--surface", Value: "#ffffff"},
				css.VarDecl{Name: "--surface-alt", Value: "#f1f5f9"},
				css.VarDecl{Name: "--surface-hover", Value: "#e2e8f0"},
				css.VarDecl{Name: "--border", Value: "#cbd5e1"},
				css.VarDecl{Name: "--border-strong", Value: "#94a3b8"},
				css.VarDecl{Name: "--fg", Value: "#0f172a"},
				css.VarDecl{Name: "--fg-strong", Value: "#020617"},
				css.VarDecl{Name: "--muted", Value: "#475569"},
				css.VarDecl{Name: "--accent", Value: "#2563eb"},
				css.VarDecl{Name: "--accent-bg", Value: "#dbeafe"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#fee2e2"},
				css.VarDecl{Name: "--danger-fg", Value: "#991b1b"},
				css.VarDecl{Name: "--danger-hover", Value: "#fecaca"},
				css.VarDecl{Name: "--success", Value: "#16a34a"},
				css.VarDecl{Name: "--space-xs", Value: "0.35rem"},
				css.VarDecl{Name: "--space-sm", Value: "0.65rem"},
				css.VarDecl{Name: "--space-md", Value: "1rem"},
				css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
				css.VarDecl{Name: "--radius-sm", Value: "6px"},
				css.VarDecl{Name: "--radius-md", Value: "8px"},
			),
			css.Theme(`[data-theme="dark"]`,
				css.VarDecl{Name: "--bg", Value: "#0b0f17"},
				css.VarDecl{Name: "--surface", Value: "#111827"},
				css.VarDecl{Name: "--surface-alt", Value: "#0f172a"},
				css.VarDecl{Name: "--surface-hover", Value: "#1e293b"},
				css.VarDecl{Name: "--border", Value: "#1e293b"},
				css.VarDecl{Name: "--border-strong", Value: "#334155"},
				css.VarDecl{Name: "--fg", Value: "#e2e8f0"},
				css.VarDecl{Name: "--fg-strong", Value: "#f8fafc"},
				css.VarDecl{Name: "--muted", Value: "#94a3b8"},
				css.VarDecl{Name: "--accent", Value: "#38bdf8"},
				css.VarDecl{Name: "--accent-bg", Value: "#1e3a5f"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#450a0a"},
				css.VarDecl{Name: "--danger-fg", Value: "#fecaca"},
				css.VarDecl{Name: "--danger-hover", Value: "#7f1d1d"},
				css.VarDecl{Name: "--success", Value: "#22c55e"},
			),
		),
		app.WithBuildHash("ex09-enterprise-1k-grid"),
	)
}
