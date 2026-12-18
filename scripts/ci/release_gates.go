//go:build !js || !wasm

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// --- verify-bench-commit (REL-2 & TST-11) ---

var gitCommitHexRE = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

type benchCommitReport struct {
	GitCommit string `json:"gitCommit"`
	Meta      struct {
		GitCommit string `json:"gitCommit"`
	} `json:"meta"`
	FW struct {
		GitCommit string `json:"gitCommit"`
	} `json:"fw"`
}

func extractBenchGitCommit(raw []byte) (string, error) {
	var doc benchCommitReport
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", fmt.Errorf("parse bench results json: %w", err)
	}
	for _, candidate := range []string{doc.GitCommit, doc.Meta.GitCommit, doc.FW.GitCommit} {
		c := strings.TrimSpace(candidate)
		if c != "" {
			if !gitCommitHexRE.MatchString(c) {
				return "", fmt.Errorf("invalid gitCommit %q in bench results: expected 7-40 hex characters", c)
			}
			return c, nil
		}
	}
	return "", errors.New("bench results json missing gitCommit (checked gitCommit, meta.gitCommit, fw.gitCommit)")
}

func isAllowedBenchCommitDiffPath(relPath string) bool {
	p := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "./")
	if p == "" {
		return false
	}
	lp := strings.ToLower(p)
	base := path.Base(lp)

	// Explicit deny-list for code, module manifests, JS/TS harness, and workflow/build files.
	switch base {
	case "go.mod", "go.sum", "go.work", "go.work.sum", "package.json", "package-lock.json":
		return false
	}
	for _, ext := range []string{
		".go", ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx",
		".wasm", ".sh", ".ps1", ".bat", ".cmd",
		".yml", ".yaml", ".html", ".css", ".tla", ".cfg",
	} {
		if strings.HasSuffix(lp, ext) {
			return false
		}
	}

	// Allow Markdown documentation anywhere (README.md, CHANGELOG.md, docs/*.md, etc.).
	if strings.HasSuffix(lp, ".md") {
		return true
	}

	// Allow root-level release metadata/doc files.
	if !strings.Contains(lp, "/") {
		switch base {
		case "version", "changelog", "changelog.txt", "readme", "readme.txt", "license", "license.txt", "notice", "notice.txt":
			return true
		}
	}

	// Allow non-code documentation assets under docs/.
	if strings.HasPrefix(lp, "docs/") {
		for _, ext := range []string{".txt", ".svg", ".png", ".jpg", ".jpeg", ".webp"} {
			if strings.HasSuffix(lp, ext) {
				return true
			}
		}
	}

	// Allow benchmark result/baseline JSON files under bench/.
	if strings.HasPrefix(lp, "bench/") && strings.HasSuffix(lp, ".json") {
		if strings.HasPrefix(base, "results") || base == "baseline.json" {
			return true
		}
	}

	return false
}

func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		errText := strings.TrimSpace(errBuf.String())
		if errText != "" {
			return outBuf.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, errText)
		}
		return outBuf.String(), fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return outBuf.String(), nil
}

