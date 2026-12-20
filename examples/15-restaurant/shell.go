package restaurant

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// toastLift raises the toast region above the phone's bottom bar.
var toastLift = css.Style(css.Media(phoneQuery, css.Decls("--fw-inset-toast: calc(64px + env(safe-area-inset-bottom))")))

var (
	shellGrid     = css.Style(css.Decls("display: grid; grid-template-columns: 76px minmax(0, 1fr); grid-template-rows: 68px minmax(0, 1fr); grid-template-areas: 'top top' 'rail main'; min-height: 100vh"), css.Media(phoneQuery, css.Decls("grid-template-columns: minmax(0, 1fr); grid-template-rows: 56px minmax(0, 1fr) 64px; grid-template-areas: 'top' 'main' 'rail'")))
	topBar        = css.Style(css.Decls("grid-area: top; display: flex; align-items: center; gap: var(--s3); padding: 0 var(--s4); background: var(--surface); border-block-end: 1px solid var(--line); position: sticky; top: 0; z-index: 20"), css.Media(phoneQuery, css.Decls("padding: 0 var(--s2); gap: var(--s1)")), noPrint)
	brand         = css.Style(css.Decls("display: flex; align-items: center; gap: var(--s2); font-family: var(--font-display); font-size: 22px; font-weight: 700; letter-spacing: 0.02em; text-decoration: none; color: var(--ink)"), focusRing)
	brandWord     = css.Style(css.Media(phoneQuery, css.Decls("display: none")))
	brandMark     = css.Style(css.Decls("width: 30px; height: 30px; border-radius: 9px; background: var(--ink); color: var(--surface); display: grid; place-items: center; font-size: 18px"))
	brandSub      = css.Style(css.Decls("font-family: var(--font-ui); font-size: 12px; font-weight: 600; color: var(--ink-3); letter-spacing: 0; display: block; margin-top: -4px"), css.Media(phoneQuery, css.Decls("display: none")))
	clockBox      = css.Style(css.Decls("white-space: nowrap; font-family: var(--font-display); font-size: 22px; font-weight: 600; padding: 0 var(--s3); min-width: 76px; text-align: center"), css.Media(phoneQuery, css.Decls("font-size: 18px; padding: 0 var(--s1); min-width: 0")))
	railNav       = css.Style(css.Decls("grid-area: rail; display: flex; flex-direction: column; gap: var(--s1); padding: var(--s2); background: var(--surface); border-inline-end: 1px solid var(--line); position: sticky; top: 68px; height: calc(100vh - 68px); overflow-y: auto"), css.Media(phoneQuery, css.Decls("flex-direction: row; position: fixed; inset-inline: 0; bottom: 0; top: auto; height: calc(64px + env(safe-area-inset-bottom)); z-index: 20; border-inline-end: 0; border-block-start: 1px solid var(--line); justify-content: space-around; padding: 4px; padding-bottom: env(safe-area-inset-bottom)")), noPrint)
	railLink      = css.Style(tintOnHover, css.Decls("position: relative; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 2px; min-height: 58px; border-radius: var(--r2); color: var(--ink-2); font-size: 11.5px; font-weight: 600; text-decoration: none; text-align: center"), css.Hover(css.Decls("background: var(--surface-3); color: var(--ink)")), focusRing, css.AttrSel(selCurrent, css.Decls("background: var(--accent-tint); color: var(--accent)")), css.Media(phoneQuery, css.Decls("flex: 1; min-height: 52px")))
	railHidePhone = css.Style(css.Media(phoneQuery, css.Decls("display: none")))
	lockBadge     = css.Style(css.Decls("position: absolute; top: 4px; inset-inline-end: 8px; color: var(--ink-3)"))
	mainArea      = css.Style(css.Decls("grid-area: main; min-width: 0; padding: var(--s4) var(--s5) var(--s6); outline: none"), css.Media(phoneQuery, css.Decls("padding: var(--s3) var(--s3) calc(64px + env(safe-area-inset-bottom) + var(--s5))")))
	skipLink      = css.Style(css.Decls("position: absolute; inset-inline-start: var(--s3); top: -80px; z-index: 100; background: var(--ink); color: var(--surface); padding: var(--s3) var(--s4); border-radius: var(--r2); font-weight: 700; text-decoration: none"), css.FocusVisible(css.Decls("top: var(--s2)")))
	simChip       = css.Style(css.Decls("white-space: nowrap; flex: none; text-decoration: none; display: inline-flex; align-items: center; gap: 8px; min-height: 36px; padding: 0 var(--s3); border-radius: 999px; background: var(--surface-3); color: var(--ink); font-size: 13px; font-weight: 700; text-decoration: none"), focusRing, css.Media(phoneQuery, css.Decls("display: none")))
	liveDot       = css.Style(css.Decls("width: 9px; height: 9px; border-radius: 50%; background: var(--ok); position: relative"))
	pulseA        = css.Style(css.Decls("animation: rest-pulse-a 1s ease-out"), css.Media(reducedQuery, css.Decls("animation: none")))
	pageTitle     = css.Style(css.Decls("font-family: var(--font-display); font-size: 30px; font-weight: 700; line-height: 1.1; letter-spacing: 0.005em"), css.Media(phoneQuery, css.Decls("font-size: 24px")))
	pageHead      = css.Style(css.Decls("display: flex; flex-wrap: wrap; align-items: center; gap: var(--s3); margin-bottom: var(--s4)"))
)

