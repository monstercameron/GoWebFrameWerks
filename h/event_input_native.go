//go:build !js || !wasm

package h

func eventInputData(e Event) string { return e.data.InputData }

func eventInputType(e Event) string { return e.data.InputType }