func runVerifyBenchCommitTo(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("verify-bench-commit", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	compareFlag := fsFlags.String("compare", "bench/vs-react/results-compare.json", "path to benchmark results-compare.json")
	headFlag := fsFlags.String("head", "HEAD", "target git revision to verify against")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}

	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}
	comparePath := *compareFlag
	if !filepath.IsAbs(comparePath) {
		comparePath = filepath.Join(rootDir, comparePath)
	}
	headRef := strings.TrimSpace(*headFlag)
	if headRef == "" || strings.HasPrefix(headRef, "-") {
		return fmt.Errorf("verify-bench-commit: invalid --head %q", headRef)
	}

	raw, err := os.ReadFile(comparePath)
	if err != nil {
		return fmt.Errorf("verify-bench-commit: read %q: %w", comparePath, err)
	}
	benchCommit, err := extractBenchGitCommit(raw)
	if err != nil {
		return fmt.Errorf("verify-bench-commit: %w", err)
	}

	headSHAOut, err := runGit(rootDir, "rev-parse", "--verify", headRef+"^{commit}")
	if err != nil {
		return fmt.Errorf("verify-bench-commit: resolve head %q: %w", headRef, err)
	}
	headSHA := strings.TrimSpace(headSHAOut)

	benchSHAOut, err := runGit(rootDir, "rev-parse", "--verify", benchCommit+"^{commit}")
	if err != nil {
		fmt.Fprintf(stdout, "verify-bench-commit: FAIL\n  bench gitCommit: %s (not found in git history)\n  target HEAD:     %s\n", benchCommit, headSHA)
		return fmt.Errorf("verify-bench-commit: bench gitCommit %s not found in git history (ensure full git history / fetch-depth: 0): %w", benchCommit, err)
	}
	benchSHA := strings.TrimSpace(benchSHAOut)

	if _, err := runGit(rootDir, "merge-base", "--is-ancestor", benchSHA, headSHA); err != nil {
		fmt.Fprintf(stdout, "verify-bench-commit: FAIL\n  bench gitCommit: %s\n  target HEAD:     %s\n  reason:          bench gitCommit is NOT an ancestor of HEAD\n", benchSHA, headSHA)
		return fmt.Errorf("verify-bench-commit: bench gitCommit %s is not an ancestor of %s (%s)", benchSHA, headRef, headSHA)
	}

	diffOut, err := runGit(rootDir, "diff", "--name-only", benchSHA+".."+headSHA)
	if err != nil {
		return fmt.Errorf("verify-bench-commit: diff %s..%s: %w", benchSHA, headSHA, err)
	}

	var allowedFiles []string
	var disallowedFiles []string
	for _, line := range strings.Split(diffOut, "\n") {
		p := strings.TrimSpace(line)
		if p == "" {
			continue
		}
		if isAllowedBenchCommitDiffPath(p) {
			allowedFiles = append(allowedFiles, p)
		} else {
			disallowedFiles = append(disallowedFiles, p)
		}
	}
	sort.Strings(allowedFiles)
	sort.Strings(disallowedFiles)

	fmt.Fprintf(stdout, "Bench commit: %s\n", benchSHA)
	fmt.Fprintf(stdout, "HEAD commit:  %s\n", headSHA)
	fmt.Fprintf(stdout, "Changed files between bench commit and HEAD: %d (%d allowed docs/bench/release metadata, %d disallowed code/harness)\n",
		len(allowedFiles)+len(disallowedFiles), len(allowedFiles), len(disallowedFiles))

	var md strings.Builder
	md.WriteString("### Benchmark Commit Freshness Gate (`verify-bench-commit`)\n\n")
	md.WriteString(fmt.Sprintf("- Bench `gitCommit`: `%s`\n", benchSHA))
	md.WriteString(fmt.Sprintf("- Target `HEAD`: `%s`\n", headSHA))

	if len(disallowedFiles) > 0 {
		fmt.Fprintln(stdout, "Disallowed changes since benchmark commit:")
		for _, f := range disallowedFiles {
			fmt.Fprintf(stdout, "  FAIL: %s\n", f)
		}
		md.WriteString(fmt.Sprintf("- Status: **FAIL** (%d code/harness file(s) changed since benchmark commit)\n\n", len(disallowedFiles)))
		for _, f := range disallowedFiles {
			md.WriteString(fmt.Sprintf("  - `%s`\n", f))
		}
		md.WriteString("\n")
		appendStepSummary(md.String())
		return fmt.Errorf("verify-bench-commit: %d code/harness file(s) changed between bench commit %s and HEAD %s: %s",
			len(disallowedFiles), benchSHA[:12], headSHA[:12], strings.Join(disallowedFiles, ", "))
	}

	if len(allowedFiles) > 0 {
		fmt.Fprintln(stdout, "Allowed non-code changes since benchmark commit:")
		for _, f := range allowedFiles {
			fmt.Fprintf(stdout, "  OK: %s\n", f)
		}
	}

	md.WriteString(fmt.Sprintf("- Status: **PASS** (ancestor verified, %d allowed non-code change(s), 0 code/harness changes)\n\n", len(allowedFiles)))
	appendStepSummary(md.String())

	fmt.Fprintf(stdout, "verify-bench-commit: PASS (bench %s -> HEAD %s, 0 code changes)\n", benchSHA[:12], headSHA[:12])
	return nil
}

