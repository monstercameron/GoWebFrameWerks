package main

import (
	"context"
	"math"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	repoURL         = "https://github.com/monstercameron/GoWebFrameWerks"
	docsURL         = "https://github.com/monstercameron/GoWebFrameWerks/tree/main/docs"
	scaleURL        = "./scale/"
	scaleWasmURL    = "./scale/scale.wasm"
	scaleHandoffKey = "fw:handoff:./scale/"
)

var (
	sitePoolKey  = rx.NewKey[*parallel.Pool]()
	siteThemeKey = rx.NewKey[*rx.Signal[string]]()
)

type demoMeta struct {
	Num      string
	ID       string
	Title    string
	Short    string
	Summary  string
	APIs     []string
	RenderFn func(context.Context) h.Node
}

var demoCatalog = []demoMeta{
	{
		Num:      "01",
		ID:       "01-counter",
		Title:    "Minimal Reactive Counter",
		Short:    "Counter & Memos",
		Summary:  "Fine-grained rx.Signal and rx.Memo tracking paired with an anim.NewSpringSignal meter bar and anim.Presence milestone pill.",
		APIs:     []string{"rx.Signal", "rx.Memo", "anim.SpringSignal", "anim.Presence"},
		RenderFn: renderDemo01Counter,
	},
	{
		Num:      "02",
		ID:       "02-todo-typed-css",
		Title:    "Todo List, Typed CSS & ForFLIP",
		Short:    "Todo & ForFLIP",
		Summary:  "Batched anim.ForFLIP list animations, O(1) rx.Selector filter tabs, anim.Presence completion banner, and spring-bound css.BindPercent progress.",
		APIs:     []string{"anim.ForFLIP", "anim.Presence", "rx.Selector", "css.BindPercent"},
		RenderFn: renderDemo02Todo,
	},
	{
		Num:      "03",
		ID:       "03-forms-validation",
		Title:    "Typed Forms, Validation & 422 RPC",
		Short:    "Forms & Validate",
		Summary:  "Zero-reflect validate.Schema + validate.Form shared rules, simulated server 422 ApplyRPCError, anim.NewSpringSignal completion meter, and anim.Presence banners.",
		APIs:     []string{"validate.Form", "ApplyRPCError", "anim.Presence", "anim.SpringSignal"},
		RenderFn: renderDemo03Forms,
	},
	{
		Num:      "04",
		ID:       "04-i18n-rtl-dashboard",
		Title:    "Multi-Locale i18n, CLDR Plurals & RTL",
		Short:    "i18n & RTL",
		Summary:  "5-locale i18n.Bundle (EN/ES/DE/AR/RU) with live dir=\"rtl\" flip, spring alert gauge, anim.Presence locale callout, and anim.MotionPreference.",
		APIs:     []string{"i18n.Bundle", "i18n.BindDir", "anim.SpringSignal", "anim.MotionPreference"},
		RenderFn: renderDemo04I18n,
	},
	{
		Num:      "05",
		ID:       "05-router-layouts-guards",
		Title:    "Nested Layouts, Route Guards & Leave Block",
		Short:    "Router & Guards",
		Summary:  "Interactive nested layout stack evaluating router.Allow, router.SafeLocalRedirect (302), router.Deny (403), and anim.Presence guard & leave-blocker banners.",
		APIs:     []string{"router.Mux", "SafeLocalRedirect", "OnBeforeLeave", "anim.Presence"},
		RenderFn: renderDemo05Router,
	},
	{
		Num:      "06",
		ID:       "06-fullstack-rpc-ssr",
		Title:    "Zero-Codegen RPC, SWR Cache & Suspense",
		Short:    "RPC & Suspense",
		Summary:  "Live in-browser rpc.Query + rpc.Action with SWR QueryCache, anim.Presence SWR status banner, anim.NewSpringSignal activity bar, and h.Suspense.",
		APIs:     []string{"rpc.Query", "rpc.WithSWR", "anim.Presence", "anim.SpringSignal"},
		RenderFn: renderDemo06RPC,
	},
	{
		Num:      "07",
		ID:       "07-animations-flip-virtual",
		Title:    "Spring Physics, Presence, ForFLIP & 10k Virtual List",
		Short:    "Motion & 10k List",
		Summary:  "Real anim.NewSpringSignal bound via css.BindPx, reversible WAAPI anim.Presence, 4-phase batched anim.ForFLIP deck, and 10,000-row virtual.List.",
		APIs:     []string{"anim.SpringSignal", "anim.Presence", "anim.ForFLIP", "virtual.List"},
		RenderFn: renderDemo07Motion,
	},
	{
		Num:      "08",
		ID:       "08-offline-pwa-idb",
		Title:    "Offline-First Storage, Queue & 409 Merge",
		Short:    "Offline & Storage",
		Summary:  "Persistent web/storage.LocalSignal state across reloads, anim.Presence offline/conflict alerts, anim.ForFLIP notes list, and 409 version conflict merge.",
		APIs:     []string{"storage.LocalSignal", "anim.Presence", "anim.ForFLIP", "409 OnConflict"},
		RenderFn: renderDemo08Offline,
	},
	{
		Num:      "09",
		ID:       "09-enterprise-1k-grid",
		Title:    "Enterprise 1,000-Row Order Book & Portal",
		Short:    "1k Grid & Portal",
		Summary:  "Live 1,000-row financial grid with O(1) cell updates, anim.NewSpringSignal activity meter, isolated h.ErrorBoundary, and anim.Presence h.Portal inspector.",
		APIs:     []string{"rx.KeyedList", "h.ErrorBoundary", "h.Portal", "anim.Presence"},
		RenderFn: renderDemo09Grid,
	},
	{
		Num:      "10",
		ID:       "10-parallel-workers",
		Title:    "Multi-Core Parallel Compute Workbench",
		Short:    "Parallel Workers",
		Summary:  "Real Web Worker pool via parallel.Define + parallel.Map executing zero-dep pure-Go SHA-256, prime sieves, and a 1-vs-N worker speedup benchmark.",
		APIs:     []string{"parallel.Map", "parallel.Bytes", "anim.SpringSignal", "anim.MotionPreference"},
		RenderFn: renderDemo10Parallel,
	},
	{
		Num:      "11",
		ID:       "11-notepad-journal",
		Title:    "Classic Notepad Journal (IndexedDB + ARIA)",
		Short:    "Notepad Journal",
		Summary:  "Classic Windows 95 Notepad journal with IndexedDB + graceful in-memory fallback, crash-safe storage.Draft recovery, serialized WriteQueue, BroadcastChannel multi-tab sync, and headless WAI-ARIA Menubar & Dialogs.",
		APIs:     []string{"idb.OpenWithFallback", "idb.WriteQueue", "storage.Draft", "a11y.Menubar", "h.Shortcut"},
		RenderFn: renderDemo11Notepad,
	},
}

