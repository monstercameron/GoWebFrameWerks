//go:build js && wasm

package app

import "context"

// addStaticPaths ignores the list: only the server prerenders.
func (a *App) addStaticPaths(func(context.Context) ([]string, error)) {}