type navItem struct {
	key, href, icon string
	manager, phone  bool
}

var navItems = []navItem{
	{"nav.floor", "/floor", "floor", false, true},
	{"nav.kitchen", "/kds/kitchen", "kitchen", false, true},
	{"nav.bar", "/kds/bar", "bar", false, true},
	{"nav.reports", "/reports", "reports", true, true},
	{"nav.history", "/history", "history", true, false},
	{"nav.sim", "/sim", "sim", false, true},
	{"nav.settings", "/settings", "settings", true, true},
}

// tr is the reactive translation of a message key.
func tr(ctx context.Context, key string, args ...i18n.Arg) h.Node {
	return h.Text(i18n.BindT(ctx, key, args...))
}

// shellLayout is the frame every screen renders inside: top bar, destination
// rail (a bottom bar on a phone), the main landmark and the toast region.
func shellLayout(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
	st := useStore(ctx)
	i18n.SyncDocumentLang(ctx)
	rx.Effect(ctx, func(context.Context, *rx.Track) {
		st.Start()
	})
	// i18n.SetLocale does not persist the choice (see the framework notes), so the
	// app remembers it and re-applies it at start. The cookie lets the server
	// negotiate the same language on the next page load.
	rx.WatchSync(ctx, func(t *rx.Track) {
		if l := st.LocaleSig.Get(t); l != "" && l != i18n.Locale(ctx)(rx.Untracked()) {
			i18n.SetLocale(ctx, l)
			setLocaleCookie(l)
		}
	})
	dark := observers.PrefersDark(ctx)
	rx.WatchSync(ctx, func(t *rx.Track) {
		eff := st.ThemePref.Get(t)
		if eff == "system" {
			eff = "light"
			if dark(t) {
				eff = "dark"
			}
		}
		setDocTheme(eff)
	})
	rx.Effect(ctx, func(context.Context, *rx.Track) {
		if rc.PeekQuery("denied") == "1" {
			st.Toasts.Push(a11y.ToastItem{Title: i18n.T(ctx, "denied.title"), Message: i18n.T(ctx, "denied.body"), Level: a11y.ToastWarning, Duration: 7e9})
		}
	})

	toaster := widgets.NewToaster(ctx, widgets.ToasterOpts{Manager: st.Toasts, ItemAttrs: testID("toast"), Position: widgets.ToastBottomEnd, Common: kit.Common{Attrs: []h.Item{toastLift}}})
	mainRef := &h.ElRef{}
	nav := make([]h.Item, 0, len(navItems))
	for _, n := range navItems {
		n := n
		isActive := router.Active(ctx, n.href, false)
		items := []h.Item{railLink, h.Attr("data-testid", "nav-"+n.key[4:]),
			h.BindAttr("aria-current", func(t *rx.Track) string {
				if isActive(t) {
					return "page"
				}
				return "false"
			}),
			icon(n.icon), h.Span(h.Text(i18n.BindT(ctx, n.key)))}
		if !n.phone {
			items = append(items, railHidePhone)
		}
		if n.manager {
			items = append(items, h.If(func(t *rx.Track) bool { return !st.Can(t, pos.Manager) }, func(context.Context) h.Node {
				return h.Span(lockBadge, h.Aria("hidden", "true"), icon("lock", icon12))
			}))
		}
		nav = append(nav, router.Link(n.href, items...))
	}

	clock := i18n.BindDateTime(ctx, func(t *rx.Track) time.Time { return time.Unix(st.Clock.Get(t), 0).UTC() },
		intl.DateTimeOptions{TimeStyle: "short", TimeZone: "UTC"})
	return h.Div(pageReset, h.TestID("app"),
		head.BindTitle(i18n.BindT(ctx, "app.title")),
		shellShortcuts(ctx, st, rc),
		// A tab in the background pauses the evening: the clock and the
		// simulation hold until it is shown again.
		h.OnDocument("visibilitychange", func(h.Event) { st.Hidden.Set(docHidden()) }),
		h.A(skipLink, h.Href("#main"), h.OnClick(func(e h.Event) { e.PreventDefault(); mainRef.Focus() }), tr(ctx, "skip")),
		h.Div(shellGrid,
			h.Header(topBar,
				router.Link("/floor", brand, h.BindAttr("aria-label", func(t *rx.Track) string { return "Brasa " + tt(ctx, t, "app.name") }),
					h.Span(brandMark, h.Aria("hidden", "true"), icon("flame")),
					h.Span(brandWord, h.T("Brasa"), h.Span(brandSub, tr(ctx, "app.name")))),
				h.Div(spacer),
				simStatus(ctx, st),
				h.Div(clockBox, h.TestID("clock"), h.BindAttr("aria-label", i18n.BindT(ctx, "clock.sim")), h.BindAttr("title", i18n.BindT(ctx, "clock.sim")), h.Role("timer"), h.TestID("clock"), h.Text(clock)),
				undoRedo(ctx, st),
				iconButton(ctx, "shortcuts-top", "keyboard", msg("shortcuts.open"), st.Shortcuts.Show, nil),
				roleMenu(ctx, st), themeMenu(ctx, st), langMenu(ctx, st),
			),
			h.Nav(railNav, h.BindAttr("aria-label", i18n.BindT(ctx, "nav.main")), h.Fragment(nav...)),
			h.Main(mainArea, h.ID("main"), h.TabIndex(-1), h.Ref(mainRef), anim.Replay(rc.Path, enterPage), outlet),
		),
		toaster.Node(ctx), shortcutSheet(ctx, st),
	)
}

