//go:build js && wasm

package devcomp

// TagEnv is the environment variable that turns identification on in a native
// server renderer. A page always identifies its components under -tags fwdev.
const TagEnv = "FW_DEV_COMPONENTS"

// tagging reports whether components are identified in this process.
func tagging() bool { return true }

// SetTagging does nothing in a page, which always identifies its components.
func SetTagging(bool) (restore func()) { return func() {} }
