package catalog

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

const (
	// RowHeightPx is the fixed pixel height of each virtualized product row.
	RowHeightPx = 48.0
	// ViewportHeightPx is the initial viewport height of the virtualized list.
	ViewportHeightPx = 480.0
)

var (
	pageStyle = css.Style(
		css.FontSans(),
		css.MaxWidth(css.Px(960)),
		css.MarginX(css.Auto),
		css.Padding(css.Px(20)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Px(16)),
		css.Color("#0f172a"),
	)

	headerStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Px(4)),
		css.Padding(css.Px(16)),
		css.Bg("#f8fafc"),
		css.Border("1px solid #cbd5e1"),
		css.Radius(css.Px(8)),
	)

	footerStyle = css.Style(
		css.FontSizeSM(),
		css.Color("#475569"),
		css.Padding(css.Px(12)),
		css.Border("1px solid #e2e8f0"),
		css.Radius(css.Px(8)),
		css.Bg("#f8fafc"),
	)

	toolbarStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Px(12)),
		css.Padding(css.Px(12)),
		css.Border("1px solid #cbd5e1"),
		css.Radius(css.Px(8)),
		css.Bg("#ffffff"),
	)

	controlsStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.Gap(css.Px(8)),
	)

	inputStyle = css.Style(
		css.PaddingX(css.Px(10)),
		css.PaddingY(css.Px(6)),
		css.Border("1px solid #94a3b8"),
		css.Radius(css.Px(6)),
		css.FontSizeSM(),
	)

	badgeStyle = css.Style(
		css.FontSizeSM(),
		css.PaddingX(css.Px(8)),
		css.PaddingY(css.Px(4)),
		css.Radius(css.Px(6)),
		css.Bg("#e2e8f0"),
		css.Color("#0f172a"),
	)

	pendingBadgeStyle = css.Style(
		css.FontSizeSM(),
		css.PaddingX(css.Px(8)),
		css.PaddingY(css.Px(4)),
		css.Radius(css.Px(6)),
		css.Bg("#fef3c7"),
		css.Color("#92400e"),
	)

	islandBoxStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Px(6)),
		css.PaddingX(css.Px(10)),
		css.PaddingY(css.Px(6)),
		css.Border("1px solid #cbd5e1"),
		css.Radius(css.Px(6)),
		css.Bg("#f1f5f9"),
		css.FontSizeSM(),
	)

	islandBtnStyle = css.Style(
		css.PaddingX(css.Px(8)),
		css.PaddingY(css.Px(2)),
		css.Border("1px solid #94a3b8"),
		css.Radius(css.Px(4)),
		css.Bg("#ffffff"),
		css.CursorPointer(),
	)

	listFrameStyle = css.Style(
		css.Border("1px solid #cbd5e1"),
		css.Radius(css.Px(8)),
		css.Bg("#ffffff"),
	)

	rowStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Px(12)),
		css.PaddingX(css.Px(12)),
		css.Height(css.Px(RowHeightPx)),
		css.BoxSizing("border-box"),
		css.RawDecl("border-bottom", "1px solid #e2e8f0"),
		css.FontSizeSM(),
	)

	rowMetaStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Px(12)),
		css.Color("#475569"),
	)
)

// NewApp constructs the GoWebFrameWerks App hosting the product catalogue on "/".
// It attaches a DocumentFunc that loads app.AutoBridgePath using the per-request
// CSP nonce so ModeAuto interactions post to POST /_fw/auto before Wasm boots.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		return CatalogPage(ctx)
	})
	return app.New(
		mux,
		app.WithBuildHash("ex14-islands-auto-v1"),
		app.WithDocument(autoDocument),
		app.WithOnMount(mountCartIslands),
	)
}

// mountCartIslands runs from the WithOnMount hook once the catalogue has mounted
// or hydrated. Mount blocks, so islands must be mounted here (or before Mount)
// rather than after it. Mounting here keeps the window.__FW_WASM_READY__ hand-off
// ordered after the app's own mount. The islands are disposed with ctx, so the
// returned dispose function is not needed.
func mountCartIslands(ctx context.Context) {
	app.MountIslands(ctx, NewRegistry())
}

