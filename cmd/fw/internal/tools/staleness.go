package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// SkipVersionCheckEnv names the environment variable that silences the
// stale-CLI warning when set to a non-empty value other than "0".
const SkipVersionCheckEnv = "FW_SKIP_VERSION_CHECK"

// StaleCLIWarning returns a one-line warning when the framework version the
// project at or above projectDir requires is newer than cliVersion by MINOR or
// MAJOR, and "" otherwise. It reads only local files: go.mod, go.work and
// the go.mod of workspace members. A project that resolves the framework to a
// local path (replace or go.work use), a PATCH-only difference, an older or
// equal project, and a CLI or project version that is not plain semver all
// yield "".
func StaleCLIWarning(projectDir, cliVersion string) string {
	cli, ok := parseSemverMinor(cliVersion)
	if !ok {
		return ""
	}
	proj, found, err := ProjectFrameworkVersion(projectDir)
	if err != nil || !found {
		return ""
	}
	want, ok := parseSemverMinor(proj)
	if !ok || !(want[0] > cli[0] || (want[0] == cli[0] && want[1] > cli[1])) {
		return ""
	}
	if frameworkIsLocal(projectDir) {
		return ""
	}
	return fmt.Sprintf("project requires GoWebFrameWerks %s but this fw is %s; run go install %s/cmd/fw@%s (set %s=1 to silence)",
		proj, cliVersion, fwModulePath, proj, SkipVersionCheckEnv)
}

// VersionCheckSkipped reports whether SkipVersionCheckEnv disables the check.
func VersionCheckSkipped() bool {
	v := strings.TrimSpace(os.Getenv(SkipVersionCheckEnv))
	return v != "" && v != "0"
}

// parseSemverMinor extracts MAJOR and MINOR from a "vX.Y.Z" version, accepting
// pre-release and build suffixes. Anything else, such as "devel", is rejected.
func parseSemverMinor(v string) ([2]int, bool) {
	var out [2]int
	if !strings.HasPrefix(v, "v") {
		return out, false
	}
	core := v[1:]
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		if i < 2 {
			out[i] = n
		}
	}
	return out, true
}

// frameworkIsLocal reports whether the nearest go.mod or go.work replaces the
// framework with a filesystem path, or a go.work uses a checkout of it.
func frameworkIsLocal(projectDir string) bool {
	dir, err := filepath.Abs(projectDir)
	if err != nil {
		return false
	}
	for d := dir; ; {
		if data, err := os.ReadFile(filepath.Join(d, "go.mod")); err == nil {
			if hasLocalReplace(string(data)) {
				return true
			}
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	for d := dir; ; {
		if data, err := os.ReadFile(filepath.Join(d, "go.work")); err == nil {
			text := string(data)
			return hasLocalReplace(text) || workUsesFramework(d, text)
		}
		parent := filepath.Dir(d)
		if parent == d {
			return false
		}
		d = parent
	}
}

// goModLines yields the directive lines of go.mod or go.work text whose
// keyword (or enclosing block keyword) is verb, without comments.
func goModLines(text, verb string) []string {
	var out []string
	inBlock := false
	for _, raw := range strings.Split(text, "\n") {
		line := raw
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		switch {
		case inBlock && line == ")":
			inBlock = false
		case inBlock:
			out = append(out, line)
		case line == verb+" (":
			inBlock = true
		case strings.HasPrefix(line, verb+" "):
			out = append(out, strings.TrimSpace(strings.TrimPrefix(line, verb+" ")))
		}
	}
	return out
}

// hasLocalReplace reports a "replace framework [ver] => path" directive whose
// target is a filesystem path (no version field).
func hasLocalReplace(text string) bool {
	for _, line := range goModLines(text, "replace") {
		left, right, ok := strings.Cut(line, "=>")
		if !ok {
			continue
		}
		l := strings.Fields(left)
		r := strings.Fields(right)
		if len(l) == 0 || l[0] != fwModulePath || len(r) != 1 {
			continue
		}
		if t := strings.Trim(r[0], `"`); strings.HasPrefix(t, ".") || filepath.IsAbs(t) || strings.HasPrefix(t, "/") {
			return true
		}
	}
	return false
}

// workUsesFramework reports whether a go.work "use" directory holds the
// framework module itself.
func workUsesFramework(workDir, text string) bool {
	for _, u := range goModLines(text, "use") {
		u = strings.Trim(u, `"`)
		if !filepath.IsAbs(u) {
			u = filepath.Join(workDir, u)
		}
		data, err := os.ReadFile(filepath.Join(u, "go.mod"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) == 2 && f[0] == "module" && f[1] == fwModulePath {
				return true
			}
		}
	}
	return false
}
