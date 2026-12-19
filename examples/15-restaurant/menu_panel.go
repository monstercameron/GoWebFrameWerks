package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	menuHead   = sx("display: flex; flex: none; flex-direction: column; gap: var(--s3); padding-bottom: var(--s3)")
	menuPane   = sx("display: flex; flex-direction: column; height: 100%; min-height: 0")
	menuScroll = sx("--fade-bg: var(--bg); flex: 1; min-height: 0; padding: 8px 0; padding-inline-end: var(--s1)", scrollFade)
	catRow     = sx("display: flex; flex-wrap: wrap; gap: var(--s2)")
	catBtn     = sx("flex: none; min-height: var(--tap); padding: 0 var(--s4); border-radius: 999px; border: 1px solid var(--line-strong); background: var(--surface); color: var(--ink-2); font: inherit; font-weight: 700; cursor: pointer", focusRing,
		ariaPressed("background: var(--ink); color: var(--bg); border-color: var(--ink)"))
	menuGrid = sx("display: grid; grid-template-columns: repeat(auto-fill, minmax(210px, 1fr)); gap: var(--s3)")
	itemCard = sx("display: flex; flex-direction: column; gap: var(--s2); text-align: start; padding: var(--s3) var(--s4); min-height: 112px; border-radius: var(--r3); border: 1px solid var(--line); background: var(--surface); color: var(--ink); font: inherit; cursor: pointer", focusRing,
		hover("border-color: var(--accent); box-shadow: var(--shadow-1)"), active("transform: scale(0.985)"))
	itemName  = sx("font-weight: 800; font-size: 15.5px; line-height: 1.25")
	itemDesc  = sx("font-size: 13px; line-height: 1.35; color: var(--ink-2); display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden")
	itemFoot  = sx("display: flex; align-items: center; gap: 6px; margin-top: auto; flex-wrap: wrap")
	itemPrice = sx("font-weight: 800; margin-inline-start: auto; font-variant-numeric: tabular-nums")
	tag       = sx("display: inline-flex; align-items: center; min-height: 22px; padding: 0 7px; border-radius: 6px; font-size: 11.5px; font-weight: 700; background: var(--surface-3); color: var(--ink-2)")
	tagDiet   = sx("background: var(--ok-tint); color: var(--ok)", tag)
	modGroup  = sx("display: flex; flex-direction: column; gap: var(--s2); border: 0; padding: 0; margin: 0")
	modLegend = sx("font-weight: 800; font-size: 14px; display: flex; gap: var(--s2); align-items: baseline; padding: 0")
	modOpts   = sx("display: flex; flex-wrap: wrap; gap: var(--s2)")
	modOpt    = sx("display: inline-flex; align-items: center; gap: var(--s2); min-height: var(--tap); padding: 0 var(--s4); border-radius: var(--r2); border: 1.5px solid var(--line-strong); background: var(--surface); color: var(--ink); font: inherit; font-weight: 600; cursor: pointer", focusRing,
		ariaChecked("border-color: var(--accent); background: var(--accent-tint); box-shadow: inset 0 0 0 1px var(--accent)"))
	stepper    = sx("display: inline-flex; align-items: center; gap: var(--s2)")
	stepperNum = sx("min-width: 28px; text-align: center; font-weight: 800; font-variant-numeric: tabular-nums")
)

// menuBrowser is the browsable menu: category chips, a search box and the item
// grid. Sold-out items are filtered out of the grid reactively, so an 86 anywhere
// removes the item from every open order screen at once.
type menuBrowser struct {
	st      *Store
	query   *rx.Signal[string]
	cat     *rx.Signal[string]
	visible rx.Getter[[]menu.Item]
	onPick  func(menu.Item)
}

