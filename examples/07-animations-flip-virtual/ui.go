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
		css.MinHeightScreen(),
		css.MaxWidth(css.Px(960)),
		css.MarginX(css.Auto),
		css.Padding(css.Var("--space-lg")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-lg")),
		css.Color("var(--fg)"),
		css.Bg("var(--bg)"),
	)

	headerStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
		css.Padding(css.Var("--space-md")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-lg")),
	)

	headerTopRowStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
	)

	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Margin(css.Zero),
	)

	subtitleStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
		css.Margin(css.Zero),
	)

	sectionStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-lg")),
		css.Padding(css.Var("--space-md")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
		css.Shadow("0 1px 2px rgba(15, 23, 42, 0.04)"),
	)

	sectionHeaderStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
	)

	sectionTitleStyle = css.Style(
		css.FontSizeLG(),
		css.FontSemibold(),
		css.Margin(css.Zero),
	)

	controlsRowStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
		css.ItemsCenter(),
	)

	btnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--border-strong)"),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--fg)"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.BorderColor("var(--accent)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
	)

	primaryBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--accent)"),
		css.Bg("var(--accent)"),
		css.Color("#ffffff"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.Bg("var(--accent-hover)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
	)

	springStageStyle = css.Style(
		css.Position("relative"),
		css.Height(css.Px(148)),
		css.WidthFull(),
		css.Radius(css.Var("--radius-md")),
		css.Bg("var(--stage-bg)"),
		css.Overflow("hidden"),
	)

	springPuckStyle = css.Style(
		css.Position("absolute"),
		css.Top(css.Zero),
		css.Left(css.Zero),
		css.Width(css.Px(36)),
		css.Height(css.Px(36)),
		css.RadiusFull(),
		css.Bg("var(--puck-bg)"),
		css.Shadow("0 0 18px var(--puck-glow)"),
		css.Transform("translate3d(var(--spring-x, 24px), var(--spring-y, 24px), 0)"),
		css.RawDecl("will-change", "transform"),
	)

	monoBadgeStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-sm")),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border)"),
	)

	drawerBackdropStyle = css.Style(
		css.Position("fixed"),
		css.Top(css.Zero),
		css.Right(css.Zero),
		css.Bottom(css.Zero),
		css.Left(css.Zero),
		css.Bg("var(--backdrop)"),
		css.DisplayFlex(),
		css.JustifyEnd(),
		css.ZIndex(50),
	)

	drawerPanelStyle = css.Style(
		css.Width(css.Px(340)),
		css.HeightFull(),
		css.Bg("var(--surface)"),
		css.Color("var(--fg)"),
		css.Padding(css.Var("--space-lg")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
		css.Border("1px solid var(--border)"),
		css.Shadow("-8px 0 24px rgba(15, 23, 42, 0.24)"),
	)

	flipGridStyle = css.Style(
		css.DisplayGrid(),
		css.GridCols(3),
		css.Gap(css.Var("--space-sm")),
		css.Position("relative"),
	)

	flipCardStyle = css.Style(
		css.Padding(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--border-strong)"),
		css.Bg("var(--surface-alt)"),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
	)

	virtualViewportStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-rows", "minmax(0, 1fr)"),
		css.Height(css.Px(VirtualViewportHeight)),
		css.Border("1px solid var(--border-strong)"),
		css.Radius(css.Var("--radius-md")),
		css.Overflow("hidden"),
		css.Bg("var(--surface)"),
	)

	virtualRowStyle = css.Style(
		css.Height(css.Px(VirtualItemHeight)),
		css.PaddingX(css.Var("--space-md")),
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.RawDecl("border-bottom", "1px solid var(--border)"),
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
	return app.New(
		mux,
		app.WithGlobalCSS(
			css.Reset(css.BoxSizing("border-box")),
			css.RootVars(
				css.VarDecl{Name: "--bg", Value: "#f8fafc"},
				css.VarDecl{Name: "--surface", Value: "#ffffff"},
				css.VarDecl{Name: "--surface-alt", Value: "#f1f5f9"},
				css.VarDecl{Name: "--border", Value: "#e2e8f0"},
				css.VarDecl{Name: "--border-strong", Value: "#cbd5e1"},
				css.VarDecl{Name: "--fg", Value: "#0f172a"},
				css.VarDecl{Name: "--muted", Value: "#475569"},
				css.VarDecl{Name: "--accent", Value: "#2563eb"},
				css.VarDecl{Name: "--accent-hover", Value: "#1d4ed8"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--success", Value: "#16a34a"},
				css.VarDecl{Name: "--stage-bg", Value: "#0f172a"},
				css.VarDecl{Name: "--puck-bg", Value: "#38bdf8"},
				css.VarDecl{Name: "--puck-glow", Value: "rgba(56, 189, 248, 0.65)"},
				css.VarDecl{Name: "--backdrop", Value: "rgba(15, 23, 42, 0.45)"},
				css.VarDecl{Name: "--space-xs", Value: "0.35rem"},
				css.VarDecl{Name: "--space-sm", Value: "0.65rem"},
				css.VarDecl{Name: "--space-md", Value: "1rem"},
				css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
				css.VarDecl{Name: "--radius-sm", Value: "6px"},
				css.VarDecl{Name: "--radius-md", Value: "10px"},
				css.VarDecl{Name: "--radius-lg", Value: "12px"},
			),
			css.Theme(`[data-theme="dark"]`,
				css.VarDecl{Name: "--bg", Value: "#0b1120"},
				css.VarDecl{Name: "--surface", Value: "#111827"},
				css.VarDecl{Name: "--surface-alt", Value: "#1e293b"},
				css.VarDecl{Name: "--border", Value: "#1e293b"},
				css.VarDecl{Name: "--border-strong", Value: "#334155"},
				css.VarDecl{Name: "--fg", Value: "#f8fafc"},
				css.VarDecl{Name: "--muted", Value: "#94a3b8"},
				css.VarDecl{Name: "--accent", Value: "#3b82f6"},
				css.VarDecl{Name: "--accent-hover", Value: "#60a5fa"},
				css.VarDecl{Name: "--danger", Value: "#f87171"},
				css.VarDecl{Name: "--success", Value: "#4ade80"},
				css.VarDecl{Name: "--stage-bg", Value: "#020617"},
				css.VarDecl{Name: "--puck-bg", Value: "#38bdf8"},
				css.VarDecl{Name: "--puck-glow", Value: "rgba(56, 189, 248, 0.8)"},
				css.VarDecl{Name: "--backdrop", Value: "rgba(2, 6, 23, 0.65)"},
			),
		),
	)
}

// HomePage renders the interactive animation, ForFLIP, and 10k virtual list showcase.
func HomePage(ctx context.Context, _ *router.Context) h.Node {
	theme := rx.New("light")
	reducedMotion := anim.MotionPreference(ctx)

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
		h.BindAttr("data-theme", theme.Get),
		h.Header(
			headerStyle,
			h.Div(
				headerTopRowStyle,
				h.H1(titleStyle, h.Text("07 — Stateful GPU Animations, ForFLIP & 10k Virtual List")),
				h.Div(
					controlsRowStyle,
					h.Span(
						monoBadgeStyle,
						h.TestID("motion-pref"),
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
