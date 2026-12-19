// Package ui defines the shared CSR + SSR application for example 06.
package ui

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/06-fullstack-rpc-ssr/shared"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	pageStyle = css.Style(
		css.FontSans(),
		css.MinHeightScreen(),
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.Padding(css.Var("--space-lg")),
	)

	shellStyle = css.Style(
		css.MaxWidth(css.Px(820)),
		css.MarginX(css.Auto),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-lg")),
	)

	headerStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-md")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
		css.Padding(css.Var("--space-md")),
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

	badgeRowStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
	)

	badgeStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border)"),
	)

	cardStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
		css.Padding(css.Var("--space-md")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
	)

	formStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
		css.ItemsCenter(),
	)

	inputStyle = css.Style(
		css.Flex1(),
		css.MinWidth(css.Px(180)),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--border)"),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--fg)"),
		css.FontSizeSM(),
		css.Focus(
			css.Outline("2px solid var(--accent)"),
			css.BorderColor("var(--accent)"),
		),
	)

	primaryBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--accent)"),
		css.Bg("var(--accent)"),
		css.Color("#ffffff"),
		css.FontSizeSM(),
		css.FontSemibold(),
		css.CursorPointer(),
		css.Hover(css.Bg("var(--accent-hover)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
		css.Disabled(css.Opacity(0.6), css.CursorNotAllowed()),
	)

	secondaryBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--border)"),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--fg)"),
		css.FontSizeXS(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.BorderColor("var(--accent)")),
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
		css.Width(css.Var("--feed-activity")),
		css.Bg("var(--accent)"),
		css.RadiusFull(),
	)

	statusBannerStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--border)"),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--fg)"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.Margin(css.Zero),
	)

	feedListStyle = css.Style(
		css.ListStyle("none"),
		css.Padding(css.Zero),
		css.Margin(css.Zero),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
	)

	feedItemStyle = css.Style(
		css.Padding(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--border)"),
		css.Bg("var(--surface-alt)"),
		css.FontSizeSM(),
	)
)