func findDemo(id string) (demoMeta, int) {
	for i, d := range demoCatalog {
		if d.ID == id {
			return d, i
		}
	}
	return demoCatalog[0], 0
}

// newSiteApp wires the entire GoWebFrameWerks showcase site using GoWebFrameWerks itself.
func newSiteApp() *app.App {
	pool := parallel.NewPool(siteParallelReg, parallel.WithMinWorkers(2))
	return newSiteAppWithPool(pool)
}

func newSiteAppWithPool(pool *parallel.Pool) *app.App {
	mux := router.New(router.WithHashMode())
	theme := rx.New("dark")
	withPool := func(fn router.PageFunc) router.PageFunc {
		return func(ctx context.Context, rc *router.Context) h.Node {
			ctx = rx.Provide(ctx, siteThemeKey, theme)
			if pool != nil {
				ctx = rx.Provide(ctx, sitePoolKey, pool)
			}
			return fn(ctx, rc)
		}
	}
	withThemeLayout := func(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
		return siteLayout(rx.Provide(ctx, siteThemeKey, theme), rc, outlet)
	}

	mux.NotFound(withPool(homePage))

	mux.Layout(withThemeLayout, func(r *router.Mux) {
		r.HandleIndex(withPool(homePage))
		r.Handle("/demos", withPool(demosIndexPage))
		r.Handle("/demos/{id}", withPool(demoDetailPage))
		r.Handle("/benchmarks", withPool(benchmarksPage))
		r.Handle("/architecture", withPool(architecturePage))
	})

	opts := []app.Option{
		app.WithBuildHash("v1.0.0-site"),
		app.WithI18n(i18n.Config{
			DefaultLocale: "en",
			Supported:     []string{"en", "es", "de", "ar", "ru"},
			Bundle:        siteI18nBundle,
		}),
		app.WithGlobalCSS(siteThemeGlobals()...),
	}
	if pool != nil {
		opts = append(opts, app.WithParallel(pool))
	}
	return app.New(mux, opts...)
}

// siteLink renders a hash-mode-friendly <a> link that updates router state cleanly
// without breaking relative subpath hosting on GitHub Pages.
func siteLink(rc *router.Context, path string, items ...h.Item) h.Node {
	hashHref := "#" + path
	all := make([]h.Item, 0, len(items)+2)
	all = append(all,
		h.Href(hashHref),
		h.On("click", func(ev h.Event) {
			if ev.DefaultPrevented() || ev.CtrlKey() || ev.MetaKey() || ev.ShiftKey() || ev.AltKey() || ev.Button() != 0 {
				return
			}
			ev.PreventDefault()
			if rc != nil {
				rc.Navigate(path)
			}
		}),
	)
	all = append(all, items...)
	return h.A(all...)
}

// scaleLink renders a lazy-binary handoff link to the standalone Scaling Workbench,
// prefetching ./scale/scale.wasm on mouseenter/focus and writing origin/theme handoff state.
func scaleLink(ctx context.Context, rc *router.Context, theme *rx.Signal[string], items ...h.Item) h.Node {
	recordHandoff := func() {
		origin := "/"
		if rc != nil {
			if p := rc.Path(rx.Untracked()); p != "" {
				origin = p
			}
		}
		activeTheme := "dark"
		if theme != nil {
			if t := theme.Peek(); t != "" {
				activeTheme = t
			}
		}
		_ = router.WriteHandoff(ctx, scaleHandoffKey, map[string]string{
			"origin": origin,
			"theme":  activeTheme,
		})
	}
	prepare := func(_ h.Event) {
		_ = router.PrefetchBinary(scaleWasmURL)
		recordHandoff()
	}
	all := make([]h.Item, 0, len(items)+4)
	all = append(all,
		h.Href(scaleURL),
		h.On("mouseenter", prepare),
		h.On("focus", prepare),
		h.On("click", func(_ h.Event) { recordHandoff() }),
	)
	all = append(all, items...)
	return h.A(all...)
}

func siteLayout(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
	theme, ok := rx.Use(ctx, siteThemeKey)
	if !ok || theme == nil {
		theme = rx.New("dark")
	}

	navBtn := func(path, label string, exact bool) h.Node {
		active := router.IsActive(ctx, path, exact)
		return siteLink(rc, path,
			navLinkStyle,
			css.When(active,
				css.Bg(tokAccentTint),
				css.Color(tokCyanHi),
			),
			h.BindAttr("aria-current", func(t *rx.Track) string {
				if active(t) {
					return "page"
				}
				return ""
			}),
			h.T(label),
		)
	}

	footerLinkStyle := css.Style(
		css.Color(tokMuted),
		css.TextDecoration("none"),
		css.Hover(css.Color(tokCyanHi)),
	)

	return h.Div(
		shellWrapStyle,
		h.BindAttr("data-theme", theme.Get),
		head.TitleTemplate("%s · GoWebFrameWerks"),
		h.Header(
			navbarStyle,
			h.Div(
				navInnerStyle,
				siteLink(rc, "/",
					brandLinkStyle,
					h.Img(brandLogoStyle, h.Src("./assets/logo.png"), h.Alt("GoWebFrameWerks logo")),
					h.Span(h.T("GoWebFrameWerks")),
					h.Span(versionBadgeStyle, h.T("v1.0.0")),
				),
				h.Nav(
					navLinksStyle,
					h.Aria("label", "Primary navigation"),
					navBtn("/", "Home", true),
					navBtn("/demos", "Live Demos", false),
					navBtn("/benchmarks", "Benchmarks", true),
					navBtn("/architecture", "Architecture", true),
					scaleLink(ctx, rc, theme,
						navExternalStyle,
						css.Style(css.BorderColor(tokBorderStrong), css.Color(tokCyanHi), css.Bg(tokAccentTint)),
						h.T("Scaling Workbench ↗"),
					),
					h.Button(
						themeToggleBtnStyle,
						h.Type("button"),
						h.TestID("site-theme-toggle"),
						h.Aria("label", "Toggle dark and light CSS design tokens"),
						h.Click(func() {
							if theme.Peek() == "dark" {
								theme.Set("light")
							} else {
								theme.Set("dark")
							}
						}),
						h.BindText(func(t *rx.Track) string {
							if theme.Get(t) == "light" {
								return "☾ Dark"
							}
							return "☀ Light"
						}),
					),
					h.A(
						navExternalStyle,
						h.Href(docsURL),
						h.Target("_blank"),
						h.Rel("noopener noreferrer"),
						h.T("Documentation ↗"),
					),
					h.A(
						navExternalStyle,
						h.Href(repoURL),
						h.Target("_blank"),
						h.Rel("noopener noreferrer"),
						h.T("GitHub ↗"),
					),
				),
			),
		),
		h.Main(
			mainWrapStyle,
			outlet,
		),
		h.Footer(
			footerStyle,
			h.Div(
				footerInnerStyle,
				h.Div(
					rowWrapStyle,
					h.Img(css.Style(css.Width(css.Px(22)), css.Height(css.Px(22)), css.Radius(css.Px(6))), h.Src("./assets/logo.png"), h.Alt("")),
					h.Span(h.T("Built 100% in GoWebFrameWerks v1.0.0 · Compiled Go/Wasm · Zero VDOM · Zero External Deps")),
				),
				h.Div(
					rowWrapStyle,
					siteLink(rc, "/demos/01-counter", footerLinkStyle, h.T("Playground")),
					h.Span(h.T("·")),
					scaleLink(ctx, rc, theme, footerLinkStyle, h.T("Scaling Workbench ↗")),
					h.Span(h.T("·")),
					siteLink(rc, "/benchmarks", footerLinkStyle, h.T("Benchmarks")),
					h.Span(h.T("·")),
					h.A(footerLinkStyle, h.Href(docsURL), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("Docs")),
					h.Span(h.T("·")),
					h.A(footerLinkStyle, h.Href(repoURL), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("GitHub")),
				),
			),
		),
	)
}

