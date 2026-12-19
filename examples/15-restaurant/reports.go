package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/report"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	repGrid   = sx("display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: var(--s3); margin-bottom: var(--s4)", phone("grid-template-columns: repeat(2, minmax(0, 1fr))"))
	repCharts = sx("display: grid; grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr); gap: var(--s4); margin-bottom: var(--s4)", tablet("grid-template-columns: minmax(0, 1fr)"))
	chartBox  = sx("padding: var(--s4); display: flex; flex-direction: column; gap: var(--s3)", card)
	chartSvg  = sx("direction: ltr; width: 100%; height: auto; display: block; overflow: visible")
	axisText  = sx("font-size: 11px; font-family: var(--font-ui); fill: var(--ink-2); font-weight: 600")
	valueText = sx("font-size: 11px; font-family: var(--font-ui); fill: var(--ink); font-weight: 800")
	recon     = sx("padding: var(--s4); display: flex; flex-direction: column; gap: var(--s2); margin-bottom: var(--s4)", card)
	reconOK   = sx("border-color: var(--ok); background: var(--ok-tint)")
	tbl       = sx("width: 100%; border-collapse: collapse; font-size: 14px; font-variant-numeric: tabular-nums")
	tblHead   = sx("text-align: start; padding: var(--s2) var(--s3); border-bottom: 2px solid var(--line-strong); font-size: 12.5px; color: var(--ink-2)")
	tblCell   = sx("padding: var(--s2) var(--s3); border-bottom: 1px solid var(--line)")
	tblNum    = sx("text-align: end", tblCell)
)

// reportsPage shows the figures for the shift or the whole day, with SVG
// charts and a reconciliation of what the bills say against what was taken.
func reportsPage(ctx context.Context, _ *router.Context) h.Node {
	st := useStore(ctx)
	scope := rx.New("shift")
	sum := rx.NewMemoEqual(ctx, func(report.Summary, report.Summary) bool { return false }, func(t *rx.Track) report.Summary {
		st.ClosedRev.Get(t)
		from := int64(0)
		if scope.Get(t) == "shift" {
			from = st.Clock.Get(t) - 4*3600
		}
		return report.Aggregate(st.W.Closed, from, 0)
	})
	figure := func(id, key string, f func(report.Summary) moneyAmount) h.Node {
		return h.Div(statCard, h.TestID(id), h.Div(statLabel, tr(ctx, key)),
			h.Div(statValue, h.Text(st.countingMoney(ctx, func(t *rx.Track) moneyAmount { return f(sum.Get(t)) }))))
	}
	count := func(id, key string, f func(*rx.Track, report.Summary) string) h.Node {
		return h.Div(statCard, h.TestID(id), h.Div(statLabel, tr(ctx, key)), h.Div(statValue, h.Text(func(t *rx.Track) string { return f(t, sum.Get(t)) })))
	}
	seg := func(id string) h.Node {
		return h.Button(btnSegment, h.Type("button"), h.TestID("scope-"+id), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return scope.Get(t) == id })),
			h.Click(func() { scope.Set(id) }), tr(ctx, "rep.scope_"+id))
	}
	return h.Div(h.TestID("reports"),
		pageHeader(ctx, "rep.title",
			h.Div(sx("display: flex; border: 1px solid var(--line-strong); border-radius: var(--r2); overflow: hidden"), h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "rep.scope")), seg("shift"), seg("day")),
			h.Button(btnBase, noPrint, h.Type("button"), icon("print"), tr(ctx, "rep.print"), h.Click(printPage))),
		h.Div(repGrid,
			figure("rep-total", "rep.total", func(s report.Summary) moneyAmount { return s.Total }),
			figure("rep-net", "rep.net", func(s report.Summary) moneyAmount { return s.NetExTax }),
			figure("rep-tips", "rep.tips", func(s report.Summary) moneyAmount { return s.Tips }),
			count("rep-bills", "rep.bills", func(_ *rx.Track, s report.Summary) string { return strconv.Itoa(s.Bills) }),
			figure("rep-avg", "rep.avg", func(s report.Summary) moneyAmount { return s.AvgCheck() }),
			count("rep-turn", "rep.turn", func(t *rx.Track, s report.Summary) string {
				return tp(ctx, t, "minutes_short", float64(s.AvgTurnMinutes()))
			})),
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
	return h.Section(recon, h.TestID("recon"), css1(func(t *rx.Track) bool { return sum.Get(t).Difference() == 0 }, reconOK),
		h.H2(sx("font-size: 15px; font-weight: 800"), tr(ctx, "rep.recon")),
		line("rep.cash", func(s report.Summary) moneyAmount { return s.Cash }, "recon-cash"),
		line("rep.card", func(s report.Summary) moneyAmount { return s.Card }, "recon-card"),
		line("rep.collected", func(s report.Summary) moneyAmount { return s.Collected() }, "recon-collected"),
		line("rep.bills_tips", func(s report.Summary) moneyAmount { return s.NetExTax + s.Tax + s.Service + s.Tips }, "recon-expected"),
		h.Div(rcRow, sx("font-weight: 800"), h.TestID("recon-diff"), tr(ctx, "rep.diff"),
			h.Span(sx("display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 0 var(--s2); min-width: 0; text-align: end"),
				h.Span(mono, h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return sum.Get(t).Difference() }))),
				h.Span(h.Text(func(t *rx.Track) string {
					if sum.Get(t).Difference() == 0 {
						return tt(ctx, t, "rep.balanced")
					}
					return tt(ctx, t, "rep.unbalanced")
				})))))
}

