// Package counter implements the minimal zero-bloat GoWebFrameWerks counter example.
package counter

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	pageStyle = css.Style(
		css.MinHeightScreen(),
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyCenter(),
		css.Padding(css.Var("--space-lg")),
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.FontSans(),
	)

	cardStyle = css.Style(
		css.WidthFull(),
		css.MaxWidth(css.Px(420)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-md")),
		css.Padding(css.Var("--space-xl")),
		css.Radius(css.Var("--radius-lg")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Shadow("0 4px 16px rgba(15, 23, 42, 0.06)"),
	)

	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("var(--fg)"),
		css.Margin(css.Zero),
	)

	countStyle = css.Style(
		css.FontSize4XL(),
		css.FontBold(),
		css.FontMono(),
		css.Color("var(--fg)"),
		css.Margin(css.Zero),
	)

	metaStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
		css.Margin(css.Zero),
	)

	meterTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(8)),
		css.Bg("var(--surface-subtle)"),
		css.RadiusFull(),
		css.Overflow("hidden"),
	)

	meterFillStyle = css.Style(
		css.HeightFull(),
		css.Width(css.Var("--counter-meter")),
		css.Bg("var(--accent)"),
		css.RadiusFull(),
	)

	badgeStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.Bg("var(--success-bg)"),
		css.Color("var(--success)"),
		css.Border("1px solid var(--success-border)"),
	)

	rowStyle = css.Style(
		css.DisplayFlex(),
		css.FlexRow(),
		css.Gap(css.Var("--space-sm")),
	)

	btnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--border-strong)"),
		css.Bg("var(--surface-subtle)"),
		css.Color("var(--fg)"),
		css.FontMedium(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--border)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--accent)")),
	)

	primaryBtnStyle = css.Style(
		btnStyle,
		css.Bg("var(--accent)"),
		css.Color("var(--accent-fg)"),
		css.BorderColor("var(--accent)"),
		css.Hover(css.Bg("var(--accent-hover)")),
	)
)

// State holds the reactive signals for the counter example.
type State struct {
	Count   *rx.Signal[int]
	Doubled *rx.Memo[int]
}

// NewState constructs a reactive counter State bound to ctx.
func NewState(ctx context.Context) *State {
	count := rx.New(0)
	doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
		return count.Get(t) * 2
	})
	return &State{
		Count:   count,
		Doubled: doubled,
	}
}

// Inc increments the counter by 1.
func (s *State) Inc() {
	s.Count.Update(func(n int) int { return n + 1 })
}

// Dec decrements the counter by 1.
func (s *State) Dec() {
	s.Count.Update(func(n int) int { return n - 1 })
}

// Reset sets the counter back to 0.
func (s *State) Reset() {
	s.Count.Set(0)
}

// View renders the counter UI node for the given reactive State.
func View(ctx context.Context, st *State) h.Node {
	meterSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		n := st.Count.Get(t)
		if n < 0 {
			n = -n
		}
		pct := float64(n) * 10
		if pct > 100 {
			return 100
		}
		return pct
	})

	badgeTransition := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(-4px)"},
			{"opacity": "1", "transform": "translateY(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px)"},
			{"opacity": "0", "transform": "translateY(-4px)"},
		},
		Duration: 180 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	return h.Main(
		pageStyle,
		h.Section(
			cardStyle,
			h.H1(titleStyle, h.Text("Minimal Counter")),
			h.P(
				countStyle,
				h.ID("count"),
				css.When(func(t *rx.Track) bool { return st.Count.Get(t) < 0 }, css.Color("var(--danger)")),
				css.When(func(t *rx.Track) bool { return st.Count.Get(t) > 0 }, css.Color("var(--accent)")),
				h.BindInt(st.Count.Get),
			),
			h.P(
				metaStyle,
				h.Text("Doubled: "),
				h.Span(h.ID("doubled"), h.BindInt(st.Doubled.Get)),
			),
			h.Div(
				meterTrackStyle,
				h.Div(
					meterFillStyle,
					h.Role("progressbar"),
					h.Aria("label", "Counter magnitude meter"),
					h.Aria("valuemin", "0"),
					h.Aria("valuemax", "100"),
					css.When(func(t *rx.Track) bool { return st.Count.Get(t) < 0 }, css.Bg("var(--danger)")),
					css.BindPercent("--counter-meter", meterSpring.Get),
				),
			),
			anim.Presence(
				func(t *rx.Track) bool { return st.Count.Get(t) != 0 },
				badgeTransition,
				func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
					return h.Span(
						badgeStyle,
						h.Role("status"),
						css.When(
							func(t *rx.Track) bool { return st.Count.Get(t) < 0 },
							css.Bg("var(--danger-bg)"),
							css.Color("var(--danger)"),
							css.BorderColor("var(--danger-border)"),
						),
						h.BindText(func(t *rx.Track) string {
							if st.Count.Get(t) < 0 {
								return "Negative count active"
							}
							return "Positive count active"
						}),
					)
				},
			),
			h.Div(
				rowStyle,
				h.Button(
					btnStyle,
					h.Type("button"),
					h.ID("dec"),
					h.OnClick(func(h.Event) { st.Dec() }),
					h.Text("-1"),
				),
				h.Button(
					btnStyle,
					h.Type("button"),
					h.ID("reset"),
					h.OnClick(func(h.Event) { st.Reset() }),
					h.Text("Reset"),
				),
				h.Button(
					primaryBtnStyle,
					h.Type("button"),
					h.ID("inc"),
					h.OnClick(func(h.Event) { st.Inc() }),
					h.Text("+1"),
				),
			),
		),
	)
}

