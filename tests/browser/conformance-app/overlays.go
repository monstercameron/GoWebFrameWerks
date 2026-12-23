//go:build js && wasm

package main

import (
	"context"
	"strconv"
	"strings"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// mountScenario mounts the overlay, transform and pointer-capture scenarios
// when the page URL asks for one (?scenario=anim-scale, anim-slide,
// transformed-translate, transformed-scale or pointer). It reports whether it
// mounted, so main keeps the default conformance page otherwise.
func mountScenario() bool {
	q := js.Global().Get("location").Get("search").String()
	q = strings.TrimPrefix(q, "?scenario=")
	switch q {
	case "anim-scale", "anim-slide":
		_ = app.Mount("#app", func(ctx context.Context) h.Node { return animScenario(ctx, q == "anim-slide") })
	case "transformed-translate":
		_ = app.Mount("#app", func(ctx context.Context) h.Node {
			return transformedScenario(ctx, "translate(37px, 53px)")
		})
	case "overlays-plain":
		_ = app.Mount("#app", func(ctx context.Context) h.Node { return transformedScenario(ctx, "none") })
	case "transformed-scale":
		_ = app.Mount("#app", func(ctx context.Context) h.Node {
			return transformedScenario(ctx, "scale(0.8)")
		})
	case "modal-overlays":
		_ = app.Mount("#app", modalScenario)
	case "trap-parts":
		_ = app.Mount("#app", trapPartsScenario)
	case "pointer":
		_ = app.Mount("#app", pointerScenario)
	case "input":
		mountInput()
	case "preview":
		mountPreview()
	case "shrink":
		mountShrink()
	case "open-blob":
		mountOpenBlob()
	case "wheel":
		mountWheel()
	case "print":
		_ = app.Mount("#app", printScenario)
	case "retire":
		mountRetire()
	case "first-render":
		mountFirstRender()
	default:
		return mountDOMProps(q)
	}
	return true
}

var overlayOpts = a11y.PositionOptions{Placement: a11y.BottomStart, Offset: 8}

// logicalOpts follows the text direction and stacks above a sticky header.
var logicalOpts = a11y.PositionOptions{Placement: a11y.BottomStart, Offset: 8, Logical: true, ZIndex: 100}

var popupBox = css.Style(
	css.Width(css.Px(160)),
	css.Height(css.Px(70)),
	css.Bg("rgb(30, 64, 175)"),
	css.Color("#ffffff"),
)

// animScenario is #118: a popup shown with anim.If and placed with
// PositionOverlay(...).Style(), with a page tall enough to scroll.
func animScenario(ctx context.Context, slide bool) h.Node {
	var anchor, popup h.ElRef
	open := rx.New(false)
	ov := a11y.PositionOverlay(ctx, &anchor, &popup, overlayOpts)
	tr := anim.Scale(anim.WithDuration(800 * time.Millisecond))
	if slide {
		tr = anim.Slide(anim.SlideDown, anim.WithDuration(800*time.Millisecond), anim.WithDistance(24))
	}
	return h.Div(
		css.Style(css.Height(css.Px(3000))),
		h.Div(
			css.Style(css.Margin(css.Px(0)), css.Position("absolute"), css.Top(css.Px(120)), css.Left(css.Vw(20))),
			h.Button(h.TestID("trigger"), h.Ref(&anchor), h.T("Trigger"), h.Click(func() { open.Set(!open.Peek()) })),
		),
		anim.If(open.Get, tr, func(context.Context) h.Node {
			return h.Div(
				h.TestID("popup"), h.Ref(&popup), ov.Style(), popupBox,
				h.OnMount(func(context.Context, *h.ElRef) { ov.Update() }),
				h.Button(h.TestID("popup-close"), h.T("Close"), h.Click(func() {
					open.Set(false)
					anchor.Focus()
				})),
			)
		}),
		h.Button(h.TestID("open-focus"), h.T("Open and focus"), h.Click(func() { open.Set(true) })),
	)
}

// transformedScenario is #56: each anchored overlay type sits inside a
// container with a persistent CSS transform. Every overlay row has an anchor
// testid "<name>-anchor" and a panel testid "<name>-panel".
func transformedScenario(ctx context.Context, transform string) h.Node {
	menu := a11y.NewMenu(ctx, a11y.MenuOptions{Items: []a11y.MenuItem{{Label: "One"}, {Label: "Two"}}})
	combo := a11y.NewCombobox(ctx, a11y.ComboboxOptions{Options: []a11y.ComboboxOption{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Beta"}}})
	portalCombo := a11y.NewCombobox(ctx, a11y.ComboboxOptions{Options: []a11y.ComboboxOption{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Beta"}}})
	tip := a11y.NewTooltip(ctx, a11y.TooltipOptions{})
	cm := a11y.NewContextMenu(ctx, a11y.ContextMenuOptions{Items: []a11y.MenuItem{{Label: "Copy"}, {Label: "Paste"}}})

	row := func(name string) h.Item {
		return css.Style(css.Position("absolute"), css.Left(css.Px(40)), css.Top(css.Px(rowTop(name))))
	}
	var menuA, menuP, comboA, comboP, portalA, portalP, tipA, tipP, cmA, cmP h.ElRef
	menuOv := a11y.PositionOverlay(ctx, &menuA, &menuP, logicalOpts)
	comboOv := a11y.PositionOverlay(ctx, &comboA, &comboP, logicalOpts)
	portalOv := a11y.PositionOverlay(ctx, &portalA, &portalP, logicalOpts)
	tipOv := a11y.PositionOverlay(ctx, &tipA, &tipP, logicalOpts)
	cmOv := a11y.PositionOverlay(ctx, &cmA, &cmP, logicalOpts)
	update := func(ov *a11y.PositionedOverlay) h.Item {
		return h.OnMount(func(context.Context, *h.ElRef) { ov.Update() })
	}
	panel := func(name string, ref *h.ElRef, ov *a11y.PositionedOverlay) []h.Item {
		return []h.Item{h.TestID(name + "-panel"), h.Ref(ref), ov.Style(), popupBox, update(ov)}
	}
	input := func(name string, ref *h.ElRef, c *a11y.Combobox) h.Node {
		return h.Input(h.TestID(name+"-anchor"), h.Ref(ref), c.Input(), row(name))
	}

	return h.Div(
		css.Style(css.Position("relative"), css.Width(css.Px(500)), css.Height(css.Px(800)), css.Margin(css.Px(30)), css.Transform(transform)),
		h.TestID("transformed"),
		h.Button(h.TestID("menu-anchor"), h.Ref(&menuA), menu.Trigger(), row("menu"), h.T("Menu")),
		menu.Panel(nil, panel("menu", &menuP, menuOv)...),
		input("combobox", &comboA, combo),
		combo.Panel(nil, panel("combobox", &comboP, comboOv)...),
		input("portal", &portalA, portalCombo),
		portalCombo.PanelPortal("#portal-root", nil, panel("portal", &portalP, portalOv)...),
		h.Button(h.TestID("tooltip-anchor"), h.Ref(&tipA), tip.Trigger(), row("tooltip"), h.T("Tip")),
		h.If(tip.OpenSignal().Get, func(context.Context) h.Node {
			return h.Div(append(panel("tooltip", &tipP, tipOv), tip.Tooltip())...)
		}),
		h.Div(h.TestID("contextmenu-anchor"), h.Ref(&cmA), cm.Trigger(), row("contextmenu"), h.TabIndex(0), h.T("Right click")),
		h.If(cm.Menu().OpenSignal().Get, func(context.Context) h.Node {
			return h.Ul(append(panel("contextmenu", &cmP, cmOv), cm.List(), cm.Item(0), cm.Item(1))...)
		}),
	)
}

func rowTop(name string) float64 {
	switch name {
	case "menu":
		return 20
	case "combobox":
		return 180
	case "portal":
		return 340
	case "tooltip":
		return 500
	}
	return 640
}

// pointerScenario is #62: a box that captures the pointer on press, plus an
// <input type=range> styled through css.RangeThumbWebKit and RangeTrackWebKit.
func pointerScenario(context.Context) h.Node {
	var box h.ElRef
	shown, probe := rx.New(true), rx.New("none")
	granted, has, moves, lost, released, bogus := rx.New("none"), rx.New("none"), rx.New(0), rx.New(0), rx.New("none"), rx.New("none")
	return h.Div(
		h.If(shown.Get, func(context.Context) h.Node {
			return h.Div(
				h.TestID("capture-box"), h.Ref(&box),
				css.Style(css.Width(css.Px(100)), css.Height(css.Px(100)), css.Bg("rgb(5, 150, 105)"), css.Position("absolute"), css.Top(css.Px(50)), css.Left(css.Px(50)), css.RawDecl("touch-action", "none")),
				h.OnPointerDown(func(e h.Event) {
					granted.Set(strconv.FormatBool(box.SetPointerCapture(e.PointerID())))
					has.Set(strconv.FormatBool(box.HasPointerCapture(e.PointerID())))
				}),
				h.OnPointerMove(func(h.Event) { moves.Update(func(n int) int { return n + 1 }) }),
				h.OnPointerUp(func(e h.Event) {
					box.ReleasePointerCapture(e.PointerID())
					released.Set(strconv.FormatBool(box.HasPointerCapture(e.PointerID())))
				}),
				h.OnLostPointerCapture(func(h.Event) { lost.Update(func(n int) int { return n + 1 }) }),
			)
		}),
		h.Span(h.TestID("cap-granted"), h.Text(granted.Get)),
		h.Span(h.TestID("cap-has"), h.Text(has.Get)),
		h.Span(h.TestID("cap-moves"), h.TextInt(moves.Get)),
		h.Span(h.TestID("cap-lost"), h.TextInt(lost.Get)),
		h.Span(h.TestID("cap-released"), h.Text(released.Get)),
		h.Span(h.TestID("cap-bogus"), h.Text(bogus.Get)),
		h.Button(h.TestID("unmount-btn"), h.T("Unmount"), h.Click(func() { shown.Set(false) })),
		h.Span(h.TestID("cap-probe"), h.Text(probe.Get)),
		h.Button(h.TestID("probe-btn"), h.T("Probe"), h.Click(func() { probe.Set(strconv.FormatBool(box.HasPointerCapture(1) || box.HasPointerCapture(9))) })),
		h.Button(h.TestID("bogus-btn"), h.T("Bogus"), h.Click(func() { bogus.Set(strconv.FormatBool(box.SetPointerCapture(9999))) })),
		h.Input(
			h.TestID("range"), h.Type("range"),
			css.Style(
				css.RawDecl("appearance", "none"),
				css.Position("absolute"), css.Top(css.Px(250)), css.Left(css.Px(50)), css.Width(css.Px(300)),
				css.RangeTrackWebKit(css.Height(css.Px(14)), css.Bg("rgb(250, 204, 21)")),
				css.RangeThumbWebKit(css.RawDecl("appearance", "none"), css.Width(css.Px(31)), css.Height(css.Px(31)), css.Bg("rgb(220, 38, 38)")),
			),
		),
	)
}
