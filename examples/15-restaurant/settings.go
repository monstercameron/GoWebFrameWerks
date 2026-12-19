package restaurant

import (
	"context"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// rateInput holds the money rules exactly as typed.
type rateInput struct {
	Food, Alcohol, Service, MinCovers, Tips string
}

var (
	rateFood      = rx.NewLens(func(s rateInput) string { return s.Food }, func(s *rateInput, v string) { s.Food = v })
	rateAlcohol   = rx.NewLens(func(s rateInput) string { return s.Alcohol }, func(s *rateInput, v string) { s.Alcohol = v })
	rateService   = rx.NewLens(func(s rateInput) string { return s.Service }, func(s *rateInput, v string) { s.Service = v })
	rateMinCovers = rx.NewLens(func(s rateInput) string { return s.MinCovers }, func(s *rateInput, v string) { s.MinCovers = v })
	rateTips      = rx.NewLens(func(s rateInput) string { return s.Tips }, func(s *rateInput, v string) { s.Tips = v })

	setSection = sx("padding: var(--s5); display: flex; flex-direction: column; gap: var(--s4); margin-bottom: var(--s4); max-width: 760px", card)
	setTitle   = sx("font-size: 17px; font-weight: 800")
	setRow     = sx("display: flex; flex-wrap: wrap; gap: var(--s2); align-items: center")
)

// parsePercent reads "8", "8.25" or "8,25" as basis points, from 0 to 50%.
func parsePercent(s string) (money.BasisPoints, bool) {
	v, ok := money.Currency{Digits: 2}.Parse(strings.TrimSpace(s))
	if !ok || v > 5000 {
		return 0, false
	}
	return money.BasisPoints(v), true
}

func formatPercent(bp money.BasisPoints) string {
	s := strconv.FormatFloat(float64(bp)/100, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

// parseTips reads up to five whole percentages, such as "15, 18, 20".
func parseTips(s string) ([]int, bool) {
	var out []int
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 || n > 100 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) >= 1 && len(out) <= 5
}

// settingsPage holds the tax, service, tip, currency, theme and language
// settings. The route is behind the manager guard.
func settingsPage(ctx context.Context, _ *router.Context) h.Node {
	st := useStore(ctx)
	cur := st.Settings.Peek()
	form := validate.NewTypedForm(ctx, rateInput{Food: formatPercent(cur.FoodRate), Alcohol: formatPercent(cur.AlcoholRate), Service: formatPercent(cur.ServiceRate),
		MinCovers: strconv.Itoa(cur.ServiceMinCovers), Tips: joinInts(cur.TipPresets)})
	pct := func(key string) validate.FieldRule[string] {
		return validate.Custom(func(s string) string {
			if _, ok := parsePercent(s); !ok {
				return key
			}
			return ""
		})
	}
	food := validate.RegisterField(form, "food", rateFood, pct("v.percent"))
	alcohol := validate.RegisterField(form, "alcohol", rateAlcohol, pct("v.percent"))
	service := validate.RegisterField(form, "service", rateService, pct("v.percent"))
	minCovers := validate.RegisterField(form, "min", rateMinCovers, validate.Custom(func(s string) string {
		if n, err := strconv.Atoi(s); err != nil || n < 0 || n > 40 {
			return "v.covers_min"
		}
		return ""
	}))
	tips := validate.RegisterField(form, "tips", rateTips, validate.Custom(func(s string) string {
		if _, ok := parseTips(s); !ok {
			return "v.tips"
		}
		return ""
	}))
	submit := form.Submit(ctx, func(_ context.Context, in rateInput) error {
		next := st.Settings.Peek()
		next.FoodRate, _ = parsePercent(in.Food)
		next.AlcoholRate, _ = parsePercent(in.Alcohol)
		next.ServiceRate, _ = parsePercent(in.Service)
		next.ServiceMinCovers, _ = strconv.Atoi(in.MinCovers)
		next.TipPresets, _ = parseTips(in.Tips)
		if st.Do(func(w *pos.World) error { w.Settings = next; return nil }) {
			st.Notify("set.saved", "")
		}
		return nil
	})
	toggle := func(id string, get func(pos.Settings) bool, set func(*pos.Settings, bool), keyOn, keyOff string) h.Node {
		return h.Div(setRow, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "set."+id)),
			h.Button(btnToggle, h.Type("button"), h.TestID(id+"-on"), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return get(st.Settings.Get(t)) })),
				h.Click(func() { apply(st, func(s *pos.Settings) { set(s, true) }) }), tr(ctx, keyOn)),
			h.Button(btnToggle, h.Type("button"), h.TestID(id+"-off"), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return !get(st.Settings.Get(t)) })),
				h.Click(func() { apply(st, func(s *pos.Settings) { set(s, false) }) }), tr(ctx, keyOff)))
	}
	pick := func(testID, labelKey string, options []string, current func(*rx.Track) string, set func(string), name func(string) rx.Getter[string]) h.Node {
		return h.Div(colFlex, sx("gap: var(--s2)"), h.Div(boxTitle, tr(ctx, labelKey)),
			h.Div(setRow, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, labelKey)), h.ForValues(func(*rx.Track) []string { return options }, func(_ context.Context, o string) h.Node {
				return h.Button(btnToggle, h.Type("button"), h.TestID(testID+"-"+o), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return current(t) == o })),
					h.Click(func() { set(o) }), h.Text(name(o)))
			})))
	}
	currencies := make([]string, len(money.Currencies))
	for i, c := range money.Currencies {
		currencies[i] = c.Code
	}
	return h.Div(h.TestID("settings"),
		pageHeader(ctx, "set.title"),
		h.Section(setSection, h.TestID("set-money"), h.H2(setTitle, tr(ctx, "set.money")),
			toggle("tax-mode", func(s pos.Settings) bool { return s.TaxInclusive }, func(s *pos.Settings, v bool) { s.TaxInclusive = v }, "set.tax_incl", "set.tax_excl"),
			toggle("tip-base", func(s pos.Settings) bool { return s.TipOnTotal }, func(s *pos.Settings, v bool) { s.TipOnTotal = v }, "set.base_total", "set.base_sub"),
			pick("currency", "set.currency", currencies, func(t *rx.Track) string { return st.Settings.Get(t).Currency },
				func(c string) { apply(st, func(s *pos.Settings) { s.Currency = c }) }, func(c string) rx.Getter[string] { return func(*rx.Track) string { return c } }),
			h.Form(colFlex, h.TestID("rates-form"), h.Attr("novalidate", "novalidate"), h.Submit(submit),
				h.Div(formGrid,
					fieldRow(ctx, "set.food", food, inputControl("text", h.Attr("inputmode", "decimal")), "set.percent_hint"),
					fieldRow(ctx, "set.alcohol", alcohol, inputControl("text", h.Attr("inputmode", "decimal")), "set.percent_hint"),
					fieldRow(ctx, "set.service", service, inputControl("text", h.Attr("inputmode", "decimal")), "set.percent_hint"),
					fieldRow(ctx, "set.min_covers", minCovers, inputControl("text", h.Attr("inputmode", "numeric")), "set.min_covers_hint"),
					h.Div(spanAll, fieldRow(ctx, "set.tips", tips, inputControl("text"), "set.tips_hint"))),
				h.Div(dialogFoot, h.Button(btnPrimary, h.Type("submit"), h.TestID("rates-save"), tr(ctx, "action.save"))))),
		h.Section(setSection, h.TestID("set-look"), h.H2(setTitle, tr(ctx, "set.look")),
			pick("theme", "theme.label", []string{"light", "dark", "system"}, st.ThemePref.Get, st.ThemePref.Set, func(o string) rx.Getter[string] { return i18n.BindT(ctx, "theme."+o) }),
			pick("lang", "lang.label", Locales, func(t *rx.Track) string { return i18n.Locale(ctx)(t) }, st.LocaleSig.Set,
				func(l string) rx.Getter[string] { return func(*rx.Track) string { return LocaleNames[l] } })),
		h.Section(setSection, h.TestID("set-data"), h.H2(setTitle, tr(ctx, "set.data")), h.P(muted, tr(ctx, "set.data_help")),
			h.Div(setRow, h.Button(btnDanger, h.Type("button"), h.TestID("reset"), icon("undo"), tr(ctx, "set.reset"), h.Click(func() { st.Reset(seed); st.Notify("set.reset_done", "") })))))
}

// apply changes one setting and records it.
func apply(st *Store, change func(*pos.Settings)) {
	next := st.Settings.Peek()
	next.TipPresets = append([]int(nil), next.TipPresets...)
	change(&next)
	st.Do(func(w *pos.World) error { w.Settings = next; return nil })
}

func joinInts(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}
