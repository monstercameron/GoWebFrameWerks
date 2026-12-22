package devserver

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
)

// devOverlayPlaceholder is the one file the overlay adds to app.outDir, so that
// //go:embed all:dist matches even when the dev build has no files yet.
const devOverlayPlaceholder = ".fw-dev-embed"

// writeDevOverlay writes the file for `go build -overlay` that makes the app
// server embed the dev build in .fw/dev in place of app.outDir, and returns its
// path. Every real file under app.outDir is hidden (mapped to "", which go
// treats as absent), and every file of the dev build is mapped to the same path
// under app.outDir. go:embed honours overlays, so nothing is written into the
// release dist, and the server embeds the same build as the Wasm it serves.
// outDir may be empty (dist), relative to projectDir or absolute.
func writeDevOverlay(projectDir, outDir string) (string, error) {
	if outDir == "" {
		outDir = "dist"
	}
	distDir := outDir
	if !filepath.IsAbs(distDir) {
		distDir = filepath.Join(projectDir, distDir)
	}
	distDir = filepath.Clean(distDir)
	devDir, err := filepath.Abs(builder.DevOutDir(projectDir))
	if err != nil {
		return "", err
	}

	fwDir := filepath.Join(projectDir, ".fw")
	if err := os.MkdirAll(fwDir, 0o700); err != nil {
		return "", err
	}
	placeholder := filepath.Join(fwDir, devOverlayPlaceholder)
	if err := os.WriteFile(placeholder, []byte("fw dev: placeholder so the server's //go:embed matches\n"), 0o600); err != nil {
		return "", err
	}

	replace := map[string]string{}
	if err := walkRegularFiles(distDir, func(path, _ string) {
		replace[path] = ""
	}); err != nil {
		return "", err
	}
	if err := walkRegularFiles(devDir, func(path, rel string) {
		replace[filepath.Join(distDir, rel)] = path
	}); err != nil {
		return "", err
	}
	replace[filepath.Join(distDir, devOverlayPlaceholder)] = placeholder

	raw, err := json.Marshal(struct {
		Replace map[string]string `json:"Replace"`
	}{replace})
	if err != nil {
		return "", err
	}
	overlay := filepath.Join(fwDir, "dev-overlay.json")
	if err := os.WriteFile(overlay, raw, 0o600); err != nil {
		return "", err
	}
	return overlay, nil
}

// walkRegularFiles calls fn with the absolute path and the slash-separated path
// relative to root of every regular file under root. A missing root has no
// files. Symlinks are not followed.
func walkRegularFiles(root string, fn func(path, rel string)) error {
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		fn(path, filepath.ToSlash(rel))
		return nil
	})
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
