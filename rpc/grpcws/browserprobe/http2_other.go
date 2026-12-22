//go:build !go1.28 && (!js || !wasm)

package main

import (
	"errors"
	"net/http"
)

// enableExtendedConnect fails on toolchains without HTTP2Config; the probe
// needs Go 1.28 to advertise Extended CONNECT.
func enableExtendedConnect(*http.Server) error {
	return errors.New("browserprobe requires Go 1.28 or newer")
}
