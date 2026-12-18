// Package counter implements the minimal zero-bloat GoWebFrameWerks counter example.
package counter

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	cardStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.ItemsCenter(),
		css.Gap(css.Rem(1)),
		css.Padding(css.Rem(2)),
		css.Radius(css.Px(12)),
		css.Bg("#ffffff"),
		css.Border("1px solid #e2e8f0"),
	)

	countStyle = css.Style(
		css.FontSize4XL(),
		css.FontBold(),
		css.FontMono(),
		css.Color("#0f172a"),
	)

	metaStyle = css.Style(
		css.FontSizeSM(),
		css.Color("#475569"),
	)

	rowStyle = css.Style(
		css.DisplayFlex(),
		css.FlexRow(),
		css.Gap(css.Rem(0.5)),
	)

	btnStyle = css.Style(
		css.PaddingX(css.Rem(1)),
		css.PaddingY(css.Rem(0.5)),
		css.Radius(css.Px(8)),
		css.Border("1px solid #cbd5e1"),
		css.Bg("#f8fafc"),
		css.Color("#0f172a"),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("#e2e8f0")),
	)

	primaryBtnStyle = css.Style(
		btnStyle,
		css.Bg("#2563eb"),
		css.Color("#ffffff"),
		css.BorderColor("#2563eb"),
		css.Hover(css.Bg("#1d4ed8")),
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
func View(_ context.Context, st *State) h.Node {
	return h.Main(
		cardStyle,
		h.H1(h.Text("Minimal Counter")),
		h.P(countStyle, h.ID("count"), h.BindInt(st.Count.Get)),
		h.P(
			metaStyle,
			h.Text("Doubled: "),
			h.Span(h.ID("doubled"), h.BindInt(st.Doubled.Get)),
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
	)
}

// NewApp constructs the minimal zero-bloat counter application.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		return View(ctx, NewState(ctx))
	})
	return app.New(mux)
}
