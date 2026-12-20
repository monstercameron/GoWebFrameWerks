package h

import "github.com/monstercameron/GoWebFrameWerks/internal/view"

// TextSelection is the caret or selected range of a text control.
//
// Start and End are UTF-16 code-unit offsets into the control's value, the same
// units as HTMLInputElement.selectionStart and selectionEnd, so a value such as
// "a😀b" has the offsets 0 to 3 for its whole text. Start equals End for a
// collapsed caret. Offsets are not byte or rune indexes; convert with care.
type TextSelection struct {
	Start int
	End   int
}

// Selection returns the selection of the referenced text control.
//
// It returns ok == false, and a zero TextSelection, when the reference is nil or
// unmounted, the element is detached, or the element has no selection: a
// non-text <input> type such as email, number or checkbox, or a non-form element.
func (r *ElRef) Selection() (TextSelection, bool) {
	sh := r.selectionHandle()
	if sh == nil {
		return TextSelection{}, false
	}
	start, end, ok := sh.TextSelection()
	if !ok {
		return TextSelection{}, false
	}
	return TextSelection{Start: start, End: end}, true
}

// SetSelection selects the UTF-16 range sel in the referenced text control and
// reports whether it was applied. Offsets past the end of the value are clamped to
// the value length, as the browser does. It returns false for a negative or reversed
// range (End < Start), an unmounted or detached element, and a control without a
// selection. It does not move keyboard focus.
func (r *ElRef) SetSelection(sel TextSelection) bool {
	sh := r.selectionHandle()
	if sh == nil || sel.Start < 0 || sel.End < sel.Start {
		return false
	}
	return sh.SetTextSelection(sel.Start, sel.End)
}

// ReplaceSelection replaces the selected text of the referenced text control with
// text and places the caret directly after the inserted text. It then dispatches a
// bubbling "input" event, as a user edit would, so bound state stays in sync.
//
// It returns false, and changes nothing, under the same conditions as Selection.
func (r *ElRef) ReplaceSelection(text string) bool {
	sh := r.selectionHandle()
	if sh == nil {
		return false
	}
	return sh.ReplaceTextSelection(text)
}

func (r *ElRef) selectionHandle() view.TextSelectionHandle {
	h := r.getHandle()
	if h == nil {
		return nil
	}
	sh, _ := h.(view.TextSelectionHandle)
	return sh
}
