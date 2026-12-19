//go:build js && wasm && production

package errcode

// Production js/wasm builds omit the full English remediation catalog from
// errcode.New so unreferenced CLI/server/vet diagnostic prose is dead-code
// eliminated from client binaries; Lookup and All still expose the catalog
// when explicitly called.
func newError(c Code, msg string, cause error) *Error {
	return &Error{
		Code:    c,
		Message: msg,
		Cause:   cause,
	}
}