// --- sbom (SEC-3 CycloneDX 1.5 JSON SBOM via Go stdlib) ---

type goListModule struct {
	Path      string `json:"Path"`
	Version   string `json:"Version"`
	Main      bool   `json:"Main"`
	Indirect  bool   `json:"Indirect"`
	GoVersion string `json:"GoVersion"`
	Sum       string `json:"Sum"`
	Replace   *struct {
		Path    string `json:"Path"`
		Version string `json:"Version"`
	} `json:"Replace"`
}

type cdxProperty struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type cdxComponent struct {
	Type       string        `json:"type"`
	BOMRef     string        `json:"bom-ref,omitempty"`
	Name       string        `json:"name"`
	Version    string        `json:"version,omitempty"`
	PURL       string        `json:"purl,omitempty"`
	Properties []cdxProperty `json:"properties,omitempty"`
}

type cdxTools struct {
	Components []cdxComponent `json:"components"`
}

type cdxMetadata struct {
	Timestamp string       `json:"timestamp"`
	Tools     cdxTools     `json:"tools"`
	Component cdxComponent `json:"component"`
}

type cdxBOM struct {
	BOMFormat    string         `json:"bomFormat"`
	SpecVersion  string         `json:"specVersion"`
	SerialNumber string         `json:"serialNumber"`
	Version      int            `json:"version"`
	Metadata     cdxMetadata    `json:"metadata"`
	Components   []cdxComponent `json:"components"`
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func decodeGoListModules(r io.Reader) ([]goListModule, error) {
	dec := json.NewDecoder(r)
	var mods []goListModule
	for {
		var m goListModule
		err := dec.Decode(&m)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode go list -m -json: %w", err)
		}
		mods = append(mods, m)
	}
	return mods, nil
}

func buildCycloneDXSBOM(appVersion, rootModPath string, mods []goListModule, now time.Time) (cdxBOM, error) {
	uuid, err := newUUIDv4()
	if err != nil {
		return cdxBOM{}, fmt.Errorf("generate serialNumber: %w", err)
	}
	if rootModPath == "" {
		rootModPath = "github.com/monstercameron/GoWebFrameWerks"
	}
	vTag := appVersion
	if vTag != "" && !strings.HasPrefix(vTag, "v") {
		vTag = "v" + vTag
	}

	type compKey struct {
		path    string
		version string
	}
	seen := make(map[compKey]goListModule)
	for _, m := range mods {
		if m.Main {
			continue
		}
		modPath := m.Path
		modVer := m.Version
		if m.Replace != nil && m.Replace.Path != "" {
			modPath = m.Replace.Path
			if m.Replace.Version != "" {
				modVer = m.Replace.Version
			}
		}
		key := compKey{path: modPath, version: modVer}
		if prev, exists := seen[key]; exists {
			// Direct dependency takes precedence over indirect.
			if prev.Indirect && !m.Indirect {
				prev.Indirect = false
				seen[key] = prev
			}
			continue
		}
		m.Path = modPath
		m.Version = modVer
		seen[key] = m
	}

	keys := make([]compKey, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].path != keys[j].path {
			return keys[i].path < keys[j].path
		}
		return keys[i].version < keys[j].version
	})

	components := make([]cdxComponent, 0, len(keys))
	for _, k := range keys {
		m := seen[k]
		purl := "pkg:golang/" + m.Path
		if m.Version != "" {
			purl += "@" + m.Version
		}
		var props []cdxProperty
		if m.GoVersion != "" {
			props = append(props, cdxProperty{Name: "go:version", Value: m.GoVersion})
		}
		if m.Indirect {
			props = append(props, cdxProperty{Name: "go:indirect", Value: "true"})
		}
		if m.Sum != "" {
			props = append(props, cdxProperty{Name: "go:sum", Value: m.Sum})
		}
		components = append(components, cdxComponent{
			Type:       "library",
			BOMRef:     purl,
			Name:       m.Path,
			Version:    m.Version,
			PURL:       purl,
			Properties: props,
		})
	}

	mainPURL := "pkg:golang/" + rootModPath
	if vTag != "" {
		mainPURL += "@" + vTag
	}

	return cdxBOM{
		BOMFormat:    "CycloneDX",
		SpecVersion:  "1.5",
		SerialNumber: "urn:uuid:" + uuid,
		Version:      1,
		Metadata: cdxMetadata{
			Timestamp: now.UTC().Format(time.RFC3339),
			Tools: cdxTools{
				Components: []cdxComponent{
					{
						Type:    "application",
						Name:    "gowebframewerks-ci-sbom",
						Version: appVersion,
					},
				},
			},
			Component: cdxComponent{
				Type:    "application",
				BOMRef:  mainPURL,
				Name:    rootModPath,
				Version: appVersion,
				PURL:    mainPURL,
			},
		},
		Components: components,
	}, nil
}

