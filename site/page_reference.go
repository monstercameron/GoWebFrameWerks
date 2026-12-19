package main

import (
	"context"
	"math"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// -----------------------------------------------------------------------------
// Demos (#/demos, #/demos/{id}), the 1.3.0 studio (#/studio), benchmarks and
// architecture.
// -----------------------------------------------------------------------------

var (
	pageHeadStyle   = sx("display: flex; flex-direction: column; gap: 1rem; padding-bottom: 2rem")
	playgroundStyle = css.Style(css.DisplayGrid(), css.GridColsTracks(css.PxTrack(232), css.MinMax(css.PxTrack(0), css.Fr(1))),
		sx("gap: 1.5rem clamp(1.5rem, 3vw, 2.5rem); align-items: start"), narrow("grid-template-columns: minmax(0, 1fr)"))
	sheetNavStyle = sx("position: sticky; top: 76px; display: flex; flex-direction: column; border-top: 1px solid var(--fw-fg)",
		narrow("position: static; order: 2; display: grid; grid-template-columns: repeat(auto-fill, minmax(160px, 1fr)); margin-top: 1rem; padding-top: 0.5rem"))
	sheetNavLink = sx("display: flex; gap: 0.6rem; align-items: center; padding: 0.4rem 0.5rem; color: var(--fw-fg-soft); text-decoration: none; font-size: 0.9063rem; border-inline-start: 3px solid transparent",
		hover("background: var(--fw-subtle-hover); color: var(--fw-fg)"),
		attr(`[aria-current="page"]`, "color: var(--fw-fg); font-weight: 600; border-inline-start-color: var(--fw-red); background: var(--fw-surface)"), focusRing)
	sheetNavNum    = sx("color: var(--fw-muted); font-size: 1rem", tNum)
	demoStageStyle = sx("border-top: 1px solid var(--fw-fg); padding-block: 1.25rem; min-width: 0")
	demoHeadStyle  = sx("display: flex; flex-direction: column; gap: 0.75rem; padding-bottom: 0.5rem")
	demoTitleStyle = sx("font-size: clamp(1.875rem, 4vw, 2.75rem); max-width: 30ch", pageTitleStyle)
	exampleOfStyle = sx("font-size: 1.125rem; color: var(--fw-muted)", tNum)
	minZero        = sx("min-width: 0")
	tabListStyle   = sx("display: flex; flex-wrap: wrap; gap: 0.25rem; border-bottom: 1px solid var(--fw-fg)")
	tabStyle       = sx("padding: 0.55rem 0.9rem; background: transparent; border: none; border-bottom: 3px solid transparent; margin-bottom: -1px; color: var(--fw-fg-soft); font-family: var(--fw-font-body); font-size: 0.9375rem; font-weight: 500; cursor: pointer",
		hover("color: var(--fw-fg)"), attr(`[aria-selected="true"]`, "color: var(--fw-fg); border-bottom-color: var(--fw-red)"), focusRing)
	tabPanelStyle = sx("padding-top: 1.5rem; outline: none")

	barRowStyle   = sx("display: flex; align-items: center; gap: 0.6rem; font-size: 0.8125rem")
	barLabelStyle = sx("width: 120px; color: var(--fw-muted)")
	barTrackStyle = sx("position: relative; flex: 1; height: 12px; border-inline-start: 1px solid var(--fw-border-strong)")
	barFillStyle  = sx("height: 100%; width: var(--bar-w, 0%); background: linear-gradient(currentColor, currentColor) center / 100% 2px no-repeat; border-inline-end: 2px solid currentColor")
	barValueStyle = sx("width: 64px; text-align: end; font-size: 0.9375rem", tNum)
	benchRowStyle = sx("display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1.3fr); gap: 0.4rem 1.5rem; padding-block: 0.9rem; border-bottom: 1px solid var(--fw-border)",
		css.Media("(max-width: 760px)", css.GridCols(1)))
	ratioStyle      = sx("font-size: 1.25rem; font-weight: 600", tNum)
	strongStyle     = sx("font-weight: 600")
	exampleNavStyle = sx("", rowBetweenStyle, narrow("flex-direction: column; align-items: flex-start"))
	idCodeStyle     = sx("font-family: var(--fw-font-code); font-size: 0.75rem; color: var(--fw-muted)")
	numCell         = sx("white-space: nowrap", tdStyle, tNum)
	numCellStrong   = sx("white-space: nowrap; font-weight: 600", tdStyle, tNum)
	layerStyle      = sx("display: grid; grid-template-columns: 56px minmax(0, 1fr) minmax(0, 1.4fr); gap: 0.25rem 1.25rem; padding: 0.9rem; background: var(--fw-surface); border: 1px solid var(--fw-border); border-top-width: 0",
		css.Media("(max-width: 760px)", decl("grid-template-columns: 44px minmax(0, 1fr)")...))
	layerNumStyle  = sx("font-size: 1.75rem; font-weight: 600; line-height: 1; color: var(--fw-muted)", tNum)
	layerNoteStyle = sx("margin: 0; font-size: 0.9063rem; color: var(--fw-fg-soft)", css.Media("(max-width: 760px)", decl("grid-column: 2")...))
	ruleHeadCell   = sx("font-weight: 600; text-align: start; width: 30%", tdStyle, stackCell, narrow("width: auto"))
	linkRowStyle   = sx("gap: 1.25rem", rowWrapStyle)
)

func pageHead(title, lead string, extra ...h.Item) h.Node {
	return h.Div(append([]h.Item{pageHeadStyle, head.Title(title), el("h1", pageTitleStyle, title), el("p", leadStyle, lead)}, extra...)...)
}

func demosIndexPage(_ context.Context, rc *router.Context) h.Node {
	return h.Div(
		pageHead("Demos", "Fourteen live examples in graduated order. 01 to 11 port the examples directory; 12 to 14 are the 1.3.0 studio. Each is ordinary Go running in this tab."),
		sheetIndex(rc),
	)
}

func demoDetailPage(ctx context.Context, rc *router.Context) h.Node {
	return renderPlayground(ctx, rc, rc.PeekPathValue("id"))
}

func renderPlayground(ctx context.Context, rc *router.Context, requestedID string) h.Node {
	dm, idx := findDemo(requestedID)
	nav := []h.Item{sheetNavStyle, h.Aria("label", "Examples")}
	for _, it := range demoCatalog {
		cur := ""
		if it.ID == dm.ID {
			cur = "page"
		}
		nav = append(nav, siteLink(rc, "/demos/"+it.ID, sheetNavLink, h.Attr("aria-current", cur), el("span", sheetNavNum, it.Num), h.T(it.Short)))
	}
	chips := []h.Item{rowWrapStyle}
	for _, api := range dm.APIs {
		chips = append(chips, el("span", chipStyle, api))
	}
	n := len(demoCatalog)
	prev, next := demoCatalog[(idx+n-1)%n], demoCatalog[(idx+1)%n]
	src := dm.Source
	if src == "" {
		src = "examples/" + dm.ID
	}
	return h.Div(playgroundStyle,
		head.Title(dm.Num+" "+dm.Title),
		h.Nav(nav...),
		h.Article(colStackStyle, minZero,
			h.Div(demoHeadStyle,
				el("span", exampleOfStyle, "Example "+dm.Num+" of "+strconv.Itoa(n)),
				el("h1", demoTitleStyle, dm.Title),
				el("p", proseStyle, dm.Summary),
				h.Div(chips...),
			),
			h.Div(demoStageStyle, dm.RenderFn(ctx)),
			h.Div(exampleNavStyle,
				siteLink(rc, "/demos/"+prev.ID, textLinkStyle, h.T("Previous: "+prev.Num+" "+prev.Short)),
				extLink(repoURL+"/tree/main/"+src, "Source on GitHub"),
				siteLink(rc, "/demos/"+next.ID, textLinkStyle, h.T("Next: "+next.Num+" "+next.Short)),
			),
		),
	)
}

func studioPage(ctx context.Context, rc *router.Context) h.Node {
	sheets := demoCatalog[11:14]
	items := make([]a11y.TabItem, len(sheets))
	for i, s := range sheets {
		items[i] = a11y.TabItem{ID: s.ID, Label: s.Short}
	}
	tabs := a11y.NewTabs(ctx, a11y.TabsOptions{Items: items})
	list := []h.Item{tabListStyle, tabs.List(), h.Aria("label", "Studio sheets")}
	panels := []h.Item{minZero}
	for i, s := range sheets {
		i := i
		list = append(list, h.Button(tabStyle, h.Type("button"), tabs.Tab(i), h.T(s.Short)))
		// Each sheet mounts on its first visit, then stays alive while hidden.
		panels = append(panels, h.Div(tabs.Panel(i), tabPanelStyle,
			h.ActivityLazy(func(t *rx.Track) bool { return tabs.ActiveIndex(t) == i }, s.RenderFn)))
	}
	return h.Div(
		pageHead("The 1.3.0 studio",
			"Three sheets, one for each area of the release. A sheet mounts the first time you open it and then stays alive, so undo history, form input and table pages are still there when you switch back. That keep-alive is h.Activity.",
			h.Div(siteLink(rc, "/demos/12-v13-reactive-core", textLinkStyle, h.T("Open the sheets one at a time in the demos instead")))),
		h.Div(list...),
		h.Div(panels...),
	)
}

func fmtMs(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) + " ms" }

