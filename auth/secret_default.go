//go:build (!js || !wasm) && (!fwexp || !goexperiment.runtimesecret)

package auth

func runSecret(fn func()) {
	fn()
}
