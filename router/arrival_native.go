//go:build !js || !wasm

package router

// loadArrival reports how the page of a full load was reached.
func loadArrival() Arrival { return ArrivedFirst }
