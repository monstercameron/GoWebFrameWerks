//go:build js && wasm && !fwdev

package app

// hotswapSignalHooksLive is false without -tags fwdev: the signal hooks return
// safe zero values (empty snapshot, no restores, no sets).
const hotswapSignalHooksLive = false
