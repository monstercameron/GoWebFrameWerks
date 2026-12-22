//go:build js && wasm

package main

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// mountDOMProps mounts the #216 scenarios: elements that lack a DOM property
// or method the framework reads. It reports whether it knows the scenario.
func mountDOMProps(scenario string) bool {
	if kind, ok := strings.CutPrefix(scenario, "initial-focus-"); ok {
		_ = app.Mount("#app", func(ctx context.Context) h.Node { return initialFocusScenario(ctx, kind) })
		return true
	}
	switch scenario {
	case "foreign-object":
		_ = app.Mount("#app", foreignObjectScenario)
	case "ref-methods":
		_ = app.Mount("#app", refMethodsScenario)
	default:
		return false
	}
	return true
}

// initialFocusScenario opens a dialog whose InitialFocus is an element of the
// given kind. It comes after a button, so the fallback to the first tabbable
// element is a different element.
func initialFocusScenario(ctx context.Context, kind string) h.Node {
	var target h.ElRef
	dialog := a11y.NewDialog(ctx, a11y.DialogOptions{InitialFocus: &target})
	items := []h.Item{h.TestID("target"), h.Ref(&target)}
	return h.Div(
		h.Button(h.TestID("open"), dialog.Trigger(), h.T("Open")),
		dialog.Panel("Read this", func(context.Context) h.Node {
			var el h.Node
			switch kind {
			case "div":
				el = h.Div(append(items, h.TabIndex(-1), h.T("Contents"))...)
			case "link":
				el = h.A(append(items, h.Href("#more"), h.T("More"))...)
			case "disabled":
				el = h.Button(append(items, h.Disabled(true), h.T("Disabled"))...)
			case "enabled":
				el = h.Button(append(items, h.Disabled(false), h.T("Enabled"))...)
			case "svg":
				el = h.Svg(append(items, h.TabIndex(-1), h.Attr("width", "40"), h.Attr("height", "40"))...)
			}
			return h.Div(h.Button(h.TestID("close"), h.T("Close"), h.Click(dialog.Close)), el)
		}),
	)
}

// foreignObjectScenario anchors a popup inside HTML that an SVG drawing holds
// and scales. SVG elements have no offsetWidth.
func foreignObjectScenario(ctx context.Context) h.Node {
	var anchor, popup h.ElRef
	ov := a11y.PositionOverlay(ctx, &anchor, &popup, overlayOpts)
	return h.Div(
		h.Svg(h.Attr("width", "700"), h.Attr("height", "500"),
			h.G(h.Attr("transform", "translate(40 30) scale(1.5)"),
				h.ForeignObject(h.Attr("x", "20"), h.Attr("y", "10"), h.Attr("width", "300"), h.Attr("height", "250"),
					h.Button(h.TestID("anchor"), h.Ref(&anchor), h.T("Anchor"), css.Style(css.Margin(css.Px(24)))),
					h.Div(h.TestID("popup"), h.Ref(&popup), ov.Style(), popupBox),
				),
			),
		),
	)
}

// refMethodsScenario calls the ElRef methods that only some elements have on
// an element that has none of them, then on one that does.
func refMethodsScenario(context.Context) h.Node {
	var editable, field h.ElRef
	done := rx.New("")
	return h.Div(
		h.Div(h.TestID("editable"), h.Ref(&editable), h.Attr("contenteditable", "true"), h.T("text")),
		h.Input(h.TestID("field"), h.Ref(&field), h.Value("hello")),
		h.Button(h.TestID("run"), h.T("Run"), h.Click(func() {
			editable.Select()
			editable.ShowModal()
			editable.Close()
			field.Select()
			done.Set("done")
		})),
		h.Span(h.TestID("done"), h.Text(done.Get)),
	)
}
