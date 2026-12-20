package main

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

const (
	repoURL         = "https://github.com/monstercameron/GoWebFrameWerks"
	docsURL         = "https://github.com/monstercameron/GoWebFrameWerks/tree/main/docs"
	scaleURL        = "./scale/"
	scaleWasmURL    = "./scale/scale.wasm"
	scaleHandoffKey = "fw:handoff:./scale/"
	themeStorageKey = "gwf.theme"
	installCmd      = "go get github.com/monstercameron/GoWebFrameWerks@latest"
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
// examples/ directory; 12–14 are the feature studio; 15 covers input and gestures.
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
		"A live order book of 1,000 rows with only the visible ones in the DOM, updating single cells, with an isolated error boundary and a portal inspector.",
		"rx.KeyedList virtual.List h.ErrorBoundary h.Portal", "", renderDemo09Grid),
	demo("10", "10-parallel-workers", "Parallel compute on Web Workers", "Web Workers",
		"The same Go binary fans SHA-256 and prime sieves out across workers and compares one worker against N.",
		"parallel.Map parallel.Bytes parallel.Pool", "", renderDemo10Parallel),
	demo("11", "11-notepad-journal", "Notepad journal on IndexedDB", "Notepad journal",
		"A journal in a classic desktop notepad window: IndexedDB with an in-memory fallback, crash-safe drafts, multi-tab sync and an accessible menubar.",
		"idb.OpenWithFallback storage.Draft a11y.Menubar h.Shortcut", "examples/12-notepad-journal", renderDemo11Notepad),
	demo("12", "12-v13-reactive-core", "Undo history, deferred search and optimistic saves", "Reactive core",
		"Readings you can undo with Ctrl+Z and re-sort with FLIP, a server merge with rx.Reconcile, a 4,000-part search that never blocks typing, optimistic saves that roll back, and a report revealed in order.",
		"rx.CommandHistory rx.Reconcile rx.Deferred rx.Optimistic h.OnRightClick h.LongPress a11y.ContextMenu h.OnDblClick h.OnKeyDown h.Shortcut anim.ForFLIP anim.Replay h.OnTransitionEnd", "site/demos_v13_core.go", renderDemo12Core),
	demo("13", "13-v13-a11y-widgets", "Accessible headless widgets", "Accessible widgets",
		"Dialog, drawer, menu, accordion, stepper, chips, tree, tooltip, toast and progress: headless a11y controllers that bring the keyboard and ARIA behaviour, styled here.",
		"a11y.Dialog a11y.Drawer a11y.ToastManager a11y.ChipList h.OnScroll ElRef.SetScrollTop h.OnDragStart h.OnDrop h.OnPaste h.OnCopy anim.Collapse h.OnTransitionEnd", "site/demos_v13_widgets.go", renderDemo13Widgets),
	demo("14", "14-v13-forms-tables-locale", "Typed forms, sortable tables and locales", "Forms, tables, locales",
		"Input modifiers that trim and parse as you type, a sortable paginated table driven by one delegated listener, and a right-to-left locale switch with ICU select and ordinals.",
		"h.BindValueWith h.OnBeforeInput h.OnPaste h.OnKeyDown virtual.TableSort virtual.Paginator h.Delegate h.Shortcut i18n.Select kit.Segmented", "site/demos_v13_platform.go", renderDemo14Platform),
	demo("15", "15-input-and-gestures", "Input and gestures", "Input and gestures",
		"A slider you throw with a drag spring, a grid you zoom with the wheel, files you drop or paste, a text field that survives an IME, and the window and tab events that need no element.",
		"ElRef.SetPointerCapture anim.NewDragSpring h.OnWheel h.OnDrop Event.Files device.FilesFromDropWith h.OnBeforeInput h.OnWindow h.OnDocument", "site/demo_gestures.go", renderDemo15Gestures),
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
		return siteLayout(ctx, rc, pageEnter(notFoundPage(ctx)))
	}))
	mux.Layout(siteLayout, func(r *router.Mux) {
		r.HandleIndex(withPool(entering(homePage)))
		r.Handle("/demos", withPool(entering(demosIndexPage)))
		r.Handle("/demos/{id}", withPool(entering(demoDetailPage)))
		r.Handle("/studio", withPool(entering(studioPage)))
		r.Handle("/benchmarks", withPool(entering(benchmarksPage)))
		r.Handle("/architecture", withPool(entering(architecturePage)))
	})
	opts := []app.Option{
		app.WithBuildHash("v" + siteVersion + "-site"),
		app.WithI18n(i18n.Config{DefaultLocale: "en", Supported: []string{"en", "es", "de", "ar", "ru", "he"}, Bundle: siteI18nBundle}),
		app.WithGlobalCSS(siteGlobals()...),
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
		if dark(t) {
			return "dark"
		}
		return "light"
	}
}

// ---- small builders -------------------------------------------------------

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
