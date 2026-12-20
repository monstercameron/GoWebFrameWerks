//go:build !production

package lists_test

// dupKeyPanics is true in dev builds: duplicate keys panic
// with their FW-* code.
const dupKeyPanics = true