func fmtRatio(r benchRow) string {
	return strconv.FormatFloat(r.SpeedupVsR, 'f', 2, 64) + "\u00d7"
}

// benchGroup returns the filter label for a scenario category.
func benchGroup(id string) string {
	for _, f := range benchFilters {
		if f[0] == id {
			return f[1]
		}
	}
	return id
}

var benchFilters = [][2]string{{"mount", "Mount and first paint"}, {"update", "Fine-grained updates"}, {"krause", "1,000-row suite"}, {"primitive", "Primitive DOM"}, {"all", "All 23"}}

func benchmarksPage(_ context.Context, _ *router.Context) h.Node {
	filter := rx.New("mount")
	btns := []h.Item{rowWrapStyle, h.Role("group"), h.Aria("label", "Filter scenarios")}
	for _, f := range benchFilters {
		id := f[0]
		btns = append(btns, h.Button(toggleBtnStyle, h.Type("button"),
			h.BindAttr("aria-pressed", func(t *rx.Track) string { return strconv.FormatBool(filter.Get(t) == id) }),
			h.Click(func() { filter.Set(id) }), h.T(f[1])))
	}
	bar := func(label, color string, ms, max float64) h.Node {
		p := ms / max * 100
		return h.Div(barRowStyle, el("span", barLabelStyle, label),
			h.Div(barTrackStyle, css.Style(css.Color(color)), h.Div(barFillStyle, css.BindPercent("--bar-w", func(*rx.Track) float64 { return p }))),
			el("span", barValueStyle, fmtMs(ms)))
	}
	scen := []h.Item{ruleTop}
	matrix := make([]h.Item, 0, len(benchResults))
	for _, r := range benchResults {
		r := r
		group := r.Category
		if r.IsMountSubset {
			group = "mount"
		}
		max := math.Max(0.1, math.Max(r.VanillaMs, math.Max(r.ReactMs, r.FWMs)))
		// All rows render once; the filter only toggles hidden, so switching
		// groups touches one attribute per row.
		scen = append(scen, h.Div(benchRowStyle,
			h.HiddenIf(func(t *rx.Track) bool {
				f := filter.Get(t)
				return !(f == "all" || (f == "mount" && r.IsMountSubset) || (f != "mount" && r.Category == f))
			}),
			h.Div(colTightStyle, el("span", strongStyle, r.Label), el("code", idCodeStyle, r.ID), el("span", ratioStyle, fmtRatio(r)+" vs React")),
			h.Div(colTightStyle, bar("Vanilla JS", tokMuted, r.VanillaMs, max), bar("React 19", tokBlue, r.ReactMs, max), bar("GoWebFrameWerks", tokRed, r.FWMs, max)),
		))
		matrix = append(matrix, h.Tr(el("td", nowrapCell, r.Label), el("td", nowrapCell, benchGroup(group)), el("td", numCell, fmtMs(r.VanillaMs)), el("td", numCell, fmtMs(r.ReactMs)),
			el("td", numCellStrong, fmtMs(r.FWMs)), el("td", numCell, fmtMs(r.FWP95Ms)), el("td", numCell, fmtRatio(r)), el("td", numCell, strconv.Itoa(r.DomNodes))))
	}
	simd := make([]h.Item, 0, len(simdBenchResults))
	for _, s := range simdBenchResults {
		simd = append(simd, h.Tr(h.Td(tdStyle, el("code", codeNameStyle, s.Kernel)), el("td", numCell, s.InputSize), el("td", numCell, s.ScalarNs),
			el("td", numCell, s.NeonNs), el("td", numCell, s.Throughput), el("td", numCellStrong, s.Speedup)))
	}
	return h.Div(pageStackXL,
		pageHead("Benchmarks",
			"Twenty-three scenarios in headless Chromium against vanilla JS, the physical ceiling, and React 19.2.4 with React.memo. Every scenario checks that all three produce the same DOM. We lead with first paint, where we are level with React rather than ahead.",
			el("p", mutedStyle, benchRun)),
		specSection("By scenario", "Lines are drawn to scale within each scenario. Shorter is faster.", h.Div(btns...), h.Div(scen...)),
		specSection("Full matrix", "All 23 scenarios: median of 15 iterations after 5 warm-ups, plus our p95.",
			table([]string{"Scenario", "Group", "Vanilla", "React 19", "GoWebFrameWerks", "Ours p95", "vs React", "DOM nodes"}, matrix...)),
		specSection("Native SIMD", "Measured natively on go1.27.3 windows/arm64 and kept apart from the browser numbers. Zero allocations per operation.",
			table([]string{"Kernel", "Input", "Scalar", "ARM64 NEON", "Throughput", "Speed-up"}, simd...)),
	)
}

