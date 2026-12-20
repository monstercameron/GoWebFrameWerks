//go:build !js || !wasm

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// --- release-check (REL-16) ---

var (
	semverTagRE             = regexp.MustCompile(`v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)`)
	errcodeConstRE          = regexp.MustCompile(`Code\s*=\s*"(FW-[A-Z0-9-]+)"`)
	errorDocRowRE           = regexp.MustCompile(`(?m)^\| ` + "`" + `(FW-[A-Z0-9-]+)` + "`" + ` \|`)
	diagErrorDocLinkRE      = regexp.MustCompile(`docs/error-codes\.md#(fw-[a-z0-9-]+)`)
	scaffoldModVerConstRE   = regexp.MustCompile(`FrameworkModuleVersion\s*=\s*"v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)"`)
	scaffoldRequireModVerRE = regexp.MustCompile(`github\.com/monstercameron/GoWebFrameWerks(?:\s+|@)v(\d+\.\d+(?:\.\d+)?(?:-[0-9A-Za-z.-]+)?)`)
	scaffoldOutdatedV0RefRE = regexp.MustCompile(`GoWebFrameWerks(?:\s+|@)v(0\.[0-9A-Za-z.-]+)`)
	siteVersionConstRE      = regexp.MustCompile(`(?m)^\s*siteVersion\s*=\s*"([^"]*)"`)
	siteReleaseNotesConstRE = regexp.MustCompile(`(?m)^\s*siteReleaseNotesFor\s*=\s*"([^"]*)"`)
	siteStaticVersionRE     = regexp.MustCompile(`(?:GoWebFrameWerks |class="fw-boot-ver">|buildHash = ")(\d+\.\d+(?:\.\d+)?)`)
)

type apiChangelogDoc struct {
	CurrentVersion string `json:"currentVersion"`
	Versions       []struct {
		Version string `json:"version"`
	} `json:"versions"`
}

func runReleaseCheckTo(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("release-check", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	failures := runReleaseChecks(rootDir, stdout)
	if len(failures) > 0 {
		fmt.Fprintln(stdout, "release-check: FAIL")
		for _, f := range failures {
			fmt.Fprintf(stdout, "  - %s\n", f)
		}
		return fmt.Errorf("release-check failed (%d issue(s)): %s", len(failures), strings.Join(failures, "; "))
	}
	fmt.Fprintln(stdout, "release-check: PASS")
	return nil
}

func runReleaseChecks(rootDir string, stdout io.Writer) []string {
	var failures []string

	// 1. VERSION file must exist and be valid strict SemVer 2.0.0.
	ver, err := readAndValidateVersion(rootDir)
	if err != nil {
		return []string{err.Error()}
	}
	majorMinor, err := versionMajorMinor(ver)
	if err != nil {
		return []string{err.Error()}
	}
	fmt.Fprintf(stdout, "VERSION: %s (valid SemVer 2.0.0)\n", ver)

	// 2. docs/api-changelog.json currentVersion + versions entry must match VERSION.
	if err := checkAPIChangelogVersion(rootDir, ver); err != nil {
		failures = append(failures, err.Error())
	} else {
		fmt.Fprintf(stdout, "docs/api-changelog.json: currentVersion=%s (matches VERSION)\n", ver)
	}

	// 3. llms.txt header must match v<major>.<minor> (and full vX.Y.Z if present).
	if err := checkLLMsHeaderStrict(rootDir, ver, majorMinor); err != nil {
		failures = append(failures, err.Error())
	} else {
		fmt.Fprintf(stdout, "llms.txt: header matches v%s\n", ver)
	}

	// 4. README.md must mention v<major>.<minor> / v<VERSION> without conflicting badge/install versions.
	if errs := checkREADMEVersionSync(rootDir, ver, majorMinor); len(errs) > 0 {
		failures = append(failures, errs...)
	} else {
		fmt.Fprintf(stdout, "README.md: version badges/install refs match v%s\n", ver)
	}

	// 5. internal/errcode <-> docs/error-codes.md <-> cmd/fw/internal/diag doc anchors.
	errCount, errSyncFailures := checkErrorCodeCatalogSync(rootDir)
	if len(errSyncFailures) > 0 {
		failures = append(failures, errSyncFailures...)
	} else {
		fmt.Fprintf(stdout, "error-codes: %d FW-* codes synced across internal/errcode, docs/error-codes.md, and cmd/fw/internal/diag\n", errCount)
	}

	// 6. cmd/fw/internal/tools/scaffold*.go must match VERSION without stale v0.* or mismatched refs.
	if scaffoldFailures := checkScaffoldVersionSync(rootDir, ver); len(scaffoldFailures) > 0 {
		failures = append(failures, scaffoldFailures...)
	} else {
		fmt.Fprintf(stdout, "scaffold: cmd/fw/internal/tools/scaffold*.go synced to v%s\n", ver)
	}

	// 7. site/ (the GitHub Pages app) must document the MAJOR.MINOR line of VERSION.
	if siteFailures := checkSiteVersionSync(rootDir, majorMinor); len(siteFailures) > 0 {
		failures = append(failures, siteFailures...)
	} else {
		fmt.Fprintf(stdout, "site: GitHub Pages app, release notes and static boot files state release line %s\n", majorMinor)
	}

	// 8. Docs and site text must not name an old release as current, and the
	// site benchmarks must come from a recent build (see freshness.go).
	if freshFailures, scanned := checkFreshness(rootDir, ver); len(freshFailures) > 0 {
		failures = append(failures, freshFailures...)
	} else {
		fmt.Fprintf(stdout, "freshness: %d docs and site files name no release older than %s without fw:history; benchmarks are recent\n", scanned, majorMinor)
	}

	return failures
}

func checkAPIChangelogVersion(rootDir, version string) error {
	p := filepath.Join(rootDir, "docs", "api-changelog.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return fmt.Errorf("docs/api-changelog.json: read failed: %w", err)
	}
	var doc apiChangelogDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("docs/api-changelog.json: invalid JSON: %w", err)
	}
	got := strings.TrimSpace(doc.CurrentVersion)
	if got != version {
		return fmt.Errorf("docs/api-changelog.json: currentVersion drift (found %q, want %q)", got, version)
	}
	foundEntry := false
	for _, entry := range doc.Versions {
		if strings.TrimSpace(entry.Version) == version {
			foundEntry = true
			break
		}
	}
	if !foundEntry {
		return fmt.Errorf("docs/api-changelog.json: versions[] missing entry for %q", version)
	}
	return nil
}

