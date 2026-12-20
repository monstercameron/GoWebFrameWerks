package restaurant

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

var (
	formGrid = css.Style(css.Decls("display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--s3) var(--s4)"), css.Media(phoneQuery, css.Decls("grid-template-columns: minmax(0, 1fr)")))
	spanAll  = css.Style(css.Decls("grid-column: 1 / -1"))
	// dialogFoot lays out the buttons of a form that sits in a page or a dialog body.
	dialogFoot = css.Style(css.Decls("display: flex; flex-wrap: wrap; justify-content: flex-end; gap: var(--s2); margin-top: var(--s2)"))
)

// dialogState is the open state of one dialog. Show and Close are what the
// screens call; the library dialog watches Open.
type dialogState struct{ Open *rx.Signal[bool] }

func newDialog() *dialogState { return &dialogState{Open: rx.New(false)} }

// Show opens the dialog.
func (d *dialogState) Show() { d.Open.Set(true) }

// Close closes the dialog.
func (d *dialogState) Close() { d.Open.Set(false) }

// modal is a library dialog: it traps focus, closes on Escape, marks the page
// inert, gives focus back to the control that opened it and renders into the
// portal root. The body is built each time it opens.
func modal(ctx context.Context, dlg *dialogState, title rx.Getter[string], wide bool, actions []widgets.Action, body func(ctx context.Context) h.Node) h.Node {
	w := widgets.WidthMd
	if wide {
		w = widgets.WidthLg
	}
	return widgets.Dialog(ctx, widgets.DialogOpts{SurfaceOpts: widgets.SurfaceOpts{
		Common: kit.Common{Motion: dialogMotion}, Title: kit.Fn(title), Open: dlg.Open, Width: w, CloseOnOutside: true, Dismissible: true,
		Body: body, Actions: actions}})
}

// cancelAction closes the dialog without doing anything.
func cancelAction(dlg *dialogState) widgets.Action {
	return widgets.Action{ID: "cancel", Label: msg("action.cancel"), Variant: kit.Secondary, OnClick: dlg.Close}
}

// confirmAction is the main action of a dialog. With form set it submits that
// form, so Enter in a field does the same; otherwise it runs click.
func confirmAction(id string, label kit.Text, variant kit.Variant, form string, disabled rx.Getter[bool], click func()) widgets.Action {
	return widgets.Action{ID: id, Label: label, Variant: variant, Form: form, Disabled: disabled, OnClick: click, Keep: true, Attrs: testID(id)}
}
