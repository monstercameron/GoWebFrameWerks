package errcode

// FromPanic turns a recovered panic value into a coded ConcPanic error whose
// message keeps the value's text. The prefix names the site, for example
// "panic in rx.Action". An error value becomes the cause, so errors.Is and
// errors.As still reach it. A string becomes a coded message with no cause.
// Any other type gets a fixed message: naming it would need fmt or reflect,
// which the wasm core avoids.
func FromPanic(prefix string, value any) error {
	switch v := value.(type) {
	case error:
		return New(ConcPanic, prefix+": "+v.Error(), v)
	case string:
		return New(ConcPanic, prefix+": "+v, nil)
	default:
		return New(ConcPanic, prefix+": non-error panic value", nil)
	}
}
