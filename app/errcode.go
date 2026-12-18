package app

import "github.com/monstercameron/GoWebFrameWerks/fwerr"

// CodeOf extracts the first canonical FW-* or custom application error code
// found in err's unwrap chain.
func CodeOf(err error) string {
	return fwerr.CodeOf(err)
}

// IsCode reports whether any error in err's unwrap chain carries code.
func IsCode(err error, code string) bool {
	return fwerr.Is(err, code)
}
