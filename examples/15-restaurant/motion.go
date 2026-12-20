package restaurant

import (
	"context"
	"math"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
)

// Motion follows one rule: a thing that arrives eases out and settles, and a
// thing that leaves is quicker and eases in, so the screen never waits on an
// exit. Presence, list reordering and replays go through MotionPreference, so
// a person who asks the system for reduced motion sees every change at once;
// the CSS transitions below switch off under the same media query.

// Easings shared by the presets and the replays.
const (
	easeOut = "cubic-bezier(0.2, 0, 0, 1)"
	easeIn  = "cubic-bezier(0.4, 0, 1, 1)"
)

// Presence presets: every exit is shorter than its entrance.
var (
	fadeTrans = anim.Fade(anim.WithDuration(200*time.Millisecond), anim.WithEasing(easeOut),
		anim.WithExitDuration(110*time.Millisecond), anim.WithExitEasing(easeIn))
	riseTrans = anim.Slide(anim.SlideUp, anim.WithDistance(10), anim.WithDuration(260*time.Millisecond), anim.WithEasing(easeOut),
		anim.WithExitDuration(120*time.Millisecond), anim.WithExitEasing(easeIn))
	popTrans = anim.Scale(anim.WithDuration(220*time.Millisecond), anim.WithEasing(easeOut),
		anim.WithExitDuration(120*time.Millisecond), anim.WithExitEasing(easeIn))
	drawerTrans = anim.Slide(anim.SlideLeft, anim.WithDistance(32), anim.WithDuration(240*time.Millisecond), anim.WithEasing(easeOut),
		anim.WithExitDuration(130*time.Millisecond), anim.WithExitEasing(easeIn))
	collapseTrans = anim.Collapse(anim.WithDistance(48), anim.WithDuration(220*time.Millisecond), anim.WithEasing(easeOut),
		anim.WithExitDuration(120*time.Millisecond), anim.WithExitEasing(easeIn))
)

// Rows of a keyed list glide to a new place and leave quickly. A row comes in
// by the CSS appear sheet rather than by an Enter transition: the rows of the
// first render are built in a detached tree, and a Web Animation started there
// never reaches the page, which would leave them invisible.
var (
	flipExit = anim.Fade(anim.WithDuration(120*time.Millisecond), anim.WithEasing(easeIn))
	flipOpts = anim.FLIPOpts{Duration: 280 * time.Millisecond, Easing: easeOut, PopLayout: true, Exit: &flipExit}
)

// Replays play on an element that stays where it is, each time its trigger changes.
var (
	// pulseStatus rings a table tile in the colour of its new status.
	pulseStatus = ringPulse("--st")
	// pulseUrgency rings a kitchen ticket when it turns late.
	pulseUrgency = ringPulse("--urg")
	// flashLine washes an order line with the accent when its state changes, so the eye finds what just moved.
	flashLine = anim.Transition{
		Enter: []anim.Keyframe{
			{"backgroundColor": "color-mix(in srgb, var(--accent) 26%, transparent)"},
			{"backgroundColor": "color-mix(in srgb, var(--accent) 0%, transparent)"},
		},
		Duration: 700 * time.Millisecond, Easing: easeOut,
	}
	// enterPage fades a screen in when the route changes.
	enterPage = anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "translate": "0px 6px"},
			{"opacity": "1", "translate": "0px 0px"},
		},
		Duration: 240 * time.Millisecond, Easing: easeOut,
	}
)

// ringPulse is a short outward ring in the colour of a custom property, with a
// small press of the element itself.
func ringPulse(colour string) anim.Transition {
	ring := func(spread, percent int) string {
		return "0 0 0 " + strconv.Itoa(spread) + "px color-mix(in srgb, var(" + colour + ") " + strconv.Itoa(percent) + "%, transparent)"
	}
	return anim.Transition{
		Enter: []anim.Keyframe{
			{"boxShadow": ring(0, 60), "scale": "1"},
			{"boxShadow": ring(7, 32), "scale": "1.035"},
			{"boxShadow": ring(14, 0), "scale": "1"},
		},
		Duration: 640 * time.Millisecond, Easing: easeOut,
	}
}

// dialogMotion is what every dialog of the app opens and closes with: a quick scale in.
// Dialogs open on a click, long after the screen is built, so they are safe
// from the first-render problem of a screen built with its presences already true.
var dialogMotion = kit.Motion{Preset: kit.MotionScale, Speed: kit.MotionFast}

// stillMotion turns a widget's own entrance and presence off. It is used on
// widgets that are built with the screen, where the entrance would never play.
var stillMotion = kit.Motion{Preset: kit.MotionNone}

// Hover and press micro-interactions. Transitions name the properties they
// move, and drop out under reduced motion.
var (
	liftOnHover = css.Style(css.Decls("transition: transform 140ms cubic-bezier(0.2, 0, 0, 1), box-shadow 140ms ease-out, background-color 140ms ease-out, border-color 140ms ease-out"),
		css.Hover(css.Decls("transform: translateY(-2px); box-shadow: var(--shadow-2)")),
		css.Active(css.Decls("transform: translateY(0) scale(0.985); box-shadow: var(--shadow-1); transition-duration: 60ms")),
		css.Media(reducedQuery, css.Decls("transition: none")))
	tintOnHover = css.Style(css.Decls("transition: background-color 120ms ease-out, color 120ms ease-out, transform 120ms ease-out"),
		css.Active(css.Decls("transform: scale(0.96)")),
		css.Media(reducedQuery, css.Decls("transition: none")))
	// appear fades a card in with CSS alone, for the many cards of the menu grid
	// where one animation each would cost more than it shows.
	appear = css.Style(css.Decls("animation: rest-appear 260ms cubic-bezier(0.2, 0, 0, 1) both"), css.Media(reducedQuery, css.Decls("animation: none")))
)

// roundCount is the whole number a counter shows while it eases toward its
// target. It never shows a negative count.
func roundCount(v float64) int {
	if v < 0 || math.IsNaN(v) {
		return 0
	}
	return int(math.Round(v))
}

// countTween returns a whole-number counter that eases toward get on a spring
// that does not overshoot, so a guest count climbs 12, 13, 14 instead of
// jumping. Under reduced motion the spring snaps to its target.
func countTween(ctx context.Context, get rx.Getter[int]) rx.Getter[int] {
	cfg := anim.SpringSmooth
	cfg.Precision = 0.05
	sp := anim.NewSpringSignal(ctx, cfg, func(t *rx.Track) float64 { return float64(get(t)) })
	return func(t *rx.Track) int { return roundCount(sp.Get(t)) }
}
