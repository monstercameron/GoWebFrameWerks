package main

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
)

// Shared pieces for the demos that handle input: visible shortcut hints, a
// shortcut sheet that enters and leaves with Presence, value-change pulses and
// the widget motion every studio sheet shares.

// widgetMotion is the entrance the studio's widgets share: a quick rise that
// plays on mount and again whenever a Replay signal changes. kit.Motion honours
// prefers-reduced-motion by itself.
var widgetMotion = kit.Motion{Preset: kit.MotionRise, Speed: kit.MotionFast}

// widgetCommon returns kit.Common with the shared motion. A non-nil replay
// repeats the entrance on the mounted element each time the value changes.
func widgetCommon(replay rx.Getter[int], attrs ...h.Item) kit.Common {
	m := widgetMotion
	m.Replay = replay
	return kit.Common{Motion: m, Attrs: attrs}
}

// pulseTrans is the value-change pulse: the element swells a little and
// settles. anim.Replay plays it without remounting, and cancels it under
// reduced motion.
var pulseTrans = anim.Transition{
	Enter:    []anim.Keyframe{{"scale": "1.2", "opacity": "0.55"}, {"scale": "1", "opacity": "1"}},
	Duration: 300 * time.Millisecond,
	Easing:   "cubic-bezier(0.2, 0, 0, 1)",
}

// replay is anim.Replay with a playable element handle (see motion.go).
func replay[T comparable](trigger rx.Getter[T], effect anim.Transition, opts ...anim.ReplayOption) h.Item {
	item := anim.Replay(trigger, effect, opts...)
	hook, ok := item.(view.MountHook)
	if !ok {
		return item
	}
	return view.MountHook{Fn: func(ctx context.Context, handle view.ElementHandle) { hook.Fn(ctx, animHandle(handle)) }}
}

// sheetTrans moves a side sheet in from the right and lets it leave a little
// faster than it arrived.
var sheetTrans = anim.Slide(anim.SlideLeft, anim.WithDistance(28), anim.WithDuration(220*time.Millisecond), anim.WithExitDuration(140*time.Millisecond))

// toastTrans is the toast and menu transition: a fade with a short exit.
var toastTrans = anim.Slide(anim.SlideLeft, anim.WithDistance(18), anim.WithDuration(200*time.Millisecond), anim.WithExitDuration(120*time.Millisecond))

// motionOK wraps declarations that move so reduced motion never runs them.
func motionOK(decls string) css.Rule {
	return css.Media("(prefers-reduced-motion: no-preference)", decl(decls)...)
}

// shortcutOn registers an h.Shortcut that runs only while this sheet is the
// visible one. The studio keeps hidden sheets mounted, so without the guard
// every sheet would answer the same key.
func shortcutOn(visible rx.Getter[bool], combo string, fn func(), opts ...h.EventOption) h.Item {
	return h.Shortcut(combo, func(h.Event) {
		if visible(rx.Untracked()) {
			fn()
		}
	}, append([]h.EventOption{h.SkipEditable()}, opts...)...)
}

// kbdHint is a keyboard hint: the keys in a kit.Kbd chip followed by what they do.
func kbdHint(ctx context.Context, keys, what string) h.Node {
	return h.Span(hintStyle,
		kit.Kbd(ctx, kit.KbdOpts{Keys: keys}),
		h.Span(hintTextStyle, h.T(what)))
}

var (
	hintStyle        = sx("display: inline-flex; align-items: center; gap: 0.35rem; white-space: nowrap")
	hintTextStyle    = sx("font-size: 0.8125rem; color: var(--fw-muted)")
	hintRowStyle     = sx("display: flex; flex-wrap: wrap; gap: 0.35rem 1rem; align-items: center")
	hintRowFullStyle = sx("grid-column: 1 / -1", hintRowStyle)

	sheetStyle    = sx("position: fixed; top: 5rem; right: 1rem; z-index: 62; width: min(340px, calc(100vw - 2rem)); background: var(--fw-bg); border: 1px solid var(--fw-fg); border-radius: 4px; box-shadow: var(--fw-shadow-float); padding: 1rem; display: flex; flex-direction: column; gap: 0.6rem")
	sheetRowStyle = sx("display: flex; justify-content: space-between; align-items: center; gap: 1rem; padding-block: 0.3rem; border-bottom: 1px solid var(--fw-border); font-size: 0.875rem")
)