func simStatus(ctx context.Context, st *Store) h.Node {
	return router.Link("/sim", simChip, h.Aria("live", "off"),
		h.Span(liveDot, h.Aria("hidden", "true"),
			h.If(st.Running.Get, func(context.Context) h.Node {
				return h.Span(pulseDot, pulseA)
			})),
		h.Text(func(t *rx.Track) string {
			if st.Running.Get(t) {
				return tt(ctx, t, "sim.live", i18n.Int("speed", st.Speed.Get(t)))
			}
			if st.Following.Get(t) {
				return tt(ctx, t, "sim.following_short")
			}
			return tt(ctx, t, "sim.paused")
		}))
}

func undoRedo(ctx context.Context, st *Store) h.Node {
	return h.Div(rowFlex, gapTight, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "action.undo")),
		iconButton(ctx, "undo", "undo", msg("action.undo"), st.Undo, rx.Not(st.History.CanUndo)),
		iconButton(ctx, "redo", "redo", msg("action.redo"), st.Redo, rx.Not(st.History.CanRedo)))
}

// menuButton is a library menu whose button shows a domain icon. Its label is
// hidden on a tablet and below, where only the icon stays.
func menuButton(ctx context.Context, id, iconName string, name, label kit.Text, entries []widgets.MenuEntry, iconOnly bool) h.Node {
	return widgets.Menu(ctx, widgets.MenuOpts{
		Common: kit.Common{AriaLabel: name, Attrs: testID(id)},
		Label:  label, Leading: glyph(iconName), IconOnly: iconOnly, Variant: kit.Ghost, NoCaret: true,
		Items: entries})
}

