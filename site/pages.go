package main

import (
	"context"
	"math"
	"strconv"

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
	repoURL = "https://github.com/monstercameron/GoWebFrameWerks"
	docsURL = "https://github.com/monstercameron/GoWebFrameWerks/tree/main/documentation"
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
		Summary:  "Fine-grained rx.Signal and rx.Memo dependency tracking with atomic h.BindInt updates and zero VDOM diffing.",
		APIs:     []string{"rx.Signal", "rx.Memo", "h.BindInt", "h.Click"},
		RenderFn: renderDemo01Counter,
	},
	{
		Num:      "02",
		ID:       "02-todo-typed-css",
		Title:    "Todo List & 7-Layer Typed CSS",
		Short:    "Todo & Typed CSS",
		Summary:  "Keyed list reconciliation, O(1) rx.Selector filter tabs, css.When conditional styles, and Strict-CSP css.BindPercent progress bar.",
		APIs:     []string{"rx.KeyedList", "rx.Selector", "css.When", "css.BindPercent"},
		RenderFn: renderDemo02Todo,
	},
	{
		Num:      "03",
		ID:       "03-forms-validation",
		Title:    "Typed Forms, Validation & 422 RPC",
		Short:    "Forms & Validate",
		Summary:  "Zero-reflect validate.Schema + validate.Form shared rules, simulated server 422 ApplyRPCError mapping, a11y.UseID, and live announcements.",
		APIs:     []string{"validate.Schema", "validate.Form", "ApplyRPCError", "a11y.Announce"},
		RenderFn: renderDemo03Forms,
	},
	{
		Num:      "04",
		ID:       "04-i18n-rtl-dashboard",
		Title:    "Multi-Locale i18n, CLDR Plurals & RTL",
		Short:    "i18n & RTL",
		Summary:  "5-locale i18n.Bundle (EN/ES/DE/AR/RU) with live dir=\"rtl\" flip, Slavic & Arabic CLDR plural rules, currency, date, and relative time formatting.",
		APIs:     []string{"i18n.Bundle", "i18n.BindDir", "i18n.BindPlural", "web/intl"},
		RenderFn: renderDemo04I18n,
	},
	{
		Num:      "05",
		ID:       "05-router-layouts-guards",
		Title:    "Nested Layouts, Route Guards & Leave Block",
		Short:    "Router & Guards",
		Summary:  "Interactive nested layout stack evaluating real router.Allow, router.SafeLocalRedirect (302), router.Deny (403), and unsaved-changes leave guards.",
		APIs:     []string{"router.Mux", "router.GuardResult", "SafeLocalRedirect", "OnBeforeLeave"},
		RenderFn: renderDemo05Router,
	},
	{
		Num:      "06",
		ID:       "06-fullstack-rpc-ssr",
		Title:    "Zero-Codegen RPC, SWR Cache & Suspense",
		Short:    "RPC & Suspense",
		Summary:  "Live in-browser rpc.Query + rpc.Action with SWR QueryCache, retry policy, latency & 503 injection, and h.Suspense + h.Await boundaries.",
		APIs:     []string{"rpc.Query", "rpc.Action", "rpc.WithSWR", "h.Suspense"},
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
		Summary:  "Persistent web/storage.LocalSignal state across reloads, simulated offline mutation queueing, queue replay, and 409 version conflict merge.",
		APIs:     []string{"storage.LocalSignal", "MutationQueue", "409 OnConflict", "web/pwa"},
		RenderFn: renderDemo08Offline,
	},
	{
		Num:      "09",
		ID:       "09-enterprise-1k-grid",
		Title:    "Enterprise 1,000-Row Order Book & Portal",
		Short:    "1k Grid & Portal",
		Summary:  "Live 1,000-row financial grid with O(1) cell updates, O(1) rx.Selector row highlight, LIS swap, isolated h.ErrorBoundary recovery, and h.Portal inspector.",
		APIs:     []string{"rx.KeyedList", "rx.Selector", "h.ErrorBoundary", "h.Portal"},
		RenderFn: renderDemo09Grid,
	},
	{
		Num:      "10",
		ID:       "10-parallel-workers",
		Title:    "Multi-Core Parallel Compute Workbench",
		Short:    "Parallel Workers",
		Summary:  "Real parallel.Define + parallel.Map executing 64-round SHA-256 + FNV-1a and multi-chunk prime sieves with graceful static-hosting COI fallback.",
		APIs:     []string{"parallel.Define", "parallel.Map", "parallel.Bytes", "SharedRing"},
		RenderFn: renderDemo10Parallel,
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
	mux := router.New(router.WithHashMode())
	mux.NotFound(homePage)

	mux.Layout(siteLayout, func(r *router.Mux) {
		r.HandleIndex(homePage)
		r.Handle("/demos", demosIndexPage)
		r.Handle("/demos/{id}", demoDetailPage)
		r.Handle("/benchmarks", benchmarksPage)
		r.Handle("/architecture", architecturePage)
	})

	return app.New(
		mux,
		app.WithBuildHash("v0.1.0-site"),
		app.WithI18n(i18n.Config{
			DefaultLocale: "en",
			Supported:     []string{"en", "es", "de", "ar", "ru"},
			Bundle:        siteI18nBundle,
		}),
		app.WithParallel(parallel.NewPool(siteParallelReg)),
		app.WithGlobalCSS(
			css.Reset(
				css.BoxSizing("border-box"),
			),
		),
	)
}