func autoDocument(ctx context.Context, slots app.DocumentSlots) h.Node {
	attrs := []h.Item{h.Src(app.AutoBridgePath), h.Attr("defer", "defer")}
	if slots.Nonce != "" {
		attrs = append(attrs, h.Nonce(slots.Nonce))
	}
	slots.BootScripts = h.Fragment(slots.BootScripts, h.Script(attrs...))
	return app.DefaultDocument(ctx, slots)
}

// NewRegistry returns an IslandRegistry populated with the example's cart counter island.
func NewRegistry() *app.IslandRegistry {
	reg := app.NewIslandRegistry()
	reg.Register(CartIslandName, CartCounterIsland)
	return reg
}

// CartCounterIsland renders the interactive shopping cart counter island.
// It is discovered by `fw island-strip` and mounted via app.MountIslands.
//
//fw:island name=cart-counter
func CartCounterIsland(_ context.Context, props string) h.Node {
	count := rx.New(ParseCartInitial(props))
	return h.Div(
		islandBoxStyle,
		h.TestID("cart-island-widget"),
		h.Span(h.T("Cart:")),
		h.Strong(
			h.TestID("cart-count"),
			h.Aria("live", "polite"),
			h.BindInt(count.Get),
		),
		h.Button(
			h.Type("button"),
			h.TestID("cart-dec"),
			h.Aria("label", "Remove item from cart"),
			islandBtnStyle,
			h.Click(func() {
				count.Update(func(n int) int {
					if n > 0 {
						return n - 1
					}
					return 0
				})
			}),
			h.T("-"),
		),
		h.Button(
			h.Type("button"),
			h.TestID("cart-add"),
			h.Aria("label", "Add item to cart"),
			islandBtnStyle,
			h.Click(func() {
				count.Update(func(n int) int { return n + 1 })
			}),
			h.T("+"),
		),
		h.Button(
			h.Type("button"),
			h.TestID("cart-reset"),
			islandBtnStyle,
			h.Click(func() { count.Set(0) }),
			h.T("Reset"),
		),
	)
}

func cartCounterPlaceholder(initial int) h.Node {
	return h.Div(
		islandBoxStyle,
		h.Span(h.T("Cart:")),
		h.Strong(h.T(strconv.Itoa(initial))),
	)
}

func staticHeader() h.Node {
	return h.Static(
		h.Header(
			headerStyle,
			h.H1(
				css.Margin(css.Zero),
				css.FontSize2XL(),
				css.FontBold(),
				h.T("Product Catalogue"),
			),
			h.P(
				css.Margin(css.Zero),
				css.FontSizeSM(),
				css.Color("#475569"),
				h.T("2,000 items filtered and sorted via rx.NewDerivedList, virtual.List, rx.Transition, app.ModeAuto, h.Static, and an interactive cart island."),
			),
		),
	)
}

func staticFooter() h.Node {
	return h.Static(
		h.Footer(
			footerStyle,
			h.T("Static footer skipped in O(1) during client hydration via data-fw-static."),
		),
	)
}

// CatalogPage renders the full product catalogue page with static header/footer,
// ModeAuto interactive wrapper, derived virtualized list, and cart counter island.
func CatalogPage(ctx context.Context) h.Node {
	return h.Div(
		pageStyle,
		head.Title("Product Catalogue — Islands & Auto Mode"),
		staticHeader(),
		app.Render(app.ModeAuto, "catalogue", func(modeCtx context.Context) h.Node {
			return RenderCatalogue(modeCtx, "", SortNameAsc)
		}),
		staticFooter(),
	)
}

// RenderCatalogue renders the interactive catalogue body initialized with query
// and sortBy. Both initial SSR and the server-side ModeAuto handler call this
// helper so pre-Wasm server updates return identical markup to the client.
func RenderCatalogue(ctx context.Context, query string, sortBy SortOption) h.Node {
	state := NewCatalogStateWithInitial(ctx, GenerateProducts(ProductCount), query, sortBy)
	return renderCatalogueBody(ctx, state)
}

