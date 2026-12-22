//go:build !js || !wasm

package app

import "context"

func (a *App) addStaticPaths(fn func(context.Context) ([]string, error)) {
	if fn != nil {
		a.staticPaths = append(a.staticPaths, fn)
	}
}