func checkLLMsHeaderStrict(rootDir, version, majorMinor string) error {
	llmsPath := filepath.Join(rootDir, "llms.txt")
	raw, err := os.ReadFile(llmsPath)
	if err != nil {
		return fmt.Errorf("llms.txt: read failed: %w", err)
	}
	header, _, _ := strings.Cut(string(raw), "\n")
	headerTrimmed := strings.TrimSpace(header)
	wantMinor := "v" + majorMinor
	if !strings.Contains(headerTrimmed, wantMinor) {
		return fmt.Errorf("llms.txt:1 header drift (found %q, expected %q for VERSION %s)", headerTrimmed, wantMinor, version)
	}
	for _, m := range semverTagRE.FindAllStringSubmatch(headerTrimmed, -1) {
		if m[1] != version {
			return fmt.Errorf("llms.txt:1 header version drift (found v%s, want v%s)", m[1], version)
		}
	}
	return nil
}

func checkREADMEVersionSync(rootDir, version, majorMinor string) []string {
	p := filepath.Join(rootDir, "README.md")
	raw, err := os.ReadFile(p)
	if err != nil {
		return []string{fmt.Sprintf("README.md: read failed: %v", err)}
	}
	lines := strings.Split(string(raw), "\n")
	wantExact := "v" + version
	wantMinor := "v" + majorMinor

	var failures []string
	foundMatchingMention := false

	for idx, line := range lines {
		lineNum := idx + 1
		if strings.Contains(line, wantExact) || strings.Contains(line, wantMinor) {
			foundMatchingMention = true
		}

		// Inspect the header/version badge area (lines 1..40) and Go module install lines
		// for any contradicting semver tag.
		isBadgeArea := lineNum <= 40
		isInstallLine := strings.Contains(line, "GoWebFrameWerks@v") ||
			strings.Contains(line, "GoWebFrameWerks/cmd/fw@v") ||
			strings.Contains(line, "GoWebFrameWerks v")
		if !isBadgeArea && !isInstallLine {
			continue
		}
		for _, m := range semverTagRE.FindAllStringSubmatch(line, -1) {
			foundVer := m[1]
			if foundVer != version {
				failures = append(failures, fmt.Sprintf("README.md:%d version drift (found v%s, want v%s): %s",
					lineNum, foundVer, version, strings.TrimSpace(line)))
			}
		}
	}

	if !foundMatchingMention {
		failures = append(failures, fmt.Sprintf("README.md: missing version reference matching %s (or %s)", wantExact, wantMinor))
	}
	return failures
}