func renderCatalogueBody(ctx context.Context, state *CatalogState) h.Node {
	initialSort := state.SortBy.Peek()
	return h.Main(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Px(12)),
		h.Div(
			toolbarStyle,
			h.Form(
				controlsStyle,
				h.Data(app.RenderActionAttr, "filter"),
				h.OnSubmit(func(ev h.Event) {
					ev.PreventDefault()
					state.SetQuery(ctx, state.InputQuery.Peek())
				}),
				h.Label(
					h.HtmlFor("catalog-search-input"),
					css.FontSizeSM(),
					h.T("Search"),
				),
				h.Input(
					h.ID("catalog-search-input"),
					h.Name("q"),
					h.TestID("catalog-search"),
					h.Type("search"),
					h.Placeholder("Filter name, category, or SKU"),
					inputStyle,
					h.BindValue(state.InputQuery),
					h.OnInput(func(ev h.Event) {
						state.SetQuery(ctx, ev.Value())
					}),
				),
				h.Label(
					h.HtmlFor("catalog-sort-select"),
					css.FontSizeSM(),
					h.T("Sort"),
				),
				h.Select(
					h.ID("catalog-sort-select"),
					h.Name("sort"),
					h.TestID("catalog-sort"),
					inputStyle,
					h.OnChange(func(ev h.Event) {
						state.SetSort(ctx, SortOption(ev.Value()))
					}),
					h.Option(h.Value(string(SortNameAsc)), h.Selected(initialSort == SortNameAsc), h.T("Name (A–Z)")),
					h.Option(h.Value(string(SortPriceAsc)), h.Selected(initialSort == SortPriceAsc), h.T("Price (Low–High)")),
					h.Option(h.Value(string(SortPriceDesc)), h.Selected(initialSort == SortPriceDesc), h.T("Price (High–Low)")),
					h.Option(h.Value(string(SortRatingDesc)), h.Selected(initialSort == SortRatingDesc), h.T("Rating (High–Low)")),
				),
				h.Button(
					h.Type("submit"),
					h.TestID("catalog-apply"),
					h.Data(app.RenderActionAttr, "filter"),
					islandBtnStyle,
					h.T("Apply"),
				),
				h.Button(
					h.Type("button"),
					h.TestID("catalog-reset"),
					h.Data(app.RenderActionAttr, "reset"),
					islandBtnStyle,
					h.Click(func() {
						state.SetSort(ctx, SortNameAsc)
						state.SetQuery(ctx, "")
					}),
					h.T("Reset"),
				),
				h.Span(
					h.TestID("catalog-count"),
					badgeStyle,
					h.BindText(func(t *rx.Track) string {
						n := state.Derived.Len(t)
						return strconv.Itoa(n) + " items"
					}),
				),
				h.If(state.Pending.Get, func(_ context.Context) h.Node {
					return h.Span(
						h.TestID("catalog-pending"),
						h.Aria("live", "polite"),
						pendingBadgeStyle,
						h.T("Updating..."),
					)
				}),
			),
			app.Island(
				CartIslandName,
				app.IslandLoad,
				"initial=0",
				cartCounterPlaceholder(0),
			),
		),
		virtual.List(
			ctx,
			state.Derived,
			virtual.Options{
				ItemHeight:     RowHeightPx,
				ViewportHeight: ViewportHeightPx,
				Overscan:       6,
				Height:         css.Px(ViewportHeightPx),
				ContainerItems: []h.Item{
					listFrameStyle,
					h.TestID("catalog-list"),
					h.Aria("label", "Product catalogue"),
				},
			},
			func(_ context.Context, item rx.Read[Product], _ rx.Read[int]) h.Node {
				return h.Div(
					rowStyle,
					h.TestID("product-row-"+strconv.Itoa(item.Peek().ID)),
					h.Div(
						css.DisplayFlex(),
						css.ItemsCenter(),
						css.Gap(css.Px(8)),
						h.Strong(h.BindText(func(t *rx.Track) string {
							return item.Get(t).Name
						})),
						h.Span(
							css.Color("#64748b"),
							h.BindText(func(t *rx.Track) string {
								return item.Get(t).Category
							}),
						),
					),
					h.Div(
						rowMetaStyle,
						h.Span(h.BindText(func(t *rx.Track) string {
							return item.Get(t).SKU
						})),
						h.Span(h.BindText(func(t *rx.Track) string {
							return FormatPrice(item.Get(t).PriceCents)
						})),
						h.Span(h.BindText(func(t *rx.Track) string {
							return FormatRating(item.Get(t).Rating) + "★"
						})),
					),
				)
			},
		),
	)
}
