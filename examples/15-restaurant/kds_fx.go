package restaurant

import (
	"context"
	"math"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
)

// The kitchen display's hands-on interactions: a ticket is swiped right to
// bump it, on a drag spring with a rubber band, and the list of tickets follows
// new arrivals to the bottom until the cook scrolls up to read.

const (
	// swipeBump is how far, in pixels, a ticket must be pulled to bump.
	swipeBump = 140.0
	// swipeMax is where the drag spring's rubber band starts.
	swipeMax = 260.0
	// nearBottom is how close to the end, in pixels, still counts as at the end.
	nearBottom = 24.0
)

var (
	ticketScroll = css.Style(themedScroll, css.Decls("max-height: min(64dvh, 720px); overflow-x: hidden; padding: 2px; margin: -2px"), focusRing)
	ticketHold   = css.Style(css.Decls("position: relative"))
	swipeCard    = css.Style(css.Decls("position: relative; z-index: 1; translate: var(--sx, 0px) 0; touch-action: pan-y; user-select: none; cursor: grab"))
	swipeLift    = css.Style(css.Decls("z-index: 3; box-shadow: var(--shadow-2)"))
	swipeReady   = css.Style(css.Decls("outline: 3px solid var(--ok); outline-offset: -3px"))
	pillSheet    = css.Style(css.Decls("position: sticky; bottom: var(--s3); z-index: 5; display: flex; justify-content: center; margin-top: calc(-1 * var(--s6)); pointer-events: none; transition: opacity 180ms ease-out, translate 180ms ease-out"),
		css.Media(reducedQuery, css.Decls("transition: none")))
	pillOut = css.Style(css.Decls("opacity: 0; translate: 0 10px"))
	pillBtn = css.Style(css.Decls("pointer-events: auto; box-shadow: var(--shadow-2)"))
)

// ticketFollow keeps the ticket list at its end while new tickets arrive.
type ticketFollow struct {
	ref      *h.ElRef
	atEnd    *rx.Signal[bool]
	pending  *rx.Signal[int]
	leaving  *rx.Signal[bool]
	previous int
}

func newTicketFollow(ctx context.Context, count rx.Getter[int]) *ticketFollow {
	f := &ticketFollow{ref: &h.ElRef{}, atEnd: rx.New(true), pending: rx.New(0), leaving: rx.New(false)}
	f.previous = count(rx.Untracked())
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		n := count(t)
		added := n - f.previous
		f.previous = n
		if added <= 0 {
			return
		}
		if f.atEnd.Peek() {
			// The new card is in the page a moment after the list changes.
			rx.After(ctx, 60*time.Millisecond, f.scrollEnd)
			return
		}
		f.pending.Set(f.pending.Peek() + added)
	})
	return f
}

func (f *ticketFollow) scrollEnd() {
	f.ref.SetScrollTop(f.ref.ScrollHeight())
}

// onScroll runs when the list scrolls and when a scroll comes to rest. Being
// back at the end ends the wait for new tickets.
func (f *ticketFollow) onScroll(h.Event) {
	at := f.ref.ScrollHeight()-f.ref.ScrollTop()-f.ref.ClientHeight() <= nearBottom
	f.atEnd.Set(at)
	if at {
		f.dismiss()
	}
}

// dismiss starts the pill's exit; its transition end removes it.
func (f *ticketFollow) dismiss() {
	if f.pending.Peek() > 0 {
		f.pending.Set(0)
		f.leaving.Set(true)
	}
}

func (f *ticketFollow) jump() {
	f.scrollEnd()
	f.atEnd.Set(true)
	f.dismiss()
}

