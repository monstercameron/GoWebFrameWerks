// Package ui defines the shared CSR + SSR full-stack TaskForge application
// for example 11, demonstrating authentication guards, typed forms, accessible
// dialogs and tabs, keyed lists, typed CSS design tokens, and head management.
package ui

import (
	"context"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/shared"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// DashboardData is the initial loader payload serialized across SSR -> Wasm boot.
type DashboardData struct {
	User  shared.User   `json:"user"`
	Tasks []shared.Task `json:"tasks"`
}

var (
	shellStyle = css.Style(
		css.MinHeightScreen(),
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.FontSans(),
		css.DisplayFlex(),
		css.FlexCol(),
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

	brandStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
		css.FontSizeLG(),
		css.FontBold(),
		css.Color("var(--fg)"),
		css.TextDecoration("none"),
	)

	brandBadgeStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.PaddingX(css.Var("--space-xs")),
		css.PaddingY(css.Px(2)),
		css.RadiusFull(),
		css.Bg("var(--accent-soft)"),
		css.Color("var(--accent)"),
		css.FontSemibold(),
	)

	navStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
	)

	navLinkStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-sm")),
		css.Color("var(--fg)"),
		css.Bg("var(--surface-alt)"),
		css.Border("1px solid var(--border)"),
		css.TextDecoration("none"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.TransitionAll(),
		css.Hover(css.BorderColor("var(--accent)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
	)

	mainStyle = css.Style(
		css.WidthFull(),
		css.MaxWidth(css.Px(960)),
		css.MarginX(css.Auto),
		css.Padding(css.Var("--space-lg")),
		css.Flex1(),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-lg")),
		css.Outline("none"),
	)

	cardStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
		css.Padding(css.Var("--space-lg")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
		css.Shadow("0 1px 3px rgba(15, 23, 42, 0.06)"),
	)

	loginCardStyle = css.Style(
		cardStyle,
		css.MaxWidth(css.Px(440)),
		css.WidthFull(),
		css.MarginX(css.Auto),
	)

	topRowStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Var("--space-md")),
	)

	headingStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("var(--fg)"),
		css.Margin(css.Zero),
	)

	subheadingStyle = css.Style(
		css.FontSizeLG(),
		css.FontSemibold(),
		css.Color("var(--fg)"),
		css.Margin(css.Zero),
	)

	mutedTextStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
		css.Margin(css.Zero),
	)

	kpiGridStyle = css.Style(
		css.DisplayGrid(),
		css.GridCols(3),
		css.Gap(css.Var("--space-md")),
	)

	kpiCardStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
		css.Padding(css.Var("--space-md")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
	)

	kpiLabelStyle = css.Style(
		css.FontSizeXS(),
		css.FontMedium(),
		css.Color("var(--muted)"),
	)

	kpiValueStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("var(--fg)"),
	)

	tabListStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-xs")),
		css.Padding(css.Var("--space-xs")),
		css.Bg("var(--surface-alt)"),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--border)"),
	)

	tabBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid transparent"),
		css.Bg("transparent"),
		css.Color("var(--muted)"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Color("var(--fg)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
	)

	taskListStyle = css.Style(
		css.ListStyle("none"),
		css.Padding(css.Zero),
		css.Margin(css.Zero),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
	)

	taskRowStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Var("--space-md")),
		css.Padding(css.Var("--space-md")),
		css.Bg("var(--surface-alt)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-sm")),
	)

	taskInfoStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
		css.Flex1(),
		css.MinWidth(css.Px(220)),
	)

	taskTitleStyle = css.Style(
		css.FontSizeBase(),
		css.FontSemibold(),
		css.Color("var(--fg)"),
	)

	taskMetaStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-xs")),
		css.FontSizeXS(),
		css.Color("var(--muted)"),
	)

	pillStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Var("--space-xs")),
		css.PaddingY(css.Px(2)),
		css.RadiusFull(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.Bg("var(--surface)"),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border)"),
	)

	actionsRowStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-xs")),
	)

	primaryBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--accent)"),
		css.Bg("var(--accent)"),
		css.Color("var(--accent-fg)"),
		css.FontSizeSM(),
		css.FontSemibold(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--accent-hover)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
		css.Disabled(css.Opacity(0.6), css.CursorNotAllowed()),
	)

	secondaryBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--border-strong)"),
		css.Bg("var(--surface)"),
		css.Color("var(--fg)"),
		css.FontSizeXS(),
		css.FontMedium(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.BorderColor("var(--accent)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
		css.Disabled(css.Opacity(0.6), css.CursorNotAllowed()),
	)

	dangerBtnStyle = css.Style(
		secondaryBtnStyle,
		css.BorderColor("var(--danger-border)"),
		css.Color("var(--danger)"),
		css.Bg("var(--danger-bg)"),
	)

	formStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
	)

	fieldStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
	)

	labelStyle = css.Style(
		css.FontSizeSM(),
		css.FontMedium(),
		css.Color("var(--fg)"),
	)

	inputStyle = css.Style(
		css.WidthFull(),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--border-strong)"),
		css.Bg("var(--surface)"),
		css.Color("var(--fg)"),
		css.FontSizeSM(),
		css.Outline("none"),
		css.Focus(css.BorderColor("var(--accent)")),
	)

	fieldErrorStyle = css.Style(
		css.Color("var(--danger)"),
		css.FontSizeXS(),
		css.FontMedium(),
		css.Margin(css.Zero),
	)

	bannerStyle = css.Style(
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

	backdropStyle = css.Style(
		css.Position("fixed"),
		css.Top(css.Zero),
		css.Right(css.Zero),
		css.Bottom(css.Zero),
		css.Left(css.Zero),
		css.ZIndex(50),
		css.Bg("rgba(15, 23, 42, 0.55)"),
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyCenter(),
		css.Padding(css.Var("--space-md")),
	)

	dialogSurfaceStyle = css.Style(
		cardStyle,
		css.WidthFull(),
		css.MaxWidth(css.Px(480)),
		css.Shadow("0 20px 40px rgba(15, 23, 42, 0.25)"),
	)
)

