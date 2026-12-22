//go:build fwdev && !production && (!js || !wasm)

package app

import (
	"io/fs"
	"os"
)

// devAssets returns the dev build that `fw dev` serves, in place of fsys, when
// the dev server names it in FW_DEV_ASSETS_DIR. An embedded dist already holds
// that build, through a build overlay. A server that opens dist at run time
// would otherwise read the release build's manifest, whose files the dev server
// does not serve. Only fwdev builds contain this.
func devAssets(fsys fs.FS) fs.FS {
	if dir := os.Getenv("FW_DEV_ASSETS_DIR"); dir != "" {
		return os.DirFS(dir)
	}
	return fsys
}
