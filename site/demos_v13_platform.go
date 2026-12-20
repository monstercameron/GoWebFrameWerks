package main

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// -----------------------------------------------------------------------------
// Studio, sheet 14: input modifiers, a sortable paginated table with one
// delegated listener, and locale-scoped ICU select and ordinals with RTL.
// -----------------------------------------------------------------------------

var (
	sortThStyle = sx("cursor: pointer; user-select: none", thStyle, hover("color: var(--fw-fg)"), focusRing,
		attr(`[aria-sort="ascending"]`, "color: var(--fw-fg); box-shadow: inset 0 -2px 0 var(--fw-red)"),
		attr(`[aria-sort="descending"]`, "color: var(--fw-fg); box-shadow: inset 0 2px 0 var(--fw-red)"))
	pickRowStyle = sx("cursor: pointer", hover("background: var(--fw-subtle-hover)"), attr(`[aria-selected="true"]`, "background: var(--fw-accent-tint)"))
	pagerStyle   = sx("display: flex; align-items: center; gap: 0.75rem; font-size: 0.875rem")
	localeBox    = sx("padding: 0.9rem; border: 1px solid var(--fw-border); border-radius: 4px; background: var(--fw-bg); display: flex; flex-direction: column; gap: 0.5rem")
	localeLine   = sx("margin: 0; font-size: 1.125rem; line-height: 1.5")
)

// Instruments for the table: name | kind | last deviation (µm) | days to due.
var instrumentKinds = []string{"indicator", "micrometer", "gauge"}

type instrumentRow struct {
	name, kind string
	dev, due   int
}

func instruments() []instrumentRow {
	out := make([]instrumentRow, 48)
	for i := range out {
		k := instrumentKinds[i%3]
		out[i] = instrumentRow{
			name: strings.ToUpper(k[:2]) + "-" + strconv.Itoa(10+i*7%89),
			kind: k,
			dev:  (i*37)%19 - 9,
			due:  (i * 53) % 120,
		}
	}
	return out
}

func init() {
	for loc, m := range map[string][3]string{
		"en": {"{kind, select, indicator {The dial indicator} micrometer {The micrometer} gauge {The gauge block} other {The instrument}} is due for its {nth} calibration.", "{n}st|{n}nd|{n}rd|{n}th", "English"},
		"de": {"{kind, select, indicator {Die Messuhr} micrometer {Die Bügelmessschraube} gauge {Das Endmaß} other {Das Messgerät}} ist zur {nth} Kalibrierung fällig.", "|||{n}.", "Deutsch"},
		"ar": {"{kind, select, indicator {ساعة القياس} micrometer {الميكرومتر} gauge {قالب القياس} other {الجهاز}} مستحق للمعايرة رقم {nth}.", "|||{n}", "العربية"},
		"he": {"{kind, select, indicator {שעון המדידה} micrometer {המיקרומטר} gauge {בלוק המדידה} other {המכשיר}} צריך כיול מספר {nth}.", "|||{n}", "עברית"},
	} {
		f := strings.Split(m[1], "|")
		siteI18nBundle.AddMessages(loc, map[string]string{"cal_due": m[0], "lang_name": m[2]})
		siteI18nBundle.AddOrdinals(loc, map[string]i18n.PluralForms{"cal_nth": {One: f[0], Two: f[1], Few: f[2], Other: f[3]}})
	}
}

