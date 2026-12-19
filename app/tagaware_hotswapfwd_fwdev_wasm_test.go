//go:build js && wasm && fwdev

package app

// hotswapSignalHooksLive is true under -tags fwdev: the devhook signal registry
// is enabled, so snapshotSignals returns the JSON object of registered signals.
const hotswapSignalHooksLive = true
