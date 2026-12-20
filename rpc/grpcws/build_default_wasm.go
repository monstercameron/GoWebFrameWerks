//go:build js && wasm

package grpcws

import (
	"strings"
	"syscall/js"
)

// defaultClientBuild reads the build hash the loader publishes, the same value
// package app uses for version-skew detection, falling back to the
// <meta name="fw-build"> tag. The dev placeholder is ignored.
func defaultClientBuild() string {
	g := js.Global()
	if v := loaderBuild(g.Get("window")); v != "" {
		return v
	}
	if v := loaderBuild(g); v != "" {
		return v
	}
	return metaBuild(g.Get("document"))
}

// buildString returns v trimmed when it is a JS string other than the dev
// placeholder. syscall/js stringifies null and undefined as "<null>", so a
// non-string value must never reach String().
func buildString(v js.Value) string {
	if v.Type() != js.TypeString {
		return ""
	}
	s := strings.TrimSpace(v.String())
	if s == "dev" {
		return ""
	}
	return s
}

// loaderBuild reads scope.__FW_LOADER__.buildHash.
func loaderBuild(scope js.Value) string {
	if scope.Type() != js.TypeObject {
		return ""
	}
	loader := scope.Get("__FW_LOADER__")
	if loader.Type() != js.TypeObject {
		return ""
	}
	return buildString(loader.Get("buildHash"))
}

// metaBuild reads the content of <meta name="fw-build"> from doc.
func metaBuild(doc js.Value) string {
	if doc.Type() != js.TypeObject {
		return ""
	}
	meta := doc.Call("querySelector", `meta[name="fw-build"]`)
	if meta.Type() != js.TypeObject {
		return ""
	}
	return buildString(meta.Call("getAttribute", "content"))
}
