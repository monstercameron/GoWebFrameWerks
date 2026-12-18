// Package routingsample demonstrates GoWebFrameWerks routing, orthogonal nested
// layouts and prefixes, route guards, blocking loaders with RevalidateOnQuery
// and KeepAlive, OnBeforeLeave, Link, NotFound, deepest-wins head merging,
// typed CSS design tokens, and anim route/guard transitions.
package routingsample

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ItemData is the payload returned by the /items/{id} blocking loader.
type ItemData struct {
	ID    string
	Sort  string
	Title string
}

// Config configures optional hooks for NewAppWithConfig.
type Config struct {
	OnItemLoad func(id, sort string)
}

type forbiddenError struct {
	msg string
}

func (e forbiddenError) Error() string   { return e.msg }
func (e forbiddenError) HTTPStatus() int { return 403 }

var (
	shellStyle = css.Style(
		css.MinHeightScreen(),
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.FontSans(),
		css.DisplayFlex(),
		css.FlexCol(),
	)

	routeBarTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(4)),
		css.Bg("var(--surface-subtle)"),
		css.Overflow("hidden"),
	)

	routeBarFillStyle = css.Style(
		css.HeightFull(),
		css.Width(css.Var("--route-progress")),
		css.Bg("var(--accent)"),
	)

	headerStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.PaddingX(css.Var("--space-lg")),
		css.PaddingY(css.Var("--space-md")),
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Var("--space-md")),
	)

	navStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
	)

	navLinkStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-md")),
		css.Color("var(--fg)"),
		css.Bg("var(--surface-subtle)"),
		css.Border("1px solid var(--border)"),
		css.TextDecoration("none"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--border)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--accent)")),
	)

	statusGroupStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
	)

	statusPillStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.Bg("var(--surface-subtle)"),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border)"),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.Margin(css.Zero),
	)

	mainStyle = css.Style(
		css.WidthFull(),
		css.MaxWidth(css.Px(880)),
		css.MarginAuto(),
		css.Padding(css.Var("--space-lg")),
		css.Flex1(),
		css.Outline("none"),
	)

	cardStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-lg")),
		css.Padding(css.Var("--space-lg")),
		css.Shadow("0 2px 10px rgba(15, 23, 42, 0.05)"),
	)

	adminLayoutStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
		css.Bg("var(--surface-subtle)"),
		css.Border("1px solid var(--border-strong)"),
		css.Radius(css.Var("--radius-lg")),
		css.Padding(css.Var("--space-lg")),
	)

	headingStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("var(--fg)"),
		css.Margin(css.Zero),
	)

	subheadingStyle = css.Style(
		css.FontSizeXL(),
		css.FontSemibold(),
		css.Color("var(--fg)"),
		css.Margin(css.Zero),
	)

	bodyTextStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
		css.Margin(css.Zero),
	)

	actionsStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
	)

	btnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-md")),
		css.Bg("var(--accent)"),
		css.Color("var(--accent-fg)"),
		css.Border("1px solid var(--accent)"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--accent-hover)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--accent-hover)")),
	)

	primaryLinkStyle = css.Style(
		btnStyle,
		css.TextDecoration("none"),
	)

	noticeStyle = css.Style(
		css.Padding(css.Var("--space-md")),
		css.Radius(css.Var("--radius-md")),
		css.Bg("var(--danger-bg)"),
		css.Color("var(--danger)"),
		css.Border("1px solid var(--danger-border)"),
		css.FontSizeSM(),
		css.FontMedium(),
	)

	navActiveBannerStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.Bg("var(--accent-soft)"),
		css.Color("var(--accent)"),
		css.FontSizeXS(),
		css.FontSemibold(),
	)
)

