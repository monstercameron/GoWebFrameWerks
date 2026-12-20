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

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// historySize is how many past bills the history screen holds.
const historySize = 10000

// historyChunk is how many bills are generated per timer tick. rx.Every waits after each chunk
// returns, so the browser paints and handles input between chunks.
const historyChunk = 250

var (
	histBar    = css.Style(css.Decls("display: flex; flex-wrap: wrap; gap: var(--s3); align-items: end; margin-bottom: var(--s3)"))
	histGrid   = css.Style(css.Decls("display: grid; grid-template-columns: 84px 150px 64px minmax(110px, 1fr) 64px 84px 100px 90px; align-items: center; column-gap: var(--s3); min-width: 800px; padding: 0 var(--s3)"))
	histHead   = css.Style(histGrid, css.Decls("min-height: 44px; border-bottom: 2px solid var(--line-strong); background: var(--surface-2); font-size: 12.5px; font-weight: 800; color: var(--ink-2)"))
	histRow    = css.Style(histGrid, css.Decls("height: 44px; border-bottom: 1px solid var(--line); font-size: 14px; font-variant-numeric: tabular-nums"))
	sortBtn    = css.Style(css.Decls("display: inline-flex; align-items: center; gap: 4px; min-height: 44px; border: 0; background: transparent; color: inherit; font: inherit; cursor: pointer; padding: 0"), focusRing)
	histSearch = css.Style(css.Decls("min-width: 260px; flex: 1"))
	histLoad   = css.Style(css.Decls("min-width: 220px"))
	histFrame  = css.Style(css.Decls("border: 1px solid var(--line); border-radius: var(--r3); background: var(--surface); overflow-x: auto"))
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
	var (
		shown   []pos.Record
		applied report.Query
		done    int
	)
	rx.WatchSync(ctx, func(t *rx.Track) {
		// HistLoad is set after each chunk is appended, so it alone wakes this watch. Reading the
		// list tracked would wake it a second time per chunk and redo the filter and sort twice.
		st.HistLoad.Get(t)
		n := st.HistAll.PeekLen()
		q := report.Query{Text: typed(t), Server: server.Get(t), Tender: tender.Get(t), Sort: report.Column(col.Get(t)), Desc: desc.Get(t)}
		// Sorting every bill loaded so far after each chunk made the load quadratic. While the
		// query is unchanged the rows shown are already ordered, so each chunk is ordered alone
		// and merged in; the result equals ordering all the bills at once.
		switch {
		case q != applied || n < done:
			shown, applied = report.Apply(st.HistAll.PeekAll(), q), q
		case n > done:
			chunk := make([]pos.Record, 0, n-done)
			for i := done; i < n; i++ {
				r, _ := st.HistAll.PeekAt(i)
				chunk = append(chunk, r)
			}
			shown = report.Merge(shown, report.Apply(chunk, q), q)
		}
		done = n
		rows.SetAll(shown)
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
		}), tr(ctx, key), h.Span(inlineBox, h.Text(func(t *rx.Track) string {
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
	servers := make([]kit.Option, 0, len(st.W.Staff)+1)
	servers = append(servers, kit.Option{Value: "", Label: msg("hist.all_servers")})
	for _, m := range st.W.Staff {
		servers = append(servers, kit.Option{Value: m.ID, Label: kit.Lit(m.Name)})
	}
	return h.Div(h.TestID("history"),
		pageHeader(ctx, "hist.title", widgets.Badge(ctx, widgets.BadgeOpts{Common: kit.Common{Attrs: testID("hist-count")},
			Label: live(i18n.BindPlural(ctx, "bills", func(t *rx.Track) float64 { return float64(rows.Len(t)) }))})),
		h.Div(histBar,
			h.Div(histSearch, kit.SearchField(ctx, kit.SearchFieldOpts{Common: kit.Common{ID: "hist-q", Attrs: testID("hist-search")}, Label: msg("hist.search"), Value: text,
				Placeholder: msg("hist.search_ph"), Clearable: true})),
			kit.Select(ctx, kit.SelectOpts{Common: kit.Common{ID: "hist-server", Attrs: testID("hist-server")}, Label: msg("hist.server"), Value: server, Options: servers}),
			kit.Select(ctx, kit.SelectOpts{Common: kit.Common{ID: "hist-tender", Attrs: testID("hist-tender")}, Label: msg("hist.tender"), Value: tender, Options: []kit.Option{
				{Value: "", Label: msg("hist.all_tenders")}, {Value: "cash", Label: msg("tender.cash")}, {Value: "card", Label: msg("tender.card")}}}),
			h.If(loading, func(ctx context.Context) h.Node {
				return h.Div(histLoad, kit.Progress(ctx, kit.ProgressOpts{Label: live(func(t *rx.Track) string {
					return tt(ctx, t, "hist.loading", i18n.Int("done", st.HistLoad.Get(t)), i18n.Int("total", historySize))
				}), Value: func(t *rx.Track) float64 { return float64(st.HistLoad.Get(t)) }, Max: historySize}))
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
						h.Span(h.Role("cell"), weight800, h.Text(st.MoneyFn(func(*rx.Track) moneyAmount { return r.Total }))),
						h.Span(h.Role("cell"), h.Text(st.MoneyFn(func(*rx.Track) moneyAmount { return r.Tip }))))
				})))
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