func runSBOMTo(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("sbom", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	outFlag := fsFlags.String("out", "fw-sbom.cdx.json", "output path for CycloneDX JSON SBOM (use '-' for stdout)")
	modulesFlag := fsFlags.String("modules", ".,cmd/fw", "comma-separated relative Go module directories to include")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}

	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}
	ver, err := readAndValidateVersion(rootDir)
	if err != nil {
		return fmt.Errorf("sbom: %w", err)
	}

	modDirs := splitCSV(*modulesFlag)
	if len(modDirs) == 0 {
		return errors.New("sbom: --modules must specify at least one module directory")
	}

	var allMods []goListModule
	rootModPath := ""
	for _, relMod := range modDirs {
		modDir := relMod
		if !filepath.IsAbs(modDir) {
			modDir = filepath.Join(rootDir, relMod)
		}
		cmd := exec.Command("go", "list", "-m", "-json", "all")
		cmd.Dir = modDir
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("sbom: go list -m -json all in %s: %w: %s", relMod, err, strings.TrimSpace(errBuf.String()))
		}
		mods, err := decodeGoListModules(&outBuf)
		if err != nil {
			return fmt.Errorf("sbom: %s: %w", relMod, err)
		}
		for _, m := range mods {
			if m.Main && rootModPath == "" && (relMod == "." || relMod == "") {
				rootModPath = m.Path
			}
		}
		allMods = append(allMods, mods...)
	}

	bom, err := buildCycloneDXSBOM(ver, rootModPath, allMods, time.Now())
	if err != nil {
		return fmt.Errorf("sbom: %w", err)
	}

	encoded, err := json.MarshalIndent(bom, "", "  ")
	if err != nil {
		return fmt.Errorf("sbom: marshal json: %w", err)
	}
	encoded = append(encoded, '\n')

	if *outFlag == "-" {
		_, err = stdout.Write(encoded)
		return err
	}

	outPath := *outFlag
	if !filepath.IsAbs(outPath) {
		outPath = filepath.Join(rootDir, outPath)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return fmt.Errorf("sbom: mkdir %s: %w", filepath.Dir(outPath), err)
	}
	if err := os.WriteFile(outPath, encoded, 0o644); err != nil {
		return fmt.Errorf("sbom: write %s: %w", outPath, err)
	}

	fmt.Fprintf(stdout, "sbom: wrote %s (CycloneDX %s, %d components, version %s)\n",
		outPath, bom.SpecVersion, len(bom.Components), ver)
	return nil
}
