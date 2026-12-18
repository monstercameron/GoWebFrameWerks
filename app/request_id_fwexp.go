//go:build (!js || !wasm) && fwexp && go1.27

package app

import "uuid"

func newRequestID() string {
	return uuid.NewV7().String()
}

// UsingUUIDv7RequestIDs reports whether generated correlation request IDs use
// time-ordered RFC 9562 UUIDv7 values.
//
// Available only when built with -tags fwexp on Go 1.27+.
func UsingUUIDv7RequestIDs() bool {
	return true
}