// barChart draws vertical bars for values, labelled underneath. The data is
// also available to screen readers as a table.
func barChart(ctx context.Context, st *Store, id, titleKey string, labels []string, values func(*rx.Track) []moneyAmount) h.Node {
	const w, hgt, pad = 520.0, 210.0, 28.0
	peak := func(t *rx.Track) moneyAmount {
		p := moneyAmount(1)
		for _, v := range values(t) {
			p = max(p, v)
		}
		return p
	}
	bar := func(i int) h.Node {
		slot := (w - 2*pad) / float64(len(labels))
		x := pad + slot*float64(i)
		return h.G(
			h.SVGRect(h.X(ff(x+slot*0.14)), h.Width(ff(slot*0.72)), h.Attr("rx", "3"), h.Fill("var(--accent)"),
				h.BindAttr("y", func(t *rx.Track) string { return ff(hgt - 22 - barH(values(t)[i], peak(t))) }),
				h.BindAttr("height", func(t *rx.Track) string { return ff(barH(values(t)[i], peak(t))) })),
			h.Elem("text", h.X(ff(x+slot/2)), h.Y(ff(hgt-6)), axisText, h.Attr("text-anchor", "middle"), h.T(labels[i])))
	}
	bars := make([]h.Item, 0, len(labels)+4)
	bars = append(bars, chartSvg, h.ViewBox("0 0 "+ff(w)+" "+ff(hgt)), h.Attr("role", "img"), h.BindAttr("aria-label", i18n.BindT(ctx, titleKey)),
		h.Line(h.X("0"), h.Attr("x1", ff(pad)), h.Attr("x2", ff(w-pad)), h.Attr("y1", ff(hgt-22)), h.Attr("y2", ff(hgt-22)), h.Stroke("var(--line-strong)"), h.StrokeWidth("1.5")))
	for i := range labels {
		bars = append(bars, bar(i))
	}
	return h.Section(chartBox, h.TestID(id),
		h.H2(sx("font-size: 15px; font-weight: 800"), tr(ctx, titleKey)),
		h.Svg(bars...),
		h.Table(srOnly, h.TestID(id+"-table"), h.Elem("caption", tr(ctx, titleKey)),
			h.Tbody(h.ForValues(func(t *rx.Track) []int {
				out := make([]int, len(labels))
				for i := range out {
					out[i] = i
				}
				return out
			}, func(_ context.Context, i int) h.Node {
				return h.Tr(h.Th(h.T(labels[i])), h.Td(h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return values(t)[i] }))))
			}))))
}

