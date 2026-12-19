//go:build !js || !wasm || !production

package errcode

func newError(c Code, msg string, cause error) *Error {
	spec, ok := Lookup(c)
	if msg == "" && ok {
		msg = spec.Headline
	}
	return &Error{
		Code:    c,
		Message: msg,
		Hint:    spec.Remediation,
		Cause:   cause,
	}
}
