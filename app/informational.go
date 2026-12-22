package app

// isInformational reports whether code is a 1xx interim response other than
// 101 Switching Protocols. Response wrappers pass these through to the client
// without recording them as the final status, so a later 200 still counts.
// The literal 101 keeps this file free of net/http, which the Wasm build bans.
func isInformational(code int) bool {
	return code >= 100 && code < 200 && code != 101
}
