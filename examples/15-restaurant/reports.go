package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/report"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/charts"
	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

var (
	repCharts    = css.Style(css.Decls("display: grid; grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr); gap: var(--s4); margin-bottom: var(--s4)"), css.Media(tabletQuery, css.Decls("grid-template-columns: minmax(0, 1fr)")))
	chartBox     = css.Style(css.Decls("min-width: 0"))
	recon        = css.Style(css.Decls("margin-bottom: var(--s4)"))
	reconDiff    = css.Style(css.Decls("font-weight: 800"))
	reconFigures = css.Style(css.Decls("display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 0 var(--s2); min-width: 0; text-align: end"))
	reconOK      = css.Style(css.Decls("border-color: var(--ok); background: var(--ok-tint)"))
)

// reportsPage shows the figures for the shift or the whole day, with SVG
// charts and a reconciliation of what the bills say against what was taken.
func reportsPage(ctx context.Context, _ *router.Context) h.Node {
	st := useStore(ctx)
	scope := rx.New("shift")
	// The clock moves every tick, but the shift window only matters when a bill
	// slides out of it, so the summary depends on how many bills are already
	// outside, not on the clock. Totalling and redrawing the charts on every
	// tick got slower with every bill closed.
	stale := rx.NewMemo(ctx, func(t *rx.Track) int {
		st.ClosedRev.Get(t)
		if scope.Get(t) != "shift" {
			return 0
		}
		from, n := st.Clock.Get(t)-4*3600, 0
		for _, r := range st.W.Closed {
			if r.Time < from {
				n++
			}
		}
		return n
	})
	sum := rx.NewMemoEqual(ctx, func(report.Summary, report.Summary) bool { return false }, func(t *rx.Track) report.Summary {
		st.ClosedRev.Get(t)
		from := int64(0)
		if stale.Get(t) > 0 {
			from = st.Clock.Peek() - 4*3600
		}
		return report.Aggregate(st.W.Closed, from, 0)
	})
	figure := func(id, key string, f func(report.Summary) moneyAmount) widgets.StatItem {
		return widgets.StatItem{Label: msg(key), Attrs: testID(id),
			Value: live(st.countingMoney(ctx, func(t *rx.Track) moneyAmount { return f(sum.Get(t)) }))}
	}
	count := func(id, key string, f func(*rx.Track, report.Summary) string) widgets.StatItem {
		return widgets.StatItem{Label: msg(key), Attrs: testID(id), Value: live(func(t *rx.Track) string { return f(t, sum.Get(t)) })}
	}
	return h.Div(h.TestID("reports"),
		pageHeader(ctx, "rep.title",
			kit.Segmented(ctx, kit.SegmentedOpts{Label: msg("rep.scope"), Value: scope, Options: []kit.Option{
				{Value: "shift", Label: msg("rep.scope_shift"), Attrs: testID("scope-shift")},
				{Value: "day", Label: msg("rep.scope_day"), Attrs: testID("scope-day")}}}),
			h.Div(noPrint, button(ctx, "print-report", kit.Secondary, msg("rep.print"), "print", printPage))),
		h.Div(statsWrap, widgets.StatGrid(ctx, widgets.StatGridOpts{Label: msg("rep.title"), Columns: 3, Items: []widgets.StatItem{
			figure("rep-total", "rep.total", func(s report.Summary) moneyAmount { return s.Total }),
			figure("rep-net", "rep.net", func(s report.Summary) moneyAmount { return s.NetExTax }),
			figure("rep-tips", "rep.tips", func(s report.Summary) moneyAmount { return s.Tips }),
			count("rep-bills", "rep.bills", func(_ *rx.Track, s report.Summary) string { return strconv.Itoa(s.Bills) }),
			figure("rep-avg", "rep.avg", func(s report.Summary) moneyAmount { return s.AvgCheck() }),
			count("rep-turn", "rep.turn", func(t *rx.Track, s report.Summary) string {
				return tp(ctx, t, "minutes_short", float64(s.AvgTurnMinutes()))
			})}})),
		reconciliation(ctx, st, sum),
		h.Div(repCharts, hourChart(ctx, st, sum), categoryChart(ctx, st, sum)),
		h.Div(repCharts, serverTable(ctx, st, sum), adjustments(ctx, st, sum)))
}

