package anim

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

// Phase represents the lifecycle state of a Presence-managed node.
type Phase uint8

const (
	// PhaseEntering indicates the node is mounted and playing its enter transition.
	PhaseEntering Phase = iota
	// PhaseEntered indicates the node has completed its enter transition.
	PhaseEntered
	// PhaseExiting indicates the node is playing its exit transition (inert and aria-hidden).
	PhaseExiting
	// PhaseExited indicates the node has completed its exit transition and is unmounted.
	PhaseExited
)

// String returns a human-readable representation of p.
func (p Phase) String() string {
	switch p {
	case PhaseEntering:
		return "entering"
	case PhaseEntered:
		return "entered"
	case PhaseExiting:
		return "exiting"
	case PhaseExited:
		return "exited"
	default:
		return "unknown"
	}
}

// Keyframe maps CSS property names to CSS values for WAAPI transitions.
type Keyframe = graphics.Keyframe

// Transition configures enter and exit WAAPI keyframe animations.
type Transition struct {
	Enter    []Keyframe
	Exit     []Keyframe
	Duration time.Duration
	Easing   string
}

type presenceState struct {
	tr         Transition
	phaseSig   *rx.Signal[Phase]
	mountedSig *rx.Signal[bool]

	mu      sync.Mutex
	el      view.ElementHandle
	anim    *graphics.AnimationHandle
	animGen uint64
	reduced bool
}

var presenceWrapperStyle = css.Style(
	css.RawDecl("display", "contents"),
)

// Presence mounts render(ctx, phase) when when(t) is true, keeps it mounted
// with inert and aria-hidden="true" during PhaseExiting, supports smooth
// mid-exit reversal back to PhaseEntering without unmounting, and cleans up
// WAAPI animations synchronously via rx.OnCleanup.
func Presence(when rx.Getter[bool], tr Transition, render func(ctx context.Context, phase rx.Read[Phase]) h.Node) h.Node {
	if when == nil || render == nil {
		return h.None()
	}

	st := &presenceState{
		tr:         tr,
		phaseSig:   rx.New(PhaseExited),
		mountedSig: rx.New(false),
	}

	inertAttr := view.DynamicBoolAttr{
		Name: "inert",
		Eval: func(tok view.TrackToken) bool {
			return st.phaseSig.Get(toTrack(tok)) == PhaseExiting
		},
	}
	ariaHiddenAttr := view.DynamicAttr{
		Name: "aria-hidden",
		Eval: func(tok view.TrackToken) string {
			if st.phaseSig.Get(toTrack(tok)) == PhaseExiting {
				return "true"
			}
			return ""
		},
	}

	return &view.CondNode{
		When: func(tok view.TrackToken) bool {
			t := toTrack(tok)
			show := when(t)
			mounted := st.mountedSig.Get(t)

			if show {
				curPhase := st.phaseSig.Peek()
				if !mounted {
					st.phaseSig.Set(PhaseEntering)
					st.mountedSig.Set(true)
					return true
				}
				if curPhase == PhaseExiting {
					st.reverseToEnter()
				}
				return true
			}

			if !mounted {
				return false
			}
			curPhase := st.phaseSig.Peek()
			if curPhase != PhaseExiting && curPhase != PhaseExited {
				if !st.startExit() {
					st.phaseSig.Set(PhaseExited)
					st.mountedSig.Set(false)
					return false
				}
				return true
			}
			return st.mountedSig.Get(t)
		},
		Then: func(ctx context.Context) view.Node {
			if o, ok := rx.OwnerFromContext(ctx); ok && !o.Disposed() {
				pref := MotionPreference(ctx)
				rx.WatchSync(ctx, func(t *rx.Track) {
					r := pref.Get(t)
					st.mu.Lock()
					st.reduced = r
					st.mu.Unlock()
				})
				o.OnCleanup(st.cleanup)
			}

			node := render(ctx, st.phaseSig)
			if node == nil {
				node = h.None()
			}
			mountHook := view.MountHook{
				Fn: func(_ context.Context, handle view.ElementHandle) {
					st.onMount(handle)
				},
			}

			if elNode, ok := node.(*view.ElementNode); ok {
				items := make([]view.Item, len(elNode.Items), len(elNode.Items)+3)
				copy(items, elNode.Items)
				items = append(items, inertAttr, ariaHiddenAttr, mountHook)
				elNode.Items = items
				return elNode
			}

			return &view.ElementNode{
				Tag: "div",
				Items: []view.Item{
					presenceWrapperStyle,
					inertAttr,
					ariaHiddenAttr,
					mountHook,
					node,
				},
			}
		},
	}
}

