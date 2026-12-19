//go:build js && wasm && !production

package app

// hotswapHookInstalled is true in dev builds: installHotSwap exposes
// window.__FW_HOTSWAP__ after the first mount (hotswap_wasm.go).
const hotswapHookInstalled = true
