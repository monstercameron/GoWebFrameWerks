//go:build !js || !wasm

package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// --- freshness ---
//
// freshness stops the documentation and the GitHub Pages site from describing
// an old release as if it were the current one. It finds every GoWebFrameWerks
// version a reader can see and fails when one is older than the release line
// of VERSION and is not marked fw:history. It also fails when the benchmark
// figures on the site were recorded on a build older than the previous minor.

// freshnessMarker marks a line (or, on a Markdown heading, a section) as
// deliberately about an old release.
const freshnessMarker = "fw:history"

// benchBuildConstRE finds the machine-readable build the site's benchmark
// figures were recorded on.
var benchBuildConstRE = regexp.MustCompile(`(?m)^\s*(?:const\s+)?benchBuild\s*=\s*"([^"]*)"`)

// versionTokenRE finds candidate version tokens: vX.Y, vX.Y.Z and X.Y.Z. A
// bare X.Y is a decimal ("1.5", "1.2 MB") and never matches; see frameworkVersions.
var versionTokenRE = regexp.MustCompile(`v\d+\.\d+(?:\.\d+)?|\d+\.\d+\.\d+`)

// nonFrameworkWords are words that, directly before a version token, say the
// version belongs to another product (Go 1.25, React 19.2.4, Node 22.1.0).
var nonFrameworkWords = map[string]bool{
	"go": true, "golang": true, "tinygo": true, "react": true, "node": true, "nodejs": true,
	"node.js": true, "chromium": true, "chrome": true, "firefox": true, "safari": true,
	"playwright": true, "wasm-opt": true, "binaryen": true, "brotli": true, "vite": true,
	"typescript": true, "esbuild": true, "tailwind": true, "solid": true, "solidjs": true,
	"svelte": true, "vue": true, "preact": true, "lighthouse": true, "linux": true,
	"windows": true, "macos": true, "ubuntu": true, "android": true, "ios": true,
	"http": true, "http/": true, "tls": true, "ecmascript": true, "es": true, "python": true,
	"npm": true, "pnpm": true, "docker": true, "sqlite": true, "unicode": true, "cldr": true,
	"semver": true, "webassembly": true,
	"gh": true, "git": true, "gofmt": true, "staticcheck": true, "golangci-lint": true,
	"bun": true, "deno": true, "jquery": true, "angular": true, "next.js": true,
	"rfc": true, "openapi": true, "grpc": true, "json-rpc": true,
	"wcag": true, "aria": true, "iso": true, "ecma": true, "ecma-262": true, "xcode": true,
}

// freshnessExemptName reports whether a file is history by nature: changelogs,
// migration guides and release notes describe old releases on purpose.
func freshnessExemptName(rel string) bool {
	low := strings.ToLower(rel)
	base := path.Base(low)
	for _, part := range []string{"migrat", "changelog", "release-notes", "release_notes", "devlog"} {
		if strings.Contains(base, part) {
			return true
		}
	}
	for _, seg := range strings.Split(low, "/") {
		if seg == "testdata" {
			return true
		}
	}
	return false
}

// freshnessFile reports whether rel (slash-separated, relative to the root) is
// one of the files people read that the check scans.
func freshnessFile(rel string) bool {
	if freshnessExemptName(rel) {
		return false
	}
	base := path.Base(rel)
	ext := path.Ext(rel)
	switch {
	case rel == "README.md" || rel == "llms.txt":
		return true
	case strings.HasPrefix(rel, "docs/"):
		return ext == ".md"
	case strings.HasPrefix(rel, "examples/"):
		return base == "README.md"
	case strings.HasPrefix(rel, "site/static/"):
		// wasm_exec.js is Go's vendored loader; its comments are not ours.
		return (ext == ".html" || ext == ".js" || ext == ".css") && base != "wasm_exec.js"
	case strings.HasPrefix(rel, "site/"):
		return ext == ".go" && !strings.HasSuffix(rel, "_test.go")
	}
	return false
}

// versionMention is one GoWebFrameWerks version found on a line.
type versionMention struct {
	token        string // as written, e.g. "v1.3.0"
	major, minor int
}

