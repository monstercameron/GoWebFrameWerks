package anim

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

type replayConfig struct {
	onMount bool
}

// ReplayOption configures Replay.
type ReplayOption func(*replayConfig)

// ReplayOnMount makes Replay also play the effect once when the element first
// mounts, before any trigger change.
func ReplayOnMount() ReplayOption {
	return func(c *replayConfig) {
		if c != nil {
			c.onMount = true
		}
	}
}

// replayAnimate starts one animation; it is a field of replayState so tests
// can observe runs without package-level mutable state.
type replayAnimate func(el any, kf []Keyframe, opts graphics.AnimOptions) *graphics.AnimationHandle

type replayState[T comparable] struct {
	effect  Transition
	cfg     replayConfig
	animate replayAnimate

	mu      sync.Mutex
	el      view.ElementHandle
	cur     *graphics.AnimationHandle
	gen     uint64
	last    T
	started bool
	closed  bool
}

// Replay returns an element item that plays effect on the element it is
// attached to each time trigger changes value, without remounting it. The
// element keeps its DOM identity, value, selection, focus and ARIA attributes:
// the effect only runs a Web Animation with no fill, so existing transforms
// are restored when it ends. The effect's Enter keyframes, Duration,
// Easing and Delay are used, so any Transition such as Fade or a custom value works.
//
// trigger may be any comparable reactive value, such as a version counter or
// a status; a nil trigger plays only on mount (with ReplayOnMount). A running
// replay is cancelled before the next one starts, on owner disposal, and when
// reduced motion turns on (see MotionPreference). Returning to full motion
// does not replay past changes, and nothing runs during SSR.
func Replay[T comparable](trigger rx.Getter[T], effect Transition, opts ...ReplayOption) h.Item {
	var cfg replayConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	st := &replayState[T]{effect: effect, cfg: cfg, animate: graphics.Animate}
	return st.item(trigger)
}

func (st *replayState[T]) item(trigger rx.Getter[T]) h.Item {
	return view.MountHook{
		Fn: func(ctx context.Context, handle view.ElementHandle) {
			st.mu.Lock()
			st.el = handle
			st.mu.Unlock()

			pref := MotionPreference(ctx)
			rx.WatchSync(ctx, func(t *rx.Track) {
				var v T
				if trigger != nil {
					v = trigger(t)
				}
				st.observe(v, pref(t))
			})
			if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
				o.OnCleanup(st.close)
			}
		},
	}
}

// observe handles one trigger or motion-preference change.
func (st *replayState[T]) observe(v T, reduced bool) {
	st.mu.Lock()
	first := !st.started
	changed := first || v != st.last
	st.started = true
	st.last = v
	closed := st.closed
	st.mu.Unlock()

	if closed {
		return
	}
	if reduced {
		st.cancel()
		return
	}
	if first && st.cfg.onMount || !first && changed {
		st.play()
	}
}

func (st *replayState[T]) cancel() {
	st.mu.Lock()
	prev := st.cur
	st.cur = nil
	st.gen++
	st.mu.Unlock()
	if prev != nil {
		prev.Cancel()
	}
}

func (st *replayState[T]) play() {
	st.mu.Lock()
	el := st.el
	prev := st.cur
	st.cur = nil
	st.gen++
	gen := st.gen
	st.mu.Unlock()

	if prev != nil {
		prev.Cancel()
	}
	if el == nil || len(st.effect.Enter) == 0 {
		return
	}
	d := st.effect.Duration
	if d <= 0 {
		d = defaultPresetDuration
	}
	a := st.animate(el, st.effect.Enter, graphics.AnimOptions{Duration: d, Easing: st.effect.Easing, Delay: st.effect.Delay})

	st.mu.Lock()
	if st.gen != gen || st.closed {
		st.mu.Unlock()
		a.Cancel()
		return
	}
	st.cur = a
	st.mu.Unlock()

	a.OnFinish(func() {
		st.mu.Lock()
		if st.gen == gen {
			st.cur = nil
		}
		st.mu.Unlock()
	})
}

func (st *replayState[T]) close() {
	st.mu.Lock()
	st.closed = true
	st.el = nil
	prev := st.cur
	st.cur = nil
	st.gen++
	st.mu.Unlock()
	if prev != nil {
		prev.Cancel()
	}
}
