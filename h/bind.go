package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// BindValue creates an IME-safe two-way controlled binding for <input> and
// <textarea> elements, mutating the DOM .value property without disrupting
// active CJK/mobile IME composition.
func BindValue(sig *rx.Signal[string]) Item {
	if sig == nil {
		return nil
	}
	return view.BindValueItem{
		Read:  func(tok view.TrackToken) string { return sig.Get(toTrack(tok)) },
		Write: sig.Set,
		Peek:  sig.Peek,
	}
}

// BindChecked creates a two-way controlled binding for checkbox/radio <input>
// elements, mutating the DOM .checked property.
func BindChecked(sig *rx.Signal[bool]) Item {
	if sig == nil {
		return nil
	}
	return view.BindCheckedItem{
		Read:  func(tok view.TrackToken) bool { return sig.Get(toTrack(tok)) },
		Write: sig.Set,
		Peek:  sig.Peek,
	}
}

// BindSelect creates a two-way controlled binding for <select> elements,
// syncing .value after <option> children mount and whenever options update.
func BindSelect(sig *rx.Signal[string]) Item {
	if sig == nil {
		return nil
	}
	return view.BindSelectItem{
		Read:  func(tok view.TrackToken) string { return sig.Get(toTrack(tok)) },
		Write: sig.Set,
		Peek:  sig.Peek,
	}
}
