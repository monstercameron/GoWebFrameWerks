// Package motion provides example 07: Stateful GPU Animations, ForFLIP & 10k Virtual List.
package motion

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
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

const (
	// VirtualRowCount is the number of rows in the virtualized KeyedList showcase.
	VirtualRowCount = 10_000
	// VirtualItemHeight is the fixed pixel height of each virtualized row.
	VirtualItemHeight = 44.0
	// VirtualViewportHeight is the initial viewport height of the virtualized list.
	VirtualViewportHeight = 352.0
)

// Card represents a reorderable item in the ForFLIP showcase.
type Card struct {
	ID    int
	Title string
	Tag   string
}

// VirtualRow represents a row in the 10,000-item virtualized KeyedList.
type VirtualRow struct {
	ID     int
	Label  string
	Bucket string
}

var (
	pageStyle = css.Style(
		css.FontSans(),
		css.MaxWidth(css.Px(960)),
		css.MarginX(css.Px(0)),
		css.RawDecl("margin", "0 auto"),
		css.Padding(css.Rem(1.5)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(1.5)),
		css.Color("#0f172a"),
		css.Bg("#f8fafc"),
	)

	headerStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(0.35)),
		css.PaddingBottom(css.Rem(0.75)),
		css.Border("0 solid #cbd5e1"),
		css.RawDecl("border-bottom-width", "1px"),
	)

	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Margin(css.Zero),
	)

	subtitleStyle = css.Style(
		css.FontSizeSM(),
		css.Color("#475569"),
		css.Margin(css.Zero),
	)

	sectionStyle = css.Style(
		css.Bg("#ffffff"),
		css.Border("1px solid #e2e8f0"),
		css.Radius(css.Px(12)),
		css.Padding(css.Rem(1.25)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(0.85)),
		css.Shadow("0 1px 2px rgba(15, 23, 42, 0.04)"),
	)

	sectionHeaderStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Rem(0.75)),
	)

	sectionTitleStyle = css.Style(
		css.FontSizeLG(),
		css.FontSemibold(),
		css.Margin(css.Zero),
	)

	controlsRowStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.Gap(css.Rem(0.5)),
		css.ItemsCenter(),
	)

	btnStyle = css.Style(
		css.PaddingX(css.Rem(0.85)),
		css.PaddingY(css.Rem(0.45)),
		css.Radius(css.Px(8)),
		css.Border("1px solid #cbd5e1"),
		css.Bg("#f1f5f9"),
		css.Color("#0f172a"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.Bg("#e2e8f0")),
	)

	primaryBtnStyle = css.Style(
		css.PaddingX(css.Rem(0.85)),
		css.PaddingY(css.Rem(0.45)),
		css.Radius(css.Px(8)),
		css.Border("1px solid #2563eb"),
		css.Bg("#2563eb"),
		css.Color("#ffffff"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.Bg("#1d4ed8")),
	)

	springStageStyle = css.Style(
		css.Position("relative"),
		css.Height(css.Px(148)),
		css.WidthFull(),
		css.Radius(css.Px(10)),
		css.Bg("#0f172a"),
		css.Overflow("hidden"),
	)

	springPuckStyle = css.Style(
		css.Position("absolute"),
		css.Top(css.Zero),
		css.Left(css.Zero),
		css.Width(css.Px(36)),
		css.Height(css.Px(36)),
		css.RadiusFull(),
		css.Bg("#38bdf8"),
		css.Shadow("0 0 18px rgba(56, 189, 248, 0.65)"),
		css.Transform("translate3d(var(--spring-x, 24px), var(--spring-y, 24px), 0)"),
		css.RawDecl("will-change", "transform"),
	)

	monoBadgeStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.PaddingX(css.Rem(0.55)),
		css.PaddingY(css.Rem(0.25)),
		css.Radius(css.Px(6)),
		css.Bg("#f1f5f9"),
		css.Color("#334155"),
		css.Border("1px solid #e2e8f0"),
	)

	drawerBackdropStyle = css.Style(
		css.Position("fixed"),
		css.Top(css.Zero),
		css.Right(css.Zero),
		css.Bottom(css.Zero),
		css.Left(css.Zero),
		css.Bg("rgba(15, 23, 42, 0.45)"),
		css.DisplayFlex(),
		css.JustifyEnd(),
		css.ZIndex(50),
	)

	drawerPanelStyle = css.Style(
		css.Width(css.Px(340)),
		css.HeightFull(),
		css.Bg("#ffffff"),
		css.Padding(css.Rem(1.5)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(1)),
		css.Shadow("-8px 0 24px rgba(15, 23, 42, 0.16)"),
	)

	flipGridStyle = css.Style(
		css.DisplayGrid(),
		css.GridCols(3),
		css.Gap(css.Rem(0.75)),
		css.Position("relative"),
	)

	flipCardStyle = css.Style(
		css.Padding(css.Rem(0.85)),
		css.Radius(css.Px(10)),
		css.Border("1px solid #cbd5e1"),
		css.Bg("#f8fafc"),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(0.35)),
	)

	virtualViewportStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-rows", "minmax(0, 1fr)"),
		css.Height(css.Px(VirtualViewportHeight)),
		css.Border("1px solid #cbd5e1"),
		css.Radius(css.Px(10)),
		css.Overflow("hidden"),
		css.Bg("#ffffff"),
	)

	virtualRowStyle = css.Style(
		css.Height(css.Px(VirtualItemHeight)),
		css.PaddingX(css.Rem(0.85)),
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Border("0 solid #f1f5f9"),
		css.RawDecl("border-bottom-width", "1px"),
		css.BoxSizing("border-box"),
		css.FontSizeSM(),
	)
)