// NewApp constructs the shared CSR + SSR GoWebFrameWerks application for example 11.
func NewApp() *app.App {
	mux := router.New(router.WithA11yFocus())

	mux.Layout(rootLayout, func(r *router.Mux) {
		r.Handle("/login", loginPage)
		r.HandleIndex(
			router.Loaded(loadDashboard, dashboardPage),
			router.WithGuard(authGuard),
		)
	})

	return app.New(
		mux,
		app.WithRPC(shared.RPC),
		app.WithGlobalCSS(
			css.Reset(css.BoxSizing("border-box"), css.Margin(css.Zero)),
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
				css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
				css.VarDecl{Name: "--accent-soft", Value: "#dbeafe"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#fef2f2"},
				css.VarDecl{Name: "--danger-border", Value: "#fecaca"},
				css.VarDecl{Name: "--success", Value: "#15803d"},
				css.VarDecl{Name: "--success-bg", Value: "#f0fdf4"},
				css.VarDecl{Name: "--success-border", Value: "#bbf7d0"},
				css.VarDecl{Name: "--warn", Value: "#b45309"},
				css.VarDecl{Name: "--warn-bg", Value: "#fffbeb"},
				css.VarDecl{Name: "--space-xs", Value: "0.35rem"},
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
				css.VarDecl{Name: "--border-strong", Value: "#475569"},
				css.VarDecl{Name: "--fg", Value: "#f8fafc"},
				css.VarDecl{Name: "--muted", Value: "#94a3b8"},
				css.VarDecl{Name: "--accent", Value: "#3b82f6"},
				css.VarDecl{Name: "--accent-hover", Value: "#60a5fa"},
				css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
				css.VarDecl{Name: "--accent-soft", Value: "#1e3a8a"},
				css.VarDecl{Name: "--danger", Value: "#f87171"},
				css.VarDecl{Name: "--danger-bg", Value: "#450a0a"},
				css.VarDecl{Name: "--danger-border", Value: "#7f1d1d"},
				css.VarDecl{Name: "--success", Value: "#4ade80"},
				css.VarDecl{Name: "--success-bg", Value: "#052e16"},
				css.VarDecl{Name: "--success-border", Value: "#166534"},
				css.VarDecl{Name: "--warn", Value: "#fbbf24"},
				css.VarDecl{Name: "--warn-bg", Value: "#451a03"},
			),
		),
	)
}

func authGuard(ctx context.Context, _ *router.Context) router.GuardResult {
	me, err := shared.CurrentUser.Call(ctx, shared.CurrentUserRequest{})
	if err != nil || !me.Authenticated || me.User == nil {
		return router.SafeLocalRedirect("/login", "/login", 303)
	}
	return router.Allow()
}

func loadDashboard(ctx context.Context, _ *router.Context) (DashboardData, error) {
	me, err := shared.CurrentUser.Call(ctx, shared.CurrentUserRequest{})
	if err != nil {
		return DashboardData{}, err
	}
	list, err := shared.ListTasks.Call(ctx, shared.ListTasksRequest{})
	if err != nil {
		return DashboardData{}, err
	}
	var user shared.User
	if me.User != nil {
		user = *me.User
	}
	return DashboardData{
		User:  user,
		Tasks: list.Tasks,
	}, nil
}

