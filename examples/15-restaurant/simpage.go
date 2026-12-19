package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	simCols    = sx("display: grid; grid-template-columns: minmax(0, 420px) minmax(0, 1fr); gap: var(--s4); align-items: start", tablet("grid-template-columns: minmax(0, 1fr)"))
	simPanel   = sx("padding: var(--s5); display: flex; flex-direction: column; gap: var(--s4)", card)
	metricGrid = sx("display: grid; grid-template-columns: repeat(auto-fill, minmax(170px, 1fr)); gap: var(--s3)")
	metric     = sx("display: flex; flex-direction: column; gap: 2px; padding: var(--s3) var(--s4); border-radius: var(--r2); background: var(--surface-2); border: 1px solid var(--line)")
	metricVal  = sx("font-family: var(--font-display); font-size: 30px; font-weight: 700; line-height: 1.1; font-variant-numeric: tabular-nums")
	metricNote = sx("font-size: 12px; color: var(--ink-3); font-weight: 600")
)

var speeds = []int{1, 2, 5, 10, 20, 50}

// simPage controls the service simulation and shows the measured performance
// of the running app. The numbers are real: nothing here is estimated.
func simPage(ctx context.Context, _ *router.Context) h.Node {
	st := useStore(ctx)
	seedText := rx.New(strconv.FormatUint(seed, 10))
	off := func(t *rx.Track) bool { return st.Following.Get(t) }
	tenth := func(f func(*Perf) *rx.Signal[int]) rx.Getter[string] {
		return func(t *rx.Track) string {
			v := f(st.Perf).Get(t)
			return strconv.Itoa(v/10) + "." + strconv.Itoa(v%10)
		}
	}
	num := func(f func(*Perf) *rx.Signal[int]) rx.Getter[string] {
		return func(t *rx.Track) string { return strconv.Itoa(f(st.Perf).Get(t)) }
	}
	tile := func(id, key, noteKey string, val rx.Getter[string]) h.Node {
		return h.Div(metric, h.TestID(id), h.Div(statLabel, tr(ctx, key)), h.Div(metricVal, h.Text(val)), h.Div(metricNote, tr(ctx, noteKey)))
	}
	return h.Div(h.TestID("sim-page"),
		pageHeader(ctx, "sim.title"),
		h.Div(simCols,
			h.Section(simPanel, h.TestID("sim-controls"), h.BindAttr("aria-label", i18n.BindT(ctx, "sim.controls")),
				h.If(off, func(context.Context) h.Node { return h.Div(statusBox, icon("globe"), tr(ctx, "sim.following_long")) }),
				h.P(muted, tr(ctx, "sim.help")),
				h.Div(wrapRow,
					h.IfElse(func(t *rx.Track) bool { return st.Running.Get(t) }, func(context.Context) h.Node {
						return h.Button(btnPrimary, h.Type("button"), h.TestID("sim-pause"), icon("pause"), tr(ctx, "sim.pause"), h.Click(st.Pause))
					}, func(context.Context) h.Node {
						return h.Button(btnPrimary, h.Type("button"), h.TestID("sim-start"), icon("sim"), tr(ctx, "sim.start"), h.Click(st.Play))
					}),
					h.Button(btnToggle, h.Type("button"), h.TestID("sim-rush"), h.BindAttr("aria-pressed", boolStr(st.Rush.Get)), icon("flame"), tr(ctx, "sim.rush"),
						h.Click(func() { st.Rush.Set(!st.Rush.Peek()); st.Sim.Rush = st.Rush.Peek(); st.saveSoon() }))),
				h.Div(colFlex, sx("gap: var(--s2)"), h.Div(boxTitle, tr(ctx, "sim.speed")),
					h.Div(wrapRow, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "sim.speed")), h.ForValues(func(*rx.Track) []int { return speeds }, func(_ context.Context, v int) h.Node {
						return h.Button(btnToggle, h.Type("button"), h.TestID("speed-"+strconv.Itoa(v)), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return st.Speed.Get(t) == v })),
							h.Click(func() { st.Speed.Set(v); st.saveSoon() }), h.T("×"+strconv.Itoa(v)))
					}))),
				h.Div(field, h.Label(h.HtmlFor("seed"), tr(ctx, "sim.seed")),
					h.Div(wrapRow, h.Input(input, h.ID("seed"), h.Type("text"), h.TestID("sim-seed"), h.Attr("inputmode", "numeric"), h.Attr("autocomplete", "off"), h.BindValue(seedText)),
						h.Button(btnBase, h.Type("button"), h.TestID("sim-restart"), icon("undo"), tr(ctx, "sim.restart"), h.Click(func() {
							if n, err := strconv.ParseUint(seedText.Peek(), 10, 64); err == nil {
								st.Reset(n)
								st.Notify("sim.restarted", seedText.Peek())
							} else {
								st.Notify("sim.bad_seed", "")
							}
						}))),
					h.Div(metricNote, tr(ctx, "sim.seed_hint")))),
			h.Section(simPanel, h.TestID("perf"), h.BindAttr("aria-label", i18n.BindT(ctx, "perf.title")),
				h.H2(setTitle, tr(ctx, "perf.title")), h.P(muted, tr(ctx, "perf.help")),
				h.Div(metricGrid,
					tile("perf-ticks", "perf.ticks", "perf.ticks_note", num(func(p *Perf) *rx.Signal[int] { return p.Ticks })),
					tile("perf-rows", "perf.rows", "perf.rows_note", num(func(p *Perf) *rx.Signal[int] { return p.RowsPerSec })),
					tile("perf-events", "perf.events", "perf.events_note", num(func(p *Perf) *rx.Signal[int] { return p.Events })),
					tile("perf-tick", "perf.tick_ms", "perf.tick_note", tenth(func(p *Perf) *rx.Signal[int] { return p.TickMs })),
					tile("perf-frame", "perf.frame_ms", "perf.frame_note", tenth(func(p *Perf) *rx.Signal[int] { return p.FrameMs })),
					tile("perf-worst", "perf.worst_ms", "perf.worst_note", tenth(func(p *Perf) *rx.Signal[int] { return p.WorstFrameMs })),
					tile("perf-nodes", "perf.nodes", "perf.nodes_note", num(func(p *Perf) *rx.Signal[int] { return p.Nodes })),
					tile("perf-owners", "perf.owners", "perf.owners_note", func(t *rx.Track) string {
						if v := st.Perf.Owners.Get(t); v >= 0 {
							return strconv.Itoa(v)
						}
						return tt(ctx, t, "perf.na")
					})))))
}
