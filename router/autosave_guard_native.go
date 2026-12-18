//go:build !js || !wasm

package router

func defaultDirtyConfirm(_ string) bool {
	return false
}
