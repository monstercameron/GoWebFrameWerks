package restaurant

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

var (
	menuHead   = css.Style(css.Decls("display: flex; flex: none; flex-direction: column; gap: var(--s3); padding-bottom: var(--s3)"))
	menuPane   = css.Style(css.Decls("display: flex; flex-direction: column; height: 100%; min-height: 0"))
	menuScroll = css.Style(scrollFade, css.Decls("--fade-bg: var(--bg); flex: 1; min-height: 0; padding: 8px 0; padding-inline-end: var(--s1)"))
	menuGrid   = css.Style(css.Decls("display: grid; grid-template-columns: repeat(auto-fill, minmax(210px, 1fr)); gap: var(--s3)"))
	itemCard   = css.Style(appear, liftOnHover, css.Decls("display: flex; flex-direction: column; gap: var(--s2); text-align: start; padding: var(--s3) var(--s4); min-height: 112px; border-radius: var(--r3); border: 1px solid var(--line); background: var(--surface); color: var(--ink); font: inherit; cursor: pointer"), focusRing, css.Hover(css.Decls("border-color: var(--accent)")))
	itemTop    = css.Style(css.Decls("display: flex; align-items: flex-start; gap: var(--s3)"))
	modArt     = css.Style(css.Decls("display: flex; align-items: center; gap: var(--s3)"))
	itemName   = css.Style(css.Decls("font-weight: 800; font-size: 15.5px; line-height: 1.25"))
	itemDesc   = css.Style(css.Decls("font-size: 13px; line-height: 1.35; color: var(--ink-2); display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden"))
	itemFoot   = css.Style(css.Decls("display: flex; align-items: center; gap: 6px; margin-top: auto; flex-wrap: wrap"))
	itemPrice  = css.Style(css.Decls("font-weight: 800; margin-inline-start: auto; font-variant-numeric: tabular-nums"))
	modGroup   = css.Style(css.Decls("display: flex; flex-direction: column; gap: var(--s2); border: 0; padding: 0; margin: 0"))
	modLegend  = css.Style(css.Decls("font-weight: 800; font-size: 14px; display: flex; gap: var(--s2); align-items: baseline; padding: 0"))
	stepper    = css.Style(css.Decls("display: inline-flex; align-items: center; gap: var(--s2)"))
	modOpts    = css.Style(css.Decls("display: flex; flex-wrap: wrap; gap: var(--s2)"))
	stepperNum = css.Style(css.Decls("min-width: 28px; text-align: center; font-weight: 800; font-variant-numeric: tabular-nums"))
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
	cat := mirror(ctx, func(t *rx.Track) string {
		if c := m.cat.Get(t); c != "" {
			return c
		}
		return "all"
	}, func(v string) {
		if v == "all" {
			v = ""
		}
		m.cat.Set(v)
	})
	options := []kit.Option{{Value: "all", Label: msg("menu.all"), Leading: glyph("list"), Attrs: testID("cat-all")}}
	for _, c := range menu.Categories {
		c := c
		options = append(options, kit.Option{Value: string(c), Label: msg("cat." + string(c)), Attrs: testID("cat-" + string(c)),
			Leading: func(context.Context) h.Node { return categoryArt(c, art22) }})
	}
	search := kit.SearchField(ctx, kit.SearchFieldOpts{Common: kit.Common{AriaLabel: msg("menu.search"), Attrs: testID("menu-search")},
		Value: m.query, Placeholder: msg("menu.search_ph"), Clearable: true})
	return h.Section(menuPane, h.BindAttr("aria-label", i18n.BindT(ctx, "menu.title")),
		h.Div(menuHead, search, kit.Segmented(ctx, kit.SegmentedOpts{Label: msg("menu.categories"), Value: cat, Options: options})),
		h.Div(h.Role("status"), srOnly, h.Text(i18n.BindPlural(ctx, "results", func(t *rx.Track) float64 { return float64(len(m.visible(t))) }))),
		h.Div(menuScroll, h.TestID("menu-scroll"),
			h.If(func(t *rx.Track) bool { return len(m.visible(t)) == 0 }, func(ctx context.Context) h.Node {
				return widgets.EmptyState(ctx, widgets.EmptyOpts{Leading: glyph("search"), Title: msg("menu.none"), Compact: true, Bordered: true})
			}),
			h.Div(menuGrid, h.TestID("menu-grid"),
				// One listener serves every card of the long grid: the card is found from the click.
				h.Delegate("click", "[data-item]", func(e h.Event) {
					if it, ok := m.st.Menu.Item(e.Data("item")); ok {
						m.onPick(it)
					}
				}),
				h.ForValues(m.visible, func(ctx context.Context, it menu.Item) h.Node { return m.card(ctx, it) }))))
}