func newMenuBrowser(ctx context.Context, st *Store, onPick func(menu.Item)) *menuBrowser {
	m := &menuBrowser{st: st, query: rx.New(""), cat: rx.New(""), onPick: onPick}
	// The grid trails the keystrokes so typing in the box never waits on
	// rebuilding the list.
	q := rx.Deferred(ctx, m.query.Get)
	m.visible = func(t *rx.Track) []menu.Item {
		items := st.Menu.Search(q(t))
		cat := m.cat.Get(t)
		out := make([]menu.Item, 0, len(items))
		for _, it := range items {
			if (cat == "" || string(it.Cat) == cat) && !st.IsSoldOut(t, it.ID) {
				out = append(out, it)
			}
		}
		return out
	}
	return m
}

func (m *menuBrowser) render(ctx context.Context) h.Node {
	chips := []h.Item{catRow, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "menu.categories"))}
	chips = append(chips, h.Button(catBtn, h.Type("button"), h.TestID("cat-all"), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return m.cat.Get(t) == "" })),
		h.Click(func() { m.cat.Set("") }), tr(ctx, "menu.all")))
	for _, c := range menu.Categories {
		c := string(c)
		chips = append(chips, h.Button(catBtn, h.Type("button"), h.TestID("cat-"+c), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return m.cat.Get(t) == c })),
			h.Click(func() { m.cat.Set(c) }), tr(ctx, "cat."+c)))
	}
	id := a11y.UseID(ctx, "q")
	search := h.Div(sx("position: relative"),
		h.Label(h.HtmlFor(id), srOnly, tr(ctx, "menu.search")),
		h.Span(sx("position: absolute; inset-inline-start: 14px; top: 50%; translate: 0 -50%; color: var(--ink-3); pointer-events: none; display: flex"), icon("search")),
		h.Input(input, sx("width: 100%; padding-inline-start: 44px"), h.ID(id), h.Type("search"), h.TestID("menu-search"), h.Attr("autocomplete", "off"),
			h.BindAttr("placeholder", i18n.BindT(ctx, "menu.search_ph")), h.BindValue(m.query)))
	return h.Section(menuPane, h.BindAttr("aria-label", i18n.BindT(ctx, "menu.title")),
		h.Div(menuHead, search, h.Div(chips...)),
		h.Div(h.Role("status"), srOnly, h.Text(i18n.BindPlural(ctx, "results", func(t *rx.Track) float64 { return float64(len(m.visible(t))) }))),
		h.Div(menuScroll, h.TestID("menu-scroll"),
			h.If(func(t *rx.Track) bool { return len(m.visible(t)) == 0 }, func(context.Context) h.Node {
				return h.Div(emptyBox, icon("search", sx("width: 32px; height: 32px")), h.P(tr(ctx, "menu.none")))
			}),
			h.Div(menuGrid, h.TestID("menu-grid"), h.ForValues(m.visible, func(ctx context.Context, it menu.Item) h.Node { return m.card(ctx, it) }))))
}

func boolStr(f rx.Getter[bool]) rx.Getter[string] {
	return func(t *rx.Track) string {
		if f(t) {
			return "true"
		}
		return "false"
	}
}

func (m *menuBrowser) card(ctx context.Context, it menu.Item) h.Node {
	tags := make([]h.Item, 0, len(it.Allergens)+len(it.Diets)+4)
	tags = append(tags, itemFoot)
	for _, d := range it.Diets {
		tags = append(tags, h.Span(tagDiet, h.Attr("title", ""), h.BindAttr("title", i18n.BindT(ctx, "diet."+d+"_long")), tr(ctx, "diet."+d)))
	}
	for _, a := range it.Allergens {
		tags = append(tags, h.Span(tag, tr(ctx, "allergen."+a)))
	}
	tags = append(tags, h.Span(itemPrice, h.Text(m.st.MoneyFn(func(*rx.Track) moneyAmount { return it.Price }))))
	loc := i18n.Locale(ctx)
	return h.Button(itemCard, h.Type("button"), h.TestID("item-"+it.ID), h.Click(func() { m.onPick(it) }),
		h.BindAttr("aria-label", func(t *rx.Track) string {
			return it.Name.In(loc(t)) + ", " + m.st.MoneyAt(t, it.Price)
		}),
		h.Div(itemName, h.Text(func(t *rx.Track) string { return it.Name.In(loc(t)) })),
		h.Div(itemDesc, h.Text(func(t *rx.Track) string { return it.Desc.In(loc(t)) })),
		h.Div(tags...))
}

