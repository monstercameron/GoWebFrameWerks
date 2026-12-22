//go:build (!fwdev || production) && (!js || !wasm)

package app

import "io/fs"

// devAssets returns fsys: only fwdev builds read the dev build directory.
func devAssets(fsys fs.FS) fs.FS { return fsys }