func roleMenu(ctx context.Context, st *Store) h.Node {
	entries := make([]widgets.MenuEntry, 0, 3)
	for _, r := range []pos.Role{pos.Server, pos.Bartender, pos.Manager} {
		r := r
		entries = append(entries, widgets.MenuEntry{ID: "role-" + string(r), Label: msg("role." + string(r)),
			Checked: rx.Eq(st.CurrentRole, r), Radio: true,
			OnSelect: func() {
				st.RoleSig.Set(string(r))
				a11y.Announce(ctx, i18n.T(ctx, "role.label")+": "+i18n.T(ctx, "role."+string(r)), a11y.Polite)
			}})
	}
	return menuButton(ctx, "role-menu", "user", msg("role.label"), live(func(t *rx.Track) string { return tt(ctx, t, "role."+st.RoleSig.Get(t)) }), entries, false)
}

func themeMenu(ctx context.Context, st *Store) h.Node {
	entries := make([]widgets.MenuEntry, 0, 4)
	for _, k := range []string{"light", "dark", "contrast", "system"} {
		k := k
		entries = append(entries, widgets.MenuEntry{ID: "theme-" + k, Label: msg("theme." + k),
			Checked: rx.Eq(st.ThemePref.Get, k), Radio: true, OnSelect: func() { st.ThemePref.Set(k) }})
	}
	return menuButton(ctx, "theme-menu", "sun", msg("theme.label"), live(func(t *rx.Track) string { return tt(ctx, t, "theme."+st.ThemePref.Get(t)) }), entries, true)
}

func langMenu(ctx context.Context, st *Store) h.Node {
	entries := make([]widgets.MenuEntry, 0, len(Locales))
	for _, l := range Locales {
		l := l
		entries = append(entries, widgets.MenuEntry{ID: "lang-" + l, Label: kit.Lit(LocaleNames[l]),
			Checked: rx.Eq(i18n.Locale(ctx), l), Radio: true, OnSelect: func() { st.LocaleSig.Set(l) }})
	}
	return menuButton(ctx, "lang-menu", "globe", msg("lang.label"), live(func(t *rx.Track) string { return LocaleNames[i18n.Locale(ctx)(t)] }), entries, true)
}

// pageHeader renders the screen title row.
func pageHeader(ctx context.Context, titleKey string, actions ...h.Item) h.Node {
	return h.Div(pageHead, h.H1(pageTitle, tr(ctx, titleKey)), h.Div(spacer), h.Div(wrapRow, h.Fragment(actions...)))
}

func notFoundPage(ctx context.Context, _ *router.Context) h.Node {
	return shellLayout(ctx, router.From(ctx), emptyState(ctx, "alert", "notfound.title", "notfound.body",
		widgets.Action{ID: "to-floor", Label: msg("notfound.cta"), Href: "/floor", Attrs: testID("notfound-cta")}))
}

// emptyState is the library's empty state with one of the domain icons.
func emptyState(ctx context.Context, iconName, titleKey, textKey string, actions ...widgets.Action) h.Node {
	return widgets.EmptyState(ctx, widgets.EmptyOpts{Leading: glyph(iconName), Title: msg(titleKey), Text: msg(textKey), Actions: actions, Bordered: true, HeadingLevel: 1})
}

var _ = strconv.Itoa

// tt resolves a message inside a reactive read, so the text follows the
// language the moment it changes (i18n.T reads the locale untracked).
func tt(ctx context.Context, t *rx.Track, key string, args ...i18n.Arg) string {
	return i18n.BindT(ctx, key, args...)(t)
}

// tp resolves a plural message inside a reactive read.
func tp(ctx context.Context, t *rx.Track, key string, n float64) string {
	return i18n.BindPlural(ctx, key, func(*rx.Track) float64 { return n })(t)
}