func checkErrorCodeCatalogSync(rootDir string) (int, []string) {
	errcodePath := filepath.Join(rootDir, "internal", "errcode", "errcode.go")
	errcodeRaw, err := os.ReadFile(errcodePath)
	if err != nil {
		return 0, []string{fmt.Sprintf("internal/errcode/errcode.go: read failed: %v", err)}
	}
	docPath := filepath.Join(rootDir, "docs", "error-codes.md")
	docRaw, err := os.ReadFile(docPath)
	if err != nil {
		return 0, []string{fmt.Sprintf("docs/error-codes.md: read failed: %v", err)}
	}

	srcCodes := make(map[string]bool)
	for _, m := range errcodeConstRE.FindAllStringSubmatch(string(errcodeRaw), -1) {
		srcCodes[m[1]] = true
	}
	if len(srcCodes) == 0 {
		return 0, []string{"internal/errcode/errcode.go: found 0 FW-* code declarations"}
	}

	docCodes := make(map[string]bool)
	for _, m := range errorDocRowRE.FindAllStringSubmatch(string(docRaw), -1) {
		docCodes[m[1]] = true
	}

	var missingInDoc []string
	for code := range srcCodes {
		if !docCodes[code] {
			missingInDoc = append(missingInDoc, code)
		}
	}
	var extraInDoc []string
	for code := range docCodes {
		if !srcCodes[code] {
			extraInDoc = append(extraInDoc, code)
		}
	}
	sort.Strings(missingInDoc)
	sort.Strings(extraInDoc)

	var failures []string
	if len(missingInDoc) > 0 {
		failures = append(failures, fmt.Sprintf("docs/error-codes.md missing codes from internal/errcode: %s", strings.Join(missingInDoc, ", ")))
	}
	if len(extraInDoc) > 0 {
		failures = append(failures, fmt.Sprintf("docs/error-codes.md has extra codes absent from internal/errcode: %s", strings.Join(extraInDoc, ", ")))
	}

	// Verify docs/error-codes.md#fw-* links in cmd/fw/internal/diag/*.go resolve to catalog codes.
	diagDir := filepath.Join(rootDir, "cmd", "fw", "internal", "diag")
	entries, err := os.ReadDir(diagDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, fmt.Sprintf("cmd/fw/internal/diag: read dir failed: %v", err))
		return len(srcCodes), failures
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fullPath := filepath.Join(diagDir, name)
		data, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			failures = append(failures, fmt.Sprintf("cmd/fw/internal/diag/%s: read failed: %v", name, readErr))
			continue
		}
		for _, m := range diagErrorDocLinkRE.FindAllStringSubmatch(string(data), -1) {
			code := strings.ToUpper(m[1])
			if !srcCodes[code] || !docCodes[code] {
				failures = append(failures, fmt.Sprintf("cmd/fw/internal/diag/%s: doc link #%s not found in internal/errcode + docs/error-codes.md", name, m[1]))
			}
		}
	}

	return len(srcCodes), failures
}