// ---- modifier dialog ----

// modifierDialog collects a choice for every modifier group of an item, with
// the min and max rules of each group, a quantity and a note.
type modifierDialog struct {
	st   *Store
	dlg  *a11y.Dialog
	item *rx.Signal[menu.Item]
	sel  *rx.Signal[[]menu.Sel]
	qty  *rx.Signal[int]
	note *rx.Signal[string]
	done func(it menu.Item, sel []menu.Sel, qty int, note string)
}

func newModifierDialog(ctx context.Context, st *Store, done func(menu.Item, []menu.Sel, int, string)) *modifierDialog {
	return &modifierDialog{st: st, dlg: a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true}),
		item: newValue(menu.Item{}), sel: newValue([]menu.Sel(nil)), qty: rx.New(1), note: rx.New(""), done: done}
}

func (d *modifierDialog) open(it menu.Item) {
	d.item.Set(it)
	d.sel.Set(nil) // a required choice is never guessed for the guest
	d.qty.Set(1)
	d.note.Set("")
	d.dlg.Show()
}

func (d *modifierDialog) toggle(g menu.Group, opt string) {
	cur := d.sel.Peek()
	next := make([]menu.Sel, 0, len(cur)+1)
	has := false
	for _, s := range cur {
		if s.Group == g.ID && s.Option == opt {
			has = true
			continue
		}
		next = append(next, s)
	}
	if !has {
		if g.Max == 1 {
			kept := next[:0]
			for _, s := range next {
				if s.Group != g.ID {
					kept = append(kept, s)
				}
			}
			next = kept
		} else if countGroup(next, g.ID) >= g.Max {
			return
		}
		next = append(next, menu.Sel{Group: g.ID, Option: opt})
	}
	d.sel.Set(next)
}

func countGroup(sel []menu.Sel, group string) int {
	n := 0
	for _, s := range sel {
		if s.Group == group {
			n++
		}
	}
	return n
}

func (d *modifierDialog) selected(t *rx.Track, group, opt string) bool {
	for _, s := range d.sel.Get(t) {
		if s.Group == group && s.Option == opt {
			return true
		}
	}
	return false
}

