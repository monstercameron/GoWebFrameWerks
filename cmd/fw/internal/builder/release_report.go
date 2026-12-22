package builder

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// DevOutDir returns the directory fw dev writes its build into. It is kept apart
// from app.outDir, which fw release fills, so a dev rebuild cannot replace the
// release manifest or leave an unoptimized dev Wasm where a release server
// would serve it (issue #174).
func DevOutDir(projectDir string) string {
	return filepath.Join(projectDir, ".fw", "dev")
}

// ReleaseReport is what a release output directory holds. The server binary
// embeds all of it with //go:embed, so Bytes is the cost of the embed.
type ReleaseReport struct {
	Dir          string   `json:"dir"`
	Files        int      `json:"files"`
	Bytes        int64    `json:"bytes"`
	Referenced   []string `json:"referenced"`
	Unreferenced []string `json:"unreferenced"`
}

// ReportRelease totals the regular files under outDir and lists the ones that
// fw-manifest.json does not reference, each with a warning, because go:embed
// ships them in the server binary anyway. Symlinks are reported and never
// followed. A missing or unreadable manifest makes every file unreferenced.
func ReportRelease(outDir string) (ReleaseReport, []string, error) {
	rep := ReleaseReport{Dir: outDir, Referenced: []string{}, Unreferenced: []string{}}
	var warnings []string

	referenced := map[string]bool{"fw-manifest.json": true}
	var m config.Manifest
	raw, readErr := os.ReadFile(filepath.Join(outDir, "fw-manifest.json"))
	switch {
	case readErr != nil:
		warnings = append(warnings, fmt.Sprintf("%s has no readable fw-manifest.json; every file in it is unreferenced", outDir))
	case json.Unmarshal(raw, &m) != nil:
		warnings = append(warnings, fmt.Sprintf("%s has an unparsable fw-manifest.json; every file in it is unreferenced", outDir))
	default:
		for _, name := range []string{m.Assets.Wasm, m.Assets.WasmSIMD, m.Assets.WasmExec, m.Assets.Loader, m.Assets.SymMap} {
			markReferenced(referenced, name)
		}
		for name := range m.SRI {
			markReferenced(referenced, name)
		}
	}

	err := filepath.WalkDir(outDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(outDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !d.Type().IsRegular() {
			warnings = append(warnings, fmt.Sprintf("%s/%s is a symlink or special file; it is not followed or counted", outDir, rel))
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rep.Files++
		rep.Bytes += info.Size()
		if referenced[rel] {
			rep.Referenced = append(rep.Referenced, rel)
			return nil
		}
		rep.Unreferenced = append(rep.Unreferenced, rel)
		warnings = append(warnings, fmt.Sprintf("%s/%s (%d bytes) is not referenced by fw-manifest.json, and the server binary embeds it", outDir, rel, info.Size()))
		return nil
	})
	if err != nil {
		return rep, warnings, fmt.Errorf("report release output: %w", err)
	}
	slices.Sort(rep.Referenced)
	return rep, warnings, nil
}

// markReferenced marks an asset and its precompressed sidecars as referenced.
func markReferenced(referenced map[string]bool, name string) {
	if name == "" {
		return
	}
	referenced[name] = true
	referenced[name+".br"] = true
	referenced[name+".gz"] = true
}