func rootLayout(_ context.Context, rc *router.Context, outlet h.Node) h.Node {
	theme := rx.New("light")

	isActive := func(path string) rx.Getter[bool] {
		return func(t *rx.Track) bool {
			return rc.Path(t) == path
		}
	}

	return h.Div(
		shellStyle,
		h.Attr("data-layout", "root"),
		h.BindAttr("data-theme", theme.Get),
		head.TitleTemplate("%s | TaskForge"),
		head.Title("Workspace"),
		head.Meta("description", "Full-stack auth, CRUD, and dashboard dogfood app built with GoWebFrameWerks"),
		h.Header(
			headerStyle,
			router.Link(
				"/",
				brandStyle,
				css.When(isActive("/"), css.Color("var(--accent)")),
				h.Span(h.T("TaskForge")),
				h.Span(brandBadgeStyle, h.T("v1.0")),
			),
			h.Nav(
				navStyle,
				h.Aria("label", "Primary"),
				router.Link(
					"/",
					navLinkStyle,
					css.When(isActive("/"), css.Bg("var(--accent)"), css.Color("var(--accent-fg)"), css.BorderColor("var(--accent)")),
					h.T("Dashboard"),
				),
				router.Link(
					"/login",
					navLinkStyle,
					css.When(isActive("/login"), css.Bg("var(--accent)"), css.Color("var(--accent-fg)"), css.BorderColor("var(--accent)")),
					h.T("Sign In"),
				),
				h.Button(
					secondaryBtnStyle,
					h.Type("button"),
					h.TestID("theme-toggle"),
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
		h.Main(
			mainStyle,
			h.TabIndex(-1),
			outlet,
		),
	)
}

func loginPage(ctx context.Context, rc *router.Context) h.Node {
	initial := shared.LoginInput{Username: "admin"}
	form := validate.NewForm(ctx, initial, shared.LoginSchema)
	usernameSig := rx.New(initial.Username)
	passwordSig := rx.New(initial.Password)
	statusMsg := rx.New("")

	loginAct := shared.Login.Bind(ctx)

	rx.WatchSync(ctx, func(t *rx.Track) {
		if err := loginAct.Err(t); err != nil {
			form.ApplyRPCError(err)
			statusMsg.Set(err.Error())
			return
		}
		if out, ok := loginAct.Value(t); ok && out.User.Username != "" {
			statusMsg.Set("Signed in as " + out.User.DisplayName)
			if rc != nil && !rpc.IsSSR(ctx) {
				go rc.Navigate("/")
			}
		}
	})

	userID := a11y.UseID(ctx, "login-username")
	userErrID := a11y.UseID(ctx, "login-username-err")
	passID := a11y.UseID(ctx, "login-password")
	passErrID := a11y.UseID(ctx, "login-password-err")

	submitLogin := func() {
		form.SetField("username", usernameSig.Peek())
		form.SetField("password", passwordSig.Peek())
		form.TouchField("username")
		form.TouchField("password")
		if !form.Validate() {
			statusMsg.Set("Please fix the highlighted fields.")
			a11y.Announce(ctx, "Login form has validation errors.", a11y.Assertive)
			return
		}
		statusMsg.Set("")
		loginAct.Submit(shared.LoginInput{
			Username: usernameSig.Peek(),
			Password: passwordSig.Peek(),
		})
	}

	return h.Section(
		loginCardStyle,
		head.Title("Sign In"),
		h.Div(
			h.H1(headingStyle, h.T("Sign In to TaskForge")),
			h.P(mutedTextStyle, h.T("Demo credentials: admin / admin123 or demo / demo1234")),
		),
		h.Form(
			formStyle,
			h.Attr("novalidate", "novalidate"),
			h.TestID("login-form"),
			h.Submit(submitLogin),
			h.Div(
				fieldStyle,
				h.Label(labelStyle, h.HtmlFor(userID), h.T("Username")),
				h.Input(
					inputStyle,
					css.When(
						func(t *rx.Track) bool { return form.FieldError("username").Get(t) != "" },
						css.BorderColor("var(--danger)"),
						css.Bg("var(--danger-bg)"),
					),
					h.ID(userID),
					h.Name("username"),
					h.Type("text"),
					h.AutoComplete("username"),
					h.BindValue(usernameSig),
					h.Aria("describedby", userErrID),
					h.BindAttr("aria-invalid", func(t *rx.Track) string {
						if form.FieldError("username").Get(t) != "" {
							return "true"
						}
						return "false"
					}),
					h.OnInput(func(_ h.Event) {
						form.SetField("username", usernameSig.Peek())
						if form.FieldTouched("username").Peek() {
							form.Validate()
						}
					}),
				),
				h.If(func(t *rx.Track) bool { return form.FieldError("username").Get(t) != "" }, func(_ context.Context) h.Node {
					return h.P(
						fieldErrorStyle,
						h.ID(userErrID),
						h.Role("alert"),
						h.TestID("login-error-username"),
						h.BindText(func(t *rx.Track) string { return form.FieldError("username").Get(t) }),
					)
				}),
			),
			h.Div(
				fieldStyle,
				h.Label(labelStyle, h.HtmlFor(passID), h.T("Password")),
				h.Input(
					inputStyle,
					css.When(
						func(t *rx.Track) bool { return form.FieldError("password").Get(t) != "" },
						css.BorderColor("var(--danger)"),
						css.Bg("var(--danger-bg)"),
					),
					h.ID(passID),
					h.Name("password"),
					h.Type("password"),
					h.AutoComplete("current-password"),
					h.BindValue(passwordSig),
					h.Aria("describedby", passErrID),
					h.BindAttr("aria-invalid", func(t *rx.Track) string {
						if form.FieldError("password").Get(t) != "" {
							return "true"
						}
						return "false"
					}),
					h.OnInput(func(_ h.Event) {
						form.SetField("password", passwordSig.Peek())
						if form.FieldTouched("password").Peek() {
							form.Validate()
						}
					}),
				),
				h.If(func(t *rx.Track) bool { return form.FieldError("password").Get(t) != "" }, func(_ context.Context) h.Node {
					return h.P(
						fieldErrorStyle,
						h.ID(passErrID),
						h.Role("alert"),
						h.TestID("login-error-password"),
						h.BindText(func(t *rx.Track) string { return form.FieldError("password").Get(t) }),
					)
				}),
			),
			h.If(func(t *rx.Track) bool { return statusMsg.Get(t) != "" }, func(_ context.Context) h.Node {
				return h.P(
					bannerStyle,
					h.Role("status"),
					h.TestID("login-status"),
					css.When(
						func(t *rx.Track) bool { return loginAct.Err(t) != nil || !form.Valid(t) },
						css.Bg("var(--danger-bg)"),
						css.Color("var(--danger)"),
						css.BorderColor("var(--danger-border)"),
					),
					h.BindText(statusMsg.Get),
				)
			}),
			h.Button(
				primaryBtnStyle,
				h.Type("submit"),
				h.TestID("login-submit"),
				h.DisabledIf(loginAct.Pending),
				h.BindText(func(t *rx.Track) string {
					if loginAct.Pending(t) {
						return "Signing in..."
					}
					return "Sign In"
				}),
			),
		),
	)
}

func filterTasksByTab(tasks []shared.Task, tabIdx int) []shared.Task {
	if tabIdx == 0 {
		out := make([]shared.Task, len(tasks))
		copy(out, tasks)
		return out
	}
	want := shared.StatusOpen
	if tabIdx == 2 {
		want = shared.StatusDone
	}
	out := make([]shared.Task, 0, len(tasks))
	for _, tk := range tasks {
		if tk.Status == want {
			out = append(out, tk)
		}
	}
	return out
}

func dashboardPage(ctx context.Context, rc *router.Context, data rx.Read[DashboardData]) h.Node {
	initial := data.Peek()
	defaultAssignee := initial.User.Username
	if defaultAssignee == "" {
		defaultAssignee = "admin"
	}

	taskList := rx.NewKeyedList(initial.Tasks, func(tk shared.Task) string { return tk.ID })
	filteredList := rx.NewKeyedList(initial.Tasks, func(tk shared.Task) string { return tk.ID })

	tabs := a11y.NewTabs(ctx, a11y.TabsOptions{
		Items: []a11y.TabItem{
			{ID: "tasks-tab-all", Label: "All"},
			{ID: "tasks-tab-open", Label: "Open"},
			{ID: "tasks-tab-done", Label: "Done"},
		},
	})

	dialog := a11y.NewDialog(ctx, a11y.DialogOptions{
		CloseOnBackdrop: true,
		AnnounceTitle:   "Create task dialog opened",
	})

	// Keep filteredList synchronized whenever taskList or the active filter tab changes.
	rx.WatchSync(ctx, func(t *rx.Track) {
		all := taskList.All(t)
		activeTab := tabs.Active().Get(t)
		filteredList.SetAll(filterTasksByTab(all, activeTab))
	})

	totalCount := rx.NewMemo(ctx, func(t *rx.Track) int {
		return taskList.Len(t)
	})
	openCount := rx.NewMemo(ctx, func(t *rx.Track) int {
		n := 0
		for _, tk := range taskList.All(t) {
			if tk.Status == shared.StatusOpen {
				n++
			}
		}
		return n
	})
	doneCount := rx.NewMemo(ctx, func(t *rx.Track) int {
		n := 0
		for _, tk := range taskList.All(t) {
			if tk.Status == shared.StatusDone {
				n++
			}
		}
		return n
	})

	createInitial := shared.CreateTaskInput{
		Priority: shared.PriorityMedium,
		Assignee: defaultAssignee,
	}
	createForm := validate.NewForm(ctx, createInitial, shared.CreateTaskSchema)
	titleSig := rx.New(createInitial.Title)
	prioritySig := rx.New(createInitial.Priority)
	assigneeSig := rx.New(createInitial.Assignee)

	bannerMsg := rx.New("")
	bannerIsErr := rx.New(false)

	createAct := shared.CreateTask.Bind(ctx)
	updateAct := shared.UpdateTask.Bind(ctx)
	deleteAct := shared.DeleteTask.Bind(ctx)
	logoutAct := shared.Logout.Bind(ctx)

	var lastCreatedID string
	rx.WatchSync(ctx, func(t *rx.Track) {
		if err := createAct.Err(t); err != nil {
			createForm.ApplyRPCError(err)
			bannerIsErr.Set(true)
			bannerMsg.Set("Create failed: " + err.Error())
			return
		}
		if out, ok := createAct.Value(t); ok && out.Task.ID != "" && out.Task.ID != lastCreatedID {
			lastCreatedID = out.Task.ID
			if _, exists := taskList.PeekKey(out.Task.ID); !exists {
				taskList.Prepend(out.Task)
			}
			titleSig.Set("")
			prioritySig.Set(shared.PriorityMedium)
			assigneeSig.Set(defaultAssignee)
			createForm.Reset()
			dialog.Close()
			bannerIsErr.Set(false)
			bannerMsg.Set("Created task: " + out.Task.Title)
			a11y.Announce(ctx, "Task created: "+out.Task.Title, a11y.Polite)
		}
	})

	var lastUpdatedSig string
	rx.WatchSync(ctx, func(t *rx.Track) {
		if err := updateAct.Err(t); err != nil {
			bannerIsErr.Set(true)
			bannerMsg.Set("Update failed: " + err.Error())
			return
		}
		if out, ok := updateAct.Value(t); ok && out.Task.ID != "" {
			sig := out.Task.ID + "|" + out.Task.Status + "|" + out.Task.Title + "|" + out.Task.UpdatedAt
			if sig != lastUpdatedSig {
				lastUpdatedSig = sig
				taskList.UpdateKey(out.Task.ID, func(cur *shared.Task) {
					*cur = out.Task
				})
				bannerIsErr.Set(false)
				bannerMsg.Set("Updated task: " + out.Task.Title)
			}
		}
	})

	var lastDeletedID string
	rx.WatchSync(ctx, func(t *rx.Track) {
		if err := deleteAct.Err(t); err != nil {
			bannerIsErr.Set(true)
			bannerMsg.Set("Delete failed: " + err.Error())
			return
		}
		if out, ok := deleteAct.Value(t); ok && out.DeletedID != "" && out.DeletedID != lastDeletedID {
			lastDeletedID = out.DeletedID
			taskList.RemoveKey(out.DeletedID)
			bannerIsErr.Set(false)
			bannerMsg.Set("Deleted task " + out.DeletedID)
		}
	})

	rx.WatchSync(ctx, func(t *rx.Track) {
		if out, ok := logoutAct.Value(t); ok && out.OK {
			if rc != nil && !rpc.IsSSR(ctx) {
				go rc.Navigate("/login")
			}
		}
	})

	submitCreate := func() {
		createForm.SetField("title", titleSig.Peek())
		createForm.SetField("priority", prioritySig.Peek())
		createForm.SetField("assignee", assigneeSig.Peek())
		createForm.TouchField("title")
		createForm.TouchField("priority")
		createForm.TouchField("assignee")
		if !createForm.Validate() {
			a11y.Announce(ctx, "Task form has validation errors.", a11y.Assertive)
			return
		}
		createAct.Submit(shared.CreateTaskInput{
			Title:    titleSig.Peek(),
			Priority: prioritySig.Peek(),
			Assignee: assigneeSig.Peek(),
		})
	}

	renderTaskList := func(_ context.Context) h.Node {
		return h.IfElse(
			func(t *rx.Track) bool { return filteredList.Len(t) == 0 },
			func(_ context.Context) h.Node {
				return h.P(mutedTextStyle, h.TestID("empty-tasks"), h.T("No tasks match this filter."))
			},
			func(_ context.Context) h.Node {
				return h.Ul(
					taskListStyle,
					h.TestID("task-list"),
					h.For(filteredList, func(_ context.Context, item rx.Read[shared.Task], _ rx.Read[int]) h.Node {
						return h.Li(
							taskRowStyle,
							h.BindAttr("data-task-id", func(t *rx.Track) string { return item.Get(t).ID }),
							h.Div(
								taskInfoStyle,
								h.Span(
									taskTitleStyle,
									css.When(
										func(t *rx.Track) bool { return item.Get(t).Status == shared.StatusDone },
										css.TextDecoration("line-through"),
										css.Color("var(--muted)"),
									),
									h.BindText(func(t *rx.Track) string { return item.Get(t).Title }),
								),
								h.Div(
									taskMetaStyle,
									h.Span(
										pillStyle,
										css.When(
											func(t *rx.Track) bool { return item.Get(t).Status == shared.StatusDone },
											css.Bg("var(--success-bg)"),
											css.Color("var(--success)"),
											css.BorderColor("var(--success-border)"),
										),
										h.BindText(func(t *rx.Track) string { return item.Get(t).Status }),
									),
									h.Span(
										pillStyle,
										css.When(
											func(t *rx.Track) bool { return item.Get(t).Priority == shared.PriorityHigh },
											css.Bg("var(--danger-bg)"),
											css.Color("var(--danger)"),
											css.BorderColor("var(--danger-border)"),
										),
										css.When(
											func(t *rx.Track) bool { return item.Get(t).Priority == shared.PriorityMedium },
											css.Bg("var(--warn-bg)"),
											css.Color("var(--warn)"),
										),
										h.BindText(func(t *rx.Track) string { return "priority: " + item.Get(t).Priority }),
									),
									h.Span(h.BindText(func(t *rx.Track) string { return "assignee: " + item.Get(t).Assignee })),
								),
							),
							h.Div(
								actionsRowStyle,
								h.Button(
									secondaryBtnStyle,
									h.Type("button"),
									h.BindAttr("data-testid", func(t *rx.Track) string { return "toggle-" + item.Get(t).ID }),
									h.Click(func() {
										cur := item.Peek()
										nextStatus := shared.StatusDone
										if cur.Status == shared.StatusDone {
											nextStatus = shared.StatusOpen
										}
										updateAct.Submit(shared.UpdateTaskInput{
											ID:       cur.ID,
											Title:    cur.Title,
											Status:   nextStatus,
											Priority: cur.Priority,
											Assignee: cur.Assignee,
										})
									}),
									h.BindText(func(t *rx.Track) string {
										if item.Get(t).Status == shared.StatusDone {
											return "Reopen"
										}
										return "Mark Done"
									}),
								),
								h.Button(
									dangerBtnStyle,
									h.Type("button"),
									h.BindAttr("data-testid", func(t *rx.Track) string { return "delete-" + item.Get(t).ID }),
									h.Click(func() {
										deleteAct.Submit(shared.DeleteTaskRequest{ID: item.Peek().ID})
									}),
									h.T("Delete"),
								),
							),
						)
					}),
				)
			},
		)
	}

	tabLabels := []string{"All", "Open", "Done"}
	tabButtons := make([]h.Item, 0, len(tabLabels)+2)
	tabButtons = append(tabButtons, tabListStyle)
	tabButtons = append(tabButtons, tabs.ListAttrs()...)
	for i, lbl := range tabLabels {
		idx := i
		btnItems := make([]h.Item, 0, 12)
		btnItems = append(btnItems, tabBtnStyle)
		btnItems = append(btnItems, css.When(
			func(t *rx.Track) bool { return tabs.Active().Get(t) == idx },
			css.Bg("var(--surface)"),
			css.Color("var(--accent)"),
			css.BorderColor("var(--border)"),
		))
		btnItems = append(btnItems, h.Type("button"))
		btnItems = append(btnItems, tabs.TabAttrs(idx)...)
		btnItems = append(btnItems, h.T(lbl))
		tabButtons = append(tabButtons, h.Button(btnItems...))
	}

	triggerItems := make([]h.Item, 0, 8)
	triggerItems = append(triggerItems, primaryBtnStyle, h.Type("button"), h.TestID("open-create-dialog"))
	triggerItems = append(triggerItems, dialog.TriggerAttrs()...)
	triggerItems = append(triggerItems, h.T("New Task"))

	panels := make([]h.Item, 0, len(tabLabels))
	for i := range tabLabels {
		idx := i
		pItems := make([]h.Item, 0, 8)
		pItems = append(pItems, tabs.PanelAttrs(idx)...)
		pItems = append(pItems, h.If(func(t *rx.Track) bool { return tabs.Active().Get(t) == idx }, renderTaskList))
		panels = append(panels, h.Div(pItems...))
	}

	userLabel := "Signed in"
	if initial.User.DisplayName != "" {
		userLabel = "Signed in as " + initial.User.DisplayName + " (" + initial.User.Role + ")"
	} else if initial.User.Username != "" {
		userLabel = "Signed in as " + initial.User.Username
	}

	sectionItems := make([]h.Item, 0, 6)
	sectionItems = append(sectionItems,
		cardStyle,
		h.Div(tabButtons...),
		h.If(func(t *rx.Track) bool { return bannerMsg.Get(t) != "" }, func(_ context.Context) h.Node {
			return h.P(
				bannerStyle,
				h.Role("status"),
				h.TestID("dashboard-status"),
				css.When(bannerIsErr.Get, css.Bg("var(--danger-bg)"), css.Color("var(--danger)"), css.BorderColor("var(--danger-border)")),
				css.When(func(t *rx.Track) bool { return !bannerIsErr.Get(t) }, css.Bg("var(--success-bg)"), css.Color("var(--success)"), css.BorderColor("var(--success-border)")),
				h.BindText(bannerMsg.Get),
			)
		}),
	)
	sectionItems = append(sectionItems, panels...)

	return h.Div(
		formStyle,
		head.Title("Task Dashboard"),
		h.Div(
			topRowStyle,
			h.Div(
				h.H1(headingStyle, h.T("Task Dashboard")),
				h.P(mutedTextStyle, h.TestID("user-badge"), h.T(userLabel)),
			),
			h.Div(
				actionsRowStyle,
				h.Button(triggerItems...),
				h.Button(
					secondaryBtnStyle,
					h.Type("button"),
					h.TestID("logout-btn"),
					h.DisabledIf(logoutAct.Pending),
					h.Click(func() {
						logoutAct.Submit(shared.LogoutRequest{})
					}),
					h.T("Sign Out"),
				),
			),
		),
		h.Div(
			kpiGridStyle,
			h.Div(
				kpiCardStyle,
				h.Span(kpiLabelStyle, h.T("Total Tasks")),
				h.Span(kpiValueStyle, h.TestID("kpi-total"), h.BindText(func(t *rx.Track) string { return strconv.Itoa(totalCount.Get(t)) })),
			),
			h.Div(
				kpiCardStyle,
				h.Span(kpiLabelStyle, h.T("Open")),
				h.Span(kpiValueStyle, h.TestID("kpi-open"), h.BindText(func(t *rx.Track) string { return strconv.Itoa(openCount.Get(t)) })),
			),
			h.Div(
				kpiCardStyle,
				h.Span(kpiLabelStyle, h.T("Completed")),
				h.Span(kpiValueStyle, h.TestID("kpi-done"), h.BindText(func(t *rx.Track) string { return strconv.Itoa(doneCount.Get(t)) })),
			),
		),
		h.Section(sectionItems...),
		h.If(dialog.Open().Get, func(modalCtx context.Context) h.Node {
			titleInputID := a11y.UseID(modalCtx, "task-title")
			titleErrID := a11y.UseID(modalCtx, "task-title-err")
			prioInputID := a11y.UseID(modalCtx, "task-priority")
			prioErrID := a11y.UseID(modalCtx, "task-priority-err")
			assigneeInputID := a11y.UseID(modalCtx, "task-assignee")
			assigneeErrID := a11y.UseID(modalCtx, "task-assignee-err")

			backdropItems := make([]h.Item, 0, 6)
			backdropItems = append(backdropItems, backdropStyle, h.TestID("create-dialog-backdrop"))
			backdropItems = append(backdropItems, dialog.BackdropAttrs()...)

			surfaceItems := make([]h.Item, 0, 16)
			surfaceItems = append(surfaceItems, dialogSurfaceStyle)
			surfaceItems = append(surfaceItems, dialog.DialogAttrs()...)
			surfaceItems = append(surfaceItems, h.On("click", func(_ h.Event) {}, h.Stop()))

			titleHeadingItems := append([]h.Item{subheadingStyle}, dialog.TitleAttrs()...)
			titleHeadingItems = append(titleHeadingItems, h.T("Create Task"))
			descItems := append([]h.Item{mutedTextStyle}, dialog.DescAttrs()...)
			descItems = append(descItems, h.T("Add a validated task to the persistent workspace store."))

			surfaceItems = append(surfaceItems,
				h.H2(titleHeadingItems...),
				h.P(descItems...),
				h.Form(
					formStyle,
					h.Attr("novalidate", "novalidate"),
					h.TestID("create-task-form"),
					h.Submit(submitCreate),
					h.Div(
						fieldStyle,
						h.Label(labelStyle, h.HtmlFor(titleInputID), h.T("Title")),
						h.Input(
							inputStyle,
							css.When(
								func(t *rx.Track) bool { return createForm.FieldError("title").Get(t) != "" },
								css.BorderColor("var(--danger)"),
								css.Bg("var(--danger-bg)"),
							),
							h.ID(titleInputID),
							h.Name("title"),
							h.Type("text"),
							h.Placeholder("Ship v1.0 release notes"),
							h.BindValue(titleSig),
							h.Aria("describedby", titleErrID),
							h.BindAttr("aria-invalid", func(t *rx.Track) string {
								if createForm.FieldError("title").Get(t) != "" {
									return "true"
								}
								return "false"
							}),
							h.OnInput(func(_ h.Event) {
								createForm.SetField("title", titleSig.Peek())
								if createForm.FieldTouched("title").Peek() {
									createForm.Validate()
								}
							}),
						),
						h.If(func(t *rx.Track) bool { return createForm.FieldError("title").Get(t) != "" }, func(_ context.Context) h.Node {
							return h.P(
								fieldErrorStyle,
								h.ID(titleErrID),
								h.Role("alert"),
								h.TestID("error-title"),
								h.BindText(func(t *rx.Track) string { return createForm.FieldError("title").Get(t) }),
							)
						}),
					),
					h.Div(
						fieldStyle,
						h.Label(labelStyle, h.HtmlFor(prioInputID), h.T("Priority")),
						h.Select(
							inputStyle,
							h.ID(prioInputID),
							h.Name("priority"),
							h.BindSelect(prioritySig),
							h.Aria("describedby", prioErrID),
							h.OnChange(func(_ h.Event) {
								createForm.SetField("priority", prioritySig.Peek())
								createForm.TouchField("priority")
								createForm.Validate()
							}),
							h.Option(h.Value(shared.PriorityLow), h.T("Low")),
							h.Option(h.Value(shared.PriorityMedium), h.T("Medium")),
							h.Option(h.Value(shared.PriorityHigh), h.T("High")),
						),
						h.If(func(t *rx.Track) bool { return createForm.FieldError("priority").Get(t) != "" }, func(_ context.Context) h.Node {
							return h.P(
								fieldErrorStyle,
								h.ID(prioErrID),
								h.Role("alert"),
								h.TestID("error-priority"),
								h.BindText(func(t *rx.Track) string { return createForm.FieldError("priority").Get(t) }),
							)
						}),
					),
					h.Div(
						fieldStyle,
						h.Label(labelStyle, h.HtmlFor(assigneeInputID), h.T("Assignee")),
						h.Input(
							inputStyle,
							css.When(
								func(t *rx.Track) bool { return createForm.FieldError("assignee").Get(t) != "" },
								css.BorderColor("var(--danger)"),
								css.Bg("var(--danger-bg)"),
							),
							h.ID(assigneeInputID),
							h.Name("assignee"),
							h.Type("text"),
							h.Placeholder("admin"),
							h.BindValue(assigneeSig),
							h.Aria("describedby", assigneeErrID),
							h.BindAttr("aria-invalid", func(t *rx.Track) string {
								if createForm.FieldError("assignee").Get(t) != "" {
									return "true"
								}
								return "false"
							}),
							h.OnInput(func(_ h.Event) {
								createForm.SetField("assignee", assigneeSig.Peek())
								if createForm.FieldTouched("assignee").Peek() {
									createForm.Validate()
								}
							}),
						),
						h.If(func(t *rx.Track) bool { return createForm.FieldError("assignee").Get(t) != "" }, func(_ context.Context) h.Node {
							return h.P(
								fieldErrorStyle,
								h.ID(assigneeErrID),
								h.Role("alert"),
								h.TestID("error-assignee"),
								h.BindText(func(t *rx.Track) string { return createForm.FieldError("assignee").Get(t) }),
							)
						}),
					),
					h.Div(
						actionsRowStyle,
						h.Button(
							primaryBtnStyle,
							h.Type("submit"),
							h.TestID("create-task-submit"),
							h.DisabledIf(createAct.Pending),
							h.BindText(func(t *rx.Track) string {
								if createAct.Pending(t) {
									return "Saving..."
								}
								return "Create Task"
							}),
						),
						h.Button(
							secondaryBtnStyle,
							h.Type("button"),
							h.TestID("create-task-cancel"),
							h.Click(func() {
								dialog.Close()
							}),
							h.T("Cancel"),
						),
					),
				),
			)

			backdropItems = append(backdropItems, h.Div(surfaceItems...))
			return h.Div(backdropItems...)
		}),
	)
}

// Keep strings import clean if needed by helper formatting.
var _ = strings.TrimSpace
