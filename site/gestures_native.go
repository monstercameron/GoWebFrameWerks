//go:build !js || !wasm

package main

import "github.com/monstercameron/GoWebFrameWerks/h"

// beginDrag has nothing to tell a browser that is not there.
func beginDrag(h.Event, string) {}

// setDropEffect has no cursor to change.
func setDropEffect(h.Event, string) {}

// beforeInputData has no browser event to read.
func beforeInputData(h.Event) (data, inputType string) { return "", "" }

// copyText has no clipboard to fill.
func copyText(h.Event, string) bool { return false }
