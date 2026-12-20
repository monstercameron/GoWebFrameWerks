//go:build !js || !wasm

package grpcws

// defaultClientBuild reports no build: native clients send fw-build only when
// WithBuildVersion is set.
func defaultClientBuild() string { return "" }
