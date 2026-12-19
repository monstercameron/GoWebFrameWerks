//go:build !js || !wasm || !production

package errcode

// errcodeCatalogStripped reports whether errcode.New omits the remediation
// catalog; false in every build that keeps it (see new_default.go).
const errcodeCatalogStripped = false
