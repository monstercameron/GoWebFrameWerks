//go:build (!js || !wasm) && fwexp && goexperiment.runtimesecret

package auth

import "runtime/secret"

func runSecret(fn func()) {
	secret.Do(fn)
}

// SecretZeroizationEnabled reports whether runtime/secret register, stack, and
// temporary heap zeroization is active for cryptographic operations.
//
// Available only on native targets when built with GOEXPERIMENT=runtimesecret
// and -tags fwexp.
func SecretZeroizationEnabled() bool {
	return secret.Enabled()
}
