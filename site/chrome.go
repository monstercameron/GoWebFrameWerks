package main

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// The site's chrome is made of widgets: the shell, the bar with its mode
// switch, the title block, spec sections and page headers.

var navItems = [][2]string{{"/", "Overview"}, {"/demos", "Demos"}, {"/studio", "Studio"}, {"/benchmarks", "Benchmarks"}, {"/architecture", "Architecture"}}

// newThemeToggle is the light and dark switch. It shares the stored choice
// with theme.js, which applies it before first paint.
func newThemeToggle(ctx context.Context) *widgets.ModeToggle {
	return widgets.NewModeToggle(ctx, widgets.ModeToggleOpts{
		Bar:        true,
		Modes:      []string{"light", "dark"},
		StorageKey: themeStorageKey,
	})
}

func siteLayout(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
	mode := newThemeToggle(ctx)
	theme := mode.Mode()
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) { syncDocumentTheme(theme(t)) })

	links := make([]widgets.NavLink, len(navItems))
	for i, n := range navItems {
		links[i] = widgets.NavLink{ID: n[1], Label: kit.Lit(n[1]), Href: n[0], Current: router.Active(ctx, n[0], n[0] == "/")}
	}
	return widgets.AppShell(ctx, widgets.AppShellOpts{
		Common: kit.Common{Attrs: []h.Item{h.BindAttr("data-theme", theme), head.TitleTemplate("%s – GoWebFrameWerks")}},
		Header: func(ctx context.Context) h.Node {
			return widgets.NavBar(ctx, widgets.NavBarOpts{
				Common:   kit.Common{AriaLabel: kit.Lit("GoWebFrameWerks home")},
				Brand:    kit.Lit("GoWebFrameWerks"),
				Version:  kit.Lit(siteVersion),
				Links:    links,
				Sticky:   true,
				Trailing: mode.Node,
			})
		},
		Main: func(context.Context) h.Node { return outlet },
		Footer: func(ctx context.Context) h.Node {
			return widgets.Container(ctx, widgets.ContainerOpts{Body: func(ctx context.Context) h.Node { return titleBlock(ctx, rc) }})
		},
	})
}

// titleBlock is the footer: project facts, the last navigation time and links.
func titleBlock(ctx context.Context, rc *router.Context) h.Node {
	nav := kit.Fn(func(t *rx.Track) string {
		if nt := rc.NavTiming(t); nt.TotalMs > 0 {
			return strconv.FormatFloat(nt.TotalMs, 'f', 1, 64) + " ms"
		}
		return "Not measured yet"
	})
	return widgets.Footer(ctx, widgets.FooterOpts{
		Cells: []widgets.FooterCell{
			{Label: kit.Lit("Project"), Value: kit.Lit("GoWebFrameWerks")},
			{Label: kit.Lit("Revision"), Value: kit.Lit(siteVersion)},
			{Label: kit.Lit("Licence"), Value: kit.Lit("MIT")},
			{Label: kit.Lit("External Go dependencies"), Value: kit.Lit("0")},
			{Label: kit.Lit("Last navigation"), Value: nav},
			{Label: kit.Lit("Read more"), Wide: true, Links: []widgets.FooterLink{
				{Label: kit.Lit("Docs"), Href: docsURL, External: true, NoMark: true},
				{Label: kit.Lit("GitHub"), Href: repoURL, External: true, NoMark: true},
				{Label: kit.Lit("Restaurant app"), Href: "./restaurant/", External: true, NoMark: true},
				{Label: kit.Lit("Scaling Workbench"), Href: scaleURL, Attrs: scaleAttrs(ctx, rc)},
			}},
		},
	})
}

// specSection lays out one spec-sheet row: title and note in the margin
// column, content in the body column.
func specSection(ctx context.Context, title, note string, body ...h.Node) h.Node {
	return reveal(widgets.SpecSection(ctx, widgets.SpecSectionOpts{Title: kit.Lit(title), Note: kit.Lit(note),
		Body: func(context.Context) h.Node { return h.Fragment(nodeItems(body)...) }}))
}

func nodeItems(nodes []h.Node) []h.Item {
	items := make([]h.Item, len(nodes))
	for i, n := range nodes {
		items[i] = n
	}
	return items
}

// pageHead is the title block at the top of a page.
func pageHead(ctx context.Context, title, lead string, extra ...h.Node) h.Node {
	o := widgets.PageHeaderOpts{Title: kit.Lit(title), Lead: kit.Lit(lead)}
	if len(extra) > 0 {
		o.Trailing = func(context.Context) h.Node { return h.Fragment(nodeItems(extra)...) }
	}
	return h.Fragment(head.Title(title), widgets.PageHeader(ctx, o))
}

// btn is a button that links to a page of the site.
func btn(ctx context.Context, path string, v kit.Variant, label string) h.Node {
	return kit.Button(ctx, kit.ButtonOpts{Label: kit.Lit(label), Href: "#" + path, Variant: v, Flat: true})
}

// textLink is a link inside the site; extLink one that leaves it.
func textLink(ctx context.Context, path, label string) h.Node {
	return kit.Link(ctx, kit.LinkOpts{Inherit: true, Label: kit.Lit(label), Href: path})
}

func extLink(ctx context.Context, href, label string) h.Node {
	return kit.Link(ctx, kit.LinkOpts{Inherit: true, Label: kit.Lit(label), Href: href, External: true, NoMark: true})
}

func notFoundPage(ctx context.Context) h.Node {
	return widgets.Stack(ctx, widgets.StackOpts{Items: []func(context.Context) h.Node{
		func(ctx context.Context) h.Node {
			return h.Fragment(head.Title("Page not found"), widgets.PageHeader(ctx, widgets.PageHeaderOpts{
				Title: kit.Lit("There's no page at this address"),
				Lead:  kit.Lit("The link may come from an older version of the site. Start from the overview or open the demos."),
				Trailing: func(ctx context.Context) h.Node {
					return widgets.Stack(ctx, widgets.StackOpts{Row: true, Wrap: true, Gap: widgets.GapSM, Items: []func(context.Context) h.Node{
						func(ctx context.Context) h.Node { return btn(ctx, "/", kit.Primary, "Go to the overview") },
						func(ctx context.Context) h.Node { return btn(ctx, "/demos", kit.Outline, "Open the demos") },
					}})
				},
			}))
		},
	}})
}

// scaleAttrs are the listeners of the link to the standalone Scaling
// Workbench binary: hovering or focusing prefetches ./scale/scale.wasm, and
// following it hands the origin and theme over.
func scaleAttrs(ctx context.Context, rc *router.Context) []h.Item {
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
	return []h.Item{h.On("mouseenter", prepare), h.On("focus", prepare), h.On("click", record)}
}

// linkRow is a row of links that wraps.
func linkRow(ctx context.Context, links ...h.Node) h.Node {
	items := make([]func(context.Context) h.Node, len(links))
	for i, l := range links {
		l := l
		items[i] = func(context.Context) h.Node { return l }
	}
	return widgets.Stack(ctx, widgets.StackOpts{Row: true, Wrap: true, Gap: widgets.GapLinks, Items: items})
}
