//go:build js && wasm && production

package app

// hotswapHookInstalled reports whether installHotSwap exposes
// window.__FW_HOTSWAP__. Production builds keep the hook out entirely
// (hotswap_wasm_prod.go), so it is never installed.
const hotswapHookInstalled = false
