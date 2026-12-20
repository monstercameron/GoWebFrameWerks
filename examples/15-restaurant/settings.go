package restaurant

import (
	"context"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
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

	setSection = css.Style(css.Decls("margin-bottom: var(--s4); max-width: 1000px"))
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
	// toggle is an on/off pair of segments over a boolean setting.
	toggle := func(id string, get func(pos.Settings) bool, set func(*pos.Settings, bool), keyOn, keyOff string) h.Node {
		value := mirror(ctx, func(t *rx.Track) string {
			if get(st.Settings.Get(t)) {
				return "on"
			}
			return "off"
		}, func(v string) { apply(st, func(s *pos.Settings) { set(s, v == "on") }) })
		return kit.Segmented(ctx, kit.SegmentedOpts{Label: msg("set." + id), Value: value, Options: []kit.Option{
			{Value: "on", Label: msg(keyOn), Attrs: testID(id + "-on")},
			{Value: "off", Label: msg(keyOff), Attrs: testID(id + "-off")}}})
	}
	pick := func(prefix, labelKey string, options []string, current func(*rx.Track) string, set func(string), name func(string) kit.Text) h.Node {
		opts := make([]kit.Option, 0, len(options))
		for _, o := range options {
			opts = append(opts, kit.Option{Value: o, Label: name(o), Attrs: testID(prefix + "-" + o)})
		}
		return kit.Segmented(ctx, kit.SegmentedOpts{Label: msg(labelKey), Value: mirror(ctx, current, set), Options: opts, Wrap: true})
	}
	currencies := make([]string, len(money.Currencies))
	for i, c := range money.Currencies {
		currencies[i] = c.Code
	}
	section := func(id, titleKey string, body ...h.Node) h.Node {
		return widgets.Card(ctx, widgets.CardOpts{Common: kit.Common{Attrs: []h.Item{h.TestID(id), setSection}}, Title: msg(titleKey), HeadingLevel: 2,
			Body: func(context.Context) h.Node { return h.Div(append([]h.Item{colFlex}, nodes(body)...)...) }})
	}
	return h.Div(h.TestID("settings"),
		pageHeader(ctx, "set.title"),
		section("set-money", "set.money",
			toggle("tax-mode", func(s pos.Settings) bool { return s.TaxInclusive }, func(s *pos.Settings, v bool) { s.TaxInclusive = v }, "set.tax_incl", "set.tax_excl"),
			toggle("tip-base", func(s pos.Settings) bool { return s.TipOnTotal }, func(s *pos.Settings, v bool) { s.TipOnTotal = v }, "set.base_total", "set.base_sub"),
			pick("currency", "set.currency", currencies, func(t *rx.Track) string { return st.Settings.Get(t).Currency },
				func(c string) { apply(st, func(s *pos.Settings) { s.Currency = c }) }, kit.Lit),
			h.Form(colFlex, h.TestID("rates-form"), h.Attr("novalidate", "novalidate"), h.Submit(submit),
				h.Div(formGrid,
					textField(ctx, "set.food", "set.percent_hint", food, kit.TextFieldOpts{InputMode: "decimal"}),
					textField(ctx, "set.alcohol", "set.percent_hint", alcohol, kit.TextFieldOpts{InputMode: "decimal"}),
					textField(ctx, "set.service", "set.percent_hint", service, kit.TextFieldOpts{InputMode: "decimal"}),
					textField(ctx, "set.min_covers", "set.min_covers_hint", minCovers, kit.TextFieldOpts{InputMode: "numeric"}),
					h.Div(spanAll, textField(ctx, "set.tips", "set.tips_hint", tips, kit.TextFieldOpts{}))),
				h.Div(dialogFoot, kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Attrs: testID("rates-save")}, Label: msg("action.save"), Variant: kit.Primary, Type: kit.TypeSubmit})))),
		section("set-look", "set.look",
			pick("theme", "theme.label", []string{"light", "dark", "contrast", "system"}, st.ThemePref.Get, st.ThemePref.Set, func(o string) kit.Text { return msg("theme." + o) }),
			pick("lang", "lang.label", Locales, i18n.Locale(ctx), st.LocaleSig.Set, func(l string) kit.Text { return kit.Lit(LocaleNames[l]) })),
		section("set-photos", "set.photos", photoSection(ctx, st)),
		section("set-data", "set.data",
			h.P(muted, tr(ctx, "set.data_help")),
			button(ctx, "reset", kit.Danger, msg("set.reset"), "undo", func() { st.Reset(seed); st.Notify("set.reset_done", "") })))
}

// nodes turns a list of nodes into the items a container takes.
func nodes(list []h.Node) []h.Item {
	out := make([]h.Item, len(list))
	for i, n := range list {
		out[i] = n
	}
	return out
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
