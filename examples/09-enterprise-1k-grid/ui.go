// Package enterprisegrid implements Example 09: a 1,000-row live telemetry
// and order-book grid demonstrating O(1) KeyedList cell updates, O(1) Selector
// row highlighting, LIS keyed reconciliation, ErrorBoundary panic containment
// with reset(), and Portal/PortalSlot inspector drawers.
package enterprisegrid

import (
	"context"
	"strconv"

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
		css.Bg("#0b0f17"),
		css.Color("#e2e8f0"),
		css.FontSans(),
		css.MinHeightScreen(),
		css.Padding(css.Rem(1.5)),
	)
	headerStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.PaddingBottom(css.Rem(1)),
		css.RawDecl("border-bottom", "1px solid #1e293b"),
		css.RawDecl("margin-bottom", "1rem"),
	)
	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("#f8fafc"),
	)
	subtitleStyle = css.Style(
		css.FontSizeSM(),
		css.Color("#94a3b8"),
	)
	toolbarStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.Gap(css.Rem(0.5)),
		css.ItemsCenter(),
		css.RawDecl("margin-bottom", "1rem"),
	)
	btnStyle = css.Style(
		css.Bg("#1e293b"),
		css.Color("#e2e8f0"),
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.4)),
		css.Radius(css.Px(6)),
		css.FontSizeXS(),
		css.FontMedium(),
		css.RawDecl("border", "1px solid #334155"),
		css.RawDecl("cursor", "pointer"),
		css.Hover(css.Bg("#334155")),
	)
	btnDangerStyle = css.Style(
		css.Bg("#7f1d1d"),
		css.Color("#fecaca"),
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.4)),
		css.Radius(css.Px(6)),
		css.FontSizeXS(),
		css.FontMedium(),
		css.RawDecl("border", "1px solid #dc2626"),
		css.RawDecl("cursor", "pointer"),
		css.Hover(css.Bg("#991b1b")),
	)
	mainLayoutStyle = css.Style(
		css.DisplayGrid(),
		css.Gap(css.Rem(1)),
		css.RawDecl("grid-template-columns", "minmax(0,1fr) 300px"),
		css.RawDecl("align-items", "start"),
	)
	tableWrapStyle = css.Style(
		css.Bg("#111827"),
		css.Radius(css.Px(8)),
		css.RawDecl("border", "1px solid #1e293b"),
		css.RawDecl("max-height", "72vh"),
		css.RawDecl("overflow", "auto"),
	)
	tableStyle = css.Style(
		css.WidthFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.RawDecl("border-collapse", "collapse"),
	)
	thStyle = css.Style(
		css.Bg("#0f172a"),
		css.Color("#94a3b8"),
		css.TextAlign("left"),
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.5)),
		css.FontSemibold(),
		css.RawDecl("position", "sticky"),
		css.RawDecl("top", "0"),
		css.RawDecl("border-bottom", "1px solid #1e293b"),
	)
	rowStyle = css.Style(
		css.RawDecl("border-bottom", "1px solid #1e293b"),
		css.RawDecl("cursor", "pointer"),
		css.Hover(css.Bg("#1e293b")),
	)
	cellStyle = css.Style(
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.35)),
		css.RawDecl("font-variant-numeric", "tabular-nums"),
		css.RawDecl("white-space", "nowrap"),
	)
	widgetCardStyle = css.Style(
		css.Bg("#111827"),
		css.Padding(css.Rem(1)),
		css.Radius(css.Px(8)),
		css.RawDecl("border", "1px solid #1e293b"),
	)
	errorCardStyle = css.Style(
		css.Bg("#450a0a"),
		css.Color("#fecaca"),
		css.Padding(css.Rem(1)),
		css.Radius(css.Px(8)),
		css.RawDecl("border", "1px solid #dc2626"),
	)
	drawerStyle = css.Style(
		css.Bg("#0f172a"),
		css.Color("#f8fafc"),
		css.Padding(css.Rem(1.25)),
		css.Width(css.Px(340)),
		css.RawDecl("position", "fixed"),
		css.RawDecl("top", "0"),
		css.RawDecl("right", "0"),
		css.RawDecl("bottom", "0"),
		css.RawDecl("border-left", "1px solid #334155"),
		css.RawDecl("z-index", "50"),
		css.RawDecl("box-shadow", "-8px 0 24px rgba(0,0,0,0.45)"),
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
func View(_ context.Context, m *GridModel) h.Node {
	return h.Div(
		pageStyle,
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
				h.Text("All"),
				h.OnClick(func(_ h.Event) { m.SetFilter("ALL") }),
			),
			h.Button(
				btnStyle,
				h.TestID("btn-filter-bid"),
				h.Text("BID"),
				h.OnClick(func(_ h.Event) { m.SetFilter("BID") }),
			),
			h.Button(
				btnStyle,
				h.TestID("btn-filter-ask"),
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
			mainLayoutStyle,
			renderGridTable(m),
			renderIsolatedWidget(m),
		),
		h.Portal("#modal-root", func(_ context.Context) h.Node {
			return h.If(func(t *rx.Track) bool {
				return m.SelectedID.Get(t) > 0
			}, func(_ context.Context) h.Node {
				return renderInspectorDrawer(m)
			})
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
						}, css.Bg("#1e3a5f"), css.Color("#ffffff")),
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
	return h.Aside(
		h.TestID("telemetry-aside"),
		h.ErrorBoundary(func(err error, reset func()) h.Node {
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

func renderInspectorDrawer(m *GridModel) h.Node {
	return h.Div(
		drawerStyle,
		h.TestID("inspector-drawer"),
		h.Role("dialog"),
		h.Aria("label", "Row Inspector"),
		h.H2(h.Text("Row Inspector")),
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
		app.WithGlobalCSS(css.Reset()),
		app.WithBuildHash("ex09-enterprise-1k-grid"),
	)
}