func checkScaffoldVersionSync(rootDir, version string) []string {
	toolsDir := filepath.Join(rootDir, "cmd", "fw", "internal", "tools")
	entries, err := os.ReadDir(toolsDir)
	if err != nil {
		return []string{fmt.Sprintf("cmd/fw/internal/tools: read dir failed: %v", err)}
	}

	var scaffoldFiles []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "scaffold") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		scaffoldFiles = append(scaffoldFiles, name)
	}
	sort.Strings(scaffoldFiles)
	if len(scaffoldFiles) == 0 {
		return []string{"cmd/fw/internal/tools: no scaffold*.go files found"}
	}

	var failures []string
	foundMatchingAnchor := false

	for _, name := range scaffoldFiles {
		fullPath := filepath.Join(toolsDir, name)
		raw, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			failures = append(failures, fmt.Sprintf("cmd/fw/internal/tools/%s: read failed: %v", name, readErr))
			continue
		}
		lines := strings.Split(string(raw), "\n")
		for idx, line := range lines {
			lineNum := idx + 1
			for _, m := range scaffoldModVerConstRE.FindAllStringSubmatch(line, -1) {
				got := m[1]
				if got != version {
					failures = append(failures, fmt.Sprintf("cmd/fw/internal/tools/%s:%d FrameworkModuleVersion drift (found v%s, want v%s)", name, lineNum, got, version))
				} else {
					foundMatchingAnchor = true
				}
			}
			for _, m := range scaffoldRequireModVerRE.FindAllStringSubmatch(line, -1) {
				got := m[1]
				if got != version {
					failures = append(failures, fmt.Sprintf("cmd/fw/internal/tools/%s:%d scaffold GoWebFrameWerks version drift (found v%s, want v%s)", name, lineNum, got, version))
				} else {
					foundMatchingAnchor = true
				}
			}
			if strings.HasPrefix(version, "1.") || !strings.HasPrefix(version, "0.") {
				for _, m := range scaffoldOutdatedV0RefRE.FindAllStringSubmatch(line, -1) {
					failures = append(failures, fmt.Sprintf("cmd/fw/internal/tools/%s:%d outdated GoWebFrameWerks v%s reference (want v%s)", name, lineNum, m[1], version))
				}
			}
		}
	}

	if !foundMatchingAnchor {
		failures = append(failures, fmt.Sprintf("cmd/fw/internal/tools/scaffold*.go: missing FrameworkModuleVersion or require github.com/monstercameron/GoWebFrameWerks v%s", version))
	}
	return failures
}

// checkSiteVersionSync verifies that the GitHub Pages app under site/ documents
// the MAJOR.MINOR release line of VERSION. It is what forces the site to be
// brought up to date on every MAJOR and MINOR bump: site/release.go must name
// the line twice (siteVersion for the displayed version, siteReleaseNotesFor
// for the release notes written for that line), and the static boot files must
// not state another line. A PATCH bump changes none of these.
func checkSiteVersionSync(rootDir, majorMinor string) []string {
	const releaseFile = "site/release.go"
	raw, err := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(releaseFile)))
	if err != nil {
		return []string{fmt.Sprintf("%s: read failed: %v (the GitHub Pages site must declare siteVersion and siteReleaseNotesFor)", releaseFile, err)}
	}

	var failures []string
	consts := []struct {
		name string
		re   *regexp.Regexp
		fix  string
	}{
		{"siteVersion", siteVersionConstRE, "update the site for the new release line: API names in the demos and reference pages, version strings in site/static, then this constant"},
		{"siteReleaseNotesFor", siteReleaseNotesConstRE, "rewrite releaseSummary and releaseChanges for the new release line, then this constant"},
	}
	for _, c := range consts {
		m := c.re.FindSubmatch(raw)
		if m == nil {
			failures = append(failures, fmt.Sprintf("%s: constant %s not found", releaseFile, c.name))
			continue
		}
		if got := string(m[1]); !sameReleaseLine(got, majorMinor) {
			failures = append(failures, fmt.Sprintf("%s: %s drift (found %q, want release line %s): %s", releaseFile, c.name, got, majorMinor, c.fix))
		}
	}

	anchors := 0
	for _, name := range []string{"index.html", "boot.css", "boot.js"} {
		rel := "site/static/" + name
		static, readErr := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(rel)))
		if readErr != nil {
			failures = append(failures, fmt.Sprintf("%s: read failed: %v", rel, readErr))
			continue
		}
		for idx, line := range strings.Split(string(static), "\n") {
			for _, m := range siteStaticVersionRE.FindAllStringSubmatch(line, -1) {
				anchors++
				if !sameReleaseLine(m[1], majorMinor) {
					failures = append(failures, fmt.Sprintf("%s:%d site version drift (found %s, want release line %s)", rel, idx+1, m[1], majorMinor))
				}
			}
		}
	}
	if anchors == 0 && len(failures) == 0 {
		failures = append(failures, "site/static: no version string found in index.html, boot.css or boot.js")
	}
	return failures
}

// sameReleaseLine reports whether got names the release line majorMinor, either
// as MAJOR.MINOR or as a full version on that line.
func sameReleaseLine(got, majorMinor string) bool {
	return got == majorMinor || strings.HasPrefix(got, majorMinor+".")
}
