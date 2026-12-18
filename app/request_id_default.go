//go:build (!js || !wasm) && (!fwexp || !go1.27)

package app

func newRequestID() string {
	return randomHex(16)
}
