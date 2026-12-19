package restaurant

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	scrim = sx("position: fixed; inset: 0; z-index: 60; background: var(--scrim); display: grid; place-items: center; padding: var(--s4); overflow-y: auto",
		phone("align-items: end; padding: 0"))
	dialogPanel = sx("width: min(560px, 100%); max-height: calc(100vh - 32px); overflow-y: auto; background: var(--surface); color: var(--ink); border: 1px solid var(--line-strong); border-radius: var(--r3); box-shadow: var(--shadow-2); padding: var(--s5); display: flex; flex-direction: column; gap: var(--s4)",
		phone("width: 100%; border-end-start-radius: 0; border-end-end-radius: 0; max-height: 92vh; padding: var(--s4)"))
	dialogWide  = sx("width: min(860px, 100%)", dialogPanel)
	dialogTitle = sx("font-family: var(--font-display); font-size: 24px; font-weight: 700; line-height: 1.15")
	dialogFoot  = sx("display: flex; flex-wrap: wrap; justify-content: flex-end; gap: var(--s2); margin-top: var(--s2)")
	formGrid    = sx("display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--s3) var(--s4)", phone("grid-template-columns: minmax(0, 1fr)"))
	spanAll     = sx("grid-column: 1 / -1")
)

// modal renders a dialog in the portal root with fade-and-scale presence. The
// a11y.Dialog traps focus, closes on Escape, marks the page inert and gives
// focus back to the control that opened it.
func modal(ctx context.Context, dlg *a11y.Dialog, title rx.Getter[string], wideBody bool, body func(ctx context.Context) h.Node) h.Node {
	panel := dialogPanel
	if wideBody {
		panel = dialogWide
	}
	return h.Portal("#modal-root", func(context.Context) h.Node {
		return anim.If(dlg.IsOpen, fadeTrans, func(ctx context.Context) h.Node {
			return h.Div(scrim, dlg.Backdrop(),
				h.Div(panel, dlg.Dialog(), h.TestID("dialog"),
					h.H2(dialogTitle, dlg.Title(), h.Text(title)),
					body(ctx)))
		})
	})
}

// fieldRow renders a labelled, validated input. Error messages are message
// keys, translated live so they follow a language switch.
func fieldRow(ctx context.Context, labelKey string, f h.BoundField, control func(extra ...h.Item) h.Node, hintKey string) h.Node {
	id := a11y.UseID(ctx, "f")
	desc := f.ErrorID()
	items := []h.Item{h.ID(id), h.TestID("f-" + labelKey), h.BindAttr("aria-invalid", func(t *rx.Track) string {
		if f.Error(t) != "" {
			return "true"
		}
		return "false"
	}), h.Attr("aria-describedby", desc), h.BindField(f)}
	return h.Div(field,
		h.Label(h.HtmlFor(id), h.Text(i18n.BindT(ctx, labelKey))),
		control(items...),
		h.Div(fieldError, h.ID(desc), h.Role("alert"), h.Text(func(t *rx.Track) string {
			if m := f.Error(t); m != "" {
				return i18n.BindT(ctx, m)(t)
			}
			return ""
		})),
		h.If(func(*rx.Track) bool { return hintKey != "" }, func(context.Context) h.Node {
			return h.Div(sx("font-size: 12.5px; color: var(--ink-3); font-weight: 500"), tr(ctx, hintKey))
		}))
}

// textInput builds an <input> for fieldRow.
func textInput(kind string, extra ...h.Item) func(items ...h.Item) h.Node {
	return func(items ...h.Item) h.Node {
		return h.Input(append(append([]h.Item{input, h.Type(kind)}, extra...), items...)...)
	}
}

func inputControl(kind string, extra ...h.Item) func(items ...h.Item) h.Node {
	return textInput(kind, extra...)
}

// dialogButtons renders the cancel and confirm buttons of a form dialog.
func dialogButtons(ctx context.Context, dlg *a11y.Dialog, confirmKey string, pending rx.Getter[bool]) h.Node {
	return h.Div(dialogFoot,
		h.Button(btnBase, h.Type("button"), h.Click(dlg.Close), tr(ctx, "action.cancel")),
		h.Button(btnPrimary, h.Type("submit"), h.TestID("dialog-confirm"), h.DisabledIf(pending), tr(ctx, confirmKey)))
}