// -----------------------------------------------------------------------------
// Page 1: Home (#/)
// -----------------------------------------------------------------------------

type codeTab struct {
	ID    string
	Label string
	File  string
	Code  string
}

var homeCodeTabs = []codeTab{
	{
		ID:    "counter",
		Label: "Counter",
		File:  "examples/01-counter/ui.go",
		Code: `count := rx.New(0)
doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
    return count.Get(t) * 2
})

return h.Main(
    h.P(h.BindInt(count.Get)),
    h.P(h.T("Doubled: "), h.BindInt(doubled.Get)),
    h.Button(h.Click(func() {
        count.Update(func(n int) int { return n + 1 })
    }), h.T("+1")),
)`,
	},
	{
		ID:    "css",
		Label: "Typed CSS",
		File:  "examples/02-todo-typed-css/ui.go",
		Code: `btnStyle := css.Style(
    css.PaddingX(css.Var("--fw-space-md")),
    css.PaddingY(css.Var("--fw-space-sm")),
    css.Radius(css.Var("--fw-radius-sm")),
    css.Bg("var(--fw-cyan)"), css.Color("var(--fw-cyan-ink)"),
    css.Hover(css.Bg("var(--fw-cyan-hi)")),
)

h.Div(
    progressFillStyle,
    css.BindPercent("--todo-progress", progressSpring.Get),
    css.When(isCompleted, css.TextDecoration("line-through")),
)`,
	},
	{
		ID:    "rpc",
		Label: "RPC + Suspense",
		File:  "examples/06-fullstack-rpc-ssr/ui/app.go",
		Code: `var LoadFeed = rpc.Query[FeedReq, FeedResp](
    RPC, "feed.list", rpc.WithSWR(5*time.Second, 30*time.Second),
)

feedRes := LoadFeed.Resource(ctx, func(*rx.Track) FeedReq {
    return FeedReq{Limit: 10}
})

h.Suspense(
    h.P(h.T("Loading feed...")),
    func(ctx context.Context) h.Node {
        return h.Await(feedRes, renderFeedList)
    },
)`,
	},
	{
		ID:    "parallel",
		Label: "Multi-Core Workers",
		File:  "examples/10-parallel-workers/shared/tasks.go",
		Code: `var PrimeBatch = parallel.Define[int, int](
    PoolReg, "ex10.prime_batch", primeBatchTask,
)

// Fans out across same-binary Go/Wasm Web Workers
counts, err := parallel.Map(
    ctx,
    []int{5000, 10000, 15000, 20000},
    PrimeBatch,
    parallel.WithConcurrency(4),
)`,
	},
	{
		ID:    "cli",
		Label: "CLI & MCP",
		File:  "cmd/fw",
		Code: `# Install the LLM-first CLI & MCP server
go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@v1.0.0

# Start HMR dev server + MCP inspector
fw dev --mcp

# Verify zero-reflect Wasm, bundle budgets & strict CSP
fw check && fw size && fw release`,
	},
}

