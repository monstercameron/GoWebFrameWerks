package restaurant

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

var (
	sheetList = css.Style(css.Decls("display: grid; grid-template-columns: auto minmax(0, 1fr); gap: var(--s2) var(--s4); align-items: center; margin: 0"))
	sheetKeys = css.Style(css.Decls("display: flex; gap: 6px; flex-wrap: wrap; margin: 0"))
	keyCap    = css.Style(css.Decls("display: inline-block; min-width: 26px; padding: 2px 8px; text-align: center; font: 700 13px var(--font-mono); background: var(--surface-3); border: 1px solid var(--line-strong); border-bottom-width: 3px; border-radius: 6px"))
)

// appShortcut is a single-key shortcut that stays out of the way: it never
// fires while a person types in a field (h.SkipEditable leaves the key to the
// field, unprevented), composes text, or has a dialog open.
func appShortcut(combo string, fn func(h.Event)) h.Item {
	return h.Shortcut(combo, func(e h.Event) {
		if shortcutAllowed(e.TargetEditable(), e.IsComposing(), dialogOpen()) {
			fn(e)
		}
	}, h.SkipEditable())
}

// shellShortcuts are the keys that work on every screen.
func shellShortcuts(ctx context.Context, st *Store, rc *router.Context) h.Item {
	go_ := func(to string) func(h.Event) { return func(h.Event) { router.Go(ctx, to) } }
	return h.Group(
		appShortcut("/", func(h.Event) { focusByTestID("menu-search") }),
		appShortcut("n", func(h.Event) {
			st.Intent.Set("walkin")
			if p := rc.Path(rx.Untracked()); p != "/" && p != "/floor" {
				router.Go(ctx, "/floor")
			}
		}),
		appShortcut("k", go_("/kds/kitchen")),
		appShortcut("f", go_("/floor")),
		appShortcut("?", func(h.Event) { st.Shortcuts.Show() }),
		// Escape keeps its default so every dialog's own close handling still runs.
		h.Shortcut("Escape", func(h.Event) { st.Shortcuts.Close() }, h.AllowDefault()),
		h.Shortcut("Mod+Z", func(h.Event) { st.Undo() }, h.SkipEditable()),
		h.Shortcut("Mod+Shift+Z", func(h.Event) { st.Redo() }, h.SkipEditable()),
		h.Shortcut("Mod+Y", func(h.Event) { st.Redo() }, h.SkipEditable()),
	)
}

// shortcutRows are the sheet's rows: the keys, then the message key of what they do.
var shortcutRows = []struct {
	keys []string
	key  string
}{
	{[]string{"/"}, "shortcuts.search"},
	{[]string{"N"}, "shortcuts.walkin"},
	{[]string{"K"}, "shortcuts.kitchen"},
	{[]string{"F"}, "shortcuts.floor"},
	{[]string{"?"}, "shortcuts.help"},
	{[]string{"Esc"}, "shortcuts.close"},
	{[]string{"Ctrl", "Z"}, "shortcuts.undo"},
	{[]string{"Ctrl", "Y"}, "shortcuts.redo"},
	{[]string{"←", "↑", "→", "↓"}, "shortcuts.arrows"},
	{[]string{"Enter"}, "shortcuts.enter"},
	{[]string{"Shift", "F10"}, "shortcuts.menu"},
	{[]string{"→"}, "shortcuts.bump"},
}

// shortcutSheet is the "?" dialog.
func shortcutSheet(ctx context.Context, st *Store) h.Node {
	return modal(ctx, st.Shortcuts, i18n.BindT(ctx, "shortcuts.title"), false,
		[]widgets.Action{{ID: "shortcuts-close", Label: msg("action.close"), Keep: true, Attrs: testID("shortcuts-close"), OnClick: st.Shortcuts.Close}},
		func(ctx context.Context) h.Node {
			rows := make([]h.Item, 0, len(shortcutRows)*2+2)
			rows = append(rows, sheetList, h.TestID("shortcuts-list"))
			for _, r := range shortcutRows {
				keys := make([]h.Item, 0, len(r.keys)+1)
				keys = append(keys, sheetKeys)
				for _, k := range r.keys {
					keys = append(keys, h.Kbd(keyCap, h.T(k)))
				}
				rows = append(rows, h.Dt(keys...), h.Dd(tr(ctx, r.key)))
			}
			return h.Div(colFlex, h.P(muted, tr(ctx, "shortcuts.intro")), h.Dl(rows...))
		})
}