// NewVirtualRows builds n deterministic rows for the virtualized KeyedList.
func NewVirtualRows(n int) []VirtualRow {
	if n <= 0 {
		return nil
	}
	rows := make([]VirtualRow, n)
	for i := range n {
		rows[i] = VirtualRow{
			ID:     i + 1,
			Label:  "Row #" + strconv.Itoa(i+1),
			Bucket: "bucket-" + strconv.Itoa(i%10),
		}
	}
	return rows
}

func initialCards() []Card {
	return []Card{
		{ID: 1, Title: "Spring Physics", Tag: "anim"},
		{ID: 2, Title: "WAAPI Presence", Tag: "reversible"},
		{ID: 3, Title: "Batched ForFLIP", Tag: "composite:add"},
		{ID: 4, Title: "10k Virtual List", Tag: "windowed"},
		{ID: 5, Title: "Strict CSP Vars", Tag: "css.BindPx"},
		{ID: 6, Title: "Zero Reflect Wasm", Tag: "production"},
	}
}

// NewApp constructs the GoWebFrameWerks application for example 07.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(HomePage)
	return app.New(mux)
}

// HomePage renders the interactive animation, ForFLIP, and 10k virtual list showcase.
func HomePage(ctx context.Context, _ *router.Context) h.Node {
	// 1. Spring physics state
	targetX := rx.New(24.0)
	targetY := rx.New(24.0)
	springX := anim.NewSpringSignal(ctx, anim.SpringBouncy, targetX.Get)
	springY := anim.NewSpringSignal(ctx, anim.SpringBouncy, targetY.Get)

	// 2. Reversible Presence drawer state
	drawerOpen := rx.New(false)
	drawerTransition := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateX(24px)"},
			{"opacity": "1", "transform": "translateX(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateX(0px)"},
			{"opacity": "0", "transform": "translateX(24px)"},
		},
		Duration: 220 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	// 3. ForFLIP reorderable cards state
	cards := rx.NewKeyedList(initialCards(), func(c Card) int { return c.ID })
	nextCardID := rx.New(7)
	flipOpts := anim.FLIPOpts{
		Duration:  260 * time.Millisecond,
		Easing:    "cubic-bezier(0.2, 0, 0, 1)",
		PopLayout: true,
		Enter: &anim.Transition{
			Enter: []anim.Keyframe{
				{"opacity": "0", "transform": "scale(0.92)"},
				{"opacity": "1", "transform": "scale(1)"},
			},
			Duration: 200 * time.Millisecond,
		},
		Exit: &anim.Transition{
			Exit: []anim.Keyframe{
				{"opacity": "1", "transform": "scale(1)"},
				{"opacity": "0", "transform": "scale(0.9)"},
			},
			Duration: 180 * time.Millisecond,
		},
	}

	// 4. 10,000-row virtualized KeyedList state
	vRows := rx.NewKeyedList(NewVirtualRows(VirtualRowCount), func(r VirtualRow) int { return r.ID })

	return h.Main(
		head.Title("07 — Stateful GPU Animations, ForFLIP & 10k Virtual List"),
		head.Meta("description", "Graduated benchmark and sanity-check showcase for anim and virtual"),
		pageStyle,
		h.Header(
			headerStyle,
			h.H1(titleStyle, h.Text("07 — Stateful GPU Animations, ForFLIP & 10k Virtual List")),
			h.P(subtitleStyle, h.Text("Zero-reflect Go/Wasm showcase combining SpringSignal + css.BindPx, reversible WAAPI Presence, 4-phase batched ForFLIP, and windowed 10,000-row virtual.List.")),
		),

		// Section 1: SpringSignal + css.BindPx
		h.Section(
			sectionStyle,
			h.TestID("spring-section"),
			h.Div(
				sectionHeaderStyle,
				h.H2(sectionTitleStyle, h.Text("1. SpringSignal + Strict-CSP css.BindPx")),
				h.Span(
					monoBadgeStyle,
					h.TestID("spring-status"),
					h.BindText(func(t *rx.Track) string {
						x := int(springX.Get(t))
						y := int(springY.Get(t))
						state := "moving"
						if springX.Settled(t) && springY.Settled(t) {
							state = "settled"
						}
						return "x=" + strconv.Itoa(x) + "px y=" + strconv.Itoa(y) + "px (" + state + ")"
					}),
				),
			),
			h.Div(
				controlsRowStyle,
				h.Button(
					btnStyle,
					h.Type("button"),
					h.TestID("spring-origin-btn"),
					h.OnClick(func(_ h.Event) {
						targetX.Set(24)
						targetY.Set(24)
					}),
					h.Text("Origin (24, 24)"),
				),
				h.Button(
					primaryBtnStyle,
					h.Type("button"),
					h.TestID("spring-target-btn"),
					h.OnClick(func(_ h.Event) {
						targetX.Set(280)
						targetY.Set(84)
					}),
					h.Text("Target (280, 84)"),
				),
				h.Button(
					btnStyle,
					h.Type("button"),
					h.TestID("spring-impulse-btn"),
					h.OnClick(func(_ h.Event) {
						springX.SetVelocity(950)
						springY.SetVelocity(-450)
					}),
					h.Text("Impulse"),
				),
			),
			h.Div(
				springStageStyle,
				h.Div(
					springPuckStyle,
					h.TestID("spring-puck"),
					css.BindPx("--spring-x", springX.Get),
					css.BindPx("--spring-y", springY.Get),
				),
			),
		),

		// Section 2: Reversible anim.Presence Drawer
		h.Section(
			sectionStyle,
			h.TestID("presence-section"),
			h.Div(
				sectionHeaderStyle,
				h.H2(sectionTitleStyle, h.Text("2. Reversible anim.Presence Drawer")),
				h.Button(
					primaryBtnStyle,
					h.Type("button"),
					h.TestID("toggle-drawer-btn"),
					h.OnClick(func(_ h.Event) {
						drawerOpen.Update(func(open bool) bool { return !open })
					}),
					h.BindText(func(t *rx.Track) string {
						if drawerOpen.Get(t) {
							return "Close Drawer"
						}
						return "Open Drawer"
					}),
				),
			),
			anim.Presence(drawerOpen.Get, drawerTransition, func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
				return h.Div(
					drawerBackdropStyle,
					h.Role("dialog"),
					h.Aria("modal", "true"),
					h.Aria("label", "Presence Drawer"),
					h.TestID("presence-drawer"),
					h.Aside(
						drawerPanelStyle,
						h.Div(
							sectionHeaderStyle,
							h.H3(sectionTitleStyle, h.Text("Presence Drawer")),
							h.Span(
								monoBadgeStyle,
								h.TestID("presence-phase"),
								h.BindText(func(t *rx.Track) string {
									return "phase: " + phase.Get(t).String()
								}),
							),
						),
						h.P(subtitleStyle, h.Text("Supports smooth mid-exit reversal, inert/aria-hidden during PhaseExiting, and automatic prefers-reduced-motion snap.")),
						h.Button(
							btnStyle,
							h.Type("button"),
							h.TestID("close-drawer-btn"),
							h.OnClick(func(_ h.Event) {
								drawerOpen.Set(false)
							}),
							h.Text("Dismiss"),
						),
					),
				)
			}),
		),

		// Section 3: 4-Phase Batched anim.ForFLIP
		h.Section(
			sectionStyle,
			h.TestID("flip-section"),
			h.Div(
				sectionHeaderStyle,
				h.H2(sectionTitleStyle, h.Text("3. 4-Phase Batched anim.ForFLIP (PopLayout: true)")),
				h.Span(
					monoBadgeStyle,
					h.TestID("flip-count"),
					h.BindText(func(t *rx.Track) string {
						return strconv.Itoa(cards.Len(t)) + " cards"
					}),
				),
			),
			h.Div(
				controlsRowStyle,
				h.Button(
					primaryBtnStyle,
					h.Type("button"),
					h.TestID("flip-reverse-btn"),
					h.OnClick(func(_ h.Event) {
						cur := cards.PeekAll()
						for i, j := 0, len(cur)-1; i < j; i, j = i+1, j-1 {
							cur[i], cur[j] = cur[j], cur[i]
						}
						cards.SetAll(cur)
					}),
					h.Text("Reverse Order"),
				),
				h.Button(
					btnStyle,
					h.Type("button"),
					h.TestID("flip-rotate-btn"),
					h.OnClick(func(_ h.Event) {
						cur := cards.PeekAll()
						if len(cur) > 1 {
							rotated := append(cur[1:], cur[0])
							cards.SetAll(rotated)
						}
					}),
					h.Text("Rotate"),
				),
				h.Button(
					btnStyle,
					h.Type("button"),
					h.TestID("flip-add-btn"),
					h.OnClick(func(_ h.Event) {
						id := nextCardID.Peek()
						nextCardID.Set(id + 1)
						cards.Append(Card{
							ID:    id,
							Title: "Card #" + strconv.Itoa(id),
							Tag:   "dynamic",
						})
					}),
					h.Text("Add Card"),
				),
				h.Button(
					btnStyle,
					h.Type("button"),
					h.TestID("flip-remove-btn"),
					h.OnClick(func(_ h.Event) {
						cur := cards.PeekAll()
						if len(cur) > 0 {
							cards.RemoveKey(cur[0].ID)
						}
					}),
					h.Text("Remove First"),
				),
			),
			h.Div(
				flipGridStyle,
				h.TestID("flip-grid"),
				anim.ForFLIP(cards, flipOpts, func(_ context.Context, item rx.Read[Card], idx rx.Read[int]) h.Node {
					return h.Div(
						flipCardStyle,
						h.TestID("flip-card"),
						h.Span(
							monoBadgeStyle,
							h.BindText(func(t *rx.Track) string {
								c := item.Get(t)
								return "#" + strconv.Itoa(idx.Get(t)+1) + " · " + c.Tag
							}),
						),
						h.Span(
							h.BindText(func(t *rx.Track) string {
								return item.Get(t).Title
							}),
						),
					)
				}),
			),
		),

		// Section 4: 10,000-Row virtual.List
		h.Section(
			sectionStyle,
			h.TestID("virtual-section"),
			h.Div(
				sectionHeaderStyle,
				h.H2(sectionTitleStyle, h.Text("4. 10,000-Row virtual.List")),
				h.Span(
					monoBadgeStyle,
					h.TestID("virtual-count"),
					h.BindText(func(t *rx.Track) string {
						return strconv.Itoa(vRows.Len(t)) + " rows"
					}),
				),
			),
			h.Div(
				virtualViewportStyle,
				h.TestID("virtual-viewport"),
				virtual.List(
					ctx,
					vRows,
					virtual.Options{
						ItemHeight:     VirtualItemHeight,
						Overscan:       6,
						ViewportHeight: VirtualViewportHeight,
					},
					func(_ context.Context, item rx.Read[VirtualRow], idx rx.Read[int]) h.Node {
						return h.Div(
							virtualRowStyle,
							h.TestID("virtual-row"),
							h.Span(
								h.BindText(func(t *rx.Track) string {
									return item.Get(t).Label
								}),
							),
							h.Span(
								monoBadgeStyle,
								h.BindText(func(t *rx.Track) string {
									return "idx=" + strconv.Itoa(idx.Get(t)) + " · " + item.Get(t).Bucket
								}),
							),
						)
					},
				),
			),
		),
	)
}
