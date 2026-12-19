package restaurant

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/report"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/sim"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

// historySize is how many past bills the history screen holds.
const historySize = 10000

// historyChunk is how many bills are generated per timer tick, so loading
// never blocks the page for more than a few milliseconds.
const historyChunk = 500

var (
	histBar   = sx("display: flex; flex-wrap: wrap; gap: var(--s3); align-items: end; margin-bottom: var(--s3)")
	histGrid  = sx("display: grid; grid-template-columns: 84px 150px 64px minmax(110px, 1fr) 64px 84px 100px 90px; align-items: center; column-gap: var(--s3); min-width: 800px; padding: 0 var(--s3)")
	histHead  = sx("min-height: 44px; border-bottom: 2px solid var(--line-strong); background: var(--surface-2); font-size: 12.5px; font-weight: 800; color: var(--ink-2)", histGrid)
	histRow   = sx("height: 44px; border-bottom: 1px solid var(--line); font-size: 14px; font-variant-numeric: tabular-nums", histGrid)
	sortBtn   = sx("display: inline-flex; align-items: center; gap: 4px; min-height: 44px; border: 0; background: transparent; color: inherit; font: inherit; cursor: pointer; padding: 0", focusRing)
	histFrame = sx("border: 1px solid var(--line); border-radius: var(--r3); background: var(--surface); overflow-x: auto")
	progress  = sx("height: 6px; border-radius: 3px; background: var(--surface-3); overflow: hidden; width: 220px")
	progBar   = sx("height: 100%; background: var(--accent); width: var(--p)")
)

// loadHistory generates the 10,000 past bills the first time they are needed.
// The bills come from a seeded generator, so every visit sees the same book.
func (s *Store) loadHistory() {
	if s.HistLoad.Peek() > 0 {
		return
	}
	s.HistLoad.Set(1)
	var cancel func()
	have := 0
	cancel = rx.Every(s.ctx, 20*time.Millisecond, func() {
		to := min(have+historyChunk, historySize)
		s.HistAll.Append(sim.HistoryChunk(seed, have, to, s.Menu, pos.DefaultSettings())...)
		have = to
		s.HistLoad.Set(have)
		if have >= historySize {
			cancel()
		}
	})
}