func homePage(ctx context.Context, rc *router.Context) h.Node {
	theme, _ := rx.Use(ctx, siteThemeKey)
	heroCount := rx.New(42)
	heroSpring := anim.NewSpringSignal(ctx, anim.SpringBouncy, func(t *rx.Track) float64 {
		v := float64(heroCount.Get(t))
		if v < 0 {
			return 0
		}
		if v > 100 {
			return 100
		}
		return v
	})
	copiedCmd := rx.New("")
	activeCodeTab := rx.New("counter")

	heroMeterFillStyle := css.Style(
		meterFillBaseStyle,
		css.Width(css.Length("var(--fw-hero-meter, 42%)")),
	)

	copyPill := func(id, cmd string) h.Node {
		return h.Div(
			installPillStyle,
			h.Code(css.Style(css.Overflow("hidden"), css.RawDecl("text-overflow", "ellipsis"), css.WhiteSpace("nowrap")), h.T(cmd)),
			h.Button(
				btnSmallStyle,
				h.Type("button"),
				css.When(func(t *rx.Track) bool { return copiedCmd.Get(t) == id },
					css.Bg(tokEmeraldTint), css.Color(tokEmeraldHi), css.BorderColor(tokEmerald),
				),
				h.Click(func() {
					copyToClipboard(cmd)
					copiedCmd.Set(id)
				}),
				h.BindText(func(t *rx.Track) string {
					if copiedCmd.Get(t) == id {
						return "Copied ✓"
					}
					return "Copy"
				}),
			),
		)
	}

	pillars := []struct {
		pkg   string
		title string
		desc  string
	}{
		{"rx", "Fine-Grained Reactivity", "Solid-style Signals, Memos, KeyedLists, O(1) Selectors, and deterministic Owner cleanup with zero VDOM diffing."},
		{"h + css", "Typed HTML & 7-Layer CSS", "Compile-time HTML/SVG builders paired with 7-layer @layer typed CSS, RootVars/Theme tokens, css.When, and Strict-CSP vars."},
		{"anim", "Physics & Batched FLIP", "Zero-reflection SpringSignal physics, reversible WAAPI Presence, 4-phase batched ForFLIP, and MotionPreference."},
		{"router + app", "Routing, SSR & HTTP/2+3", "Go 1.22+ ServeMux precedence, orthogonal nested layouts, safe guards, streaming Suspense SSR, and pure-Go Wasm DOM."},
		{"rpc + grpcws", "Zero-Codegen RPC", "End-to-end typed Query, Action, SSE Stream, SWR QueryCache, CSRF protection, and gRPC-over-WebSocket transport."},
		{"parallel + fw", "Workers, CLI & MCP", "Self-spawning Go/Wasm Web Worker pools, Transferable Bytes, HMR dev server, MCP inspector, and release budgets."},
	}

	pillarNodes := make([]h.Item, 0, len(pillars))
	for _, p := range pillars {
		pillarNodes = append(pillarNodes, h.Div(
			cardStyle,
			colTightStyle,
			h.Div(h.Span(chipStyle, h.T(p.pkg))),
			h.H3(css.Style(css.FontSizeLG(), css.FontBold(), css.Margin(css.Zero), css.PaddingTop(css.Var("--fw-space-xs"))), h.T(p.title)),
			h.P(css.Style(css.FontSizeSM(), css.Color(tokMuted), css.LineHeight("1.55"), css.Margin(css.Zero)), h.T(p.desc)),
		))
	}

	kpis := []struct {
		val   string
		label string
	}{
		{"0", "External Deps (Root go.mod)"},
		{"31/31", "Zero-Reflect Core Wasm Pkgs"},
		{"7-Layer", "Typed @layer CSS & Tokens"},
		{"10", "Live Animated Examples"},
		{"11/11", "Chromium E2E & Strict-CSP"},
	}
	kpiNodes := make([]h.Item, 0, len(kpis))
	for _, k := range kpis {
		kpiNodes = append(kpiNodes, h.Div(
			surfacePanelStyle,
			colTightStyle,
			h.Div(css.Style(css.FontMono(), css.FontSize2XL(), css.FontBold(), css.Color(tokCyanHi)), h.T(k.val)),
			h.Div(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.T(k.label)),
		))
	}

	codeTabBtns := make([]h.Item, 0, len(homeCodeTabs))
	for _, tab := range homeCodeTabs {
		tid := tab.ID
		codeTabBtns = append(codeTabBtns, h.Button(
			btnSmallStyle,
			h.Type("button"),
			css.When(func(t *rx.Track) bool { return activeCodeTab.Get(t) == tid },
				css.Bg(tokCyan), css.Color(tokCyanInk), css.BorderColor(tokCyanHi),
			),
			h.Click(func() { activeCodeTab.Set(tid) }),
			h.T(tab.Label),
		))
	}

	activeCode := func(t *rx.Track) codeTab {
		cur := activeCodeTab.Get(t)
		for _, tab := range homeCodeTabs {
			if tab.ID == cur {
				return tab
			}
		}
		return homeCodeTabs[0]
	}

	launchpadNodes := make([]h.Item, 0, len(demoCatalog))
	for _, d := range demoCatalog {
		dm := d
		chips := make([]h.Item, 0, len(dm.APIs))
		for _, api := range dm.APIs {
			chips = append(chips, h.Span(chipStyle, h.T(api)))
		}
		launchpadNodes = append(launchpadNodes, siteLink(rc, "/demos/"+dm.ID,
			interactiveCardStyle,
			colTightStyle,
			h.Div(
				rowBetweenStyle,
				h.Span(versionBadgeStyle, h.T("Example "+dm.Num)),
				h.Span(css.Style(css.FontSizeXS(), css.Color(tokCyanHi), css.FontSemibold()), h.T("Launch Live →")),
			),
			h.H3(css.Style(css.FontSizeLG(), css.FontBold(), css.Margin(css.Zero), css.PaddingTop(css.Var("--fw-space-xs"))), h.T(dm.Title)),
			h.P(css.Style(css.FontSizeSM(), css.Color(tokMuted), css.LineHeight("1.5"), css.Margin(css.Zero), css.PaddingBottom(css.Var("--fw-space-xs"))), h.T(dm.Summary)),
			h.Div(rowWrapStyle, h.Fragment(chips...)),
		))
	}

	return h.Div(
		css.Style(css.DisplayFlex(), css.FlexCol(), css.Gap(css.Rem(3))),
		head.Title("Pure-Go WebAssembly Framework"),
		// Hero
		h.Section(
			heroGridStyle,
			h.Div(
				colStackStyle,
				h.Div(h.Span(eyebrowStyle, h.T("Go 1.25+ · MIT License · Pure WebAssembly · Zero External Deps"))),
				h.H1(heroTitleStyle, h.T("Pure-Go WebAssembly. Zero VDOM. Full-Stack Speed.")),
				h.P(
					subTitleStyle,
					h.T("Build type-safe, Strict-CSP web applications from database to browser DOM in pure Go. Fine-grained reactivity, 7-layer typed CSS design tokens, WAAPI springs & FLIP, streaming SSR, zero-codegen RPC, and multi-core Web Workers — running live right now inside this page."),
				),
				h.Div(
					colTightStyle,
					copyPill("goget", "go get github.com/monstercameron/GoWebFrameWerks@v1.0.0"),
					copyPill("goinstall", "go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@v1.0.0"),
					anim.Presence(
						func(t *rx.Track) bool { return copiedCmd.Get(t) != "" },
						sitePillTrans,
						func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
							return h.Div(
								bannerEmeraldStyle,
								rowBetweenStyle,
								h.Span(h.BindText(func(t *rx.Track) string {
									return "Copied! (" + copiedCmd.Get(t) + ") · anim.Presence: " + phase.Get(t).String()
								})),
								h.Button(
									btnSmallStyle,
									h.Type("button"),
									h.Click(func() { copiedCmd.Set("") }),
									h.T("Dismiss"),
								),
							)
						},
					),
				),
				h.Div(
					rowWrapStyle,
					siteLink(rc, "/demos/01-counter", btnPrimaryStyle, h.T("Launch 10 Live Demos →")),
					scaleLink(ctx, rc, theme, btnSecondaryStyle, css.Style(css.BorderColor(tokBorderStrong), css.Color(tokCyanHi)), h.T("Scaling Workbench ↗")),
					h.A(btnSecondaryStyle, h.Href(docsURL), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("Read Docs ↗")),
					siteLink(rc, "/benchmarks", btnSecondaryStyle, h.T("View Chromium Benchmarks")),
				),
			),
			// Mascot Showcase + Live Wasm Counter & Spring Meter
			h.Div(
				mascotCardStyle,
				h.Img(mascotImgStyle, h.Src("./assets/mascot.jpg"), h.Alt("GoWebFrameWerks Gopher Engineer holding a cyan prism")),
				h.Div(
					css.Style(
						css.Bg(tokBg),
						css.Border("1px solid "+tokBorderStrong),
						css.Radius(css.Var("--fw-radius-md")),
						css.Padding(css.Rem(0.9)),
						css.DisplayFlex(),
						css.FlexCol(),
						css.Gap(css.Var("--fw-space-sm")),
					),
					h.Div(
						rowBetweenStyle,
						h.Div(
							colTightStyle,
							h.Div(
								rowWrapStyle,
								h.Span(badgeEmeraldStyle, h.T("LIVE WASM")),
								h.Span(css.Style(css.FontSizeXS(), css.Color(tokMuted)), h.T("Compiled Go + Spring Physics")),
							),
							h.Div(
								css.Style(css.FontMono(), css.FontSizeLG(), css.FontBold(), css.Color(tokFg)),
								h.T("Signal = "),
								h.Span(css.Style(css.Color(tokCyanHi)), h.TestID("hero-counter-val"), h.BindInt(heroCount.Get)),
							),
						),
						h.Div(
							rowWrapStyle,
							h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { heroCount.Update(func(n int) int { return n - 10 }) }), h.T("-10")),
							h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { heroCount.Update(func(n int) int { return n - 1 }) }), h.T("-1")),
							h.Button(btnPrimaryStyle, h.Type("button"), h.TestID("hero-counter-inc"), h.Click(func() { heroCount.Update(func(n int) int { return n + 1 }) }), h.T("+1")),
							h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { heroCount.Update(func(n int) int { return n + 10 }) }), h.T("+10")),
						),
					),
					h.Div(
						colTightStyle,
						h.Div(
							rowBetweenStyle,
							h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.T("anim.NewSpringSignal → css.BindPercent")),
							h.Span(chipStyle, h.BindText(func(t *rx.Track) string {
								return strconv.Itoa(int(math.Round(heroSpring.Get(t)))) + "%"
							})),
						),
						h.Div(
							meterTrackStyle,
							h.Div(
								heroMeterFillStyle,
								h.Role("progressbar"),
								h.Aria("label", "Hero signal spring meter"),
								css.BindPercent("--fw-hero-meter", heroSpring.Get),
							),
						),
					),
				),
			),
		),

		// Credibility Strip
		h.Section(
			kpiGridStyle,
			h.Fragment(kpiNodes...),
		),

		// 6-Pillar Feature Grid
		h.Section(
			colStackStyle,
			h.Div(
				colTightStyle,
				h.H2(sectionTitleStyle, h.T("Six Pillars. One Cohesive Go Toolchain.")),
				h.P(subTitleStyle, h.T("Every layer is designed for zero-reflection client builds, strict security defaults, and predictable sub-millisecond reactive updates.")),
			),
			h.Div(grid3Style, h.Fragment(pillarNodes...)),
		),

		// Interactive Code Showcase
		h.Section(
			cardStyle,
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.Div(
					colTightStyle,
					h.H2(sectionTitleStyle, h.T("Idiomatic Go From UI to Workers")),
					h.P(css.Style(css.FontSizeSM(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("No templates, no JSX compilers, no codegen build steps — just Go.")),
				),
				h.Div(rowWrapStyle, h.Fragment(codeTabBtns...)),
			),
			h.Div(
				colTightStyle,
				h.Div(
					rowBetweenStyle,
					h.Span(chipStyle, h.BindText(func(t *rx.Track) string { return activeCode(t).File })),
					h.Button(
						btnSmallStyle,
						h.Type("button"),
						h.Click(func() {
							copyToClipboard(activeCode(rx.Untracked()).Code)
							copiedCmd.Set("code-tab")
						}),
						h.BindText(func(t *rx.Track) string {
							if copiedCmd.Get(t) == "code-tab" {
								return "Snippet Copied ✓"
							}
							return "Copy Snippet"
						}),
					),
				),
				h.Pre(
					codeBlockStyle,
					h.Code(h.BindText(func(t *rx.Track) string { return activeCode(t).Code })),
				),
			),
		),

		// 10-Example Launchpad Grid
		h.Section(
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.Div(
					colTightStyle,
					h.H2(sectionTitleStyle, h.T("10 Graduated Interactive Examples")),
					h.P(subTitleStyle, h.T("From a 40-line signal counter to a 1,000-row order book and multi-core SHA-256 compute workbench — click any card to run it live.")),
				),
				siteLink(rc, "/demos/01-counter", btnPrimaryStyle, h.T("Open Playground →")),
			),
			h.Div(grid2Style, h.Fragment(launchpadNodes...)),
		),
	)
}