const archLayers = `5|Tooling and agents|cmd/fw, devtools, testkit|Dev server with hot reload, MCP server, size budgets, a headless full-stack test harness and leak checks.
4|Platform suites|rpc, parallel, anim, virtual, validate, i18n, web/*|Typed RPC, Web Worker pools, springs and FLIP, virtual lists, IndexedDB and storage.
3|App and delivery|app, router, head, a11y, flags|Streaming SSR, HTTP/2 and HTTP/3 delivery, the router, hydration and CSP nonces.
2|UI and styling|h, css, css/tw, sanitize|Typed HTML and SVG builders, the seven-layer typed CSS engine and sanitisers.
1|Reactive core|rx, internal/view, fwerr|Signals, memos, keyed lists, selectors, the owner tree and stable FW error codes.
0|Browser bridge|window.__FW_DOM__, syscall/js|A Strict-CSP command buffer of template bulk mounts and typed-array ops, with a pure-Go fallback.`

const archRules = `Strict CSP by construction|No eval, no new Function, per-request nonces for SSR, and reactive styles set through CSS variables rather than inline style attributes. This site's HTML has no inline script or style.
Sanitised by default|URLs with javascript:, vbscript: or unsafe data: schemes are blocked, on* and srcdoc attributes are dropped, and raw HTML needs a typed SafeHTML value.
Escaped boot payloads|SSR boot data escapes <, >, &, U+2028 and U+2029. CSS values reject semicolons, braces, </style and url( with byte checks, not regular expressions.
Reads|x.Get(t) reads and subscribes; x.Peek() reads without subscribing. Is…, Has… and Can… take the track first and return bool.
Parameter order|ctx, t, subject, values, callbacks, opts. Pass a tracked read as a method value: h.If(q.IsLoading, spinner).
Bound arguments|Bind one argument with rx.At(tree.IsExpanded, id). Project one field with rx.View(item.Get, fn).
Widget parts|Named for the part alone: menu.Trigger(), tabs.Panel(i).
No global mutable state|Each app and each SSR request owns its reactive runtime, router, RPC cache and CSS sink, so concurrent renders never share state.`

