package anim

import (
	"context"
	"math"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

const maxSpringSubstepMs = 8.0

// SpringConfig configures the damped harmonic oscillator used by SpringSignal.
type SpringConfig struct {
	Stiffness float64
	Damping   float64
	Mass      float64
	Precision float64
}

var (
	// SpringDefault is a balanced spring suitable for general UI transitions.
	SpringDefault = SpringConfig{Stiffness: 170, Damping: 26, Mass: 1, Precision: 0.01}
	// SpringSmooth is critically damped (damping ratio 1): it approaches its target
	// without overshooting and settles as fast as that allows. Use it for values shown to
	// the user, such as counters and progress, that must never pass their target.
	SpringSmooth = SpringConfig{Stiffness: 100, Damping: 20, Mass: 1, Precision: 0.01}
	// SpringSnappy is a fast, responsive spring for micro-interactions. It is
	// under-damped (damping ratio about 0.81) and overshoots its target before
	// settling, so do not drive numeric values shown to the user (counters,
	// progress) with it; the value dips below and above the target on the way.
	SpringSnappy = SpringConfig{Stiffness: 300, Damping: 28, Mass: 1, Precision: 0.01}
	// SpringGentle is a slower, softer spring for large layout transitions.
	SpringGentle = SpringConfig{Stiffness: 120, Damping: 20, Mass: 1, Precision: 0.01}
	// SpringBouncy is an underdamped spring with noticeable overshoot.
	SpringBouncy = SpringConfig{Stiffness: 220, Damping: 12, Mass: 1, Precision: 0.01}
)

var frameSchedulerKey = rx.NewKey[*graphics.FrameScheduler]()

// WithFrameScheduler binds a shared *graphics.FrameScheduler into ctx so
// multiple SpringSignals multiplex onto a single requestAnimationFrame loop.
func WithFrameScheduler(ctx context.Context, sched *graphics.FrameScheduler) context.Context {
	if sched == nil {
		return ctx
	}
	return rx.Provide(ctx, frameSchedulerKey, sched)
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func normalizeSpringConfig(cfg SpringConfig) SpringConfig {
	if cfg == (SpringConfig{}) {
		return SpringDefault
	}
	if !isFinite(cfg.Stiffness) || cfg.Stiffness <= 0 {
		cfg.Stiffness = SpringDefault.Stiffness
	}
	if !isFinite(cfg.Damping) || cfg.Damping < 0 {
		cfg.Damping = SpringDefault.Damping
	}
	if !isFinite(cfg.Mass) || cfg.Mass <= 0 {
		cfg.Mass = 1
	}
	if !isFinite(cfg.Precision) || cfg.Precision <= 0 {
		cfg.Precision = SpringDefault.Precision
	}
	return cfg
}

// SpringSignal is a physics-driven reactive float64 signal implementing rx.Read[float64].
// It clamps frame deltas to <= 50ms with fixed-dt substepping, idles at 0% CPU
// when settled, and snaps immediately when prefers-reduced-motion is active.
type SpringSignal struct {
	cfg         SpringConfig
	posSig      *rx.Signal[float64]
	settledSig  *rx.Signal[bool]
	reducedPref rx.Getter[bool]

	sched    *graphics.FrameScheduler
	ownSched bool

	mu        sync.Mutex
	pos       float64
	vel       float64
	targetVal float64
	settled   bool
	disposed  bool
	cancelSub func()
}

// NewSpringSignal creates a SpringSignal tracking target(t) under ctx.
func NewSpringSignal(ctx context.Context, cfg SpringConfig, target rx.Getter[float64]) *SpringSignal {
	cfg = normalizeSpringConfig(cfg)
	initial := 0.0
	if target != nil {
		initial = target(rx.Untracked())
	}
	if !isFinite(initial) {
		initial = 0.0
	}

	sched, ok := rx.Use(ctx, frameSchedulerKey)
	ownSched := false
	if !ok || sched == nil {
		sched = graphics.NewFrameScheduler()
		ownSched = true
	}

	s := &SpringSignal{
		cfg:         cfg,
		posSig:      rx.New(initial),
		settledSig:  rx.New(true),
		reducedPref: MotionPreference(ctx),
		sched:       sched,
		ownSched:    ownSched,
		pos:         initial,
		targetVal:   initial,
		settled:     true,
	}

	if o, hasOwner := rx.OwnerFromContext(ctx); hasOwner && !o.Disposed() {
		o.OnCleanup(s.dispose)
		rx.WatchSync(ctx, func(t *rx.Track) {
			reduced := s.reducedPref(t)
			nextTarget := initial
			if target != nil {
				nextTarget = target(t)
			}
			s.onTargetChange(nextTarget, reduced)
		})
	}

	return s
}

func (s *SpringSignal) onTargetChange(nextTarget float64, reduced bool) {
	if !isFinite(nextTarget) {
		return
	}
	if reduced {
		s.Snap(nextTarget)
		return
	}

	s.mu.Lock()
	if s.disposed {
		s.mu.Unlock()
		return
	}
	s.targetVal = nextTarget
	needRun := math.Abs(s.pos-s.targetVal) > s.cfg.Precision || math.Abs(s.vel) > s.cfg.Precision
	if !needRun {
		s.pos = nextTarget
		s.vel = 0
		s.settled = true
		cancel := s.cancelSub
		s.cancelSub = nil
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		s.posSig.Set(nextTarget)
		s.settledSig.Set(true)
		return
	}
	s.settled = false
	needSub := s.cancelSub == nil
	s.mu.Unlock()

	s.settledSig.Set(false)
	if needSub {
		s.ensureSubscribed()
	}
}

// Get reads the current spring position and subscribes t.
func (s *SpringSignal) Get(t *rx.Track) float64 {
	return s.posSig.Get(t)
}

// Peek reads the current spring position without tracking dependencies.
func (s *SpringSignal) Peek() float64 {
	return s.posSig.Peek()
}

// IsSettled reports whether the spring has converged to its target and subscribed t.
func (s *SpringSignal) IsSettled(t *rx.Track) bool {
	return s.settledSig.Get(t)
}

// SetVelocity injects an instantaneous velocity (in units/second) into the spring.
func (s *SpringSignal) SetVelocity(v float64) {
	if !isFinite(v) || s.reducedPref(rx.Untracked()) {
		return
	}

	s.mu.Lock()
	if s.disposed {
		s.mu.Unlock()
		return
	}
	s.vel = v
	needRun := math.Abs(s.pos-s.targetVal) > s.cfg.Precision || math.Abs(s.vel) > s.cfg.Precision
	if !needRun {
		s.mu.Unlock()
		return
	}
	s.settled = false
	needSub := s.cancelSub == nil
	s.mu.Unlock()

	s.settledSig.Set(false)
	if needSub {
		s.ensureSubscribed()
	}
}

// Snap immediately sets the spring position and target to v, zeros velocity,
// marks the spring settled, and unsubscribes from the frame loop.
func (s *SpringSignal) Snap(v float64) {
	if !isFinite(v) {
		return
	}
	s.mu.Lock()
	if s.disposed {
		s.mu.Unlock()
		return
	}
	s.pos = v
	s.targetVal = v
	s.vel = 0
	s.settled = true
	cancel := s.cancelSub
	s.cancelSub = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.posSig.Set(v)
	s.settledSig.Set(true)
}

// Step advances the spring physics deterministically by dtMs milliseconds
// (clamped to <= 50ms with fixed-dt substepping).
func (s *SpringSignal) Step(dtMs float64) {
	_, cancel := s.stepInternal(dtMs)
	if cancel != nil {
		cancel()
	}
}

func (s *SpringSignal) stepInternal(dtMs float64) (settled bool, cancel func()) {
	if !isFinite(dtMs) {
		s.mu.Lock()
		settled = s.settled
		s.mu.Unlock()
		return settled, nil
	}
	clamped := graphics.ClampDeltaMs(dtMs)
	if math.IsNaN(clamped) || clamped <= 0 {
		s.mu.Lock()
		settled = s.settled
		s.mu.Unlock()
		return settled, nil
	}

	s.mu.Lock()
	if s.disposed || s.settled {
		s.mu.Unlock()
		return true, nil
	}

	pos := s.pos
	vel := s.vel
	target := s.targetVal
	stiffness := s.cfg.Stiffness
	damping := s.cfg.Damping
	mass := s.cfg.Mass
	precision := s.cfg.Precision

	remaining := clamped
	for remaining > 0 {
		subMs := remaining
		if subMs > maxSpringSubstepMs {
			subMs = maxSpringSubstepMs
		}
		remaining -= subMs

		dtSec := subMs / 1000.0
		force := -stiffness * (pos - target)
		dampingForce := -damping * vel
		accel := (force + dampingForce) / mass
		vel += accel * dtSec
		pos += vel * dtSec
	}

	if !isFinite(pos) || !isFinite(vel) {
		pos = target
		vel = 0
	}

	nowSettled := math.Abs(pos-target) <= precision && math.Abs(vel) <= precision
	if nowSettled {
		pos = target
		vel = 0
	}
	s.pos = pos
	s.vel = vel
	s.settled = nowSettled
	if nowSettled {
		cancel = s.cancelSub
		s.cancelSub = nil
	}
	s.mu.Unlock()

	s.posSig.Set(pos)
	s.settledSig.Set(nowSettled)
	return nowSettled, cancel
}

func (s *SpringSignal) ensureSubscribed() {
	s.mu.Lock()
	if s.disposed || s.settled || s.cancelSub != nil || s.sched == nil {
		s.mu.Unlock()
		return
	}
	sched := s.sched
	s.mu.Unlock()

	cancel := sched.Subscribe(func(dtMs float64) bool {
		settled, _ := s.stepInternal(dtMs)
		return !settled
	})

	s.mu.Lock()
	if s.disposed || s.settled {
		s.mu.Unlock()
		cancel()
		return
	}
	if s.cancelSub != nil {
		// Another concurrent call subscribed first; keep existing and cancel duplicate.
		s.mu.Unlock()
		cancel()
		return
	}
	s.cancelSub = cancel
	s.mu.Unlock()
}

func (s *SpringSignal) dispose() {
	s.mu.Lock()
	if s.disposed {
		s.mu.Unlock()
		return
	}
	s.disposed = true
	cancel := s.cancelSub
	s.cancelSub = nil
	ownSched := s.ownSched
	sched := s.sched
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if ownSched && sched != nil {
		sched.Close()
	}
}