// shortcutEntry is one line of a shortcut sheet.
type shortcutEntry struct{ Keys, What string }

// shortcutSheet is a keyboard cheat sheet that enters with Presence and leaves
// over a shorter exit (anim.WithExitDuration). Escape closes it. Pass the
// visible getter of the sheet that owns it.
func shortcutSheet(ctx context.Context, open *rx.Signal[bool], visible rx.Getter[bool], title string, entries []shortcutEntry) h.Node {
	return presence(open.Get, sheetTrans, func(context.Context, rx.Read[anim.Phase]) h.Node {
		rows := make([]h.Item, 0, len(entries)+4)
		rows = append(rows, sheetStyle, h.Role("dialog"), h.Aria("label", title), h.TestID("shortcut-sheet"),
			shortcutOn(visible, "Escape", func() { open.Set(false) }, h.AllowDefault()),
			el("h3", plateTitleStyle, title))
		for _, e := range entries {
			rows = append(rows, h.Div(sheetRowStyle, h.Span(softStyle, h.T(e.What)), kit.Kbd(ctx, kit.KbdOpts{Keys: e.Keys})))
		}
		rows = append(rows, button(btnSmallStyle, "Close", func() { open.Set(false) }))
		return h.Div(rows...)
	})
}

// shortcutsButton opens a sheet, with the key that does the same shown on it.
func shortcutsButton(ctx context.Context, open *rx.Signal[bool]) h.Node {
	common := widgetCommon(nil)
	common.Size = kit.SizeSm
	return kit.Button(ctx, kit.ButtonOpts{
		Common:   common,
		Label:    kit.Lit("Shortcuts"),
		Shortcut: "?",
		Variant:  kit.Outline,
		Flat:     true,
		OnClick:  func() { open.Update(func(v bool) bool { return !v }) },
	})
}

// formatBytes writes a byte count the way a file manager does.
func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return trimFloat(float64(n)/(1<<20)) + " MB"
	case n >= 1<<10:
		return trimFloat(float64(n)/(1<<10)) + " KB"
	}
	return strconv.FormatInt(n, 10) + " B"
}

func trimFloat(v float64) string {
	s := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 1, 64), "0"), ".")
	if s == "" {
		return "0"
	}
	return s
}

// btnOpt adjusts one kit.Button made by kbtn.
type btnOpt func(*kit.ButtonOpts)

func withShortcut(keys string) btnOpt       { return func(o *kit.ButtonOpts) { o.Shortcut = keys } }
func withDisabled(g rx.Getter[bool]) btnOpt { return func(o *kit.ButtonOpts) { o.Disabled = g } }
func withTestID(id string) btnOpt {
	return func(o *kit.ButtonOpts) { o.Attrs = append(o.Attrs, h.TestID(id)) }
}
func withAttrs(items ...h.Item) btnOpt {
	return func(o *kit.ButtonOpts) { o.Attrs = append(o.Attrs, items...) }
}
func withPressed(g rx.Getter[bool]) btnOpt { return func(o *kit.ButtonOpts) { o.Pressed = g } }

// kbtn is a small flat kit.Button that shares the studio's motion.
func kbtn(ctx context.Context, label string, v kit.Variant, fn func(), opts ...btnOpt) h.Node {
	o := kit.ButtonOpts{Common: widgetCommon(nil), Label: kit.Lit(label), Variant: v, Flat: true, OnClick: fn}
	o.Size = kit.SizeSm
	for _, opt := range opts {
		opt(&o)
	}
	return kit.Button(ctx, o)
}

// dialogTrans fades a dialog scrim in over 180 ms and out over 110 ms.
var dialogTrans = anim.Fade(anim.WithDuration(180*time.Millisecond), anim.WithExitDuration(110*time.Millisecond))

// panelSlide is the drawer panel's own entrance, played on mount by anim.Replay
// while the scrim around it fades through Presence.
var panelSlide = anim.Slide(anim.SlideLeft, anim.WithDistance(36), anim.WithDuration(240*time.Millisecond))
