package h

// Click attaches a zero-argument click event listener.
// When the h.Event is needed, use h.OnClick(func(e h.Event), opts...).
// It returns nil if fn is nil.
func Click(fn func()) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("click", func(Event) { fn() }, false, nil)
}

// DblClick attaches a zero-argument dblclick event listener.
// When the h.Event is needed, use h.OnDblClick(func(e h.Event), opts...).
// It returns nil if fn is nil.
func DblClick(fn func(), opts ...EventOption) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("dblclick", func(Event) { fn() }, false, opts)
}

// RightClick attaches a zero-argument contextmenu event listener that calls
// preventDefault() automatically to suppress the native browser context menu
// unless AllowDefault() is passed.
// When the h.Event is needed, use h.OnRightClick(func(e h.Event), opts...).
// It returns nil if fn is nil.
func RightClick(fn func(), opts ...EventOption) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("contextmenu", func(Event) { fn() }, true, opts)
}

// Submit attaches a zero-argument form submit event listener that calls
// preventDefault() automatically.
// When the h.Event is needed, use h.OnSubmit(func(e h.Event), opts...).
// It returns nil if fn is nil.
func Submit(fn func()) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("submit", func(Event) { fn() }, true, nil)
}