// -----------------------------------------------------------------------------
// Page 2: Interactive 10-Example Playground (#/demos & #/demos/{id})
// -----------------------------------------------------------------------------

func demosIndexPage(ctx context.Context, rc *router.Context) h.Node {
	return renderPlayground(ctx, rc, demoCatalog[0].ID)
}

func demoDetailPage(ctx context.Context, rc *router.Context) h.Node {
	id := rc.PathValue("id")
	if id == "" {
		id = demoCatalog[0].ID
	}
	return renderPlayground(ctx, rc, id)
}

func renderPlayground(ctx context.Context, rc *router.Context, requestedID string) h.Node {
	dm, idx := findDemo(requestedID)

	sidebarItems := make([]h.Item, 0, len(demoCatalog))
	for _, item := range demoCatalog {
		it := item
		isCur := it.ID == dm.ID
		sidebarItems = append(sidebarItems, siteLink(rc, "/demos/"+it.ID,
			sidebarItemStyle,
			h.WhenItem(isCur, css.Style(
				css.Bg(tokAccentTint),
				css.Color(tokCyanHi),
				css.BorderColor(tokBorderStrong),
			)),
			h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokCyanHi), css.FontBold()), h.T(it.Num)),
			h.Span(h.T(it.Short)),
		))
	}

	apiChips := make([]h.Item, 0, len(dm.APIs))
	for _, api := range dm.APIs {
		apiChips = append(apiChips, h.Span(chipStyle, h.T(api)))
	}

	prevIdx := (idx - 1 + len(demoCatalog)) % len(demoCatalog)
	nextIdx := (idx + 1) % len(demoCatalog)
	srcURL := repoURL + "/tree/main/examples/" + dm.ID

	return h.Div(
		colStackStyle,
		head.Title("Demo "+dm.Num+": "+dm.Short),
		h.Div(
			rowBetweenStyle,
			h.Div(
				colTightStyle,
				h.H1(sectionTitleStyle, h.T("Interactive 10-Example Playground")),
				h.P(subTitleStyle, h.T("Every demo below is compiled Go running natively inside your browser via WebAssembly + typed CSS tokens + anim.")),
			),
			h.Div(
				rowWrapStyle,
				siteLink(rc, "/demos/"+demoCatalog[prevIdx].ID, btnSmallStyle, h.T("← "+demoCatalog[prevIdx].Num)),
				siteLink(rc, "/demos/"+demoCatalog[nextIdx].ID, btnSmallStyle, h.T(demoCatalog[nextIdx].Num+" →")),
			),
		),
		h.Div(
			playgroundLayoutStyle,
			h.Aside(
				sidebarCardStyle,
				h.Div(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted), css.PaddingX(css.Rem(0.6)), css.PaddingY(css.Var("--fw-space-xs"))), h.T("EXAMPLES 01 → 10")),
				h.Fragment(sidebarItems...),
			),
			h.Section(
				cardStyle,
				h.Div(
					colStackStyle,
					h.Div(
						rowBetweenStyle,
						h.Div(
							colTightStyle,
							h.Div(rowWrapStyle, h.Span(versionBadgeStyle, h.T("Example "+dm.Num)), h.Fragment(apiChips...)),
							h.H2(css.Style(css.FontSize2XL(), css.FontBold(), css.Margin(css.Zero)), h.T(dm.Title)),
							h.P(css.Style(css.FontSizeSM(), css.Color(tokMuted), css.Margin(css.Zero)), h.T(dm.Summary)),
						),
						h.A(
							btnSecondaryStyle,
							h.Href(srcURL),
							h.Target("_blank"),
							h.Rel("noopener noreferrer"),
							h.T("Inspect Source on GitHub ↗"),
						),
					),
					h.Hr(css.Style(css.WidthFull(), css.Border("none"), css.RawDecl("border-top", "1px solid "+tokBorder), css.Margin(css.Zero))),
					dm.RenderFn(ctx),
				),
			),
		),
	)
}

