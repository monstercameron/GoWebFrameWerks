//go:build !js || !wasm

package main

import "github.com/monstercameron/GoWebFrameWerks/internal/view"

func animHandle(el view.ElementHandle) view.ElementHandle { return el }
