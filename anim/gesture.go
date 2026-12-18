package anim

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	defaultVelocityProjection = 0.15
	dragVelocityTimeConstant  = 0.04
)

// DragConfig configures gesture/drag spring physics, optional bounds with
// rubber-banding, and velocity-projected snap points.
type DragConfig struct {
	Min                float64
	Max                float64
	HasBounds          bool
	RubberBand         float64
	SnapPoints         []float64
	Spring             SpringConfig
	VelocityProjection float64
}

func normalizeDragConfig(cfg DragConfig) DragConfig {
	cfg.Spring = normalizeSpringConfig(cfg.Spring)
	if !isFinite(cfg.VelocityProjection) || cfg.VelocityProjection <= 0 {
		cfg.VelocityProjection = defaultVelocityProjection
	}
	if !isFinite(cfg.RubberBand) || cfg.RubberBand < 0 {
		cfg.RubberBand = 0
	} else if cfg.RubberBand > 1 {
		cfg.RubberBand = 1
	}
	if cfg.HasBounds {
		if !isFinite(cfg.Min) || !isFinite(cfg.Max) {
			cfg.HasBounds = false
			cfg.Min = 0
			cfg.Max = 0
		} else if cfg.Min > cfg.Max {
			cfg.Min, cfg.Max = cfg.Max, cfg.Min
		}
	}
	if len(cfg.SnapPoints) > 0 {
		pts := make([]float64, 0, len(cfg.SnapPoints))
		for _, p := range cfg.SnapPoints {
			if isFinite(p) {
				pts = append(pts, p)
			}
		}
		cfg.SnapPoints = pts
	}
	return cfg
}

