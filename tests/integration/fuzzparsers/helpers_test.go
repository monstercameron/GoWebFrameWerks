//go:build !js || !wasm

package fuzzparsers_test

import (
	"errors"
	"strings"
)

type fwCoder interface {
	FWCode() string
}

// fwCodeOf extracts a canonical FW-* error code via the exported structural
// FWCode() method without importing internal/errcode.
func fwCodeOf(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	var coded fwCoder
	if errors.As(err, &coded) && coded != nil {
		if code := coded.FWCode(); strings.HasPrefix(code, "FW-") {
			return code, true
		}
	}
	return "", false
}

// clampString truncates s to at most maxBytes without splitting unnecessarily
// in short fuzz inputs so individual iterations remain bounded in memory/CPU.
func clampString(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes]
}
