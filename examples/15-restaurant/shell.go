package restaurant

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

var (
	shellGrid = sx("display: grid; grid-template-columns: 76px minmax(0, 1fr); grid-template-rows: 60px minmax(0, 1fr); grid-template-areas: 'top top' 'rail main'; min-height: 100vh",
		phone("grid-template-columns: minmax(0, 1fr); grid-template-rows: 56px minmax(0, 1fr) 64px; grid-template-areas: 'top' 'main' 'rail'"))
	topBar = sx("grid-area: top; display: flex; align-items: center; gap: var(--s3); padding: 0 var(--s4); background: var(--surface); border-block-end: 1px solid var(--line); position: sticky; top: 0; z-index: 20",
		phone("padding: 0 var(--s2); gap: var(--s1)"), noPrint)
	brand     = sx("display: flex; align-items: center; gap: var(--s2); font-family: var(--font-display); font-size: 22px; font-weight: 700; letter-spacing: 0.02em; text-decoration: none; color: var(--ink)", focusRing)
	brandWord = sx("", phone("display: none"))
	brandMark = sx("width: 30px; height: 30px; border-radius: 9px; background: var(--ink); color: var(--surface); display: grid; place-items: center; font-size: 18px")
	brandSub  = sx("font-family: var(--font-ui); font-size: 12px; font-weight: 600; color: var(--ink-3); letter-spacing: 0; display: block; margin-top: -4px", phone("display: none"))
	clockBox  = sx("white-space: nowrap; font-family: var(--font-display); font-size: 22px; font-weight: 600; padding: 0 var(--s3); min-width: 76px; text-align: center", phone("font-size: 18px; padding: 0 var(--s1); min-width: 0"))
	railNav   = sx("grid-area: rail; display: flex; flex-direction: column; gap: var(--s1); padding: var(--s2); background: var(--surface); border-inline-end: 1px solid var(--line); position: sticky; top: 60px; height: calc(100vh - 60px); overflow-y: auto",
		phone("flex-direction: row; position: fixed; inset-inline: 0; bottom: 0; top: auto; height: calc(64px + env(safe-area-inset-bottom)); z-index: 20; border-inline-end: 0; border-block-start: 1px solid var(--line); justify-content: space-around; padding: 4px; padding-bottom: env(safe-area-inset-bottom)"), noPrint)
	railLink = sx("position: relative; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 2px; min-height: 58px; border-radius: var(--r2); color: var(--ink-2); font-size: 11.5px; font-weight: 600; text-decoration: none; text-align: center",
		hover("background: var(--surface-3); color: var(--ink)"), focusRing,
		ariaCurrent("background: var(--accent-tint); color: var(--accent)"),
		phone("flex: 1; min-height: 52px"))
	railHidePhone = sx("", phone("display: none"))
	lockBadge     = sx("position: absolute; top: 4px; inset-inline-end: 8px; color: var(--ink-3)")
	mainArea      = sx("grid-area: main; min-width: 0; padding: var(--s4) var(--s5) var(--s6); outline: none", phone("padding: var(--s3) var(--s3) calc(64px + env(safe-area-inset-bottom) + var(--s5))"))
	skipLink      = sx("position: absolute; inset-inline-start: var(--s3); top: -80px; z-index: 100; background: var(--ink); color: var(--surface); padding: var(--s3) var(--s4); border-radius: var(--r2); font-weight: 700; text-decoration: none", focusRule("top: var(--s2)"))
	menuWrap      = sx("position: relative; display: inline-flex")
	menuPanel     = sx("position: absolute; top: calc(100% + 6px); inset-inline-end: 0; z-index: 40; min-width: 200px; margin: 0; padding: var(--s1); list-style: none; background: var(--surface); border: 1px solid var(--line-strong); border-radius: var(--r2); box-shadow: var(--shadow-2)")
	simChip       = sx("white-space: nowrap; flex: none; text-decoration: none; display: inline-flex; align-items: center; gap: 8px; min-height: 36px; padding: 0 var(--s3); border-radius: 999px; background: var(--surface-3); color: var(--ink); font-size: 13px; font-weight: 700; text-decoration: none", focusRing, phone("display: none"))
	liveDot       = sx("width: 9px; height: 9px; border-radius: 50%; background: var(--ok); position: relative")
	pulseA        = sx("animation: rest-pulse-a 1s ease-out", reduced("animation: none"))
	pulseB        = sx("animation: rest-pulse-b 1s ease-out", reduced("animation: none"))
	toastRegion   = sx("position: fixed; inset-inline-end: var(--s4); bottom: var(--s4); z-index: 80; display: flex; flex-direction: column; gap: var(--s2); width: min(380px, calc(100vw - 32px)); pointer-events: none", phone("bottom: 76px"))
	toastCard     = sx("font-family: var(--font-ui); pointer-events: auto; display: flex; gap: var(--s3); align-items: flex-start; padding: var(--s3) var(--s4); background: var(--ink); color: var(--surface); border-radius: var(--r2); box-shadow: var(--shadow-2); border-inline-start: 6px solid var(--ok)")
	toastErr      = sx("border-inline-start-color: var(--danger)")
	pageTitle     = sx("font-family: var(--font-display); font-size: 30px; font-weight: 700; line-height: 1.1; letter-spacing: 0.005em", phone("font-size: 24px"))
	pageHead      = sx("display: flex; flex-wrap: wrap; align-items: center; gap: var(--s3); margin-bottom: var(--s4)")
	emptyBox      = sx("display: flex; flex-direction: column; align-items: center; gap: var(--s3); text-align: center; padding: var(--s6) var(--s4); color: var(--ink-2); border: 2px dashed var(--line-strong); border-radius: var(--r3); background: var(--surface-2)")
)

