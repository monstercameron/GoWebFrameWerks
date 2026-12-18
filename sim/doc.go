// Package sim provides a deterministic simulation testing engine for
// GoWebFrameWerks UI applications (inspired by FoundationDB and TigerBeetle).
//
// A Model defines how simulated browser tabs, reactive state, timers, storage,
// network faults, and cross-tab sync channels evolve when deterministic Steps
// are applied, along with invariants checked after every step. Given a seed,
// sim generates an identical step sequence on every run, automatically shrinks
// failing traces to a minimal counterexample via delta debugging, and exports
// minimal reproductions as portable .fwreplay.json sessions via package replay.
//
// The simulation harness targets native Go test binaries (//go:build !js || !wasm);
// this package documentation file remains unconstrained so `go list ./...` and
// WebAssembly builds include the package cleanly.
package sim
