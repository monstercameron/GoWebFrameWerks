package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

var (
	simCols = css.Style(css.Decls("display: grid; grid-template-columns: minmax(0, 420px) minmax(0, 1fr); gap: var(--s4); align-items: start"), css.Media(tabletQuery, css.Decls("grid-template-columns: minmax(0, 1fr)")))
)

var speeds = []int{1, 2, 5, 10, 20, 50}

// simPage controls the service simulation and shows the measured performance
// of the running app. The numbers are real: nothing here is estimated.
func simPage(ctx context.Context, _ *router.Context) h.Node {
	st := useStore(ctx)
	seedText := rx.New(strconv.FormatUint(seed, 10))
	off := st.Following.Get
	tenth := func(f func(*Perf) *rx.Signal[int]) rx.Getter[string] {
		return func(t *rx.Track) string {
			v := f(st.Perf).Get(t)
			return strconv.Itoa(v/10) + "." + strconv.Itoa(v%10)
		}
	}
	num := func(f func(*Perf) *rx.Signal[int]) rx.Getter[string] {
		return func(t *rx.Track) string { return strconv.Itoa(f(st.Perf).Get(t)) }
	}
	tile := func(id, key, noteKey string, val rx.Getter[string]) widgets.StatItem {
		return widgets.StatItem{Label: msg(key), Value: live(val), Note: msg(noteKey), Attrs: testID(id)}
	}
	speedOptions := make([]kit.Option, 0, len(speeds))
	for _, v := range speeds {
		speedOptions = append(speedOptions, kit.Option{Value: strconv.Itoa(v), Label: kit.Lit("×" + strconv.Itoa(v)), Attrs: testID("speed-" + strconv.Itoa(v))})
	}
	speed := mirror(ctx, func(t *rx.Track) string { return strconv.Itoa(st.Speed.Get(t)) }, func(v string) {
		n, _ := strconv.Atoi(v)
		st.Speed.Set(n)
		st.saveSoon()
	})
	restart := func() {
		if n, err := strconv.ParseUint(seedText.Peek(), 10, 64); err == nil {
			st.Reset(n)
			st.Notify("sim.restarted", seedText.Peek())
		} else {
			st.Notify("sim.bad_seed", "")
		}
	}
	return h.Div(h.TestID("sim-page"),
		pageHeader(ctx, "sim.title"),
		h.Div(simCols,
			widgets.Card(ctx, widgets.CardOpts{Common: kit.Common{Attrs: append(testID("sim-controls"), h.BindAttr("aria-label", i18n.BindT(ctx, "sim.controls")))}, HeadingLevel: 2,
				Body: func(ctx context.Context) h.Node {
					return h.Div(colFlex,
						h.If(off, func(ctx context.Context) h.Node {
							return widgets.Alert(ctx, widgets.AlertOpts{Tone: widgets.ToneInfo, Text: msg("sim.following_long")})
						}),
						h.P(muted, tr(ctx, "sim.help")),
						h.Div(wrapRow,
							h.IfElse(st.Running.Get, func(ctx context.Context) h.Node {
								return button(ctx, "sim-pause", kit.Primary, msg("sim.pause"), "pause", st.Pause)
							}, func(ctx context.Context) h.Node {
								return button(ctx, "sim-start", kit.Primary, msg("sim.start"), "sim", st.Play)
							}),
							kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Attrs: testID("sim-rush")}, Label: msg("sim.rush"), Variant: kit.Secondary, Leading: glyph("flame"), Pressed: st.Rush.Get,
								OnClick: func() { st.Rush.Set(!st.Rush.Peek()); st.Sim.Rush = st.Rush.Peek(); st.saveSoon() }})),
						kit.Segmented(ctx, kit.SegmentedOpts{Label: msg("sim.speed"), Value: speed, Options: speedOptions, Wrap: true}),
						h.Div(colFlex,
							kit.TextField(ctx, kit.TextFieldOpts{Common: kit.Common{ID: "seed", Attrs: testID("sim-seed"), Description: msg("sim.seed_hint")}, Label: msg("sim.seed"), Value: seedText, InputMode: "numeric", Autocomplete: "off"}),
							h.Div(wrapRow, button(ctx, "sim-restart", kit.Secondary, msg("sim.restart"), "undo", restart))))
				}}),
			h.Section(h.TestID("perf"), h.BindAttr("aria-label", i18n.BindT(ctx, "perf.title")),
				h.P(muted, tr(ctx, "perf.help")),
				widgets.StatGrid(ctx, widgets.StatGridOpts{Label: msg("perf.title"), Columns: 3, Items: []widgets.StatItem{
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
					})}}))))
}
