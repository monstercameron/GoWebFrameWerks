package main

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

// -----------------------------------------------------------------------------
// 1.3.0 studio, sheet 14: input modifiers, a sortable paginated table with one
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
	name := rx.New("")
	note := rx.New("")
	depth := rx.New(12.5)

	// ---- Sortable, paginated table with one delegated click listener ---------
	rows := instruments()
	ts := virtual.NewTableSort("due", virtual.SortAsc)
	pager := virtual.NewPaginator(ctx, virtual.PaginatorOptions{PageSize: 8, TotalItems: func(*rx.Track) int { return len(rows) }})
	order := rx.NewMemo(ctx, func(t *rx.Track) string {
		st := ts.State().Get(t)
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
	cols := [][2]string{{"name", "Instrument"}, {"kind", "Kind"}, {"dev", "Deviation"}, {"due", "Due in"}}
	head := []h.Item{}
	for _, c := range cols {
		head = append(head, h.Th(sortThStyle, ts.HeaderAttrs(c[0]), h.Attr("scope", "col"), h.T(c[1])))
	}
	body := []h.Item{
		// One listener on the tbody handles every row (h.Delegate).
		h.Delegate("click", "tr[data-slot]", func(e h.Event) {
			slot, _ := e.DataInt("slot")
			if r, ok := rowAt(rx.Untracked(), slot); ok {
				picked.Set(r.name)
			}
		}),
	}
	for slot := 0; slot < 8; slot++ {
		slot := slot
		cell := func(col int) h.Node {
			return h.Td(tdStyle, text(func(t *rx.Track) string {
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
		body = append(body, h.Tr(pickRowStyle, h.Data("slot", strconv.Itoa(slot)),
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
	choice := func(sig *rx.Signal[string], value, label string) h.Node {
		return button(toggleBtnStyle, label, func() { sig.Set(value) }, pressed(func(t *rx.Track) bool { return sig.Get(t) == value }))
	}

	return h.Div(studioGridStyle,
		plate("Input modifiers", "h.BindValueWith takes modifiers: Trim strips spaces as you type, Lazy waits until you leave the field, and h.BindNumber parses numbers without clobbering half-typed input.",
			field("Instrument name, trimmed", h.Input(inputDarkStyle, h.Type("text"), h.Aria("label", "Instrument name"), h.BindValueWith(name, h.Trim()))),
			field("Note, saved when you leave the field", h.Input(inputDarkStyle, h.Type("text"), h.Aria("label", "Note"), h.BindValueWith(note, h.Lazy()))),
			field("Plunger depth in mm", h.Input(inputDarkStyle, h.Aria("label", "Plunger depth in mm"), h.Attr("inputmode", "decimal"), h.BindNumber(depth))),
			h.P(statusStyle, text(func(t *rx.Track) string {
				return "Stored: \u201c" + name.Get(t) + "\u201d, note \u201c" + note.Get(t) + "\u201d, depth " + strconv.FormatFloat(depth.Get(t), 'f', -1, 64) + " mm"
			})),
		),
		plate("Sortable table", "virtual.TableSort gives each header aria-sort and keyboard toggling; virtual.Paginator slices the rows. A single h.Delegate listener on the table body handles clicks for every row.",
			h.Div(tableWrapStyle, h.Table(tableStyle, h.Thead(h.Tr(head...)), h.Tbody(body...))),
			h.Div(pagerStyle,
				button(btnSmallStyle, "Previous page", pager.Prev, h.DisabledIf(rx.Not(pager.HasPrev))),
				h.Span(tNum, h.Aria("live", "polite"), text(func(t *rx.Track) string {
					return "Page " + strconv.Itoa(pager.Page(t)+1) + " of " + strconv.Itoa(pager.TotalPages(t))
				})),
				button(btnSmallStyle, "Next page", pager.Next, h.DisabledIf(rx.Not(pager.HasNext)))),
			h.P(statusStyle, h.Role("status"), text(func(t *rx.Track) string {
				if p := picked.Get(t); p != "" {
					return "Selected " + p + "."
				}
				return "Click a row to select it."
			})),
		),
		plate("Locales and ICU", "Each locale renders in its own scope with i18n.WithLocale. The sentence uses an ICU select for the instrument and i18n.Ordinal for the count; Arabic and Hebrew flip to right-to-left.",
			h.Div(rowWrapStyle, choice(locale, "en", "English"), choice(locale, "de", "Deutsch"), choice(locale, "ar", "\u0627\u0644\u0639\u0631\u0628\u064a\u0629"), choice(locale, "he", "\u05e2\u05d1\u05e8\u05d9\u05ea")),
			h.Div(rowWrapStyle, choice(kind, "indicator", "Indicator"), choice(kind, "micrometer", "Micrometer"), choice(kind, "gauge", "Gauge block"),
				button(btnSmallStyle, "Next calibration", func() { nth.Set(nth.Peek() + 1) })),
			h.Switch(locale.Get, localeView("en"), localeView("de"), localeView("ar"), localeView("he")),
			el("p", mutedStyle, "The rest of the page keeps its own language; only this panel changes."),
		),
	)
}

var _ = css.Style