func focusRule(d string) css.Rule { return css.FocusVisible(decl(d)...) }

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
		raf := graphics.NewRAF()
		raf.Subscribe(func(dt float64) bool { st.Perf.frame(dt); return true })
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
				return h.Span(lockBadge, h.Aria("hidden", "true"), icon("lock", sx("width: 12px; height: 12px")))
			}))
		}
		nav = append(nav, router.Link(n.href, items...))
	}

	clock := i18n.BindDateTime(ctx, func(t *rx.Track) time.Time { return time.Unix(st.Clock.Get(t), 0).UTC() },
		intl.DateTimeOptions{TimeStyle: "short", TimeZone: "UTC"})
	return h.Div(pageReset, h.TestID("app"),
		head.BindTitle(i18n.BindT(ctx, "app.title")),
		h.Shortcut("Mod+Z", func(h.Event) { st.Undo() }),
		h.Shortcut("Mod+Shift+Z", func(h.Event) { st.Redo() }),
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
				roleMenu(ctx, st), themeMenu(ctx, st), langMenu(ctx, st),
			),
			h.Nav(railNav, h.BindAttr("aria-label", i18n.BindT(ctx, "nav.main")), h.Fragment(nav...)),
			h.Main(mainArea, h.ID("main"), h.TabIndex(-1), h.Ref(mainRef), outlet),
		),
		h.Portal("#modal-root", func(context.Context) h.Node { return toastHost(ctx, st) }),
	)
}