func clampFloat(v, minVal, maxVal float64) float64 {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

// ApplyRubberBand applies resistance to pos when it exceeds [min, max].
// factor is clamped to [0, 1]: 0 hard-clamps to [min, max], 1 applies no
// resistance, and intermediate values (e.g. 0.55) scale overshoot past bounds.
func ApplyRubberBand(pos, min, max, factor float64) float64 {
	if !isFinite(pos) {
		return 0
	}
	if !isFinite(min) || !isFinite(max) {
		return pos
	}
	if min > max {
		min, max = max, min
	}
	if !isFinite(factor) || factor <= 0 {
		return clampFloat(pos, min, max)
	}
	if factor >= 1 {
		return pos
	}
	if pos < min {
		return min - (min-pos)*factor
	}
	if pos > max {
		return max + (pos-max)*factor
	}
	return pos
}

// NearestSnapPoint selects the finite point in points closest to the
// inertia-projected position pos + velocity*projection. If points contains no
// finite entries, pos (or 0 if pos is non-finite) is returned.
func NearestSnapPoint(pos, velocity, projection float64, points []float64) float64 {
	if !isFinite(pos) {
		pos = 0
	}
	if len(points) == 0 {
		return pos
	}
	if !isFinite(velocity) {
		velocity = 0
	}
	if !isFinite(projection) || projection < 0 {
		projection = 0
	}
	projected := pos + velocity*projection
	if !isFinite(projected) {
		projected = pos
	}

	best := pos
	bestDist := math.Inf(1)
	found := false
	for _, p := range points {
		if !isFinite(p) {
			continue
		}
		dist := math.Abs(p - projected)
		if !found || dist < bestDist {
			best = p
			bestDist = dist
			found = true
		}
	}
	if !found {
		return pos
	}
	return best
}

// DragSpring combines pointer drag tracking, bounds rubber-banding, smoothed
// pointer velocity estimation, snap-point projection, and SpringSignal settling.
type DragSpring struct {
	cfg         DragConfig
	targetSig   *rx.Signal[float64]
	spring      *SpringSignal
	draggingSig *rx.Signal[bool]
	velSig      *rx.Signal[float64]
	hasOwner    bool

	mu                sync.Mutex
	dragging          bool
	startPos          float64
	startPointer      float64
	lastPointer       float64
	lastPos           float64
	lastTime          time.Time
	hasLastTime       bool
	hasVelocitySample bool
	velocity          float64
}

// NewDragSpring creates a DragSpring initialized at initial under ctx.
func NewDragSpring(ctx context.Context, initial float64, cfg DragConfig) *DragSpring {
	cfg = normalizeDragConfig(cfg)
	if !isFinite(initial) {
		initial = 0
	}

	targetSig := rx.New(initial)
	spring := NewSpringSignal(ctx, cfg.Spring, targetSig.Get)
	o, hasOwner := rx.OwnerFromContext(ctx)
	ownerActive := hasOwner && o != nil && !o.Disposed()

	d := &DragSpring{
		cfg:         cfg,
		targetSig:   targetSig,
		spring:      spring,
		draggingSig: rx.New(false),
		velSig:      rx.New(0.0),
		hasOwner:    ownerActive,
		lastPos:     initial,
	}

	if ownerActive {
		rx.WatchSync(ctx, func(t *rx.Track) {
			_ = d.spring.Get(t)
			settled := d.spring.Settled(t)
			d.mu.Lock()
			dragging := d.dragging
			d.mu.Unlock()
			if dragging {
				return
			}
			if settled {
				d.velSig.Set(0)
			} else {
				d.velSig.Set(d.springVelocity())
			}
		})
	}

	return d
}

// Position returns a reactive getter for the current drag/spring position.
func (d *DragSpring) Position() rx.Getter[float64] {
	if d == nil {
		return func(_ *rx.Track) float64 { return 0 }
	}
	return d.spring.Get
}

// Dragging returns a reactive getter reporting whether a drag gesture is active.
func (d *DragSpring) Dragging() rx.Getter[bool] {
	if d == nil {
		return func(_ *rx.Track) bool { return false }
	}
	return d.draggingSig.Get
}

// Velocity returns a reactive getter for the current velocity in px/sec.
func (d *DragSpring) Velocity() rx.Getter[float64] {
	if d == nil {
		return func(_ *rx.Track) float64 { return 0 }
	}
	return d.velSig.Get
}

// Settled returns a reactive getter reporting whether the underlying spring is settled.
func (d *DragSpring) Settled() rx.Getter[bool] {
	if d == nil {
		return func(_ *rx.Track) bool { return true }
	}
	return d.spring.Settled
}

// Start begins a drag gesture anchored at pointerPos and timestamp at,
// immediately freezing any in-flight spring animation at the current position.
func (d *DragSpring) Start(pointerPos float64, at time.Time) {
	if d == nil || !isFinite(pointerPos) {
		return
	}

	curPos := d.spring.Peek()
	if !isFinite(curPos) {
		curPos = 0
	}

	d.mu.Lock()
	d.dragging = true
	d.startPos = curPos
	d.startPointer = pointerPos
	d.lastPointer = pointerPos
	d.lastPos = curPos
	d.lastTime = at
	d.hasLastTime = !at.IsZero()
	d.hasVelocitySample = false
	d.velocity = 0
	d.mu.Unlock()

	d.spring.Snap(curPos)
	d.targetSig.Set(curPos)
	d.velSig.Set(0)
	d.draggingSig.Set(true)
}

// Move updates the active drag position with rubber-banding past bounds and
// updates the smoothed pointer velocity estimate in px/sec.
func (d *DragSpring) Move(pointerPos float64, at time.Time) {
	if d == nil || !isFinite(pointerPos) {
		return
	}

	d.mu.Lock()
	if !d.dragging {
		d.mu.Unlock()
		return
	}

	rawPos := d.startPos + (pointerPos - d.startPointer)
	if !isFinite(rawPos) {
		d.mu.Unlock()
		return
	}

	nextPos := rawPos
	if d.cfg.HasBounds {
		nextPos = ApplyRubberBand(rawPos, d.cfg.Min, d.cfg.Max, d.cfg.RubberBand)
	}

	if d.hasLastTime && !at.IsZero() {
		dt := at.Sub(d.lastTime).Seconds()
		if dt > 0 {
			instVel := (nextPos - d.lastPos) / dt
			if isFinite(instVel) {
				if !d.hasVelocitySample {
					d.velocity = instVel
					d.hasVelocitySample = true
				} else {
					alpha := 1 - math.Exp(-dt/dragVelocityTimeConstant)
					d.velocity += alpha * (instVel - d.velocity)
				}
			}
		}
	}

	d.lastPointer = pointerPos
	d.lastPos = nextPos
	if !at.IsZero() && (!d.hasLastTime || at.After(d.lastTime)) {
		d.lastTime = at
		d.hasLastTime = true
	}
	vel := d.velocity
	d.mu.Unlock()

	d.spring.Snap(nextPos)
	d.targetSig.Set(nextPos)
	d.velSig.Set(vel)
}

// End finishes the active drag, projects velocity to choose the nearest snap
// point (or clamped bound), and hands the release velocity into the spring so
// it smoothly settles.
func (d *DragSpring) End() {
	if d == nil {
		return
	}

	d.mu.Lock()
	if !d.dragging {
		d.mu.Unlock()
		return
	}
	d.dragging = false
	d.hasVelocitySample = false
	vel := d.velocity
	d.mu.Unlock()

	d.draggingSig.Set(false)

	curPos := d.spring.Peek()
	if !isFinite(curPos) {
		curPos = 0
	}

	target := curPos
	if len(d.cfg.SnapPoints) > 0 {
		target = NearestSnapPoint(curPos, vel, d.cfg.VelocityProjection, d.cfg.SnapPoints)
		if d.cfg.HasBounds {
			target = clampFloat(target, d.cfg.Min, d.cfg.Max)
		}
	} else if d.cfg.HasBounds {
		target = clampFloat(curPos, d.cfg.Min, d.cfg.Max)
	}

	reduced := d.spring.reducedPref.Peek()
	d.targetSig.Set(target)
	d.spring.onTargetChange(target, reduced)
	d.spring.SetVelocity(vel)

	if reduced || d.spring.Settled(rx.Untracked()) {
		d.velSig.Set(0)
	} else {
		d.velSig.Set(vel)
	}
}

// SnapTo programmatically moves the spring toward target (clamped to bounds if
// HasBounds is enabled), rejecting NaN and ±Inf.
func (d *DragSpring) SnapTo(target float64) {
	if d == nil || !isFinite(target) {
		return
	}
	if d.cfg.HasBounds {
		target = clampFloat(target, d.cfg.Min, d.cfg.Max)
	}

	d.mu.Lock()
	wasDragging := d.dragging
	d.dragging = false
	d.hasVelocitySample = false
	d.mu.Unlock()

	if wasDragging {
		d.draggingSig.Set(false)
	}

	reduced := d.spring.reducedPref.Peek()
	d.targetSig.Set(target)
	d.spring.onTargetChange(target, reduced)
	if reduced || d.spring.Settled(rx.Untracked()) {
		d.velSig.Set(0)
	}
}

// Step advances the underlying spring physics deterministically by dtMs
// milliseconds when not actively dragging.
func (d *DragSpring) Step(dtMs float64) {
	if d == nil {
		return
	}
	d.mu.Lock()
	dragging := d.dragging
	d.mu.Unlock()
	if dragging {
		return
	}
	d.spring.Step(dtMs)
	if !d.hasOwner {
		d.velSig.Set(d.springVelocity())
	}
}

func (d *DragSpring) springVelocity() float64 {
	d.spring.mu.Lock()
	v := d.spring.vel
	settled := d.spring.settled
	d.spring.mu.Unlock()
	if settled || !isFinite(v) {
		return 0
	}
	return v
}