var presenceFade = anim.Transition{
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

// NewApp constructs the multi-page router sample application.
func NewApp() *app.App {
	return NewAppWithConfig(Config{})
}

// NewAppWithConfig constructs the multi-page router sample application with
// optional instrumentation hooks.
func NewAppWithConfig(cfg Config) *app.App {
	mux := router.New(router.WithViewTransition(), router.WithA11yFocus())

	mux.NotFound(notFoundPage)
	mux.ErrorPage(errorPage)

	mux.Layout(rootLayout, func(r *router.Mux) {
		r.HandleIndex(homePage)
		r.Handle("/login", loginPage)
		r.Handle("/editor", editorPage)

		r.Handle("/sso", func(_ context.Context, _ *router.Context) h.Node {
			return h.None()
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			return router.ExternalRedirect("https://auth.example.com/sso", 302)
		}))

		r.Handle("/items/{id}",
			router.LoadedPage(
				func(_ context.Context, rc *router.Context) (ItemData, error) {
					id := rc.PathValue("id")
					sort := rc.Query("sort")
					if sort == "" {
						sort = "asc"
					}
					if cfg.OnItemLoad != nil {
						cfg.OnItemLoad(id, sort)
					}
					return ItemData{
						ID:    id,
						Sort:  sort,
						Title: "Item #" + id + " (" + sort + ")",
					}, nil
				},
				func(ctx context.Context, rc *router.Context, data rx.Read[ItemData]) router.Component {
					return &itemPage{
						rc:   rc,
						data: data,
					}
				},
			),
			router.KeepAlive(),
			router.RevalidateOnQuery("sort"),
		)

		r.Prefix("/admin", func(admin *router.Mux) {
			admin.Layout(adminLayout, func(ar *router.Mux) {
				ar.HandleIndex(adminIndexPage)
				ar.Handle("/users", adminUsersPage)
			}, router.WithGuard(adminGuard))
		})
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
				css.VarDecl{Name: "--accent-soft", Value: "#e0f2fe"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#fef2f2"},
				css.VarDecl{Name: "--danger-border", Value: "#fecaca"},
				css.VarDecl{Name: "--success", Value: "#059669"},
				css.VarDecl{Name: "--success-bg", Value: "#ecfdf5"},
				css.VarDecl{Name: "--success-border", Value: "#a7f3d0"},
				css.VarDecl{Name: "--space-xs", Value: "0.35rem"},
				css.VarDecl{Name: "--space-sm", Value: "0.5rem"},
				css.VarDecl{Name: "--space-md", Value: "1rem"},
				css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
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
				css.VarDecl{Name: "--accent-soft", Value: "#1e3a5f"},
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

func adminGuard(_ context.Context, rc *router.Context) router.GuardResult {
	switch rc.Query("role") {
	case "admin":
		return router.Allow()
	case "guest":
		return router.Deny(forbiddenError{msg: "admin role required"})
	default:
		return router.SafeLocalRedirect("/login", "/", 302)
	}
}

func navLink(rc *router.Context, href, matchPrefix, label string) h.Node {
	isActive := func(t *rx.Track) bool {
		p := rc.Path(t)
		if matchPrefix == "/" {
			return p == "/"
		}
		return p == matchPrefix || strings.HasPrefix(p, matchPrefix+"/")
	}
	return router.Link(
		href,
		navLinkStyle,
		css.When(
			isActive,
			css.Bg("var(--accent)"),
			css.Color("var(--accent-fg)"),
			css.BorderColor("var(--accent)"),
		),
		h.T(label),
	)
}

func rootLayout(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
	routeProgress := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		if rc.Navigating(t) {
			return 75
		}
		return 100
	})

	return h.Div(
		shellStyle,
		h.Attr("data-layout", "root"),
		head.TitleTemplate("%s | GoWebFrameWerks Router"),
		head.Title("App"),
		head.Meta("description", "Graduated router, nested layouts, guards, and loaders example"),
		h.Div(
			routeBarTrackStyle,
			h.Div(
				routeBarFillStyle,
				h.Role("progressbar"),
				h.Aria("label", "Route transition progress"),
				h.Aria("valuemin", "0"),
				h.Aria("valuemax", "100"),
				css.When(rc.Navigating, css.Bg("var(--accent-hover)")),
				css.BindPercent("--route-progress", routeProgress.Get),
			),
		),
		h.Header(
			headerStyle,
			h.Nav(
				navStyle,
				h.Attr("aria-label", "Primary"),
				navLink(rc, "/", "/", "Home"),
				navLink(rc, "/items/42?sort=asc", "/items", "Item 42"),
				navLink(rc, "/editor", "/editor", "Editor"),
				navLink(rc, "/admin?role=admin", "/admin", "Admin"),
				navLink(rc, "/login", "/login", "Login"),
			),
			h.Div(
				statusGroupStyle,
				anim.Presence(
					rc.Navigating,
					presenceFade,
					func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
						return h.Span(
							navActiveBannerStyle,
							h.Role("status"),
							h.T("Transitioning route..."),
						)
					},
				),
				h.P(
					statusPillStyle,
					h.Attr("data-navigating", "indicator"),
					css.When(
						rc.Navigating,
						css.Bg("var(--accent-soft)"),
						css.Color("var(--accent)"),
						css.BorderColor("var(--accent)"),
					),
					h.BindText(func(t *rx.Track) string {
						if rc.Navigating(t) {
							return "Navigating..."
						}
						return "Ready"
					}),
				),
			),
		),
		h.Main(
			mainStyle,
			h.Attr("tabindex", "-1"),
			outlet,
		),
	)
}

func adminLayout(_ context.Context, rc *router.Context, outlet h.Node) h.Node {
	return h.Section(
		adminLayoutStyle,
		h.Attr("data-layout", "admin"),
		head.Title("Admin"),
		head.Meta("robots", "noindex"),
		h.H2(subheadingStyle, h.T("Admin Console")),
		h.Nav(
			navStyle,
			h.Attr("aria-label", "Admin"),
			navLink(rc, "/admin?role=admin", "/admin", "Overview"),
			navLink(rc, "/admin/users?role=admin", "/admin/users", "Users"),
		),
		h.Div(
			h.Attr("data-admin-outlet", "true"),
			outlet,
		),
	)
}

func homePage(_ context.Context, _ *router.Context) h.Node {
	return h.Div(
		cardStyle,
		head.Title("Home"),
		h.H1(headingStyle, h.T("Router, Nested Layouts, Guards & Loaders")),
		h.P(bodyTextStyle, h.T("Welcome to the graduated routing benchmark.")),
	)
}

func loginPage(_ context.Context, _ *router.Context) h.Node {
	return h.Div(
		cardStyle,
		head.Title("Sign In"),
		h.H1(headingStyle, h.T("Sign In")),
		h.P(bodyTextStyle, h.T("Please authenticate with role=admin to access /admin.")),
		h.Div(
			actionsStyle,
			router.Link("/admin?role=admin", primaryLinkStyle, h.T("Continue as Admin")),
		),
	)
}

func adminIndexPage(_ context.Context, _ *router.Context) h.Node {
	return h.Div(
		cardStyle,
		head.Title("Admin Dashboard"),
		h.H1(headingStyle, h.T("Admin Dashboard")),
		h.P(bodyTextStyle, h.T("Protected by adminGuard and wrapped in root + admin layouts.")),
	)
}

func adminUsersPage(_ context.Context, _ *router.Context) h.Node {
	return h.Div(
		cardStyle,
		head.Title("Admin Users"),
		h.H1(headingStyle, h.T("Admin Users")),
		h.P(bodyTextStyle, h.T("Nested /admin/users route.")),
	)
}

type itemPage struct {
	rc   *router.Context
	data rx.Read[ItemData]
}

func (p *itemPage) View(_ context.Context) h.Node {
	idSig := p.rc.PathValueSignal("id")
	sortSig := p.rc.QuerySignal("sort")

	currentID := func(t *rx.Track) string {
		if id := idSig.Get(t); id != "" {
			return id
		}
		return p.data.Get(t).ID
	}
	nextHref := func(t *rx.Track) string {
		return "/items/" + nextItemID(currentID(t)) + "?sort=asc"
	}

	return h.Article(
		cardStyle,
		head.BindTitle(func(t *rx.Track) string {
			return "Item " + currentID(t)
		}),
		h.H1(headingStyle, h.BindText(func(t *rx.Track) string {
			return p.data.Get(t).Title
		})),
		h.P(
			bodyTextStyle,
			h.BindAttr("data-item-id", currentID),
			h.BindText(func(t *rx.Track) string {
				id := idSig.Get(t)
				sort := sortSig.Get(t)
				if sort == "" {
					sort = p.data.Get(t).Sort
				}
				return "ID=" + id + " Sort=" + sort
			}),
		),
		h.Div(
			actionsStyle,
			h.Button(
				btnStyle,
				h.Type("button"),
				h.Click(func() {
					next := "desc"
					if p.rc.Query("sort") == "desc" {
						next = "asc"
					}
					p.rc.SetQuery("sort", next, router.WithReplace(), router.WithScroll(false))
				}),
				h.T("Toggle Sort"),
			),
			h.A(
				navLinkStyle,
				h.BindAttr("href", nextHref),
				h.On("click", func(ev h.Event) {
					if ev.DefaultPrevented() || ev.CtrlKey() || ev.MetaKey() || ev.ShiftKey() || ev.AltKey() || ev.Button() != 0 {
						return
					}
					ev.PreventDefault()
					p.rc.Navigate(nextHref(rx.Untracked()))
				}),
				h.T("Next Item"),
			),
		),
	)
}

func nextItemID(cur string) string {
	n, err := strconv.Atoi(cur)
	if err != nil || n < 1 {
		return "1"
	}
	return strconv.Itoa(n + 1)
}

func editorPage(ctx context.Context, _ *router.Context) h.Node {
	dirty := rx.New(false)
	router.OnBeforeLeave(ctx, func(_ router.Location) bool {
		return !dirty.Peek()
	})

	return h.Div(
		cardStyle,
		head.Title("Editor"),
		h.H1(headingStyle, h.T("Guarded Editor")),
		h.P(
			bodyTextStyle,
			h.BindText(func(t *rx.Track) string {
				if dirty.Get(t) {
					return "Unsaved changes (navigation blocked)"
				}
				return "Clean (navigation allowed)"
			}),
		),
		anim.Presence(
			dirty.Get,
			presenceFade,
			func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
				return h.Div(
					noticeStyle,
					h.Role("status"),
					h.Attr("data-guard-notice", "active"),
					h.T("Leave guard active: save or toggle clean before navigating away."),
				)
			},
		),
		h.Div(
			actionsStyle,
			h.Button(
				btnStyle,
				h.Type("button"),
				css.When(
					dirty.Get,
					css.Bg("var(--danger)"),
					css.BorderColor("var(--danger)"),
				),
				h.Click(func() {
					dirty.Set(!dirty.Peek())
				}),
				h.T("Toggle Dirty"),
			),
		),
	)
}

func notFoundPage(_ context.Context, rc *router.Context) h.Node {
	return h.Div(
		shellStyle,
		h.Main(
			mainStyle,
			h.Div(
				cardStyle,
				head.Title("Not Found"),
				h.H1(headingStyle, h.T("404 Not Found")),
				h.P(bodyTextStyle, h.T("No route matched "+rc.Path(rx.Untracked()))),
				h.Div(
					actionsStyle,
					router.Link("/", navLinkStyle, h.T("Back Home")),
				),
			),
		),
	)
}

func errorPage(_ context.Context, _ *router.Context, err error) h.Node {
	msg := "Access denied"
	if err != nil {
		msg = err.Error()
	}
	return h.Div(
		shellStyle,
		h.Main(
			mainStyle,
			h.Div(
				cardStyle,
				head.Title("Access Denied"),
				h.H1(headingStyle, h.T("403 Forbidden")),
				h.P(noticeStyle, h.T(msg)),
				h.Div(
					actionsStyle,
					router.Link("/login", primaryLinkStyle, h.T("Sign In")),
				),
			),
		),
	)
}
