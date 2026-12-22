//go:build !js || !wasm

package ui

import "github.com/monstercameron/GoWebFrameWerks/h"

// frameState runs only in the browser, where OnMount runs.
func frameState(*h.ElRef) string { return "" }
