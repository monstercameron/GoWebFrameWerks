package builder

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ResolveModulePath returns the Go import path of dir: the module path from
// the nearest go.mod at or above dir, plus dir's slash-separated offset below
// that go.mod. Islands use it to import the project's own packages.
func ResolveModulePath(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("resolve module path: directory must not be empty")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve module path: %w", err)
	}
	modRoot, goModPath, ok, err := findNearestGoMod(absDir)
	if err != nil {
		return "", fmt.Errorf("resolve module path: %w", err)
	}
	if !ok {
		return "", fmt.Errorf("resolve module path: no go.mod found in %s or any parent directory; run `go mod init <module>` in the project root", absDir)
	}
	raw, err := os.ReadFile(goModPath)
	if err != nil {
		return "", fmt.Errorf("resolve module path: read %s: %w", filepath.ToSlash(goModPath), err)
	}
	modPath, err := parseGoModModule(raw)
	if err != nil {
		return "", fmt.Errorf("resolve module path: %s: %w", filepath.ToSlash(goModPath), err)
	}
	rel, err := filepath.Rel(modRoot, absDir)
	if err != nil {
		return "", fmt.Errorf("resolve module path: relative path of %s: %w", absDir, err)
	}
	if slash := filepath.ToSlash(rel); slash != "." {
		modPath += "/" + slash
	}
	return modPath, nil
}

// findNearestGoMod walks upward from start until it finds a go.mod file. Only
// a missing file moves the walk up; any other stat error stops it.
func findNearestGoMod(start string) (modRoot, goModPath string, ok bool, err error) {
	for cur := start; ; {
		cand := filepath.Join(cur, "go.mod")
		info, statErr := os.Stat(cand)
		switch {
		case statErr == nil && !info.IsDir():
			return cur, cand, true, nil
		case statErr != nil && !errors.Is(statErr, fs.ErrNotExist):
			return "", "", false, fmt.Errorf("stat %s: %w", filepath.ToSlash(cand), statErr)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", false, nil
		}
		cur = parent
	}
}

// parseGoModModule returns the path of the module directive in a go.mod file.
// It accepts the plain, quoted and parenthesised forms the go command accepts.
func parseGoModModule(raw []byte) (string, error) {
	lines := strings.Split(strings.TrimPrefix(string(raw), "\ufeff"), "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module")
		if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t' && rest[0] != '(') {
			continue
		}
		rest = strings.TrimSpace(rest)
		if rest == "(" {
			for i++; i < len(lines); i++ {
				inner := strings.TrimSpace(lines[i])
				if inner == "" || strings.HasPrefix(inner, "//") {
					continue
				}
				return unquoteModulePath(strings.TrimSpace(strings.TrimSuffix(inner, ")")))
			}
			return "", fmt.Errorf("module directive block is not closed")
		}
		return unquoteModulePath(rest)
	}
	return "", fmt.Errorf("missing module directive")
}

func unquoteModulePath(s string) (string, error) {
	if s == "" {
		return "", fmt.Errorf("empty module path")
	}
	if s[0] == '"' || s[0] == '`' {
		u, err := strconv.Unquote(s)
		if err != nil {
			return "", fmt.Errorf("invalid module path %s: %w", s, err)
		}
		s = u
	}
	if s == "" {
		return "", fmt.Errorf("empty module path")
	}
	if strings.ContainsAny(s, " \t") || strings.HasPrefix(s, "/") {
		return "", fmt.Errorf("invalid module path %q", s)
	}
	return s, nil
}