// boolStr renders a boolean as the "true"/"false" string ARIA state attributes expect.
func boolStr(f rx.Getter[bool]) rx.Getter[string] { return rx.Choose(f, "true", "false") }

func (m *menuBrowser) card(ctx context.Context, it menu.Item) h.Node {
	tags := make([]h.Item, 0, len(it.Allergens)+len(it.Diets)+4)
	tags = append(tags, itemFoot)
	for _, d := range it.Diets {
		tags = append(tags, widgets.Badge(ctx, widgets.BadgeOpts{Common: kit.Common{Size: kit.SizeSm, Attrs: []h.Item{h.BindAttr("title", i18n.BindT(ctx, "diet."+d+"_long"))}}, Label: msg("diet." + d), Tone: widgets.ToneSuccess}))
	}
	for _, a := range it.Allergens {
		tags = append(tags, widgets.Badge(ctx, widgets.BadgeOpts{Common: kit.Common{Size: kit.SizeSm}, Label: msg("allergen." + a)}))
	}
	tags = append(tags, h.Span(itemPrice, h.Text(m.st.MoneyFn(func(*rx.Track) moneyAmount { return it.Price }))))
	loc := i18n.Locale(ctx)
	return h.Button(itemCard, h.Type("button"), h.TestID("item-"+it.ID), h.Attr("data-item", it.ID),
		h.BindAttr("aria-label", func(t *rx.Track) string {
			return it.Name.In(loc(t)) + ", " + m.st.MoneyAt(t, it.Price)
		}),
		h.Div(itemTop, dishPicture(m.st, it, art56, artTile5),
			h.Div(itemName, h.Text(func(t *rx.Track) string { return it.Name.In(loc(t)) }))),
		h.Div(itemDesc, h.Text(func(t *rx.Track) string { return it.Desc.In(loc(t)) })),
		h.Div(tags...))
}

// ---- modifier dialog ----

// modifierDialog collects a choice for every modifier group of an item, with
// the min and max rules of each group, a quantity and a note.
type modifierDialog struct {
	st   *Store
	dlg  *dialogState
	item *rx.Signal[menu.Item]
	sel  *rx.Signal[[]menu.Sel]
	qty  *rx.Signal[int]
	note *rx.Signal[string]
	done func(it menu.Item, sel []menu.Sel, qty int, note string)
}

