package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ProjectFrameworkVersion returns the GoWebFrameWerks version that the nearest
// go.mod at or above projectDir requires. found is false when no go.mod is
// found, or when it does not require the framework module.
func ProjectFrameworkVersion(projectDir string) (version string, found bool, err error) {
	dir, err := filepath.Abs(projectDir)
	if err != nil {
		return "", false, fmt.Errorf("resolve project dir %q: %w", projectDir, err)
	}
	for {
		data, readErr := os.ReadFile(filepath.Join(dir, "go.mod"))
		if readErr == nil {
			version = frameworkRequireVersion(string(data))
			return version, version != "", nil
		}
		if !os.IsNotExist(readErr) {
			return "", false, fmt.Errorf("read go.mod in %q: %w", dir, readErr)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false, nil
		}
		dir = parent
	}
}

// frameworkRequireVersion scans go.mod text for the framework module in either
// a single-line require or a require block, ignoring trailing // comments.
func frameworkRequireVersion(goMod string) string {
	inBlock := false
	for _, raw := range strings.Split(goMod, "\n") {
		line := raw
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		switch {
		case inBlock && line == ")":
			inBlock = false
			continue
		case inBlock:
		case line == "require (":
			inBlock = true
			continue
		case strings.HasPrefix(line, "require "):
			line = strings.TrimSpace(strings.TrimPrefix(line, "require "))
		default:
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == fwModulePath {
			return fields[1]
		}
	}
	return ""
}
