//go:build !js || !wasm

package rpc

import (
	"errors"
	"net/http"
)

// admissionStatus maps an admission error to the HTTP status of the denial.
// An error exposing HTTPStatus() int with a 4xx value (401, 403 and so on)
// chooses its own status; everything else is a 403.
func admissionStatus(err error) int {
	var hs interface{ HTTPStatus() int }
	if errors.As(err, &hs) {
		if s := hs.HTTPStatus(); s >= 400 && s < 500 {
			return s
		}
	}
	return http.StatusForbidden
}
