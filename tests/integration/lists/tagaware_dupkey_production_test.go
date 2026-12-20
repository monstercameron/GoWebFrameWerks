//go:build production

package lists_test

// dupKeyPanics is false under -tags production: duplicate keys dedupe (last
// value wins, first position kept) instead of panicking (spec.md; h/control.go).
const dupKeyPanics = false
