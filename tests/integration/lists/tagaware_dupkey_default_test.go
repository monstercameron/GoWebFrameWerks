//go:build !production

package lists_test

// dupKeyPanics is true in dev builds: duplicate and unstringable keys panic
// with their FW-* code.
const dupKeyPanics = true