func (d *modifierDialog) render(ctx context.Context) h.Node {
	loc := i18n.Locale(ctx)
	valid := func(t *rx.Track) string { return d.st.Menu.Validate(d.item.Get(t), d.sel.Get(t)) }
	title := func(t *rx.Track) string { return d.item.Get(t).Name.In(loc(t)) }
	return modal(ctx, d.dlg, title, false, func(ctx context.Context) h.Node {
		groups := func(t *rx.Track) []menu.Group {
			var out []menu.Group
			for _, id := range d.item.Get(t).Groups {
				out = append(out, d.st.Menu.Groups[id])
			}
			return out
		}
		return h.Div(colFlex, h.TestID("modifier-form"),
			h.Div(muted, h.Text(func(t *rx.Track) string { return d.item.Get(t).Desc.In(loc(t)) })),
			h.ForValues(groups, func(ctx context.Context, g menu.Group) h.Node {
				kind := "radio"
				if g.Max > 1 {
					kind = "checkbox"
				}
				opts := make([]h.Item, 0, len(g.Options)+2)
				opts = append(opts, modOpts, h.Role(map[string]string{"radio": "radiogroup", "checkbox": "group"}[kind]))
				for _, o := range g.Options {
					o := o
					opts = append(opts, h.Button(modOpt, h.Type("button"), h.TestID("mod-"+g.ID+"-"+o.ID), h.Role(kind),
						h.BindAttr("aria-checked", boolStr(func(t *rx.Track) bool { return d.selected(t, g.ID, o.ID) })),
						h.Click(func() { d.toggle(g, o.ID) }),
						h.Text(func(t *rx.Track) string {
							s := o.Name.In(loc(t))
							if o.Delta != 0 {
								s += " +" + d.st.MoneyAt(t, o.Delta)
							}
							return s
						})))
				}
				return h.Div(modGroup,
					h.Div(modLegend, h.Text(func(t *rx.Track) string { return g.Name.In(loc(t)) }),
						h.Span(sx("font-weight: 600; font-size: 12.5px; color: var(--ink-3)"), h.Text(func(t *rx.Track) string {
							return tt(ctx, t, ruleKey(g), i18n.Int("min", g.Min), i18n.Int("max", g.Max))
						}))),
					h.Div(opts...))
			}),
			h.Div(field, h.Label(h.HtmlFor("mod-note"), tr(ctx, "order.note")),
				h.Input(input, h.ID("mod-note"), h.Type("text"), h.TestID("mod-note"), h.Attr("maxlength", "80"), h.Attr("autocomplete", "off"),
					h.BindAttr("placeholder", i18n.BindT(ctx, "order.note_ph")), h.BindValue(d.note))),
			h.Div(rowFlex, sx("justify-content: space-between"),
				d.qtyStepper(ctx),
				h.Div(sx("font-family: var(--font-display); font-size: 26px; font-weight: 700"), h.Text(func(t *rx.Track) string {
					it := d.item.Get(t)
					return d.st.MoneyAt(t, d.st.Menu.Price(it, d.sel.Get(t))*moneyAmount(d.qty.Get(t)))
				}))),
			h.Div(fieldError, h.Role("alert"), h.Text(func(t *rx.Track) string {
				if c := valid(t); c != "" {
					return tt(ctx, t, "err.modifier", i18n.Str("what", d.st.groupName(c)))
				}
				return ""
			})),
			h.Div(dialogFoot,
				h.Button(btnBase, h.Type("button"), h.Click(d.dlg.Close), tr(ctx, "action.cancel")),
				h.Button(btnPrimary, h.Type("button"), h.TestID("mod-add"), h.DisabledIf(func(t *rx.Track) bool { return valid(t) != "" }),
					h.Click(func() {
						d.done(d.item.Peek(), d.sel.Peek(), d.qty.Peek(), d.note.Peek())
						d.dlg.Close()
					}), icon("plus"), tr(ctx, "order.add"))))
	})
}

func ruleKey(g menu.Group) string {
	switch {
	case g.Min == 1 && g.Max == 1:
		return "mod.pick_one"
	case g.Min == 0:
		return "mod.up_to"
	}
	return "mod.between"
}

func (d *modifierDialog) qtyStepper(ctx context.Context) h.Node {
	return qtyControl(ctx, d.qty.Get, func(n int) { d.qty.Set(max(1, min(n, 99))) })
}

// qtyControl is a minus/number/plus stepper with 44px targets.
func qtyControl(ctx context.Context, get rx.Getter[int], set func(int)) h.Node {
	return h.Div(stepper, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "order.qty")),
		h.Button(btnBase, btnIcon, h.Type("button"), h.TestID("qty-dec"), h.BindAttr("aria-label", i18n.BindT(ctx, "order.less")), h.Click(func() { set(get(rx.Untracked()) - 1) }), icon("minus")),
		h.Span(stepperNum, h.Aria("live", "polite"), h.Text(func(t *rx.Track) string { return strconv.Itoa(get(t)) })),
		h.Button(btnBase, btnIcon, h.Type("button"), h.TestID("qty-inc"), h.BindAttr("aria-label", i18n.BindT(ctx, "order.more")), h.Click(func() { set(get(rx.Untracked()) + 1) }), icon("plus")))
}