// NewApp constructs the shared GoWebFrameWerks application wired with
// shared.RPC, design token global CSS, and a streaming Suspense feed route.
func NewApp() *app.App {
	mux := router.New()
	mux.Handle("/", feedPage)
	return app.New(
		mux,
		app.WithRPC(shared.RPC),
		app.WithGlobalCSS(
			css.Reset(css.BoxSizing("border-box")),
			css.RootVars(
				css.VarDecl{Name: "--bg", Value: "#f8fafc"},
				css.VarDecl{Name: "--surface", Value: "#ffffff"},
				css.VarDecl{Name: "--surface-alt", Value: "#f1f5f9"},
				css.VarDecl{Name: "--border", Value: "#cbd5e1"},
				css.VarDecl{Name: "--fg", Value: "#0f172a"},
				css.VarDecl{Name: "--muted", Value: "#475569"},
				css.VarDecl{Name: "--accent", Value: "#2563eb"},
				css.VarDecl{Name: "--accent-hover", Value: "#1d4ed8"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#fef2f2"},
				css.VarDecl{Name: "--success", Value: "#15803d"},
				css.VarDecl{Name: "--success-bg", Value: "#f0fdf4"},
				css.VarDecl{Name: "--space-xs", Value: "0.25rem"},
				css.VarDecl{Name: "--space-sm", Value: "0.6rem"},
				css.VarDecl{Name: "--space-md", Value: "1rem"},
				css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
				css.VarDecl{Name: "--radius-sm", Value: "6px"},
				css.VarDecl{Name: "--radius-md", Value: "12px"},
			),
			css.Theme(`[data-theme="dark"]`,
				css.VarDecl{Name: "--bg", Value: "#0b1120"},
				css.VarDecl{Name: "--surface", Value: "#111827"},
				css.VarDecl{Name: "--surface-alt", Value: "#1e293b"},
				css.VarDecl{Name: "--border", Value: "#334155"},
				css.VarDecl{Name: "--fg", Value: "#f8fafc"},
				css.VarDecl{Name: "--muted", Value: "#94a3b8"},
				css.VarDecl{Name: "--accent", Value: "#3b82f6"},
				css.VarDecl{Name: "--accent-hover", Value: "#60a5fa"},
				css.VarDecl{Name: "--danger", Value: "#f87171"},
				css.VarDecl{Name: "--danger-bg", Value: "#450a0a"},
				css.VarDecl{Name: "--success", Value: "#4ade80"},
				css.VarDecl{Name: "--success-bg", Value: "#052e16"},
			),
		),
	)
}

func feedPage(ctx context.Context, _ *router.Context) h.Node {
	feedRes := shared.LoadFeed.Resource(ctx, func(*rx.Track) shared.FeedRequest {
		return shared.FeedRequest{Limit: 10}
	}, rx.WithKeepPrevious[shared.FeedResponse]())
	createAct := shared.CreatePost.Bind(ctx)
	var lastCreatedID string
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		out, ok := createAct.Value(t)
		if !ok || out.Post.ID == "" || out.Post.ID == lastCreatedID {
			return
		}
		lastCreatedID = out.Post.ID
		feedRes.Refetch()
	})
	author := rx.New("gopher")
	body := rx.New("")
	theme := rx.New("light")
	submittedCount := rx.New(0)
	reducedMotion := anim.MotionPreference(ctx)

	activitySpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		if createAct.Pending(t) {
			return 80.0
		}
		pct := 25.0 + float64(submittedCount.Get(t))*15.0
		if pct > 100.0 {
			pct = 100.0
		}
		return pct
	})

	bannerTransition := anim.Transition{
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

	hasStatus := func(t *rx.Track) bool {
		if createAct.Pending(t) || createAct.Err(t) != nil {
			return true
		}
		_, ok := createAct.Value(t)
		return ok
	}

	return h.Div(
		pageStyle,
		h.BindAttr("data-theme", theme.Get),
		h.Div(
			shellStyle,
			h.Header(
				headerStyle,
				h.Div(
					h.H1(titleStyle, h.T("Full-Stack RPC & Streaming SSR")),
					h.P(subtitleStyle, h.T("Zero-codegen typed RPC, streaming Suspense chunks, design tokens, and spring activity telemetry.")),
				),
				h.Div(
					badgeRowStyle,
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
						secondaryBtnStyle,
						h.Type("button"),
						h.Click(func() {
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
			h.Section(
				cardStyle,
				h.Form(
					formStyle,
					h.Submit(func() {
						b := body.Peek()
						if b == "" {
							return
						}
						submittedCount.Update(func(n int) int { return n + 1 })
						createAct.Submit(shared.CreatePostRequest{
							Author: author.Peek(),
							Body:   b,
						})
						body.Set("")
					}),
					h.Input(
						inputStyle,
						h.Type("text"),
						h.Placeholder("Author"),
						h.BindValue(author),
					),
					h.Input(
						inputStyle,
						h.Type("text"),
						h.Placeholder("Write a post..."),
						h.BindValue(body),
					),
					h.Button(
						primaryBtnStyle,
						h.Type("submit"),
						h.BindBoolAttr("disabled", func(t *rx.Track) bool {
							return createAct.Pending(t)
						}),
						h.T("Post"),
					),
				),
				h.Div(
					meterHeaderStyle,
					h.Span(h.T("Feed Activity")),
					h.Span(
						h.BindText(func(t *rx.Track) string {
							return strconv.Itoa(int(activitySpring.Get(t))) + "%"
						}),
					),
				),
				h.Div(
					meterTrackStyle,
					h.Div(
						meterFillStyle,
						css.BindPercent("--feed-activity", activitySpring.Get),
					),
				),
				anim.Presence(hasStatus, bannerTransition, func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
					return h.P(
						statusBannerStyle,
						css.When(
							func(t *rx.Track) bool { return createAct.Err(t) != nil },
							css.Bg("var(--danger-bg)"),
							css.Color("var(--danger)"),
							css.BorderColor("var(--danger)"),
						),
						css.When(
							func(t *rx.Track) bool {
								if createAct.Pending(t) || createAct.Err(t) != nil {
									return false
								}
								_, ok := createAct.Value(t)
								return ok
							},
							css.Bg("var(--success-bg)"),
							css.Color("var(--success)"),
							css.BorderColor("var(--success)"),
						),
						h.BindText(func(t *rx.Track) string {
							if createAct.Pending(t) {
								return "Submitting..."
							}
							if err := createAct.Err(t); err != nil {
								return "Error: " + err.Error()
							}
							if out, ok := createAct.Value(t); ok {
								return "Created post " + out.Post.ID
							}
							return ""
						}),
					)
				}),
			),
			h.Section(
				cardStyle,
				h.Suspense(
					h.P(subtitleStyle, h.T("Loading feed...")),
					func(_ context.Context) h.Node {
						return h.Await(feedRes, func(_ context.Context, v rx.Read[shared.FeedResponse]) h.Node {
							feed := v.Peek()
							items := make([]h.Item, 0, len(feed.Posts)+1)
							items = append(items, feedListStyle)
							for _, p := range feed.Posts {
								items = append(items, h.Li(feedItemStyle, h.T(p.Author+": "+p.Body)))
							}
							return h.Ul(items...)
						})
					},
				),
			),
		),
	)
}