func newModifierDialog(ctx context.Context, st *Store, done func(menu.Item, []menu.Sel, int, string)) *modifierDialog {
	return &modifierDialog{st: st, dlg: newDialog(),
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
	add := func() {
		d.done(d.item.Peek(), d.sel.Peek(), d.qty.Peek(), d.note.Peek())
		d.dlg.Close()
	}
	actions := []widgets.Action{cancelAction(d.dlg), {ID: "mod-add", Label: msg("order.add"), Leading: glyph("plus"), Keep: true, Attrs: testID("mod-add"),
		Disabled: rx.Not(rx.Eq(valid, "")), OnClick: add}}
	return modal(ctx, d.dlg, title, false, actions, func(ctx context.Context) h.Node {
		groups := func(t *rx.Track) []menu.Group {
			var out []menu.Group
			for _, id := range d.item.Get(t).Groups {
				out = append(out, d.st.Menu.Groups[id])
			}
			return out
		}
		return h.Div(colFlex, h.TestID("modifier-form"),
			h.Div(modArt,
				h.Key(func(t *rx.Track) string { return d.item.Get(t).ID }, func(context.Context, string) h.Node { return dishArt(d.item.Peek(), art56, artTile5) }),
				h.Div(muted, h.Text(func(t *rx.Track) string { return d.item.Get(t).Desc.In(loc(t)) }))),
			h.ForValues(groups, func(ctx context.Context, g menu.Group) h.Node {
				kind := "radio"
				if g.Max > 1 {
					kind = "checkbox"
				}
				opts := make([]h.Item, 0, len(g.Options)+2)
				opts = append(opts, modOpts, h.Role(map[string]string{"radio": "radiogroup", "checkbox": "group"}[kind]))
				for _, o := range g.Options {
					o := o
					opts = append(opts, kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Attrs: testID("mod-" + g.ID + "-" + o.ID)},
						Variant: kit.Secondary, Pressed: func(t *rx.Track) bool { return d.selected(t, g.ID, o.ID) }, OnClick: func() { d.toggle(g, o.ID) },
						Label: live(func(t *rx.Track) string {
							s := o.Name.In(loc(t))
							if o.Delta != 0 {
								s += " +" + d.st.MoneyAt(t, o.Delta)
							}
							return s
						})}))
				}
				return h.Div(modGroup,
					h.Div(modLegend, h.Text(func(t *rx.Track) string { return g.Name.In(loc(t)) }),
						h.Span(quietNote, h.Text(func(t *rx.Track) string {
							return tt(ctx, t, ruleKey(g), i18n.Int("min", g.Min), i18n.Int("max", g.Max))
						}))),
					h.Div(opts...))
			}),
			kit.TextField(ctx, kit.TextFieldOpts{Common: kit.Common{ID: "mod-note", Attrs: testID("mod-note")}, Label: msg("order.note"), Value: d.note, MaxLength: 80, Autocomplete: "off", Placeholder: msg("order.note_ph")}),
			h.Div(rowFlex, spreadRow,
				d.qtyStepper(ctx),
				h.Div(totalFigure, h.Text(func(t *rx.Track) string {
					it := d.item.Get(t)
					return d.st.MoneyAt(t, d.st.Menu.Price(it, d.sel.Get(t))*moneyAmount(d.qty.Get(t)))
				}))),
			h.Div(fieldError, h.Role("alert"), h.Text(func(t *rx.Track) string {
				if c := valid(t); c != "" {
					return tt(ctx, t, "err.modifier", i18n.Str("what", d.st.groupName(c)))
				}
				return ""
			})))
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
	step := func(id, iconName, nameKey string, delta int) h.Node {
		return kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{AriaLabel: msg(nameKey), Attrs: testID(id)}, Variant: kit.Secondary, IconOnly: true,
			Leading: glyph(iconName), OnClick: func() { set(get(rx.Untracked()) + delta) }})
	}
	// The wheel steps the count while the pointer is over the stepper.
	wheel := h.OnWheel(func(e h.Event) {
		switch {
		case e.DeltaY() < 0:
			set(get(rx.Untracked()) + 1)
		case e.DeltaY() > 0:
			set(get(rx.Untracked()) - 1)
		}
	}, h.ThrottleLeadingOnly(90*time.Millisecond))
	return h.Div(stepper, wheel, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "order.qty")),
		step("qty-dec", "minus", "order.less", -1),
		h.Span(stepperNum, h.Aria("live", "polite"), h.Text(rx.View(get, strconv.Itoa))),
		step("qty-inc", "plus", "order.more", 1))
}
