package builder

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// hashedBundleBases are the file-name stems of the content-hashed client
// bundle, written as <stem>.<12 hex>.<ext> by BuildWasm.
var hashedBundleBases = []string{"app", "loader", "wasm_exec"}

// readPreviousManifest returns the manifest left in outDir by the last build,
// or the zero value when there is none or it cannot be parsed. A broken
// previous manifest only means nothing extra is kept alive.
func readPreviousManifest(outDir string) config.Manifest {
	raw, err := os.ReadFile(filepath.Join(outDir, "fw-manifest.json"))
	if err != nil {
		return config.Manifest{}
	}
	var m config.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return config.Manifest{}
	}
	return m
}

// pruneStaleBuilds deletes content-hashed bundle files in outDir that neither
// the new manifest nor the previous one references. Keeping the previous build
// lets a page loaded before this rebuild still fetch its own assets. Files that
// do not match the hashed bundle names are never touched, and symlinks, named
// like a bundle or not, are left alone: removing one must never reach the file
// it points at, and it is not a bundle this build wrote.
func pruneStaleBuilds(outDir string, current, previous config.Manifest) error {
	keep := make(map[string]bool)
	for _, m := range []config.Manifest{current, previous} {
		for _, name := range []string{m.Assets.Wasm, m.Assets.WasmSIMD, m.Assets.WasmExec, m.Assets.Loader, m.Assets.SymMap} {
			if name != "" {
				keep[name] = true
			}
		}
		for name := range m.SRI {
			keep[name] = true
		}
	}

	entries, err := os.ReadDir(outDir)
	if err != nil {
		return fmt.Errorf("prune builds: read %s: %w", outDir, err)
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || keep[bundleBaseName(name)] || !isHashedBundleName(name) {
			continue
		}
		if err := os.Remove(filepath.Join(outDir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("prune builds: remove %s: %w", name, err)
		}
	}
	return nil
}

// bundleBaseName strips a precompressed sidecar suffix, so app.<hash>.wasm.br
// is kept exactly when app.<hash>.wasm is.
func bundleBaseName(name string) string {
	for _, suffix := range []string{".br", ".gz"} {
		if base, ok := strings.CutSuffix(name, suffix); ok {
			return base
		}
	}
	return name
}

// isHashedBundleName reports whether name has the shape <base>.<12 hex>.<ext>
// for one of hashedBundleBases.
func isHashedBundleName(name string) bool {
	parts := strings.SplitN(name, ".", 3)
	if len(parts) != 3 || parts[2] == "" {
		return false
	}
	if !slices.Contains(hashedBundleBases, parts[0]) {
		return false
	}
	hash := parts[1]
	if len(hash) != 12 {
		return false
	}
	for i := 0; i < len(hash); i++ {
		if c := hash[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