func renderDemo14Platform(ctx context.Context) h.Node {
	// ---- Input modifiers -------------------------------------------------------
	visible := h.ActivityVisible(ctx)
	sheet := rx.New(false)
	name := rx.New("")
	note := rx.New("")
	depth := rx.New(12.5)
	noteRef, tbodyRef := &h.ElRef{}, &h.ElRef{}
	depthNote := rx.New("Digits, one point and a leading minus sign are accepted.")
	noteNote := rx.New("Paste several lines and they join into one.")

	// ---- Sortable, paginated table with one delegated click listener ---------
	rows := instruments()
	ts := virtual.NewTableSort("due", virtual.SortAsc)
	pager := virtual.NewPaginator(ctx, virtual.PaginatorOptions{PageSize: 8, TotalItems: func(*rx.Track) int { return len(rows) }})
	order := rx.NewMemo(ctx, func(t *rx.Track) string {
		st := ts.State(t)
		idx := make([]int, len(rows))
		for i := range idx {
			idx[i] = i
		}
		slices.SortStableFunc(idx, func(a, b int) int {
			ra, rb := rows[a], rows[b]
			c := 0
			switch st.Column {
			case "name":
				c = strings.Compare(ra.name, rb.name)
			case "kind":
				c = strings.Compare(ra.kind, rb.kind)
			case "dev":
				c = ra.dev - rb.dev
			default:
				c = ra.due - rb.due
			}
			if st.Dir == virtual.SortDesc {
				c = -c
			}
			return c
		})
		var b strings.Builder
		for _, i := range idx {
			b.WriteString(strconv.Itoa(i))
			b.WriteByte(',')
		}
		return b.String()
	})
	rowAt := func(t *rx.Track, slot int) (instrumentRow, bool) {
		start, end := pager.SliceRange(t)
		if start+slot >= end {
			return instrumentRow{}, false
		}
		ids := strings.Split(order.Get(t), ",")
		i, _ := strconv.Atoi(ids[start+slot])
		return rows[i], true
	}
	picked := rx.New("")
	focusSlot := rx.New(int64(0))
	cols := [][2]string{{"name", "Instrument"}, {"kind", "Kind"}, {"dev", "Deviation"}, {"due", "Due in"}}
	head := []h.Item{}
	for _, c := range cols {
		head = append(head, h.Th(sortThStyle, ts.Header(c[0]), h.Attr("scope", "col"), h.T(c[1])))
	}
	pick := func(slot int) {
		if r, ok := rowAt(rx.Untracked(), slot); ok {
			picked.Set(r.name)
		}
	}
	body := []h.Item{h.Ref(tbodyRef),
		// One listener on the tbody handles every row (h.Delegate).
		h.Delegate("click", "tr[data-slot]", func(e h.Event) {
			slot, _ := e.DataInt("slot")
			pick(slot)
		}),
		// Arrow keys move through the visible rows; Enter picks the focused one.
		h.OnKeyDown(func(e h.Event) {
			rows := tbodyRef.FindAll("tr[data-slot]:not([hidden])")
			at := -1
			for i, r := range rows {
				if slot, _ := r.DataInt("slot"); slot == int(focusSlot.Peek()) {
					at = i
				}
			}
			if at < 0 {
				return
			}
			switch e.Key() {
			case "ArrowDown":
				at++
			case "ArrowUp":
				at--
			case "Home":
				at = 0
			case "End":
				at = len(rows) - 1
			case "Enter", " ":
				pick(int(focusSlot.Peek()))
				e.PreventDefault()
				return
			default:
				return
			}
			rows[max(0, min(len(rows)-1, at))].Focus()
			e.PreventDefault()
		}),
		h.Delegate("focusin", "tr[data-slot]", func(e h.Event) {
			if slot, ok := e.DataInt("slot"); ok {
				focusSlot.Set(int64(slot))
			}
		}),
	}
	for slot := 0; slot < 8; slot++ {
		slot := slot
		cell := func(col int) h.Node {
			if col == 1 {
				return h.Td(nowrapCell, widgets.Badge(ctx, widgets.BadgeOpts{Common: widgetCommon(pager.Page), Variant: widgets.BadgeOutline,
					Label: kit.Fn(func(t *rx.Track) string { r, _ := rowAt(t, slot); return r.kind })}))
			}
			return h.Td(nowrapCell, text(func(t *rx.Track) string {
				r, _ := rowAt(t, slot)
				switch col {
				case 0:
					return r.name
				case 1:
					return r.kind
				case 2:
					return fmtDev(float64(r.dev))
				}
				return strconv.Itoa(r.due) + " days"
			}))
		}
		body = append(body, h.Tr(pickRowStyle, h.Data("slot", strconv.Itoa(slot)), h.TabIndex(0), h.TestID("inst-row"),
			h.HiddenIf(func(t *rx.Track) bool { _, ok := rowAt(t, slot); return !ok }),
			h.BindAttr("aria-selected", func(t *rx.Track) string {
				r, ok := rowAt(t, slot)
				return strconv.FormatBool(ok && r.name == picked.Get(t))
			}),
			cell(0), cell(1), cell(2), cell(3)))
	}

	// ---- Locale-scoped ICU messages -------------------------------------------
	locale := rx.New("en")
	kind := rx.New("indicator")
	nth := rx.New(3)
	localeView := func(code string) h.CaseBranch[string] {
		return h.Case(code, func(c context.Context) h.Node {
			lc := i18n.WithLocale(c, code)
			ord := i18n.BindOrdinal(lc, "cal_nth", func(t *rx.Track) float64 { return float64(nth.Get(t)) })
			return h.Div(localeBox, h.Attr("dir", i18n.Dir(code)), h.Attr("lang", code),
				el("span", mutedStyle, i18n.T(lc, "lang_name")+", dir="+i18n.Dir(code)),
				h.P(localeLine, text(func(t *rx.Track) string {
					return i18n.T(lc, "cal_due", i18n.Str("kind", kind.Get(t)), i18n.Str("nth", ord(t)))
				})))
		})
	}
	segmented := func(label string, sig *rx.Signal[string], opts ...kit.Option) h.Node {
		return kit.Segmented(ctx, kit.SegmentedOpts{Common: widgetCommon(nil), Label: kit.Lit(label), Value: sig, Options: opts, Wrap: true})
	}
	opt := func(v, label string) kit.Option { return kit.Option{Value: v, Label: kit.Lit(label)} }
	locales := []string{"en", "de", "ar", "he"}

	localeKeys := make([]h.Item, 0, len(locales))
	for i, code := range locales {
		code := code
		localeKeys = append(localeKeys, shortcutOn(visible, "Alt+"+strconv.Itoa(i+1), func() { locale.Set(code) }))
	}
	root := []h.Item{studioGridStyle,
		shortcutOn(visible, "[", pager.Prev), shortcutOn(visible, "]", pager.Next),
		shortcutOn(visible, "?", func() { sheet.Update(func(v bool) bool { return !v }) }),
		h.Div(hintRowFullStyle,
			kbdHint(ctx, "[", "previous page"), kbdHint(ctx, "]", "next page"), kbdHint(ctx, "Alt+1", "switch language"), kbdHint(ctx, "?", "all shortcuts"),
			shortcutsButton(ctx, sheet))}
	root = append(root, localeKeys...)
	root = append(root,
		plate("Input modifiers", "h.BindValueWith takes modifiers: Trim strips spaces as you type, Lazy waits until you leave the field, and h.BindNumber parses numbers without clobbering half-typed input.",
			field("Instrument name, trimmed", h.Input(inputDarkStyle, h.Type("text"), h.Aria("label", "Instrument name"), h.BindValueWith(name, h.Trim()))),
			field("Note, saved when you leave the field", h.Input(inputDarkStyle, h.Ref(noteRef), h.TestID("d14-note"), h.Type("text"), h.Aria("label", "Note"), h.BindValueWith(note, h.Lazy()),
				// Pasted lines join into one, because a note is a single line.
				h.OnPaste(func(e h.Event) {
					joined := strings.Join(strings.Fields(e.DataText()), " ")
					if joined == "" || joined == e.DataText() {
						return
					}
					e.PreventDefault()
					cur := e.Value()
					sel, ok := noteRef.Selection()
					if !ok || sel.Start > len(cur) || sel.End > len(cur) {
						sel = h.TextSelection{Start: len(cur), End: len(cur)}
					}
					note.Set(cur[:sel.Start] + joined + cur[sel.End:])
					noteNote.Set("Pasted " + strconv.Itoa(len(strings.Split(e.DataText(), "\n"))) + " lines as one.")
				}),
				h.OnCopy(func(h.Event) { noteNote.Set("Copied from the note field.") }))),
			h.P(statusStyle, h.TestID("d14-note-status"), text(noteNote.Get)),
			field("Plunger depth in mm", h.Input(inputDarkStyle, h.TestID("d14-depth"), h.Aria("label", "Plunger depth in mm"), h.Attr("inputmode", "decimal"), h.BindNumber(depth),
				// Letters never reach the field: the browser is told before it inserts them.
				h.OnBeforeInput(func(e h.Event) {
					data, _ := beforeInputData(e)
					for _, r := range data {
						if !(r >= '0' && r <= '9' || r == '.' || r == '-') {
							e.PreventDefault()
							depthNote.Set("Blocked \u201c" + string(r) + "\u201d: depth is a number.")
							return
						}
					}
				}))),
			h.P(statusStyle, h.TestID("d14-depth-status"), text(depthNote.Get)),
			h.P(statusStyle, text(func(t *rx.Track) string {
				return "Stored: \u201c" + name.Get(t) + "\u201d, note \u201c" + note.Get(t) + "\u201d, depth " + strconv.FormatFloat(depth.Get(t), 'f', -1, 64) + " mm"
			})),
		),
		plate("Sortable table", "virtual.TableSort gives each header aria-sort and keyboard toggling; virtual.Paginator slices the rows. A single h.Delegate listener on the table body handles clicks for every row.",
			tallPlateStyle,
			h.Div(tableWrapStyle, h.Table(tableStyle, h.Thead(h.Tr(head...)), h.Tbody(body...))),
			h.Div(pagerStyle,
				kbtn(ctx, "Previous page", kit.Outline, pager.Prev, withShortcut("["), withDisabled(rx.Not(pager.HasPrev))),
				h.Span(tNum, h.Aria("live", "polite"), text(func(t *rx.Track) string {
					return "Page " + strconv.Itoa(pager.Page(t)+1) + " of " + strconv.Itoa(pager.TotalPages(t))
				})),
				kbtn(ctx, "Next page", kit.Outline, pager.Next, withShortcut("]"), withDisabled(rx.Not(pager.HasNext)))),
			h.P(statusStyle, h.Role("status"), h.TestID("d14-picked"), replay(picked.Get, pulseTrans), text(func(t *rx.Track) string {
				if p := picked.Get(t); p != "" {
					return "Selected " + p + "."
				}
				return "Click a row, or tab into the table and use the arrow keys."
			})),
		),
		plate("Locales and ICU", "Each locale renders in its own scope with i18n.WithLocale. The sentence uses an ICU select for the instrument and i18n.Ordinal for the count; Arabic and Hebrew flip to right-to-left.",
			segmented("Language", locale, opt("en", "English"), opt("de", "Deutsch"), opt("ar", "\u0627\u0644\u0639\u0631\u0628\u064a\u0629"), opt("he", "\u05e2\u05d1\u05e8\u05d9\u05ea")),
			h.Div(rowWrapStyle,
				segmented("Instrument", kind, opt("indicator", "Indicator"), opt("micrometer", "Micrometer"), opt("gauge", "Gauge block")),
				kbtn(ctx, "Next calibration", kit.Outline, func() { nth.Set(nth.Peek() + 1) })),
			h.Switch(locale.Get, localeView("en"), localeView("de"), localeView("ar"), localeView("he")),
			el("p", mutedStyle, "The rest of the page keeps its own language; only this panel changes."),
		),
		shortcutSheet(ctx, sheet, visible, "Forms, tables, locales", []shortcutEntry{
			{"[", "Previous page of the table"}, {"]", "Next page of the table"}, {"ArrowDown", "Next table row"}, {"ArrowUp", "Previous table row"},
			{"Enter", "Select the focused row"}, {"Alt+1", "English"}, {"Alt+2", "Deutsch"}, {"Alt+3", "Arabic"}, {"Alt+4", "Hebrew"}, {"?", "Show or hide this sheet"}}),
	)
	return h.Div(root...)
}
