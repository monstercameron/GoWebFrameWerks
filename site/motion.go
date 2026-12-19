package main

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Motion adapters.
//
// anim plays its keyframes through web/graphics.Animate, which accepts a
// js.Value or a value with a JS() js.Value method. The element handles the app
// runtime passes to mount hooks expose RawJS() instead, so in a browser the
// animation never starts, and an exit that never starts never finishes:
// closed dialogs and banners would stay on the page. These helpers keep anim's
// own engine and only adapt the handle it receives (see animHandle).
//
// TODO(anim): call anim.Presence, anim.If and anim.ForFLIP directly once
// web/graphics.Animate accepts view.ElementHandle.

// presence is anim.Presence with a playable element handle.
func presence(when rx.Getter[bool], tr anim.Transition, render func(context.Context, rx.Read[anim.Phase]) h.Node) h.Node {
	return playable(anim.Presence(when, tr, render))
}

// animIf is anim.If with a playable element handle.
func animIf(when rx.Getter[bool], tr anim.Transition, render func(context.Context) h.Node) h.Node {
	return playable(anim.If(when, tr, render))
}

// flipList is anim.ForFLIP with playable row handles.
func flipList[K comparable, T any](list *rx.KeyedList[K, T], opts anim.FLIPOpts, render func(context.Context, rx.Read[T], rx.Read[int]) h.Node) h.Node {
	node := anim.ForFLIP(list, opts, render)
	if rows, ok := node.(*view.ForNode); ok {
		mount, exit := rows.OnRowMount, rows.OnRowExit
		rows.OnRowMount = func(key string, el view.ElementHandle) { mount(key, animHandle(el)) }
		rows.OnRowExit = func(key string, el view.ElementHandle, done func()) bool { return exit(key, animHandle(el), done) }
	}
	return node
}

// playable wraps the mount hook Presence appends to its rendered element.
func playable(node h.Node) h.Node {
	cond, ok := node.(*view.CondNode)
	if !ok {
		return node
	}
	then := cond.Then
	cond.Then = func(ctx context.Context) view.Node {
		out := then(ctx)
		el, ok := out.(*view.ElementNode)
		if !ok || len(el.Items) == 0 {
			return out
		}
		for i := len(el.Items) - 1; i >= 0; i-- {
			if hook, ok := el.Items[i].(view.MountHook); ok {
				el.Items[i] = view.MountHook{Fn: func(ctx context.Context, handle view.ElementHandle) { hook.Fn(ctx, animHandle(handle)) }}
				break
			}
		}
		return out
	}
	return cond
}

// springMeter renders a labelled gauge whose fill follows pct, usually an
// anim.SpringSignal, through a CSS variable.
func springMeter(label string, reading rx.Getter[string], pct rx.Getter[float64]) h.Node {
	return h.Div(colTightStyle,
		h.Div(rowBetweenStyle, el("span", softStyle, label), h.Span(mutedStyle, h.BindText(reading))),
		h.Div(meterTrackStyle, h.Role("progressbar"), h.Aria("label", label),
			h.BindAttr("aria-valuenow", func(t *rx.Track) string { return strconv.Itoa(int(pct(t))) }),
			h.Div(meterFillStyle, css.BindPercent("--meter", pct))),
	)
}