// frameworkVersions returns the GoWebFrameWerks version mentions on line. A
// mention is vX.Y, vX.Y.Z or X.Y.Z with major 0 or 1. It is not a mention
// when it is part of a longer dotted number or identifier (127.0.0.1, go1.25.0,
// a path or URL segment), when it is preceded by the name of another product
// (Go 1.25, React 19.2.4, Node 22.1.0) or by "@" on a module other than
// GoWebFrameWerks.
func frameworkVersions(line string) []versionMention {
	var out []versionMention
	for _, loc := range versionTokenRE.FindAllStringIndex(line, -1) {
		start, end := loc[0], loc[1]
		tok := line[start:end]
		if start > 0 {
			c := line[start-1]
			if c == '.' || c == '/' || c == '-' || c == '_' || isWordByte(c) {
				continue // inside a longer number, identifier, path or URL
			}
		}
		if end < len(line) {
			c := line[end]
			if c == '.' && end+1 < len(line) && line[end+1] >= '0' && line[end+1] <= '9' {
				continue // four-part number such as an IP address
			}
			if c == '/' || c == '_' || isWordByte(c) {
				continue // "1.2.3x", "v1.2/path"
			}
		}
		if previousWordIsOtherProduct(line[:start]) {
			continue
		}
		if start > 0 && line[start-1] == '@' && !strings.Contains(lastField(line[:start-1]), "GoWebFrameWerks") {
			continue
		}
		digits := strings.TrimPrefix(tok, "v")
		parts := strings.Split(digits, ".")
		maj, _ := strconv.Atoi(parts[0])
		min, _ := strconv.Atoi(parts[1])
		if maj > 1 || len(parts[0]) > 1 || len(parts[1]) > 3 {
			continue
		}
		out = append(out, versionMention{token: tok, major: maj, minor: min})
	}
	return out
}

func isWordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// lastField returns the last whitespace-separated field of s.
func lastField(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// previousWordIsOtherProduct reports whether the word before a version token
// names another product, ignoring a trailing space, quote or "(".
func previousWordIsOtherProduct(before string) bool {
	before = strings.TrimRight(before, " \t`'\"(*_")
	i := len(before)
	for i > 0 {
		c := before[i-1]
		if isWordByte(c) || c == '.' || c == '-' || c == '/' {
			i--
			continue
		}
		break
	}
	return nonFrameworkWords[strings.ToLower(before[i:])]
}

// markerOnLine reports whether line carries the fw:history marker.
func markerOnLine(line string) bool { return strings.Contains(line, freshnessMarker) }

// headingLevel returns the Markdown ATX heading level of line, or 0.
func headingLevel(line string) int {
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || n >= len(line) || line[n] != ' ' {
		return 0
	}
	return n
}

// scanFreshness returns one failure per stale mention in content, a file whose
// slash-separated path relative to the root is rel. major and minor are the
// release line of VERSION.
func scanFreshness(rel, content string, major, minor int) []string {
	markdown := path.Ext(rel) == ".md"
	var failures []string
	historyLevel := 0 // level of the marked heading whose section is open, or 0
	inFence := false
	for idx, line := range strings.Split(content, "\n") {
		line = strings.TrimRight(line, "\r")
		if markdown {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				inFence = !inFence
			}
			if lvl := headingLevel(line); lvl > 0 && !inFence {
				if historyLevel > 0 && lvl <= historyLevel {
					historyLevel = 0
				}
				if markerOnLine(line) {
					historyLevel = lvl
				}
			}
		}
		if historyLevel > 0 || markerOnLine(line) || benchBuildConstRE.MatchString(line) {
			continue // the benchBuild declaration is checked by checkBenchProvenance
		}
		seen := make(map[string]bool)
		for _, m := range frameworkVersions(line) {
			if seen[m.token] {
				continue
			}
			seen[m.token] = true
			if m.major < major || m.major == major && m.minor < minor {
				failures = append(failures, fmt.Sprintf(
					"%s:%d mentions %s but the current release line is %d.%d: update it, or mark it %s if it is deliberately about an old release",
					rel, idx+1, m.token, major, minor, freshnessMarker))
			}
		}
	}
	return failures
}