// reconciliation proves the books balance: the tenders taken equal the bills
// plus the tips, to the cent.
func reconciliation(ctx context.Context, st *Store, sum *rx.Memo[report.Summary]) h.Node {
	line := func(key string, f func(report.Summary) moneyAmount, id string) h.Node {
		return h.Div(rcRow, h.TestID(id), tr(ctx, key), h.Span(mono, h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return f(sum.Get(t)) }))))
	}
	return widgets.Card(ctx, widgets.CardOpts{Common: kit.Common{Attrs: []h.Item{h.TestID("recon"), recon, css1(func(t *rx.Track) bool { return sum.Get(t).Difference() == 0 }, reconOK)}},
		Title: msg("rep.recon"), HeadingLevel: 2,
		Body: func(ctx context.Context) h.Node {
			return h.Div(colFlex,
				line("rep.cash", func(s report.Summary) moneyAmount { return s.Cash }, "recon-cash"),
				line("rep.card", func(s report.Summary) moneyAmount { return s.Card }, "recon-card"),
				line("rep.collected", func(s report.Summary) moneyAmount { return s.Collected() }, "recon-collected"),
				line("rep.bills_tips", func(s report.Summary) moneyAmount { return s.NetExTax + s.Tax + s.Service + s.Tips }, "recon-expected"),
				h.Div(rcRow, reconDiff, h.TestID("recon-diff"), tr(ctx, "rep.diff"),
					h.Span(reconFigures,
						h.Span(mono, h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return sum.Get(t).Difference() }))),
						h.Span(h.Text(func(t *rx.Track) string {
							if sum.Get(t).Difference() == 0 {
								return tt(ctx, t, "rep.balanced")
							}
							return tt(ctx, t, "rep.unbalanced")
						})))))
		}})
}

// moneyBars is the library bar chart over money, with its data table for
// screen readers and a toggle that shows it.
func moneyBars(ctx context.Context, st *Store, id string, titleKey string, horizontal bool, labels func(*rx.Track) []kit.Text, values func(*rx.Track) []moneyAmount) h.Node {
	series := func(t *rx.Track) []charts.Values {
		v := values(t)
		out := make([]float64, len(v))
		for i, a := range v {
			out[i] = float64(a)
		}
		return []charts.Values{{Name: msg("rep.sales"), Values: out}}
	}
	return widgets.Card(ctx, widgets.CardOpts{Common: kit.Common{Attrs: []h.Item{h.TestID(id), chartBox}}, Title: msg(titleKey), HeadingLevel: 2,
		Body: func(ctx context.Context) h.Node {
			return charts.Bar(ctx, charts.BarOpts{Common: kit.Common{Attrs: testID(id + "-chart"), AriaLabel: msg(titleKey)}, Labels: labels, Series: series,
				Horizontal: horizontal, ShowValues: horizontal, DataToggle: true,
				FormatValue: func(v float64) string { return st.Money(moneyAmount(v)) }})
		}})
}

func hourChart(ctx context.Context, st *Store, sum *rx.Memo[report.Summary]) h.Node {
	hours := []int{12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23}
	labels := make([]kit.Text, len(hours))
	for i, hr := range hours {
		labels[i] = kit.Lit(strconv.Itoa(hr))
	}
	return moneyBars(ctx, st, "chart-hours", "rep.by_hour", false, func(*rx.Track) []kit.Text { return labels }, func(t *rx.Track) []moneyAmount {
		s := sum.Get(t)
		out := make([]moneyAmount, len(hours))
		for i, hr := range hours {
			out[i] = s.Hour[hr]
		}
		return out
	})
}