// NewApp constructs the minimal zero-bloat counter application.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		return View(ctx, NewState(ctx))
	})
	return app.New(
		mux,
		app.WithGlobalCSS(
			css.Reset(css.BoxSizing("border-box"), css.Margin(css.Zero)),
			css.RootVars(
				css.VarDecl{Name: "--bg", Value: "#f8fafc"},
				css.VarDecl{Name: "--surface", Value: "#ffffff"},
				css.VarDecl{Name: "--surface-subtle", Value: "#f1f5f9"},
				css.VarDecl{Name: "--border", Value: "#e2e8f0"},
				css.VarDecl{Name: "--border-strong", Value: "#cbd5e1"},
				css.VarDecl{Name: "--fg", Value: "#0f172a"},
				css.VarDecl{Name: "--muted", Value: "#475569"},
				css.VarDecl{Name: "--accent", Value: "#2563eb"},
				css.VarDecl{Name: "--accent-hover", Value: "#1d4ed8"},
				css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#fef2f2"},
				css.VarDecl{Name: "--danger-border", Value: "#fecaca"},
				css.VarDecl{Name: "--success", Value: "#059669"},
				css.VarDecl{Name: "--success-bg", Value: "#ecfdf5"},
				css.VarDecl{Name: "--success-border", Value: "#a7f3d0"},
				css.VarDecl{Name: "--space-xs", Value: "0.25rem"},
				css.VarDecl{Name: "--space-sm", Value: "0.5rem"},
				css.VarDecl{Name: "--space-md", Value: "1rem"},
				css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
				css.VarDecl{Name: "--space-xl", Value: "2rem"},
				css.VarDecl{Name: "--radius-md", Value: "8px"},
				css.VarDecl{Name: "--radius-lg", Value: "12px"},
			),
			css.Theme(`[data-theme="dark"]`,
				css.VarDecl{Name: "--bg", Value: "#0f172a"},
				css.VarDecl{Name: "--surface", Value: "#1e293b"},
				css.VarDecl{Name: "--surface-subtle", Value: "#334155"},
				css.VarDecl{Name: "--border", Value: "#334155"},
				css.VarDecl{Name: "--border-strong", Value: "#475569"},
				css.VarDecl{Name: "--fg", Value: "#f8fafc"},
				css.VarDecl{Name: "--muted", Value: "#94a3b8"},
				css.VarDecl{Name: "--accent", Value: "#3b82f6"},
				css.VarDecl{Name: "--accent-hover", Value: "#60a5fa"},
				css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
				css.VarDecl{Name: "--danger", Value: "#f87171"},
				css.VarDecl{Name: "--danger-bg", Value: "#450a0a"},
				css.VarDecl{Name: "--danger-border", Value: "#7f1d1d"},
				css.VarDecl{Name: "--success", Value: "#34d399"},
				css.VarDecl{Name: "--success-bg", Value: "#064e3b"},
				css.VarDecl{Name: "--success-border", Value: "#065f46"},
			),
		),
	)
}
