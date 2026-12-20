package restaurant

import (
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

// baseRate is how many restaurant seconds pass per real second at 1x.
const baseRate = 10.0

// tickEvery is the real-time period of the service loop.
const tickEvery = 100 * time.Millisecond

// Start runs the service loop for the life of the owner: it advances the
// restaurant clock and, while the simulation runs, plays the guests and the
// kitchen. It must be called on the client only.
//
// The shell calls Start every time it renders, which is every navigation, so
// only the first call starts the loop: a second loop would run the same
// evening twice as fast and double the work of every tick.
func (s *Store) Start() {
	if s.started {
		return
	}
	s.started = true
	raf := graphics.NewRAF()
	raf.Subscribe(func(dt float64) bool { s.Perf.frame(dt); return true })
	last := time.Now()
	lastFlush := last
	carry := 0.0
	// One timer runs the clock and publishes the measurements, so a single
	// goroutine owns the Perf counters on native builds as well as in the browser.
	rx.Every(s.ctx, tickEvery, func() {
		now := time.Now()
		if s.Hidden.Peek() {
			// A tab in the background holds the evening where it was: the time
			// away is dropped, not caught up on when the tab returns.
			last = now
			return
		}
		if now.Sub(lastFlush) >= time.Second {
			lastFlush = now
			s.Perf.flush(domNodes(), ownerCount())
		}
		dt := now.Sub(last).Seconds()
		last = now
		dt = min(dt, 1.0)
		rate := 1.0
		running := s.Running.Peek()
		if running {
			rate = baseRate * float64(s.Speed.Peek())
		}
		carry += dt * rate
		adv := int64(carry)
		if adv <= 0 {
			return
		}
		carry -= float64(adv)
		s.Perf.ticks++
		before := s.W.Next
		if running {
			s.Sim.Rush = s.Rush.Peek()
			s.Sim.Step(s.W, adv)
		} else {
			s.W.Advance(adv)
		}
		changed := s.sync()
		s.Perf.rows += changed
		s.Perf.events += s.W.Next.Order - before.Order + s.W.Next.Ticket - before.Ticket + s.W.Next.Payment - before.Payment
		// A tick that touched nothing saves nothing, however many seconds passed.
		if s.touched && s.saveSoon != nil {
			s.touched = false
			s.saveSoon()
		}
		s.Perf.TickMs.Set(int(time.Since(now).Microseconds() / 100))
	})
}

// Play starts or resumes the simulation.
func (s *Store) Play() {
	s.Following.Set(false)
	s.Running.Set(true)
	s.saveSoon()
}

// Pause stops the simulation; the restaurant clock keeps running at 1x.
func (s *Store) Pause() {
	s.Running.Set(false)
	s.saveSoon()
}
