package restaurant

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Perf holds the honest, measured numbers shown on the performance panel.
// Every figure comes from a real measurement: wall-clock durations of the work
// done per tick, rows the reconciler actually changed, DOM nodes counted in the
// document, and the gap between animation frames.
type Perf struct {
	// RowsPerSec is rows repainted per second by the store reconciler.
	RowsPerSec *rx.Signal[int]
	// TickMs is the wall time of the last simulation-plus-sync tick, in tenths of a millisecond.
	TickMs *rx.Signal[int]
	// FrameMs is the average gap between animation frames, in tenths of a millisecond.
	FrameMs *rx.Signal[int]
	// WorstFrameMs is the longest frame gap in the last second, in tenths of a millisecond.
	WorstFrameMs *rx.Signal[int]
	// Nodes is the number of DOM elements in the document.
	Nodes *rx.Signal[int]
	// Owners is the number of live reactive owners (development builds only).
	Owners *rx.Signal[int]
	// Ticks is the number of ticks per second actually delivered.
	Ticks *rx.Signal[int]
	// Events is the number of domain mutations per second.
	Events *rx.Signal[int]

	rows, ticks, events int
	frames, frameSum    float64
	worst               float64
}

func newPerf(ctx context.Context) *Perf {
	return &Perf{RowsPerSec: rx.New(0), TickMs: rx.New(0), FrameMs: rx.New(0), WorstFrameMs: rx.New(0),
		Nodes: rx.New(0), Owners: rx.New(-1), Ticks: rx.New(0), Events: rx.New(0)}
}

// frame records one animation frame gap.
func (p *Perf) frame(dtMs float64) {
	p.frames++
	p.frameSum += dtMs
	p.worst = max(p.worst, dtMs)
}

// flush publishes the last second of measurements.
func (p *Perf) flush(nodes, owners int) {
	rx.Batch(context.Background(), func() {
		p.RowsPerSec.Set(p.rows)
		p.Ticks.Set(p.ticks)
		p.Events.Set(p.events)
		if p.frames > 0 {
			p.FrameMs.Set(int(p.frameSum / p.frames * 10))
			p.WorstFrameMs.Set(int(p.worst * 10))
		}
		p.Nodes.Set(nodes)
		p.Owners.Set(owners)
	})
	p.rows, p.ticks, p.events, p.frames, p.frameSum, p.worst = 0, 0, 0, 0, 0, 0
}

var _ = time.Now
