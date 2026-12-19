//go:build js && wasm && production

package errcode

// errcodeCatalogStripped reports whether errcode.New omits the remediation
// catalog: js/wasm production builds drop it so the English prose is not
// linked into client binaries (see new_wasm_prod.go).
const errcodeCatalogStripped = true
