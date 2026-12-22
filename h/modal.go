package h

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ModalDialog builds a <dialog> whose modal state is the signal open. While
// open is true the dialog is shown with showModal(); when it becomes false the
// dialog is closed. The dialog writes the signal back when the user closes it
// by any route: Escape (cancel, then close), a form with method="dialog", or
// ref.Close(). Items are the dialog's children, usually a ModalBody and any
// buttons.
//
// The server renders a closed <dialog> with no open attribute. A signal that is
// true at render time puts its body into that closed dialog, and the dialog
// opens after mount and hydration. Setting open to true before mount is
// therefore safe, and so is rendering nothing: the closed dialog is hidden either
// way. Showing and closing are idempotent: showing an open dialog, closing a
// closed one, or showing a dialog that is detached does nothing and does not
// throw. A dialog unmounted while open is closed first, and the signal becomes
// false, so a later mount does not reopen it.
//
// Focus trapping, the inert page and focus return come from the browser's modal
// dialog. To stop the page scrolling behind an open modal, add this one-liner to
// a global stylesheet:
//
//	css.Global(css.LayerBase, ":root:has(dialog[open])", css.Decls("overflow: hidden"))
func ModalDialog(open *rx.Signal[bool], items ...Item) Node {
	if open == nil {
		return elem("dialog", items...)
	}
	ref := &ElRef{}
	all := make([]Item, 0, len(items)+5)
	all = append(all,
		Ref(ref),
		OnMount(func(ctx context.Context, _ *ElRef) {
			// The effect runs after mount, so an initially open signal opens
			// the dialog once the element is in the document.
			rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
				if open.Get(t) {
					modalShow(ref)
					return
				}
				modalHide(ref)
			})
			// Removing a dialog from the document takes it out of the top layer,
			// so the signal only has to say it is closed. The owner cleanup is
			// used rather than OnUnmount, which the hydration path does not run.
			if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
				o.OnCleanup(func() { open.Set(false) })
			}
		}),
		// A close event can arrive after the dialog was shown again, when a
		// toggle ran close and show in one turn. The state check keeps that stale
		// event from writing false over the new open state.
		On("close", func(Event) {
			if open.Peek() && !modalOpen(ref) {
				open.Set(false)
			}
		}),
		On("cancel", func(Event) {
			if open.Peek() {
				open.Set(false)
			}
		}),
	)
	all = append(all, items...)
	return elem("dialog", all...)
}

// ModalBody renders fn only while open is true, so the contents of a closed
// dialog are not in the DOM and their images do not load. It is an h.If on the
// open signal, provided so the dialog's body reads as one unit.
func ModalBody(open *rx.Signal[bool], fn func(ctx context.Context) Node) Node {
	if open == nil || fn == nil {
		return None()
	}
	return If(open.Get, fn)
}

// modalShow opens el as a modal dialog. It does nothing when el is unbound,
// detached or already open, because showModal would throw in the first case
// and is a no-op in the second.
func modalShow(el *ElRef) {
	if !el.IsConnected() || modalOpen(el) {
		return
	}
	el.ShowModal()
}

// modalHide closes el. Closing a dialog that is already closed does nothing.
func modalHide(el *ElRef) {
	if modalOpen(el) {
		el.Close()
	}
}