// historyPage is the searchable, sortable, filterable book of past bills.
func historyPage(ctx context.Context, _ *router.Context) h.Node {
	st := useStore(ctx)
	st.loadHistory()
	text, server, tender := rx.New(""), rx.New(""), rx.New("")
	col, desc := rx.New(string(report.ByTime)), rx.New(true)
	typed := rx.Deferred(ctx, text.Get)
	rows := rx.NewKeyedList(nil, func(r pos.Record) int { return r.ID })
	rx.WatchSync(ctx, func(t *rx.Track) {
		all := st.HistAll.All(t)
		st.HistLoad.Get(t)
		q := report.Query{Text: typed(t), Server: server.Get(t), Tender: tender.Get(t), Sort: report.Column(col.Get(t)), Desc: desc.Get(t)}
		rows.SetAll(report.Apply(all, q))
	})
	dateOpts := intl.DateTimeOptions{DateStyle: "short", TimeStyle: "short", TimeZone: "UTC"}
	sortHead := func(c report.Column, key string) h.Node {
		return h.Span(h.Role("columnheader"), h.BindAttr("aria-sort", func(t *rx.Track) string {
			if col.Get(t) != string(c) {
				return "none"
			}
			if desc.Get(t) {
				return "descending"
			}
			return "ascending"
		}), h.Button(sortBtn, h.Type("button"), h.TestID("sort-"+string(c)), h.Click(func() {
			if col.Peek() == string(c) {
				desc.Set(!desc.Peek())
				return
			}
			col.Set(string(c))
			desc.Set(c == report.ByTime || c == report.ByTotal || c == report.ByTip)
		}), tr(ctx, key), h.Span(sx("display: inline-flex"), h.Text(func(t *rx.Track) string {
			if col.Get(t) != string(c) {
				return ""
			}
			if desc.Get(t) {
				return "▼"
			}
			return "▲"
		}))))
	}
	loading := func(t *rx.Track) bool { return st.HistLoad.Get(t) < historySize }
	return h.Div(h.TestID("history"),
		pageHeader(ctx, "hist.title", h.Span(chip, h.TestID("hist-count"), h.Text(i18n.BindPlural(ctx, "bills", func(t *rx.Track) float64 { return float64(rows.Len(t)) })))),
		h.Div(histBar,
			h.Div(field, sx("min-width: 260px; flex: 1"), h.Label(h.HtmlFor("hist-q"), tr(ctx, "hist.search")),
				h.Input(input, h.ID("hist-q"), h.Type("search"), h.TestID("hist-search"), h.Attr("autocomplete", "off"), h.BindAttr("placeholder", i18n.BindT(ctx, "hist.search_ph")), h.BindValue(text))),
			h.Div(field, h.Label(h.HtmlFor("hist-server"), tr(ctx, "hist.server")),
				h.Select(input, h.ID("hist-server"), h.TestID("hist-server"), h.BindSelect(server), h.Option(h.Value(""), tr(ctx, "hist.all_servers")),
					h.ForValues(func(*rx.Track) []pos.Staff { return st.W.Staff }, func(_ context.Context, s pos.Staff) h.Node { return h.Option(h.Value(s.ID), h.T(s.Name)) }))),
			h.Div(field, h.Label(h.HtmlFor("hist-tender"), tr(ctx, "hist.tender")),
				h.Select(input, h.ID("hist-tender"), h.TestID("hist-tender"), h.BindSelect(tender), h.Option(h.Value(""), tr(ctx, "hist.all_tenders")),
					h.Option(h.Value("cash"), tr(ctx, "tender.cash")), h.Option(h.Value("card"), tr(ctx, "tender.card")))),
			h.If(loading, func(context.Context) h.Node {
				return h.Div(colFlex, sx("gap: var(--s1)"), h.Div(muted, h.Text(func(t *rx.Track) string {
					return tt(ctx, t, "hist.loading", i18n.Int("done", st.HistLoad.Get(t)), i18n.Int("total", historySize))
				})), h.Div(progress, h.Role("progressbar"), h.Div(progBar, css.BindPercent("--p", func(t *rx.Track) float64 { return float64(st.HistLoad.Get(t)) * 100 / historySize }))))
			})),
		h.Div(histFrame, h.Role("table"), h.BindAttr("aria-label", i18n.BindT(ctx, "hist.title")), h.Aria("rowcount", strconv.Itoa(historySize)),
			h.Div(histHead, h.Role("row"),
				sortHead(report.ByID, "hist.c_bill"), sortHead(report.ByTime, "hist.c_time"), sortHead(report.ByTable, "hist.c_table"), sortHead(report.ByServer, "hist.c_server"),
				sortHead(report.ByCovers, "hist.c_covers"), h.Span(h.Role("columnheader"), tr(ctx, "hist.c_tender")), sortHead(report.ByTotal, "hist.c_total"), sortHead(report.ByTip, "hist.c_tip")),
			virtual.List(ctx, rows, virtual.Options{ItemHeight: 44, Height: css.Px(520), Overscan: 6},
				func(ctx context.Context, row rx.Read[pos.Record], _ rx.Read[int]) h.Node {
					r := row.Peek()
					tenderKey := "tender.card"
					switch {
					case r.Cash > 0 && r.Card > 0:
						tenderKey = "hist.split"
					case r.Cash > 0:
						tenderKey = "tender.cash"
					}
					return h.Div(histRow, h.Role("row"), h.TestID("hist-row"),
						h.Span(h.Role("cell"), h.T("#"+strconv.Itoa(abs(r.ID)))),
						h.Span(h.Role("cell"), h.Text(i18n.BindDateTime(ctx, func(*rx.Track) time.Time { return time.Unix(r.Time, 0).UTC() }, dateOpts))),
						h.Span(h.Role("cell"), h.T(r.Table)),
						h.Span(h.Role("cell"), h.T(st.StaffName(r.Server))),
						h.Span(h.Role("cell"), h.T(strconv.Itoa(r.Covers))),
						h.Span(h.Role("cell"), tr(ctx, tenderKey)),
						h.Span(h.Role("cell"), sx("font-weight: 800"), h.Text(st.MoneyFn(func(*rx.Track) moneyAmount { return r.Total }))),
						h.Span(h.Role("cell"), h.Text(st.MoneyFn(func(*rx.Track) moneyAmount { return r.Tip }))))
				})))
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
