//go:build production

package lists_test

// dupKeyPanics is false under -tags production: duplicate keys dedupe (last
// value wins, first position kept) and unstringable h.For keys fall back to
// index keys instead of panicking (spec.md on duplicate keys; h/control.go).
const dupKeyPanics = false