// siteLink renders a hash-mode-friendly <a> link that updates router state cleanly
// without breaking relative subpath hosting on GitHub Pages.
func siteLink(rc *router.Context, path string, items ...h.Item) h.Node {
	hashHref := "#" + path
	all := make([]h.Item, 0, len(items)+2)
	all = append(all,
		h.Href(hashHref),
		h.OnClick(func(ev h.Event) {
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

func siteLayout(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
	navBtn := func(path, label string, exact bool) h.Node {
		active := router.IsActive(ctx, path, exact)
		return siteLink(rc, path,
			navLinkStyle,
			css.When(active,
				css.Bg("rgba(0, 173, 216, 0.16)"),
				css.Color("#38BDF8"),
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

	return h.Div(
		shellWrapStyle,
		head.TitleTemplate("%s · GoWebFrameWerks"),
		h.Header(
			navbarStyle,
			h.Div(
				navInnerStyle,
				siteLink(rc, "/",
					brandLinkStyle,
					h.Img(brandLogoStyle, h.Src("./assets/logo.png"), h.Alt("GoWebFrameWerks logo")),
					h.Span(h.T("GoWebFrameWerks")),
					h.Span(versionBadgeStyle, h.T("v0.1.0")),
				),
				h.Nav(
					navLinksStyle,
					h.Aria("label", "Primary navigation"),
					navBtn("/", "Home", true),
					navBtn("/demos", "Live Demos", false),
					navBtn("/benchmarks", "Benchmarks", true),
					navBtn("/architecture", "Architecture", true),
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
					h.Span(h.T("Built 100% in GoWebFrameWerks v0.1.0 · Compiled Go/Wasm · Zero VDOM · Zero External Deps")),
				),
				h.Div(
					rowWrapStyle,
					siteLink(rc, "/demos/01-counter", css.Style(css.Color(colMuted), css.TextDecoration("none"), css.Hover(css.Color("#38BDF8"))), h.T("Playground")),
					h.Span(h.T("·")),
					siteLink(rc, "/benchmarks", css.Style(css.Color(colMuted), css.TextDecoration("none"), css.Hover(css.Color("#38BDF8"))), h.T("Benchmarks")),
					h.Span(h.T("·")),
					h.A(css.Style(css.Color(colMuted), css.TextDecoration("none"), css.Hover(css.Color("#38BDF8"))), h.Href(docsURL), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("Docs")),
					h.Span(h.T("·")),
					h.A(css.Style(css.Color(colMuted), css.TextDecoration("none"), css.Hover(css.Color("#38BDF8"))), h.Href(repoURL), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("GitHub")),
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
    css.PaddingX(css.Rem(1)), css.PaddingY(css.Rem(0.5)),
    css.Radius(css.Px(8)), css.Bg("#00ADD8"), css.Color("#04131C"),
    css.Hover(css.Bg("#22D3EE")),
)

h.Div(
    progressFillStyle,
    css.BindPercent("--todo-progress", store.ProgressPct.Get),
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
go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@v0.1.0

# Start HMR dev server + MCP inspector
fw dev --mcp

# Verify zero-reflect Wasm, bundle budgets & strict CSP
fw check && fw size && fw release`,
	},
}

func homePage(ctx context.Context, rc *router.Context) h.Node {
	heroCount := rx.New(42)
	copiedCmd := rx.New("")
	activeCodeTab := rx.New("counter")

	copyPill := func(id, cmd string) h.Node {
		return h.Div(
			installPillStyle,
			h.Code(css.Style(css.RawDecl("overflow", "hidden"), css.RawDecl("text-overflow", "ellipsis"), css.RawDecl("white-space", "nowrap")), h.T(cmd)),
			h.Button(
				btnSmallStyle,
				h.Type("button"),
				css.When(func(t *rx.Track) bool { return copiedCmd.Get(t) == id },
					css.Bg("rgba(16, 185, 129, 0.2)"), css.Color("#34D399"), css.BorderColor(colEmerald),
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
		{"h + css", "Typed HTML & 7-Layer CSS", "Compile-time HTML/SVG builders paired with 7-layer @layer typed CSS, 64-bit hashes, css.When, and Strict-CSP vars."},
		{"router + app", "Routing, SSR & HTTP/2+3", "Go 1.22+ ServeMux precedence, orthogonal nested layouts, safe guards, streaming Suspense SSR, and pure-Go Wasm DOM."},
		{"rpc + grpcws", "Zero-Codegen RPC", "End-to-end typed Query, Action, SSE Stream, SWR QueryCache, CSRF protection, and gRPC-over-WebSocket transport."},
		{"parallel", "Multi-Core Web Workers", "Self-spawning same-binary Go/Wasm Web Worker pools, zero-copy Transferable Bytes, parallel.Map, and SharedRing."},
		{"cmd/fw", "LLM-First CLI & MCP", "Single-binary toolchain with HMR dev server, built-in MCP server, bundle size budgets, doctor diagnostics, and release builds."},
	}

	pillarNodes := make([]h.Item, 0, len(pillars))
	for _, p := range pillars {
		pillarNodes = append(pillarNodes, h.Div(
			cardStyle,
			h.Span(chipStyle, h.T(p.pkg)),
			h.H3(css.Style(css.FontSizeLG(), css.FontBold(), css.RawDecl("margin", "0.75rem 0 0.4rem 0")), h.T(p.title)),
			h.P(css.Style(css.FontSizeSM(), css.Color(colMuted), css.LineHeight("1.55"), css.Margin(css.Zero)), h.T(p.desc)),
		))
	}

	kpis := []struct {
		val   string
		label string
	}{
		{"0", "External Deps (Root go.mod)"},
		{"31/31", "Zero-Reflect Core Wasm Pkgs"},
		{"7-Layer", "Typed @layer CSS Engine"},
		{"10", "Live Graduated Examples"},
		{"11/11", "Chromium E2E & Strict-CSP"},
	}
	kpiNodes := make([]h.Item, 0, len(kpis))
	for _, k := range kpis {
		kpiNodes = append(kpiNodes, h.Div(
			surfacePanelStyle,
			h.Div(css.Style(css.FontMono(), css.FontSize2XL(), css.FontBold(), css.Color("#38BDF8")), h.T(k.val)),
			h.Div(css.Style(css.FontSizeXS(), css.Color(colMuted), css.RawDecl("margin-top", "0.25rem")), h.T(k.label)),
		))
	}

	codeTabBtns := make([]h.Item, 0, len(homeCodeTabs))
	for _, tab := range homeCodeTabs {
		tid := tab.ID
		codeTabBtns = append(codeTabBtns, h.Button(
			btnSmallStyle,
			h.Type("button"),
			css.When(func(t *rx.Track) bool { return activeCodeTab.Get(t) == tid },
				css.Bg(colCyan), css.Color("#04131C"), css.BorderColor("#22D3EE"),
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
			h.Div(
				rowBetweenStyle,
				h.Span(versionBadgeStyle, h.T("Example "+dm.Num)),
				h.Span(css.Style(css.FontSizeXS(), css.Color("#38BDF8"), css.FontSemibold()), h.T("Launch Live →")),
			),
			h.H3(css.Style(css.FontSizeLG(), css.FontBold(), css.RawDecl("margin", "0.65rem 0 0.35rem 0")), h.T(dm.Title)),
			h.P(css.Style(css.FontSizeSM(), css.Color(colMuted), css.LineHeight("1.5"), css.RawDecl("margin", "0 0 0.85rem 0")), h.T(dm.Summary)),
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
				h.Span(eyebrowStyle, h.T("Go 1.25+ · MIT License · Pure WebAssembly · Zero External Deps")),
				h.H1(heroTitleStyle, h.T("Pure-Go WebAssembly. Zero VDOM. Full-Stack Speed.")),
				h.P(
					subTitleStyle,
					h.T("Build type-safe, Strict-CSP web applications from database to browser DOM in pure Go. Fine-grained reactivity, 7-layer typed CSS, streaming SSR, zero-codegen RPC, and multi-core Web Workers — running live right now inside this page."),
				),
				h.Div(
					colStackStyle,
					copyPill("goget", "go get github.com/monstercameron/GoWebFrameWerks@v0.1.0"),
					copyPill("goinstall", "go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@v0.1.0"),
				),
				h.Div(
					rowWrapStyle,
					siteLink(rc, "/demos/01-counter", btnPrimaryStyle, h.T("Launch 10 Live Demos →")),
					h.A(btnSecondaryStyle, h.Href(docsURL), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T("Read Docs ↗")),
					siteLink(rc, "/benchmarks", btnSecondaryStyle, h.T("View Chromium Benchmarks")),
				),
			),
			// Mascot Showcase + Live Wasm Counter Pill
			h.Div(
				mascotCardStyle,
				h.Img(mascotImgStyle, h.Src("./assets/mascot.jpg"), h.Alt("GoWebFrameWerks Gopher Engineer holding a cyan prism")),
				h.Div(
					css.Style(css.Bg("rgba(11, 17, 32, 0.88)"), css.Border("1px solid rgba(56, 189, 248, 0.3)"), css.Radius(css.Px(12)), css.Padding(css.Rem(0.85)), css.DisplayFlex(), css.ItemsCenter(), css.JustifyBetween(), css.FlexWrap(), css.Gap(css.Rem(0.65))),
					h.Div(
						h.Div(css.Style(css.DisplayFlex(), css.ItemsCenter(), css.Gap(css.Rem(0.45))),
							h.Span(badgeEmeraldStyle, h.T("LIVE WASM")),
							h.Span(css.Style(css.FontSizeXS(), css.Color(colMuted)), h.T("Compiled Go Running in Browser")),
						),
						h.Div(css.Style(css.FontMono(), css.FontSizeLG(), css.FontBold(), css.Color(colText), css.RawDecl("margin-top", "0.25rem")),
							h.T("Signal = "),
							h.Span(css.Style(css.Color("#38BDF8")), h.TestID("hero-counter-val"), h.BindInt(heroCount.Get)),
						),
					),
					h.Div(
						rowWrapStyle,
						h.Button(btnSmallStyle, h.Type("button"), h.Click(func() { heroCount.Update(func(n int) int { return n - 1 }) }), h.T("-1")),
						h.Button(btnPrimaryStyle, h.Type("button"), h.TestID("hero-counter-inc"), h.Click(func() { heroCount.Update(func(n int) int { return n + 1 }) }), h.T("+1")),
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
				h.H2(sectionTitleStyle, h.T("Six Pillars. One Cohesive Go Toolchain.")),
				h.P(subTitleStyle, h.T("Every layer is designed for zero-reflection client builds, strict security defaults, and predictable sub-millisecond reactive updates.")),
			),
			h.Div(grid3Style, h.Fragment(pillarNodes...)),
		),

		// Interactive Code Showcase
		h.Section(
			cardStyle,
			h.Div(
				rowBetweenStyle,
				h.Div(
					h.H2(sectionTitleStyle, h.T("Idiomatic Go From UI to Workers")),
					h.P(css.Style(css.FontSizeSM(), css.Color(colMuted), css.RawDecl("margin", "0.3rem 0 0 0")), h.T("No templates, no JSX compilers, no codegen build steps — just Go.")),
				),
				h.Div(rowWrapStyle, h.Fragment(codeTabBtns...)),
			),
			h.Div(
				css.Style(css.RawDecl("margin-top", "1rem")),
				h.Div(
					rowBetweenStyle,
					h.Span(chipStyle, h.BindText(func(t *rx.Track) string { return activeCode(t).File })),
					h.Button(
						btnSmallStyle,
						h.Type("button"),
						h.Click(func() {
							copyToClipboard(activeCode(rx.Untracked).Code)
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
					css.Style(css.RawDecl("margin-top", "0.6rem")),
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
				css.Bg("rgba(0, 173, 216, 0.16)"),
				css.Color("#38BDF8"),
				css.BorderColor("rgba(0, 173, 216, 0.45)"),
			)),
			h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color("#38BDF8"), css.FontBold()), h.T(it.Num)),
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
				h.H1(sectionTitleStyle, h.T("Interactive 10-Example Playground")),
				h.P(subTitleStyle, h.T("Every demo below is compiled Go running natively inside your browser via WebAssembly + GoWebFrameWerks.")),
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
				h.Div(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(colMuted), css.PaddingX(css.Rem(0.6)), css.PaddingY(css.Rem(0.35))), h.T("EXAMPLES 01 → 10")),
				h.Fragment(sidebarItems...),
			),
			h.Section(
				cardStyle,
				h.Div(
					colStackStyle,
					h.Div(
						rowBetweenStyle,
						h.Div(
							h.Div(rowWrapStyle, h.Span(versionBadgeStyle, h.T("Example "+dm.Num)), h.Fragment(apiChips...)),
							h.H2(css.Style(css.FontSize2XL(), css.FontBold(), css.RawDecl("margin", "0.55rem 0 0.25rem 0")), h.T(dm.Title)),
							h.P(css.Style(css.FontSizeSM(), css.Color(colMuted), css.Margin(css.Zero)), h.T(dm.Summary)),
						),
						h.A(
							btnSecondaryStyle,
							h.Href(srcURL),
							h.Target("_blank"),
							h.Rel("noopener noreferrer"),
							h.T("Inspect Source on GitHub ↗"),
						),
					),
					h.Hr(css.Style(css.WidthFull(), css.Border("none"), css.RawDecl("border-top", "1px solid "+colBorder), css.Margin(css.Zero))),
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
				css.Bg(colCyan), css.Color("#04131C"), css.BorderColor("#22D3EE"),
			),
			h.Click(func() { tab.Set(tid) }),
			h.T(tb.label),
		))
	}

	barTrackStyle := css.Style(
		css.Flex1(),
		css.Height(css.Px(10)),
		css.Bg("#070C18"),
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
				css.Style(css.DisplayFlex(), css.ItemsCenter(), css.Gap(css.Rem(0.6)), css.FontMono(), css.FontSizeXS()),
				h.Span(css.Style(css.Width(css.Px(74)), css.Color(colMuted)), h.T(label)),
				h.Div(
					barTrackStyle,
					h.Div(
						css.Style(css.HeightFull(), css.RadiusFull(), css.Bg(color), css.Width(css.Length("var(--bar-w, 0%)"))),
						css.BindPercent("--bar-w", func(*rx.Track) float64 { return p }),
					),
				),
				h.Span(css.Style(css.Width(css.Px(58)), css.TextAlign("right"), css.Color(colTextSoft)), h.T(strconv.FormatFloat(ms, 'f', 1, 64)+"ms")),
			)
		}
		return h.Div(
			surfacePanelStyle,
			h.Div(
				rowBetweenStyle,
				h.Div(
					h.Strong(css.Style(css.FontSizeSM()), h.T(r.Label)),
					h.Span(css.Style(css.FontMono(), css.FontSizeXS(), css.Color(colMuted), css.RawDecl("margin-left", "0.5rem")), h.T(r.ID)),
				),
				h.Span(speedBadge, h.T(strconv.FormatFloat(r.SpeedupVsR, 'f', 2, 64)+"× vs React")),
			),
			h.Div(
				css.Style(css.DisplayFlex(), css.FlexCol(), css.Gap(css.Rem(0.35)), css.RawDecl("margin-top", "0.65rem")),
				barLine("Vanilla", "#94A3B8", r.VanillaMs),
				barLine("React 19", "#F59E0B", r.ReactMs),
				barLine("FW 0.1.0", colCyan, r.FWMs),
			),
		)
	}

	return h.Div(
		colStackStyle,
		head.Title("Real-Chromium Benchmarks"),
		h.Div(
			h.Span(eyebrowStyle, h.T(benchTimestamp)),
			h.H1(css.Style(sectionTitleStyle, css.RawDecl("margin-top", "0.65rem")), h.T("Honest 3-Way Chromium Benchmarks")),
			h.P(subTitleStyle, h.T("Measured in headless Chromium with identical DOM checksum verification (23/23 parity) against Vanilla JS (physical ceiling) and fair React.memo React 19.2.4. Per AGENTS.md §3.4, we lead transparently with the Mount / First-Paint Subset.")),
		),
		// Executive Summary Callouts
		h.Div(
			grid3Style,
			h.Div(
				cardStyle,
				h.Span(badgeAmberStyle, h.T("MOUNT / FIRST-PAINT SUBSET (7)")),
				h.Div(css.Style(css.FontMono(), css.FontSize2XL(), css.FontBold(), css.Color("#FBBF24"), css.RawDecl("margin", "0.5rem 0 0.25rem 0")), h.T("0.57× vs React · 3.26× vs Vanilla")),
				h.P(css.Style(css.FontSizeXS(), css.Color(colMuted), css.Margin(css.Zero)), h.T("Honest v0.1.0 (0.x) tradeoff: bulk 1k-row Wasm initial mount currently lags native JS (94.6 ms vs 54.3 ms React / 41.7 ms Vanilla). Closing this mount gap is our primary pre-1.0 priority.")),
			),
			h.Div(
				cardStyle,
				h.Span(badgeEmeraldStyle, h.T("FINE-GRAINED & KEYED UPDATES")),
				h.Div(css.Style(css.FontMono(), css.FontSize2XL(), css.FontBold(), css.Color("#34D399"), css.RawDecl("margin", "0.5rem 0 0.25rem 0")), h.T("Up to 8.58× Faster Than React")),
				h.P(css.Style(css.FontSizeXS(), css.Color(colMuted), css.Margin(css.Zero)), h.T("Zero VDOM diffing matches Vanilla JS on 1k-row select (12.7 ms) & update-10th (12.3 ms), and beats fair React.memo React: 8.58× swap, 4.0× refresh, 3.5× deep leaf, 2.58× enterprise subtree.")),
			),
			h.Div(
				cardStyle,
				h.Span(chipStyle, h.T("VERIFIED DOM PARITY")),
				h.Div(css.Style(css.FontMono(), css.FontSize2XL(), css.FontBold(), css.Color("#38BDF8"), css.RawDecl("margin", "0.5rem 0 0.25rem 0")), h.T("23 / 23 Identical Checksums")),
				h.P(css.Style(css.FontSizeXS(), css.Color(colMuted), css.Margin(css.Zero)), h.T("Every single scenario runs a TreeWalker FNV-1a checksum over tags, classes, data-* attributes, and text nodes across Vanilla, React, and FW.")),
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
			h.H3(css.Style(css.Margin(css.Zero), css.FontSizeLG(), css.RawDecl("margin-bottom", "0.75rem")), h.T("Full 23-Scenario Headless Chromium Matrix (Lower ms is Better)")),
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
							h.Th(thStyle, h.T("FW 0.1.0 ms")),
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
							ratioColor := colTextSoft
							if r.SpeedupVsR >= 1.5 {
								ratioColor = "#34D399"
							} else if r.SpeedupVsR < 1.0 {
								ratioColor = "#FB7185"
							}
							trs = append(trs, h.Tr(
								h.Td(tdStyle, h.T(r.ID)),
								h.Td(tdStyle, h.Span(chipStyle, h.T(subset))),
								h.Td(tdStyle, h.T(strconv.FormatFloat(r.VanillaMs, 'f', 1, 64))),
								h.Td(tdStyle, h.T(strconv.FormatFloat(r.ReactMs, 'f', 1, 64))),
								h.Td(tdStyle, css.Style(css.Color("#38BDF8"), css.FontBold()), h.T(strconv.FormatFloat(r.FWMs, 'f', 1, 64))),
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
	)
}

// -----------------------------------------------------------------------------
// Page 4: Architecture (#/architecture)
// -----------------------------------------------------------------------------

func architecturePage(_ context.Context, _ *router.Context) h.Node {
	stackLayers := []struct {
		tier  string
		pkgs  string
		notes string
	}{
		{"Layer 5 · Tooling & AI", "cmd/fw · devtools · testkit", "HMR dev server, MCP server, bundle size budgets, headless full-stack test harness, leak assertions."},
		{"Layer 4 · Platform Suites", "rpc · parallel · anim · virtual · validate · i18n · web/*", "Zero-codegen RPC + gRPC-WS, multi-core Web Workers, WAAPI/FLIP/Springs, 10k virtual lists, IDB/PWA/Storage."},
		{"Layer 3 · App & Delivery", "app · router · head · a11y · flags", "SSR + Streaming SSR, HTTP/2 & HTTP/3 delivery, Go 1.22+ ServeMux router, hydration & Strict CSP nonces."},
		{"Layer 2 · UI & Styling", "h · css · sanitize", "Typed HTML/SVG builders, 7-layer @layer CSS engine with 64-bit hashes, URL/attr/HTML sanitization."},
		{"Layer 1 · Reactive Core", "rx · internal/view · internal/errcode", "Fine-grained Signals, Memos, KeyedList, O(1) Selector, Owner disposal tree, canonical FW-* error codes."},
		{"Layer 0 · Browser Bridge", "window.__FW_DOM__ · pure syscall/js fallback", "Compact Strict-CSP command-buffer bridge (<template> bulk mount + typed-array ops) with pure-Go DOM fallback."},
	}

	layerNodes := make([]h.Item, 0, len(stackLayers))
	for _, l := range stackLayers {
		layerNodes = append(layerNodes, h.Div(
			surfacePanelStyle,
			css.Style(css.RawDecl("border-inline-start", "4px solid #00ADD8")),
			h.Div(
				rowBetweenStyle,
				h.Strong(css.Style(css.FontSizeSM(), css.Color(colText)), h.T(l.tier)),
				h.Span(chipStyle, h.T(l.pkgs)),
			),
			h.P(css.Style(css.FontSizeXS(), css.Color(colMuted), css.RawDecl("margin", "0.4rem 0 0 0")), h.T(l.notes)),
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
			h.H3(css.Style(css.FontSizeBase(), css.FontBold(), css.RawDecl("margin", "0 0 0.4rem 0"), css.Color("#38BDF8")), h.T(s.title)),
			h.P(css.Style(css.FontSizeSM(), css.Color(colMuted), css.LineHeight("1.55"), css.Margin(css.Zero)), h.T(s.body)),
		))
	}

	return h.Div(
		colStackStyle,
		head.Title("Architecture & Security"),
		h.Div(
			h.Span(eyebrowStyle, h.T("Acyclic DAG · Zero External Deps · Zero-Reflect Wasm")),
			h.H1(css.Style(sectionTitleStyle, css.RawDecl("margin-top", "0.65rem")), h.T("Architecture & Dependency Discipline")),
			h.P(subTitleStyle, h.T("Root go.mod contains zero third-party require entries. Core client Wasm packages import zero reflect, regexp, fmt, net/http, or html/template — keeping binaries lean and TinyGo-compatible.")),
		),
		h.Div(
			cardStyle,
			h.H2(css.Style(css.FontSizeXL(), css.FontBold(), css.RawDecl("margin", "0 0 0.9rem 0")), h.T("Layered Package Stack")),
			h.Div(colStackStyle, h.Fragment(layerNodes...)),
		),
		h.Div(
			colStackStyle,
			h.H2(css.Style(css.FontSizeXL(), css.FontBold(), css.Margin(css.Zero)), h.T("Security-by-Default Invariants")),
			h.Div(grid2Style, h.Fragment(secNodes...)),
		),
		h.Div(
			cardStyle,
			h.H2(css.Style(css.FontSizeXL(), css.FontBold(), css.RawDecl("margin", "0 0 0.65rem 0")), h.T("Deep-Dive Technical Documentation")),
			h.P(css.Style(css.FontSizeSM(), css.Color(colMuted), css.RawDecl("margin", "0 0 1rem 0")), h.T("Explore the full guides, canonical v1.0 specification, error code registry, and LLM context manifest on GitHub.")),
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