func simStatus(ctx context.Context, st *Store) h.Node {
	return router.Link("/sim", simChip, h.Aria("live", "off"),
		h.Span(liveDot, h.Aria("hidden", "true"),
			h.If(func(t *rx.Track) bool { return st.Running.Get(t) }, func(context.Context) h.Node {
				return h.Span(sx("position: absolute; inset: 0; border-radius: 50%; background: var(--ok)"), pulseA)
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
	return h.Div(rowFlex, sx("gap: 2px"), h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "action.undo")),
		h.Button(btnGhost, btnIcon, h.Type("button"), h.TestID("undo"), icon("undo"), h.BindAttr("aria-label", i18n.BindT(ctx, "action.undo")),
			h.BindAttr("title", i18n.BindT(ctx, "action.undo")),
			h.DisabledIf(func(t *rx.Track) bool { return !st.History.CanUndo(t) }), h.Click(st.Undo)),
		h.Button(btnGhost, btnIcon, h.Type("button"), h.TestID("redo"), icon("redo"), h.BindAttr("aria-label", i18n.BindT(ctx, "action.redo")),
			h.BindAttr("title", i18n.BindT(ctx, "action.redo")),
			h.DisabledIf(func(t *rx.Track) bool { return !st.History.CanRedo(t) }), h.Click(st.Redo)))
}

// dropdown is an icon-and-label button that opens an a11y.Menu. The items are
// rebuilt when the language changes because menu labels are plain strings.
func dropdown(ctx context.Context, testID, iconName string, label rx.Getter[string], items func() []a11y.MenuItem) h.Node {
	return h.Key(i18n.Locale(ctx), func(ctx context.Context, _ string) h.Node {
		m := a11y.NewMenu(ctx, a11y.MenuOptions{Items: items(), PanelAttrs: []h.Item{menuPanel}})
		return h.Div(menuWrap,
			h.Button(btnGhost, h.Type("button"), m.Trigger(), h.TestID(testID), icon(iconName), h.Span(sx("font-size: 13px; white-space: nowrap", tablet("display: none")), h.Text(label)),
				h.Attr("aria-label", label(rx.Untracked()))),
			m.Panel(nil))
	})
}

func roleMenu(ctx context.Context, st *Store) h.Node {
	label := func(t *rx.Track) string { return tt(ctx, t, "role."+st.RoleSig.Get(t)) }
	return dropdown(ctx, "role-menu", "user", label, func() []a11y.MenuItem {
		items := make([]a11y.MenuItem, 0, 3)
		for _, r := range []pos.Role{pos.Server, pos.Bartender, pos.Manager} {
			r := r
			items = append(items, a11y.MenuItem{ID: "role-" + string(r), Label: i18n.T(ctx, "role."+string(r)),
				CheckedFn: func(t *rx.Track) bool { return st.CurrentRole(t) == r },
				OnSelect: func() {
					st.RoleSig.Set(string(r))
					a11y.Announce(ctx, i18n.T(ctx, "role.label")+": "+i18n.T(ctx, "role."+string(r)), a11y.Polite)
				}})
		}
		return items
	})
}

func themeMenu(ctx context.Context, st *Store) h.Node {
	label := func(t *rx.Track) string { return tt(ctx, t, "theme."+st.ThemePref.Get(t)) }
	return dropdown(ctx, "theme-menu", "sun", label, func() []a11y.MenuItem {
		var items []a11y.MenuItem
		for _, k := range []string{"light", "dark", "system"} {
			k := k
			items = append(items, a11y.MenuItem{ID: "theme-" + k, Label: i18n.T(ctx, "theme."+k),
				CheckedFn: func(t *rx.Track) bool { return st.ThemePref.Get(t) == k }, OnSelect: func() { st.ThemePref.Set(k) }})
		}
		return items
	})
}

func langMenu(ctx context.Context, st *Store) h.Node {
	label := func(t *rx.Track) string { return LocaleNames[i18n.Locale(ctx)(t)] }
	return dropdown(ctx, "lang-menu", "globe", label, func() []a11y.MenuItem {
		var items []a11y.MenuItem
		for _, l := range Locales {
			l := l
			items = append(items, a11y.MenuItem{ID: "lang-" + l, Label: LocaleNames[l],
				CheckedFn: func(t *rx.Track) bool { return i18n.Locale(ctx)(t) == l }, OnSelect: func() { st.LocaleSig.Set(l) }})
		}
		return items
	})
}

// toastHost renders the live toast stack with enter and exit motion.
func toastHost(ctx context.Context, st *Store) h.Node {
	return h.Div(toastRegion, st.Toasts.Region(), h.BindAttr("aria-label", i18n.BindT(ctx, "toast.region")),
		h.ForValues(st.Toasts.Items, func(_ context.Context, it a11y.ToastItem) h.Node {
			cls := toastCard
			return h.Div(cls, h.TestID("toast"), h.If(func(*rx.Track) bool { return it.Level == a11y.ToastError }, func(context.Context) h.Node { return h.Span(toastErr, srOnly) }),
				st.Toasts.Toast(it),
				h.Div(sx("flex: 1; min-width: 0"), h.Div(strong, h.T(it.Title)), h.Div(sx("font-size: 13.5px; opacity: 0.92"), h.T(it.Message))),
				h.Button(btnGhost, btnSmall, sx("color: inherit; min-width: 36px; padding: 0"), h.Type("button"), h.BindAttr("aria-label", i18n.BindT(ctx, "action.close")),
					icon("x"), h.Click(func() { st.Toasts.Dismiss(it.ID) })))
		}))
}

// pageHeader renders the screen title row.
func pageHeader(ctx context.Context, titleKey string, actions ...h.Item) h.Node {
	return h.Div(pageHead, h.H1(pageTitle, tr(ctx, titleKey)), h.Div(spacer), h.Div(wrapRow, h.Fragment(actions...)))
}

func notFoundPage(ctx context.Context, _ *router.Context) h.Node {
	return shellLayout(ctx, router.From(ctx), h.Div(emptyBox, icon("alert", sx("width: 40px; height: 40px")),
		h.H1(pageTitle, tr(ctx, "notfound.title")), h.P(sx("max-width: 46ch"), tr(ctx, "notfound.body")),
		router.Link("/floor", btnPrimary, tr(ctx, "notfound.cta"))))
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