// scroller wraps the ticket list in its scroll container.
func (f *ticketFollow) scroller(ctx context.Context, list h.Node) h.Node {
	pillShown := func(t *rx.Track) bool { return f.pending.Get(t) > 0 || f.leaving.Get(t) }
	return h.Div(ticketHold,
		h.Div(ticketScroll, h.Ref(f.ref), h.TestID("ticket-scroll"), h.Role("region"), h.TabIndex(0),
			h.BindAttr("aria-label", i18n.BindT(ctx, "kds.list_label")),
			h.OnScroll(f.onScroll), h.OnScrollEnd(f.onScroll), list),
		h.If(pillShown, func(context.Context) h.Node {
			return h.Div(pillSheet, css.When(f.leaving.Get, pillOut), h.TestID("new-pill-wrap"),
				h.OnTransitionEnd(func(ev h.Event) {
					if ev.PropertyName() == "opacity" && f.leaving.Peek() {
						f.leaving.Set(false)
					}
				}),
				kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Attrs: append(testID("new-tickets"), pillBtn)}, Variant: kit.Primary, Shape: kit.ShapePill,
					Label:   live(i18n.BindPlural(ctx, "new_tickets", func(t *rx.Track) float64 { return float64(f.pending.Get(t)) })),
					OnClick: f.jump}))
		}))
}

// swipe is the swipe-to-bump behaviour of one ticket.
type swipe struct {
	spring        *anim.DragSpring
	ref           *h.ElRef
	active, moved bool
	id            int
	sx, sy        float64
	// implicit is true while a touch pointer's own implicit capture, on whatever
	// child was touched, is yet to be released by taking explicit capture.
	implicit bool
}

// swipeItems returns the items that make a ticket card swipeable and
// keyboard-bumpable.
func swipeItems(ctx context.Context, st *Store, tk pos.Ticket) h.Item {
	s := &swipe{ref: &h.ElRef{}, spring: anim.NewDragSpring(ctx, 0, anim.DragConfig{
		HasBounds: true, Min: 0, Max: swipeMax, RubberBand: 0.35, Spring: anim.SpringSnappy})}
	bump := func() {
		if st.Do(func(w *pos.World) error { return w.Bump(tk.ID) }) {
			a11y.Announce(ctx, i18n.T(ctx, "kds.bumped", i18n.Str("table", tk.TableName)), a11y.Polite)
		}
	}
	end := func() {
		s.active, s.moved = false, false
		s.spring.SnapTo(0)
	}
	pos0 := func(t *rx.Track) float64 { return s.spring.Position(t) }
	return h.Group(swipeCard, h.Ref(s.ref), h.TabIndex(0), h.Aria("keyshortcuts", "ArrowRight"),
		css.BindPx("--sx", pos0),
		css.When(func(t *rx.Track) bool { return pos0(t) > 1 }, swipeLift),
		css.When(func(t *rx.Track) bool { return pos0(t) >= swipeBump }, swipeReady),
		h.OnPointerDown(func(e h.Event) {
			if !e.IsPrimaryButton() {
				return
			}
			s.active, s.moved, s.id, s.sx, s.sy = true, false, e.PointerID(), e.ClientX(), e.ClientY()
			s.implicit = e.PointerType() != "mouse"
		}),
		h.OnPointerMove(func(e h.Event) {
			if !s.active || e.PointerID() != s.id {
				return
			}
			now := time.Now()
			if !s.moved {
				dx, dy := e.ClientX()-s.sx, e.ClientY()-s.sy
				if math.Abs(dx) < 8 || math.Abs(dy) > math.Abs(dx) {
					return
				}
				// Capture waits for a clear sideways pull, so the Bump button
				// still receives a plain click.
				s.moved = true
				s.ref.SetPointerCapture(s.id)
				s.spring.Start(s.sx, now)
			}
			s.spring.Move(e.ClientX(), now)
		}),
		h.OnPointerUp(func(e h.Event) {
			if !s.active || e.PointerID() != s.id {
				return
			}
			moved := s.moved
			over := s.spring.Position(rx.Untracked()) >= swipeBump
			s.ref.ReleasePointerCapture(s.id)
			end()
			if moved && over {
				bump()
			}
		}),
		h.OnPointerCancel(func(h.Event) {
			if s.active {
				end()
			}
		}),
		h.OnLostPointerCapture(func(h.Event) {
			// Taking capture ends the touch's implicit one, and that loss bubbles up here.
			if s.implicit {
				s.implicit = false
				return
			}
			if s.active {
				end()
			}
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.Key() == "ArrowRight" && !e.CtrlKey() && !e.AltKey() && !e.MetaKey() && !e.ShiftKey() {
				e.PreventDefault()
				bump()
			}
		}),
		h.Attr("data-ticket", strconv.Itoa(tk.ID)),
	)
}
