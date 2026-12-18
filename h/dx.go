package h

// Click attaches a zero-argument click event listener.
// It returns nil if fn is nil.
func Click(fn func()) Item {
	if fn == nil {
		return nil
	}
	return OnClick(func(Event) { fn() })
}

// Submit attaches a zero-argument form submit event listener that calls
// preventDefault() automatically (inheriting OnSubmit's default behavior).
// It returns nil if fn is nil.
func Submit(fn func()) Item {
	if fn == nil {
		return nil
	}
	return OnSubmit(func(Event) { fn() })
}

// T creates a static text node; concise alias for Text.
func T(s string) Node {
	return Text(s)
}
