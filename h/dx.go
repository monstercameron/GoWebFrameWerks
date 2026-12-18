package h

// Click attaches a zero-argument click event listener.
// When the h.Event is needed, use h.On("click", func(e h.Event), opts...).
// It returns nil if fn is nil.
func Click(fn func()) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("click", func(Event) { fn() }, false, nil)
}

// Submit attaches a zero-argument form submit event listener that calls
// preventDefault() automatically.
// When the h.Event is needed, use h.On("submit", func(e h.Event), h.Prevent()).
// It returns nil if fn is nil.
func Submit(fn func()) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("submit", func(Event) { fn() }, true, nil)
}