func barH(v, peak moneyAmount) float64 {
	return 150 * float64(v) / float64(peak)
}

// ff formats a coordinate with one decimal and no fmt.
func ff(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) }

func hourChart(ctx context.Context, st *Store, sum *rx.Memo[report.Summary]) h.Node {
	hours := []int{12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23}
	labels := make([]string, len(hours))
	for i, hr := range hours {
		labels[i] = strconv.Itoa(hr)
	}
	return barChart(ctx, st, "chart-hours", "rep.by_hour", labels, func(t *rx.Track) []moneyAmount {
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
	peak := func(t *rx.Track) moneyAmount {
		p := moneyAmount(1)
		for _, v := range sum.Get(t).Cat {
			p = max(p, v)
		}
		return p
	}
	row := func(i int, c menu.Category) h.Node {
		y := 8 + float64(i)*28
		return h.G(
			h.Elem("text", h.X("0"), h.Y(ff(y+14)), axisText, h.Text(i18n.BindT(ctx, "cat."+string(c)))),
			h.SVGRect(h.X("96"), h.Y(ff(y+2)), h.Attr("rx", "3"), h.Height("18"), h.Fill("var(--accent)"),
				h.BindAttr("width", func(t *rx.Track) string { return ff(300 * float64(sum.Get(t).Cat[i]) / float64(peak(t))) })),
			h.Elem("text", h.BindAttr("x", func(t *rx.Track) string { return ff(104 + 300*float64(sum.Get(t).Cat[i])/float64(peak(t))) }), h.Y(ff(y+15)), valueText,
				h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return sum.Get(t).Cat[i] }))))
	}
	items := []h.Item{chartSvg, h.ViewBox("0 0 520 " + ff(float64(len(menu.Categories))*28+12)), h.Attr("role", "img"), h.BindAttr("aria-label", i18n.BindT(ctx, "rep.by_category"))}
	for i, c := range menu.Categories {
		items = append(items, row(i, c))
	}
	return h.Section(chartBox, h.TestID("chart-cats"), h.H2(sx("font-size: 15px; font-weight: 800"), tr(ctx, "rep.by_category")), h.Svg(items...))
}

func serverTable(ctx context.Context, st *Store, sum *rx.Memo[report.Summary]) h.Node {
	return h.Section(chartBox, h.TestID("servers"), h.H2(sx("font-size: 15px; font-weight: 800"), tr(ctx, "rep.by_server")),
		h.Div(hscroll, h.Table(tbl,
			h.Thead(h.Tr(h.Th(tblHead, h.Attr("scope", "col"), tr(ctx, "rep.server")), h.Th(tblHead, tblNum, h.Attr("scope", "col"), tr(ctx, "rep.bills")),
				h.Th(tblHead, tblNum, h.Attr("scope", "col"), tr(ctx, "rep.sales")), h.Th(tblHead, tblNum, h.Attr("scope", "col"), tr(ctx, "rep.tips")))),
			h.Tbody(h.ForValues(func(t *rx.Track) []report.ServerTotals { return sum.Get(t).Servers }, func(_ context.Context, s report.ServerTotals) h.Node {
				return h.Tr(h.Td(tblCell, h.T(st.StaffName(s.Server))), h.Td(tblNum, h.T(strconv.Itoa(s.Bills))),
					h.Td(tblNum, h.Text(func(t *rx.Track) string { return st.MoneyAt(t, s.Sales) })), h.Td(tblNum, h.Text(func(t *rx.Track) string { return st.MoneyAt(t, s.Tips) })))
			})))))
}

func adjustments(ctx context.Context, st *Store, sum *rx.Memo[report.Summary]) h.Node {
	line := func(key string, f func(report.Summary) moneyAmount, id string) h.Node {
		return h.Div(rcRow, h.TestID(id), tr(ctx, key), h.Span(mono, h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return f(sum.Get(t)) }))))
	}
	return h.Section(chartBox, h.TestID("adjust"), h.H2(sx("font-size: 15px; font-weight: 800"), tr(ctx, "rep.adjust")),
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
}
