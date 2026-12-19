package main

import (
	"context"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

const (
	siteVersion     = "1.3.0"
	repoURL         = "https://github.com/monstercameron/GoWebFrameWerks"
	docsURL         = "https://github.com/monstercameron/GoWebFrameWerks/tree/main/docs"
	scaleURL        = "./scale/"
	scaleWasmURL    = "./scale/scale.wasm"
	scaleHandoffKey = "fw:handoff:./scale/"
	themeStorageKey = "gwf.theme"
	installCmd      = "go get github.com/monstercameron/GoWebFrameWerks@v1.3.0"
)

var sitePoolKey = rx.NewKey[*parallel.Pool]()

type demoMeta struct {
	Num      string
	ID       string
	Title    string
	Short    string
	Summary  string
	APIs     []string
	Source   string // repo path; empty means examples/<ID>
	RenderFn func(context.Context) h.Node
}

func demo(num, id, title, short, summary, apis, src string, fn func(context.Context) h.Node) demoMeta {
	return demoMeta{num, id, title, short, summary, strings.Fields(apis), src, fn}
}

// demoCatalog lists every live example in graduated order. 01–11 port the
// examples/ directory; 12–14 are the 1.3.0 feature studio.
var demoCatalog = []demoMeta{
	demo("01", "01-counter", "Reactive counter", "Counter",
		"A signal, two memos, a spring-driven meter and a milestone pill that enters and leaves with Presence.",
		"rx.Signal rx.Memo anim.NewSpringSignal anim.Presence", "", renderDemo01Counter),
	demo("02", "02-todo-typed-css", "Todo list with typed CSS and FLIP", "Todo and FLIP",
		"Batched FLIP list moves, O(1) selector filters and a spring progress bar bound through a CSS variable.",
		"anim.ForFLIP rx.Selector css.BindPercent", "", renderDemo02Todo),
	demo("03", "03-forms-validation", "Validated forms and server errors", "Forms",
		"Shared validation rules on client and server, and a simulated 422 response mapped back onto fields.",
		"validate.Form ApplyRPCError anim.Presence", "", renderDemo03Forms),
	demo("04", "04-i18n-rtl-dashboard", "Five locales with plurals and RTL", "Locales and RTL",
		"English, Spanish, German, Arabic and Russian with CLDR plurals and a live right-to-left flip.",
		"i18n.Bundle i18n.BindDir anim.MotionPreference", "", renderDemo04I18n),
	demo("05", "05-router-layouts-guards", "Nested layouts and route guards", "Router and guards",
		"Allow, redirect and deny guards evaluated live, plus a leave-blocker for unsaved changes.",
		"router.Mux SafeLocalRedirect OnBeforeLeave", "", renderDemo05Router),
	demo("06", "06-fullstack-rpc-ssr", "Typed RPC with a stale-while-revalidate cache", "RPC and cache",
		"In-browser queries and actions with a shared SWR cache, suspense fallbacks and an activity meter.",
		"rpc.Query rpc.WithSWR h.Suspense", "", renderDemo06RPC),
	demo("07", "07-animations-flip-virtual", "Springs, FLIP and a 10,000-row list", "Motion and 10k rows",
		"Spring physics bound to CSS variables, reversible Presence, a FLIP deck and a virtualised 10,000-row list.",
		"anim.ForFLIP anim.Presence virtual.List", "", renderDemo07Motion),
	demo("08", "08-offline-pwa-idb", "Offline storage and conflict merge", "Offline storage",
		"State that survives reloads, an offline write queue and a 409 version conflict you can resolve.",
		"storage.LocalSignal anim.ForFLIP OnConflict", "", renderDemo08Offline),
	demo("09", "09-enterprise-1k-grid", "1,000-row order book", "1,000-row grid",
		"A live order book updating single cells, an isolated error boundary and a portal inspector.",
		"rx.KeyedList h.ErrorBoundary h.Portal", "", renderDemo09Grid),
	demo("10", "10-parallel-workers", "Parallel compute on Web Workers", "Web Workers",
		"The same Go binary fans SHA-256 and prime sieves out across workers and compares one worker against N.",
		"parallel.Map parallel.Bytes parallel.Pool", "", renderDemo10Parallel),
	demo("11", "11-notepad-journal", "Notepad journal on IndexedDB", "Notepad journal",
		"A journal in a classic desktop notepad window: IndexedDB with an in-memory fallback, crash-safe drafts, multi-tab sync and an accessible menubar.",
		"idb.OpenWithFallback storage.Draft a11y.Menubar h.Shortcut", "examples/12-notepad-journal", renderDemo11Notepad),
	demo("12", "12-v13-reactive-core", "Undo history, deferred search and optimistic saves", "Reactive core",
		"Readings you can undo with Ctrl+Z and re-sort with FLIP, a server merge with rx.Reconcile, a 4,000-part search that never blocks typing, optimistic saves that roll back, and a report revealed in order.",
		"rx.CommandHistory rx.Reconcile rx.Deferred rx.Transition rx.Optimistic h.Reveal", "site/demos_v13_core.go", renderDemo12Core),
	demo("13", "13-v13-a11y-widgets", "Accessible headless widgets", "Accessible widgets",
		"Dialog, drawer, menu, accordion, stepper, chips, tree, tooltip, toast and progress: headless a11y controllers that bring the keyboard and ARIA behaviour, styled here.",
		"a11y.Dialog a11y.Drawer a11y.Accordion a11y.TreeView a11y.Toast anim.Collapse", "site/demos_v13_widgets.go", renderDemo13Widgets),
	demo("14", "14-v13-forms-tables-locale", "Typed forms, sortable tables and locales", "Forms, tables, locales",
		"Input modifiers that trim and parse as you type, a sortable paginated table driven by one delegated listener, and a right-to-left locale switch with ICU select and ordinals.",
		"h.BindValueWith virtual.TableSort virtual.Paginator h.Delegate i18n.Select", "site/demos_v13_platform.go", renderDemo14Platform),
}

func findDemo(id string) (demoMeta, int) {
	for i, d := range demoCatalog {
		if d.ID == id {
			return d, i
		}
	}
	return demoCatalog[0], 0
}

// newSiteApp wires the showcase site using GoWebFrameWerks itself.
func newSiteApp() *app.App {
	return newSiteAppWithPool(parallel.NewPool(siteParallelReg, parallel.WithMinWorkers(2)))
}

func newSiteAppWithPool(pool *parallel.Pool) *app.App {
	mux := router.New(router.WithHashMode())
	withPool := func(fn router.PageFunc) router.PageFunc {
		return func(ctx context.Context, rc *router.Context) h.Node {
			if pool != nil {
				ctx = rx.Provide(ctx, sitePoolKey, pool)
			}
			return fn(ctx, rc)
		}
	}
	mux.NotFound(withPool(func(ctx context.Context, rc *router.Context) h.Node {
		return siteLayout(ctx, rc, notFoundPage(rc))
	}))
	mux.Layout(siteLayout, func(r *router.Mux) {
		r.HandleIndex(withPool(homePage))
		r.Handle("/demos", withPool(demosIndexPage))
		r.Handle("/demos/{id}", withPool(demoDetailPage))
		r.Handle("/studio", withPool(studioPage))
		r.Handle("/benchmarks", withPool(benchmarksPage))
		r.Handle("/architecture", withPool(architecturePage))
	})
	opts := []app.Option{
		app.WithBuildHash("v" + siteVersion + "-site"),
		app.WithI18n(i18n.Config{DefaultLocale: "en", Supported: []string{"en", "es", "de", "ar", "ru", "he"}, Bundle: siteI18nBundle}),
		app.WithGlobalCSS(siteThemeGlobals()...),
	}
	if pool != nil {
		opts = append(opts, app.WithParallel(pool))
	}
	return app.New(mux, opts...)
}

// siteTheme returns the persisted theme choice ("" follows the OS) and the
// effective theme. storage.LocalSignal returns the same signal for the same
// runtime and key, so every caller shares one source of truth.
func siteTheme(ctx context.Context) (*storage.StoredSignal[string], rx.Getter[string]) {
	stored := storage.LocalSignal(ctx, themeStorageKey, "")
	dark := observers.MatchMedia(ctx, "(prefers-color-scheme: dark)")
	return stored, func(t *rx.Track) string {
		if v := stored.Get(t); v == "light" || v == "dark" {
			return v
		}
		if dark.Get(t) {
			return "dark"
		}
		return "light"
	}
}

// ---- small builders -------------------------------------------------------

// siteLink renders a hash-mode link that navigates through the router.
func siteLink(rc *router.Context, path string, items ...h.Item) h.Node {
	return h.A(append([]h.Item{h.Href("#" + path), h.On("click", func(ev h.Event) {
		if ev.DefaultPrevented() || ev.CtrlKey() || ev.MetaKey() || ev.ShiftKey() || ev.AltKey() || ev.Button() != 0 {
			return
		}
		ev.PreventDefault()
		if rc != nil {
			rc.Navigate(path)
		}
	})}, items...)...)
}

func extLink(href, label string) h.Node {
	return h.A(textLinkStyle, h.Href(href), h.Target("_blank"), h.Rel("noopener noreferrer"), h.T(label))
}

// el is a one-call element builder for text-only nodes.
func el(tag string, cls css.Sheet, text string) h.Node { return h.Elem(tag, cls, h.T(text)) }

func splitLines(s string) []string { return strings.Split(s, "\n") }
func splitBar(s string) []string   { return strings.Split(s, "|") }

// sv builds an SVG element from a compact attribute list ("k=v k=v"); commas
// stand in for spaces inside values. Drawing data stays data, not code.
func sv(tag, attrs string, kids ...h.Item) h.Node {
	f := strings.Fields(attrs)
	items := make([]h.Item, 0, len(f)+len(kids))
	for _, kv := range f {
		if i := strings.IndexByte(kv, '='); i > 0 {
			items = append(items, h.Attr(kv[:i], strings.ReplaceAll(kv[i+1:], ",", " ")))
		}
	}
	return h.Elem(tag, append(items, kids...)...)
}

// svgDraw renders a list of "tag attrs" lines into nodes.
func svgDraw(lines string) []h.Item {
	var out []h.Item
	for _, ln := range strings.Split(lines, "\n") {
		if ln = strings.TrimSpace(ln); ln != "" {
			tag, rest, _ := strings.Cut(ln, " ")
			out = append(out, sv(tag, rest))
		}
	}
	return out
}

// scaleLink links to the standalone Scaling Workbench binary. It prefetches
// ./scale/scale.wasm on hover or focus and hands the origin and theme over.
func scaleLink(ctx context.Context, rc *router.Context, cls css.Sheet, label string) h.Node {
	_, theme := siteTheme(ctx)
	record := func(h.Event) {
		origin := "/"
		if rc != nil {
			if p := rc.Path(rx.Untracked()); p != "" {
				origin = p
			}
		}
		_ = router.WriteHandoff(ctx, scaleHandoffKey, map[string]string{"origin": origin, "theme": theme(rx.Untracked())})
	}
	prepare := func(e h.Event) {
		_ = router.PrefetchBinary(scaleWasmURL)
		record(e)
	}
	return h.A(cls, h.Href(scaleURL), h.On("mouseenter", prepare), h.On("focus", prepare), h.On("click", record), h.T(label))
}

const markSVG = `circle cx=16 cy=16 r=14 fill=none stroke=currentColor stroke-width=2
line x1=16 y1=16 x2=23 y2=7 stroke=var(--fw-red) stroke-width=2.5 stroke-linecap=round
circle cx=16 cy=16 r=2.5 fill=currentColor`

var (
	headerStyle      = sx("position: sticky; top: 0; z-index: 40; background: var(--fw-bg); border-bottom: 1px solid var(--fw-border)")
	headerInnerStyle = sx("display: flex; flex-wrap: wrap; align-items: center; column-gap: 1.5rem; min-height: 60px", narrow("padding-top: 0.6rem"))
	brandLinkStyle   = sx("display: inline-flex; align-items: center; gap: 0.6rem; color: var(--fw-fg); text-decoration: none; font-family: var(--fw-font-display); font-weight: 600; font-size: 1.3125rem; border-radius: 3px", focusRing)
	versionTagStyle  = sx("font-family: var(--fw-font-display); font-size: 0.9375rem; font-weight: 500; color: var(--fw-muted)")
	skipLinkStyle    = sx("position: absolute; left: 1rem; top: -80px; z-index: 70", btnPrimaryStyle, css.Focus(css.Top(css.Rem(0.75))))
	titleBlockStyle  = css.Style(css.DisplayGrid(), css.GridColsTracks(css.RepeatAutoFit(css.PxTrack(150), css.Fr(1))),
		sx("gap: 1px; background: var(--fw-border); border: 1px solid var(--fw-fg); margin-block: 2.5rem"))
	titleCellStyle  = sx("background: var(--fw-bg); padding: 0.6rem 0.75rem; display: flex; flex-direction: column; gap: 0.15rem")
	titleWideStyle  = css.Media("(min-width: 1100px)", decl("grid-column: span 2")...)
	titleLabelStyle = sx("font-size: 0.75rem; color: var(--fw-muted)")
	titleValueStyle = sx("font-size: 1.0625rem; font-weight: 500", tNum)
	mainStyle       = sx("flex: 1; padding-block: clamp(1.5rem, 4vw, 3rem); outline: none")
)

var navItems = [][2]string{{"/", "Overview"}, {"/demos", "Demos"}, {"/studio", "Studio"}, {"/benchmarks", "Benchmarks"}, {"/architecture", "Architecture"}}

func siteLayout(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
	stored, theme := siteTheme(ctx)
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) { syncDocumentTheme(theme(t)) })
	isDark := func(t *rx.Track) bool { return theme(t) == "dark" }
	var mainRef h.ElRef

	navNodes := func() h.Node {
		out := make([]h.Item, 0, len(navItems))
		for _, n := range navItems {
			active := router.IsActive(ctx, n[0], n[0] == "/")
			out = append(out, siteLink(rc, n[0], navLinkStyle, h.BindAttr("aria-current", func(t *rx.Track) string {
				if active(t) {
					return "page"
				}
				return ""
			}), h.T(n[1])))
		}
		return h.Fragment(out...)
	}
	themeBtn := func() h.Node {
		return h.Button(iconBtnStyle, themeSlotStyle, h.Type("button"), h.TestID("site-theme-toggle"),
			h.BindAttr("aria-label", func(t *rx.Track) string {
				if isDark(t) {
					return "Switch to the light theme"
				}
				return "Switch to the dark theme"
			}),
			h.Click(func() {
				if isDark(rx.Untracked()) {
					stored.Set("light")
				} else {
					stored.Set("dark")
				}
			}),
			sv("svg", "viewBox=0,0,16,16 width=14 height=14 aria-hidden=true",
				sv("circle", "cx=8 cy=8 r=6.5 fill=none stroke=currentColor stroke-width=1.5"),
				sv("path", "d=M8,1.5a6.5,6.5,0,0,1,0,13z fill=currentColor")),
			h.BindText(func(t *rx.Track) string {
				if isDark(t) {
					return "Light"
				}
				return "Dark"
			}),
		)
	}
	cell := func(label string, value h.Node) h.Node {
		return h.Div(titleCellStyle, el("span", titleLabelStyle, label), h.Span(titleValueStyle, value))
	}

	return h.Div(
		shellWrapStyle,
		h.BindAttr("data-theme", theme),
		head.TitleTemplate("%s – GoWebFrameWerks"),
		h.Button(skipLinkStyle, h.Type("button"), h.Click(func() { mainRef.Focus() }), h.T("Skip to content")),
		h.Header(headerStyle,
			h.Div(pageColumn, headerInnerStyle,
				siteLink(rc, "/", brandLinkStyle, h.Aria("label", "GoWebFrameWerks home"),
					sv("svg", "viewBox=0,0,32,32 width=28 height=28 aria-hidden=true", svgDraw(markSVG)...),
					h.T("GoWebFrameWerks"), el("span", versionTagStyle, siteVersion)),
				h.Nav(navLinksStyle, h.Aria("label", "Primary"), navNodes()),
				themeBtn(),
			),
		),
		h.Main(mainStyle, h.ID("main"), h.TabIndex(-1), h.Ref(&mainRef), h.Div(pageColumn, outlet)),
		h.Footer(h.Div(pageColumn,
			h.Div(titleBlockStyle, h.Aria("label", "Title block"),
				cell("Project", h.T("GoWebFrameWerks")),
				cell("Revision", h.T(siteVersion)),
				cell("Licence", h.T("MIT")),
				cell("External Go dependencies", h.T("0")),
				cell("Last navigation", h.BindText(func(t *rx.Track) string {
					if nt := router.LastNavTiming(rc, t); nt.TotalMs > 0 {
						return strconv.FormatFloat(nt.TotalMs, 'f', 1, 64) + " ms"
					}
					return "Not measured yet"
				})),
				h.Div(titleCellStyle, css.Style(titleWideStyle), el("span", titleLabelStyle, "Read more"), h.Span(titleValueStyle, linkRowStyle,
					extLink(docsURL, "Docs"), extLink(repoURL, "GitHub"), scaleLink(ctx, rc, textLinkStyle, "Scaling Workbench"))),
			),
		)),
	)
}

// specSection lays out one spec-sheet row: title and note in the margin
// column, content in the body column.
func specSection(title, note string, body ...h.Item) h.Node {
	return h.Section(specSectionStyle,
		h.Div(el("h2", specTitleStyle, title), el("p", specNoteStyle, note)),
		h.Div(append([]h.Item{colStackStyle, css.Style(css.MinWidth(css.Zero))}, body...)...),
	)
}

func notFoundPage(rc *router.Context) h.Node {
	return h.Div(colStackStyle,
		head.Title("Page not found"),
		el("h1", pageTitleStyle, "There's no page at this address"),
		el("p", leadStyle, "The link may come from an older version of the site. Start from the overview or open the demos."),
		h.Div(rowWrapStyle,
			siteLink(rc, "/", btnPrimaryStyle, h.T("Go to the overview")),
			siteLink(rc, "/demos", btnSecondaryStyle, h.T("Open the demos"))),
	)
}