// -----------------------------------------------------------------------------
// Page 3: Real-Chromium Benchmarks (#/benchmarks)
// -----------------------------------------------------------------------------

func benchmarksPage(_ context.Context, _ *router.Context) h.Node {
	tab := rx.New("mount") // "mount" | "all" | "krause" | "update" | "primitive"

	filterRows := func(kind string) []benchRow {
		out := make([]benchRow, 0, len(benchResults))
		for _, r := range benchResults {
			switch kind {
			case "mount":
				if r.IsMountSubset {
					out = append(out, r)
				}
			case "krause":
				if r.Category == "krause" {
					out = append(out, r)
				}
			case "update":
				if r.Category == "update" {
					out = append(out, r)
				}
			case "primitive":
				if r.Category == "primitive" {
					out = append(out, r)
				}
			default:
				out = append(out, r)
			}
		}
		return out
	}

	tabs := []struct {
		id    string
		label string
	}{
		{"mount", "Mount / First-Paint Subset (7)"},
		{"krause", "Krause 1,000-Row Suite (7)"},
		{"update", "Fine-Grained Updates (8)"},
		{"primitive", "Primitive DOM (4)"},
		{"all", "All 23 Scenarios"},
	}
	tabBtns := make([]h.Item, 0, len(tabs))
	for _, tb := range tabs {
		tid := tb.id
		tabBtns = append(tabBtns, h.Button(
			btnSmallStyle,
			h.Type("button"),
			css.When(func(t *rx.Track) bool { return tab.Get(t) == tid },
				css.Bg(tokCyan), css.Color(tokCyanInk), css.BorderColor(tokCyanHi),
			),
			h.Click(func() { tab.Set(tid) }),
			h.T(tb.label),
		))
	}

	barTrackStyle := css.Style(
		css.Flex1(),
		css.Height(css.Px(10)),
		css.Bg(tokBg),
		css.Border("1px solid "+tokBorder),
		css.RadiusFull(),
		css.Overflow("hidden"),
	)

	renderBarRow := func(r benchRow) h.Node {
		maxMs := math.Max(r.VanillaMs, math.Max(r.ReactMs, r.FWMs))
		if maxMs < 0.1 {
			maxMs = 0.1
		}
		pct := func(v float64) float64 {
			p := (v / maxMs) * 100.0
			if p < 2.0 && v > 0 {
				return 2.0
			}
			return p
		}
		speedBadge := badgeAmberStyle
		if r.SpeedupVsR >= 1.5 {
			speedBadge = badgeEmeraldStyle
		} else if r.SpeedupVsR < 1.0 {
			speedBadge = badgeRoseStyle
		}
		barLine := func(label, color string, ms float64) h.Node {
			p := pct(ms)
			return h.Div(
				css.Style(css.DisplayFlex(), css.ItemsCenter(), css.Gap(css.Var("--fw-space-sm")), css.FontMono(), css.FontSizeXS()),
				h.Span(css.Style(css.Width(css.Px(74)), css.Color(tokMuted)), h.T(label)),
				h.Div(
					barTrackStyle,
					h.Div(
						css.Style(css.HeightFull(), css.RadiusFull(), css.Bg(color), css.Width(css.Length("var(--bar-w, 0%)"))),
						css.BindPercent("--bar-w", func(*rx.Track) float64 { return p }),
					),
				),
				h.Span(css.Style(css.Width(css.Px(58)), css.TextAlign("right"), css.Color(tokFgSoft)), h.T(strconv.FormatFloat(ms, 'f', 1, 64)+"ms")),
			)
		}
		return h.Div(
			surfacePanelStyle,
			colTightStyle,
			h.Div(
				rowBetweenStyle,
				h.Div(
					rowWrapStyle,
					h.Strong(css.Style(css.FontSizeSM()), h.T(r.Label)),
					h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(tokMuted)), h.T(r.ID)),
				),
				h.Span(speedBadge, h.T(strconv.FormatFloat(r.SpeedupVsR, 'f', 2, 64)+"× vs React")),
			),
			h.Div(
				colTightStyle,
				barLine("Vanilla", tokMuted, r.VanillaMs),
				barLine("React 19", tokAmber, r.ReactMs),
				barLine(benchFWVersion, tokCyan, r.FWMs),
			),
		)
	}

	return h.Div(
		colStackStyle,
		head.Title("Real-Chromium Benchmarks"),
		h.Div(
			colTightStyle,
			h.Div(h.Span(eyebrowStyle, h.T(benchTimestamp))),
			h.H1(sectionTitleStyle, h.T("Honest 3-Way Chromium Benchmarks")),
			h.P(subTitleStyle, h.T("Measured in headless Chromium with identical DOM checksum verification (23/23 parity) against Vanilla JS (physical ceiling) and fair React.memo React 19.2.4. Per AGENTS.md §3.4, we lead transparently with the Mount / First-Paint Subset.")),
		),
		// Executive Summary Callouts
		h.Div(
			grid3Style,
			h.Div(
				cardStyle,
				colTightStyle,
				h.Div(h.Span(badgeAmberStyle, h.T("MOUNT / FIRST-PAINT SUBSET (7)"))),
				h.Div(css.Style(css.FontMono(), css.FontSize2XL(), css.FontBold(), css.Color(tokAmberHi)), h.T(benchMountGeoVsReact)),
				h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T(benchMountSummary)),
			),
			h.Div(
				cardStyle,
				colTightStyle,
				h.Div(h.Span(badgeEmeraldStyle, h.T("FINE-GRAINED & KEYED UPDATES (16)"))),
				h.Div(css.Style(css.FontMono(), css.FontSize2XL(), css.FontBold(), css.Color(tokEmeraldHi)), h.T(benchUpdateHeadline)),
				h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T(benchUpdateSummary)),
			),
			h.Div(
				cardStyle,
				colTightStyle,
				h.Div(h.Span(chipStyle, h.T("VERIFIED DOM PARITY"))),
				h.Div(css.Style(css.FontMono(), css.FontSize2XL(), css.FontBold(), css.Color(tokCyanHi)), h.T("23 / 23 Identical Checksums")),
				h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Every single scenario runs a TreeWalker FNV-1a checksum over tags, classes, data-* attributes, and text nodes across Vanilla, React, and FW.")),
			),
		),
		// Filter Tabs
		h.Div(rowWrapStyle, h.Fragment(tabBtns...)),
		// Visual Bar Charts
		h.Switch(
			tab.Get,
			h.Case("mount", func(_ context.Context) h.Node {
				rows := filterRows("mount")
				nodes := make([]h.Item, 0, len(rows))
				for _, r := range rows {
					nodes = append(nodes, renderBarRow(r))
				}
				return h.Div(grid2Style, h.Fragment(nodes...))
			}),
			h.Case("krause", func(_ context.Context) h.Node {
				rows := filterRows("krause")
				nodes := make([]h.Item, 0, len(rows))
				for _, r := range rows {
					nodes = append(nodes, renderBarRow(r))
				}
				return h.Div(grid2Style, h.Fragment(nodes...))
			}),
			h.Case("update", func(_ context.Context) h.Node {
				rows := filterRows("update")
				nodes := make([]h.Item, 0, len(rows))
				for _, r := range rows {
					nodes = append(nodes, renderBarRow(r))
				}
				return h.Div(grid2Style, h.Fragment(nodes...))
			}),
			h.Case("primitive", func(_ context.Context) h.Node {
				rows := filterRows("primitive")
				nodes := make([]h.Item, 0, len(rows))
				for _, r := range rows {
					nodes = append(nodes, renderBarRow(r))
				}
				return h.Div(grid2Style, h.Fragment(nodes...))
			}),
			h.Default[string](func(_ context.Context) h.Node {
				rows := filterRows("all")
				nodes := make([]h.Item, 0, len(rows))
				for _, r := range rows {
					nodes = append(nodes, renderBarRow(r))
				}
				return h.Div(grid2Style, h.Fragment(nodes...))
			}),
		),
		// Full 23-Row Reference Table
		h.Div(
			cardStyle,
			colStackStyle,
			h.H3(css.Style(css.Margin(css.Zero), css.FontSizeLG()), h.T("Full 23-Scenario Headless Chromium Matrix (Lower ms is Better)")),
			h.Div(
				tableWrapStyle,
				h.Table(
					tableStyle,
					h.Thead(
						h.Tr(
							h.Th(thStyle, h.T("Scenario")),
							h.Th(thStyle, h.T("Subset")),
							h.Th(thStyle, h.T("Vanilla ms")),
							h.Th(thStyle, h.T("React 19 ms")),
							h.Th(thStyle, h.T(benchFWVersion+" ms")),
							h.Th(thStyle, h.T("vs React")),
							h.Th(thStyle, h.T("DOM Nodes")),
							h.Th(thStyle, h.T("Parity")),
						),
					),
					h.Tbody(func() h.Node {
						trs := make([]h.Item, 0, len(benchResults))
						for _, r := range benchResults {
							subset := r.Category
							if r.IsMountSubset {
								subset = "mount"
							}
							ratioColor := tokFgSoft
							if r.SpeedupVsR >= 1.5 {
								ratioColor = tokEmeraldHi
							} else if r.SpeedupVsR < 1.0 {
								ratioColor = tokRoseHi
							}
							trs = append(trs, h.Tr(
								h.Td(tdStyle, h.T(r.ID)),
								h.Td(tdStyle, h.Span(chipStyle, h.T(subset))),
								h.Td(tdStyle, h.T(strconv.FormatFloat(r.VanillaMs, 'f', 1, 64))),
								h.Td(tdStyle, h.T(strconv.FormatFloat(r.ReactMs, 'f', 1, 64))),
								h.Td(tdStyle, css.Style(css.Color(tokCyanHi), css.FontBold()), h.T(strconv.FormatFloat(r.FWMs, 'f', 1, 64))),
								h.Td(tdStyle, css.Style(css.Color(ratioColor), css.FontBold()), h.T(strconv.FormatFloat(r.SpeedupVsR, 'f', 2, 64)+"×")),
								h.Td(tdStyle, h.Int(r.DomNodes)),
								h.Td(tdStyle, h.Span(badgeEmeraldStyle, h.T("OK"))),
							))
						}
						return h.Fragment(trs...)
					}()),
				),
			),
		),
		// Native Hardware SIMD (strictly separated from Chromium Wasm timings)
		h.Div(
			cardStyle,
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.H3(css.Style(css.Margin(css.Zero), css.FontSizeLG()), h.T("Optional Hardware SIMD (internal/simdfast · GOEXPERIMENT=simd)")),
				h.Span(chipStyle, h.T("Native ARM64 NEON · 0 allocs/op")),
			),
			h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Strictly separated from Chromium Wasm ms above per BENCHMARK_GOVERNANCE.md §5. Measured natively on go1.27.3 windows/arm64 (0 B/op, 0 allocs/op); ships ARM64 NEON, Wasm simd128, AMD64 AVX2, and pure-Go scalar fallback with zero fmt/reflect imports.")),
			h.Div(
				tableWrapStyle,
				h.Table(
					tableStyle,
					h.Thead(
						h.Tr(
							h.Th(thStyle, h.T("Kernel")),
							h.Th(thStyle, h.T("Input")),
							h.Th(thStyle, h.T("Scalar")),
							h.Th(thStyle, h.T("ARM64 NEON")),
							h.Th(thStyle, h.T("Throughput")),
							h.Th(thStyle, h.T("Speedup")),
						),
					),
					h.Tbody(func() h.Node {
						trs := make([]h.Item, 0, len(simdBenchResults))
						for _, s := range simdBenchResults {
							trs = append(trs, h.Tr(
								h.Td(tdStyle, h.T(s.Kernel)),
								h.Td(tdStyle, h.T(s.InputSize)),
								h.Td(tdStyle, h.T(s.ScalarNs)),
								h.Td(tdStyle, css.Style(css.Color(tokCyanHi), css.FontBold()), h.T(s.NeonNs)),
								h.Td(tdStyle, h.T(s.Throughput)),
								h.Td(tdStyle, css.Style(css.Color(tokEmeraldHi), css.FontBold()), h.T(s.Speedup)),
							))
						}
						return h.Fragment(trs...)
					}()),
				),
			),
		),
	)
}

