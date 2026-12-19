package restaurant

import (
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// baseRate is how many restaurant seconds pass per real second at 1x.
const baseRate = 10.0

// tickEvery is the real-time period of the service loop.
const tickEvery = 100 * time.Millisecond

// Start runs the service loop for the life of the owner: it advances the
// restaurant clock and, while the simulation runs, plays the guests and the
// kitchen. It must be called on the client only.
func (s *Store) Start() {
	last := time.Now()
	carry := 0.0
	rx.Every(s.ctx, tickEvery, func() {
		now := time.Now()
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
		if changed > 0 && s.saveSoon != nil {
			s.saveSoon()
		}
		s.Perf.TickMs.Set(int(time.Since(now).Microseconds() / 100))
	})
	rx.Every(s.ctx, time.Second, func() { s.Perf.flush(domNodes(), ownerCount()) })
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