func (st *presenceState) onMount(handle view.ElementHandle) {
	st.mu.Lock()
	st.el = handle
	st.mu.Unlock()

	if st.phaseSig.Peek() == PhaseEntering {
		st.startEnter()
	}
}

func (st *presenceState) startEnter() {
	st.mu.Lock()
	el := st.el
	reduced := st.reduced
	prev := st.anim
	st.anim = nil
	st.animGen++
	gen := st.animGen
	st.mu.Unlock()

	if prev != nil {
		prev.Cancel()
	}
	if reduced || len(st.tr.Enter) == 0 || st.tr.Duration <= 0 || el == nil {
		st.phaseSig.Set(PhaseEntered)
		return
	}

	anim := graphics.Animate(el, st.tr.Enter, graphics.AnimOptions{
		Duration: st.tr.Duration,
		Easing:   st.tr.Easing,
		Fill:     "forwards",
	})

	st.mu.Lock()
	if st.animGen != gen {
		st.mu.Unlock()
		anim.Cancel()
		return
	}
	st.anim = anim
	st.mu.Unlock()

	anim.OnFinish(func() {
		st.mu.Lock()
		match := st.animGen == gen
		if match {
			st.anim = nil
		}
		st.mu.Unlock()
		if match {
			st.phaseSig.Set(PhaseEntered)
		}
	})
}

func (st *presenceState) startExit() bool {
	st.mu.Lock()
	el := st.el
	reduced := st.reduced
	prev := st.anim
	st.anim = nil
	st.animGen++
	gen := st.animGen
	st.mu.Unlock()

	if prev != nil {
		prev.Cancel()
	}
	if reduced || len(st.tr.Exit) == 0 || st.tr.Duration <= 0 || el == nil {
		return false
	}

	st.phaseSig.Set(PhaseExiting)
	anim := graphics.Animate(el, st.tr.Exit, graphics.AnimOptions{
		Duration: st.tr.Duration,
		Easing:   st.tr.Easing,
		Fill:     "forwards",
	})

	st.mu.Lock()
	if st.animGen != gen {
		st.mu.Unlock()
		anim.Cancel()
		return false
	}
	st.anim = anim
	st.mu.Unlock()

	anim.OnFinish(func() {
		st.mu.Lock()
		match := st.animGen == gen
		if match {
			st.anim = nil
		}
		st.mu.Unlock()
		if match {
			st.phaseSig.Set(PhaseExited)
			st.mountedSig.Set(false)
		}
	})
	return true
}

func (st *presenceState) reverseToEnter() {
	st.mu.Lock()
	anim := st.anim
	reduced := st.reduced
	st.animGen++
	gen := st.animGen
	st.mu.Unlock()

	st.phaseSig.Set(PhaseEntering)
	if reduced || anim == nil {
		st.startEnter()
		return
	}

	anim.Reverse()
	anim.OnFinish(func() {
		st.mu.Lock()
		match := st.animGen == gen
		if match {
			st.anim = nil
		}
		st.mu.Unlock()
		if match {
			st.phaseSig.Set(PhaseEntered)
		}
	})
}

func (st *presenceState) cleanup() {
	st.mu.Lock()
	anim := st.anim
	st.anim = nil
	st.el = nil
	st.animGen++
	st.mu.Unlock()

	if anim != nil {
		anim.Cancel()
	}
}

func toTrack(tok view.TrackToken) *rx.Track {
	if t, ok := tok.(*rx.Track); ok && t != nil {
		return t
	}
	return rx.Untracked()
}