func architecturePage(ctx context.Context, rc *router.Context) h.Node {
	layers := []h.Item{ruleTop}
	for _, ln := range splitLines(archLayers) {
		f := splitBar(ln)
		layers = append(layers, h.Div(layerStyle, el("span", layerNumStyle, f[0]),
			h.Div(colTightStyle, el("strong", strongStyle, f[1]), el("code", idCodeStyle, f[2])),
			el("p", layerNoteStyle, f[3])))
	}
	var rules []h.Item
	for _, ln := range splitLines(archRules) {
		f := splitBar(ln)
		rules = append(rules, h.Tr(stackRow, h.Th(ruleHeadCell, h.Attr("scope", "row"), h.T(f[0])), el("td", softCell, f[1])))
	}
	return h.Div(pageStackXL,
		pageHead("Architecture", "An acyclic stack of packages with no third-party requirements in the root go.mod. Client packages avoid reflect, regexp, fmt and net/http so the WebAssembly stays lean."),
		specSection("Package layers", "Each layer imports only the layers below it.", h.Div(layers...)),
		specSection("Rules", "Defaults you get without configuring anything, and the naming scheme for the API.", h.Div(tableWrapStyle, h.Table(tableStyle, h.Tbody(rules...)))),
		specSection("Split binaries", "Large apps can ship features as separate WebAssembly binaries.",
			el("p", proseStyle, "The Scaling Workbench is its own binary at ./scale/. It runs 100,000 rows through off-thread workers, shows the Go heap and Wasm memory live, and hosts a canvas widget, without adding a byte to this site. Hovering the link prefetches it."),
			h.Div(scaleLink(ctx, rc, btnSecondaryStyle, "Open the Scaling Workbench"))),
		specSection("Documentation", "Guides, the specification and the error code registry.",
			h.Div(linkRowStyle,
				extLink(docsURL, "Documentation"),
				extLink(repoURL+"/blob/main/spec.md", "Specification"),
				extLink(repoURL+"/blob/main/docs/error-codes.md", "Error codes"),
				extLink(repoURL+"/blob/main/llms.txt", "llms.txt"),
				extLink(repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
				extLink(repoURL+"/blob/main/CHANGELOG.md", "Changelog"))),
	)
}