// parseLine parses "X.Y" or "X.Y.Z[...]" into its major and minor.
func parseLine(v string) (major, minor int, err error) {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return 0, 0, fmt.Errorf("version %q is not MAJOR.MINOR[.PATCH]", v)
	}
	if major, err = strconv.Atoi(parts[0]); err != nil {
		return 0, 0, fmt.Errorf("version %q: %w", v, err)
	}
	if minor, err = strconv.Atoi(parts[1]); err != nil {
		return 0, 0, fmt.Errorf("version %q: %w", v, err)
	}
	return major, minor, nil
}

// checkBenchProvenance fails when the site's benchmark figures were recorded
// on a build older than the previous MINOR of the release line (1.7.0 accepts
// 1.6.x and 1.7.x, rejects 1.5.x). For a X.0 line the previous minor is not
// known, so the previous major is accepted.
func checkBenchProvenance(rootDir string, major, minor int) []string {
	const rel = "site/bench_data.go"
	raw, err := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(rel)))
	if err != nil {
		return []string{fmt.Sprintf("%s: read failed: %v (the site's benchmark data must declare benchBuild)", rel, err)}
	}
	m := benchBuildConstRE.FindSubmatch(raw)
	if m == nil {
		return []string{fmt.Sprintf("%s: constant benchBuild not found: record the build the benchmark figures were measured on", rel)}
	}
	bMajor, bMinor, err := parseLine(string(m[1]))
	if err != nil {
		return []string{fmt.Sprintf("%s: benchBuild: %v", rel, err)}
	}
	wantMajor, wantMinor := major, minor-1
	if minor == 0 {
		wantMajor, wantMinor = major-1, 0
	}
	if bMajor < wantMajor || bMajor == wantMajor && bMinor < wantMinor {
		return []string{fmt.Sprintf(
			"%s: benchmark figures were recorded on build %s, older than %d.%d (the previous minor of release line %d.%d): re-record them from the latest CI benchmark artifact and update benchBuild",
			rel, m[1], wantMajor, wantMinor, major, minor)}
	}
	return nil
}

// checkFreshness runs the whole freshness check for version (strict SemVer)
// and returns the failures plus the number of files scanned.
func checkFreshness(rootDir, version string) (failures []string, scanned int) {
	major, minor, err := parseLine(version)
	if err != nil {
		return []string{err.Error()}, 0
	}
	walkErr := filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relOS, relErr := filepath.Rel(rootDir, p)
		if relErr != nil {
			return relErr
		}
		rel := filepath.ToSlash(relOS)
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "dist", ".fw", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !freshnessFile(rel) {
			return nil
		}
		raw, readErr := os.ReadFile(p)
		if readErr != nil {
			failures = append(failures, fmt.Sprintf("%s: read failed: %v", rel, readErr))
			return nil
		}
		scanned++
		failures = append(failures, scanFreshness(rel, string(raw), major, minor)...)
		return nil
	})
	if walkErr != nil {
		failures = append(failures, fmt.Sprintf("freshness: walk failed: %v", walkErr))
	}
	failures = append(failures, checkBenchProvenance(rootDir, major, minor)...)
	sort.Strings(failures)
	return failures, scanned
}

func runFreshnessTo(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("freshness", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	versionFlag := fsFlags.String("version", "", "version to check against (default: the VERSION file)")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}
	version := *versionFlag
	if version == "" {
		if version, err = readAndValidateVersion(rootDir); err != nil {
			return err
		}
	}
	failures, scanned := checkFreshness(rootDir, version)
	if len(failures) > 0 {
		fmt.Fprintln(stdout, "freshness: FAIL")
		for _, f := range failures {
			fmt.Fprintf(stdout, "  - %s\n", f)
		}
		return fmt.Errorf("freshness failed (%d issue(s))", len(failures))
	}
	fmt.Fprintf(stdout, "freshness: PASS (%d files, release line %s)\n", scanned, version)
	return nil
}