// categoryChart draws one horizontal bar per menu category.
func categoryChart(ctx context.Context, st *Store, sum *rx.Memo[report.Summary]) h.Node {
	labels := make([]kit.Text, len(menu.Categories))
	for i, c := range menu.Categories {
		labels[i] = msg("cat." + string(c))
	}
	return moneyBars(ctx, st, "chart-cats", "rep.by_category", true, func(*rx.Track) []kit.Text { return labels }, func(t *rx.Track) []moneyAmount {
		s := sum.Get(t)
		out := make([]moneyAmount, len(menu.Categories))
		for i := range out {
			out[i] = s.Cat[i]
		}
		return out
	})
}

func serverTable(ctx context.Context, st *Store, sum *rx.Memo[report.Summary]) h.Node {
	rows := newValue(sum.Peek().Servers)
	rx.WatchSync(ctx, func(t *rx.Track) { rows.Set(sum.Get(t).Servers) })
	money := func(get func(report.ServerTotals) moneyAmount) func(context.Context, report.ServerTotals) h.Node {
		return func(_ context.Context, s report.ServerTotals) h.Node {
			return h.Span(h.Text(func(t *rx.Track) string { return st.MoneyAt(t, get(s)) }))
		}
	}
	return widgets.Card(ctx, widgets.CardOpts{Common: kit.Common{Attrs: []h.Item{h.TestID("servers"), chartBox}}, Title: msg("rep.by_server"), HeadingLevel: 2,
		Body: func(ctx context.Context) h.Node {
			return widgets.Table(ctx, widgets.TableOpts[report.ServerTotals]{Title: msg("rep.by_server"), Rows: rows, Key: func(s report.ServerTotals) string { return s.Server }, Dense: true,
				Columns: []widgets.Column[report.ServerTotals]{
					{ID: "server", Title: msg("rep.server"), Value: func(s report.ServerTotals) string { return st.StaffName(s.Server) }},
					{ID: "bills", Title: msg("rep.bills"), Numeric: true, Value: func(s report.ServerTotals) string { return strconv.Itoa(s.Bills) }},
					{ID: "sales", Title: msg("rep.sales"), Numeric: true, Value: func(s report.ServerTotals) string { return strconv.FormatInt(int64(s.Sales), 10) }, Cell: money(func(s report.ServerTotals) moneyAmount { return s.Sales })},
					{ID: "tips", Title: msg("rep.tips"), Numeric: true, Value: func(s report.ServerTotals) string { return strconv.FormatInt(int64(s.Tips), 10) }, Cell: money(func(s report.ServerTotals) moneyAmount { return s.Tips })}}})
		}})
}

func adjustments(ctx context.Context, st *Store, sum *rx.Memo[report.Summary]) h.Node {
	line := func(key string, f func(report.Summary) moneyAmount, id string) h.Node {
		return h.Div(rcRow, h.TestID(id), tr(ctx, key), h.Span(mono, h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return f(sum.Get(t)) }))))
	}
	return widgets.Card(ctx, widgets.CardOpts{Common: kit.Common{Attrs: []h.Item{h.TestID("adjust"), chartBox}}, Title: msg("rep.adjust"), HeadingLevel: 2,
		Body: func(ctx context.Context) h.Node {
			return h.Div(colFlex,
				line("rep.discounts", func(s report.Summary) moneyAmount { return s.Discounts }, "adj-discounts"),
				line("rep.comps", func(s report.Summary) moneyAmount { return s.Comps }, "adj-comps"),
				line("rep.voids", func(s report.Summary) moneyAmount { return s.Voids }, "adj-voids"),
				line("rep.tax", func(s report.Summary) moneyAmount { return s.Tax }, "adj-tax"),
				line("rep.service", func(s report.Summary) moneyAmount { return s.Service }, "adj-service"),
				h.Div(rcRow, h.TestID("adj-refunds"), tr(ctx, "rep.refunds"), h.Span(mono, h.Text(func(t *rx.Track) string {
					st.ClosedRev.Get(t)
					var sumR moneyAmount
					for _, r := range st.W.Refunds {
						sumR += r.Record.Total
					}
					return st.MoneyAt(t, sumR) + " (" + strconv.Itoa(len(st.W.Refunds)) + ")"
				}))))
		}})
}