// -----------------------------------------------------------------------------
// Page 4: Architecture (#/architecture)
// -----------------------------------------------------------------------------

func architecturePage(ctx context.Context, rc *router.Context) h.Node {
	theme, _ := rx.Use(ctx, siteThemeKey)
	stackLayers := []struct {
		tier  string
		pkgs  string
		notes string
	}{
		{"Layer 5 · Tooling & AI", "cmd/fw · devtools · testkit", "HMR dev server, MCP server, bundle size budgets, headless full-stack test harness, leak assertions."},
		{"Layer 4 · Platform Suites", "rpc · parallel · anim · virtual · validate · i18n · web/*", "Zero-codegen RPC + gRPC-WS, multi-core Web Workers, WAAPI/FLIP/Springs, 10k virtual lists, IDB/PWA/Storage."},
		{"Layer 3 · App & Delivery", "app · router · head · a11y · flags", "SSR + Streaming SSR, HTTP/2 & HTTP/3 delivery, Go 1.22+ ServeMux router, hydration & Strict CSP nonces."},
		{"Layer 2 · UI & Styling", "h · css · sanitize", "Typed HTML/SVG builders, 7-layer @layer CSS engine with RootVars/Theme design tokens, URL/attr/HTML sanitization."},
		{"Layer 1 · Reactive Core", "rx · internal/view · internal/errcode", "Fine-grained Signals, Memos, KeyedList, O(1) Selector, Owner disposal tree, canonical FW-* error codes."},
		{"Layer 0 · Browser Bridge", "window.__FW_DOM__ · pure syscall/js fallback", "Compact Strict-CSP command-buffer bridge (<template> bulk mount + typed-array ops) with pure-Go DOM fallback."},
	}

	layerNodes := make([]h.Item, 0, len(stackLayers))
	for _, l := range stackLayers {
		layerNodes = append(layerNodes, h.Div(
			surfacePanelStyle,
			colTightStyle,
			css.Style(css.RawDecl("border-inline-start", "4px solid "+tokCyan)),
			h.Div(
				rowBetweenStyle,
				h.Strong(css.Style(css.FontSizeSM(), css.Color(tokFg)), h.T(l.tier)),
				h.Span(chipStyle, h.T(l.pkgs)),
			),
			h.P(css.Style(css.FontSizeXS(), css.Color(tokMuted), css.Margin(css.Zero)), h.T(l.notes)),
		))
	}

	secItems := []struct {
		title string
		body  string
	}{
		{"Strict CSP by Construction", "Zero eval, zero new Function, per-request 128-bit nonces on SSR, and CSS variable bindings (css.BindPx / BindPercent) instead of unsafe inline style attributes."},
		{"Zero-Reflect Sanitization", "sanitize.URL blocks javascript:, vbscript:, and unsafe data: schemes. sanitize.IsBlockedAttr drops all on* and srcdoc attributes. RawHTML requires typed sanitize.SafeHTML."},
		{"XSS-Safe Boot Payloads", "SSR boot scripts escape <, >, &, U+2028, and U+2029. CSS RawDecl and BindProp reject ;, {, }, </style, and url( with manual ASCII byte checks (zero regexp)."},
		{"Zero Global Mutable State", "Every reactive runtime, Owner tree, router context, RPC QueryCache, and CSS sink is strictly per-App / per-SSR-request for 100% isolated concurrent rendering."},
	}
	secNodes := make([]h.Item, 0, len(secItems))
	for _, s := range secItems {
		secNodes = append(secNodes, h.Div(
			cardStyle,
			colTightStyle,
			h.H3(css.Style(css.FontSizeBase(), css.FontBold(), css.Margin(css.Zero), css.Color(tokCyanHi)), h.T(s.title)),
			h.P(css.Style(css.FontSizeSM(), css.Color(tokMuted), css.LineHeight("1.55"), css.Margin(css.Zero)), h.T(s.body)),
		))
	}

	return h.Div(
		colStackStyle,
		head.Title("Architecture & Security"),
		h.Div(
			colTightStyle,
			h.Div(h.Span(eyebrowStyle, h.T("Acyclic DAG · Zero External Deps · Zero-Reflect Wasm"))),
			h.H1(sectionTitleStyle, h.T("Architecture & Dependency Discipline")),
			h.P(subTitleStyle, h.T("Root go.mod contains zero third-party require entries. Core client Wasm packages import zero reflect, regexp, fmt, net/http, or html/template — keeping binaries lean and TinyGo-compatible.")),
		),
		h.Div(
			cardStyle,
			colStackStyle,
			h.H2(css.Style(css.FontSizeXL(), css.FontBold(), css.Margin(css.Zero)), h.T("Layered Package Stack")),
			h.Div(colStackStyle, h.Fragment(layerNodes...)),
		),
		h.Div(
			colStackStyle,
			h.H2(css.Style(css.FontSizeXL(), css.FontBold(), css.Margin(css.Zero)), h.T("Security-by-Default Invariants")),
			h.Div(grid2Style, h.Fragment(secNodes...)),
		),
		h.Div(
			cardStyle,
			colStackStyle,
			h.Div(
				rowBetweenStyle,
				h.Div(
					colTightStyle,
					h.Div(h.Span(badgeEmeraldStyle, h.T("MULTI-BINARY AREA SPLITTING"))),
					h.H2(css.Style(css.FontSizeXL(), css.FontBold(), css.Margin(css.Zero)), h.T("Standalone Scaling Workbench (./scale/)")),
					h.P(css.Style(css.FontSizeSM(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Large Go/Wasm apps split cleanly into independent feature binaries. ./scale/ ships as its own standalone Wasm bundle demonstrating 100k off-thread worker rows, live Go GC & Wasm linear memory HUD, and Strict-CSP JS Canvas widget interop without bloating the main site.")),
				),
				scaleLink(ctx, rc, theme, btnPrimaryStyle, h.T("Scaling Workbench ↗")),
			),
		),
		h.Div(
			cardStyle,
			colStackStyle,
			h.H2(css.Style(css.FontSizeXL(), css.FontBold(), css.Margin(css.Zero)), h.T("Deep-Dive Technical Documentation")),
			h.P(css.Style(css.FontSizeSM(), css.Color(tokMuted), css.Margin(css.Zero)), h.T("Explore the full guides, canonical v1.0 specification, error code registry, and LLM context manifest on GitHub.")),
			h.Div(
				rowWrapStyle,
				h.A(btnPrimaryStyle, h.Href(docsURL), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("Documentation Hub ↗")),
				h.A(btnSecondaryStyle, h.Href(repoURL+"/blob/main/spec.md"), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("Canonical spec.md ↗")),
				h.A(btnSecondaryStyle, h.Href(repoURL+"/blob/main/docs/error-codes.md"), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("FW-* Error Codes ↗")),
				h.A(btnSecondaryStyle, h.Href(repoURL+"/blob/main/llms.txt"), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("llms.txt ↗")),
			),
		),
	)
}
