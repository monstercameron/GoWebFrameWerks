//go:build !js || !wasm

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// docSnippetAllowlist names the Go code blocks in docs/ and README.md that do
// not compile on purpose, with the reason. A key is "<path>#<n>", where <n> is
// the block's position among all ```go fences in that file, counted from 0. An
// entry that starts to compile fails the check, so the list cannot go stale.
var docSnippetAllowlist = map[string]string{
	"docs/01-getting-started.md#2":             "placeholder module path example.com/myapp",
	"docs/01-getting-started.md#3":             "placeholder module path example.com/myapp",
	"docs/04-routing-ssr-http.md#3":            "embeds dist/*, which exists only after a fw build",
	"docs/05-rpc-grpcws-parallel.md#1":         "placeholder module path example.com/myapp/shared",
	"docs/09-scaling-and-js-interop.md#5":      "excerpt that uses mountVendorChart from an earlier block",
	"docs/09-scaling-and-js-interop.md#6":      "excerpt that uses ChartProps from an earlier block",
	"docs/09-scaling-and-js-interop.md#7":      "excerpt that uses ChartProps from an earlier block",
	"docs/09-scaling-and-js-interop.md#8":      "placeholder module path example.com/myapp/chartwidget",
	"docs/10-end-to-end-tutorial.md#1":         "excerpt that uses Task from an earlier step",
	"docs/19-domain-first-apps.md#3":           "imports examples/15-restaurant, a module with its own dependencies",
	"docs/19-domain-first-apps.md#4":           "imports examples/15-restaurant, a module with its own dependencies",
	"docs/19-domain-first-apps.md#12":          "imports examples/15-restaurant, a module with its own dependencies",
	"docs/COMPONENTS.md#2":                     "placeholder module path github.com/example/gwfw-badge",
	"docs/MIGRATING_FROM_GOWEBCOMPONENTS.md#0": "excerpt that uses ui from the surrounding code",
}

// docGoFence matches one ```go fence and captures its body.
var docGoFence = regexp.MustCompile("(?s)```go\n(.*?)```")

// docPackageClause reports whether a snippet is a whole file. Fragments without a
// package clause are excerpts of larger files and are not compiled.
var docPackageClause = regexp.MustCompile(`(?m)^package \w+`)

// docSnippet is one compilable Go block from a Markdown file.
type docSnippet struct {
	File  string // slash-separated path relative to the repository root
	Index int    // position among all ```go fences in File
	Src   string
}

// extractDocSnippets returns the blocks of one Markdown document that start with
// a package clause.
func extractDocSnippets(file, markdown string) []docSnippet {
	var out []docSnippet
	for i, m := range docGoFence.FindAllStringSubmatch(markdown, -1) {
		if !docPackageClause.MatchString(m[1]) {
			continue
		}
		out = append(out, docSnippet{File: file, Index: i, Src: m[1]})
	}
	return out
}

func cmdDocsSnippets(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("docs-snippets", flag.ContinueOnError)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	goFlag := fsFlags.String("go", "go", "go command used to vet each snippet")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}
	snippets, err := collectDocSnippets(rootDir)
	if err != nil {
		return err
	}

	var failures []string
	var failing []string
	for _, sn := range snippets {
		key := fmt.Sprintf("%s#%d", sn.File, sn.Index)
		msg, err := vetDocSnippet(*goFlag, rootDir, sn.Src)
		if err == nil {
			if reason, listed := docSnippetAllowlist[key]; listed {
				failures = append(failures, fmt.Sprintf("%s now compiles; remove its allowlist entry (%s)", key, reason))
			}
			continue
		}
		failing = append(failing, key)
		if _, listed := docSnippetAllowlist[key]; !listed {
			failures = append(failures, fmt.Sprintf("%s does not compile: %s", key, msg))
		}
	}
	for key := range docSnippetAllowlist {
		if !containsString(failing, key) && !hasSnippetKey(snippets, key) {
			failures = append(failures, fmt.Sprintf("%s is allowlisted but no such snippet exists", key))
		}
	}
	sort.Strings(failures)
	if len(failures) > 0 {
		for _, f := range failures {
			fmt.Fprintln(stdout, f)
		}
		return fmt.Errorf("docs-snippets: %d problem(s) in %d compiled snippets", len(failures), len(snippets))
	}
	fmt.Fprintf(stdout, "docs-snippets: PASS (%d snippets compile, %d allowlisted)\n", len(snippets)-len(failing), len(failing))
	return nil
}

// collectDocSnippets reads docs/**/*.md and README.md under rootDir.
func collectDocSnippets(rootDir string) ([]docSnippet, error) {
	var files []string
	err := filepath.WalkDir(filepath.Join(rootDir, "docs"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".md") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan docs: %w", err)
	}
	files = append(files, filepath.Join(rootDir, "README.md"))
	sort.Strings(files)

	var out []docSnippet
	for _, p := range files {
		src, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(rootDir, p)
		if err != nil {
			return nil, err
		}
		out = append(out, extractDocSnippets(filepath.ToSlash(rel), string(src))...)
	}
	return out, nil
}

// vetDocSnippet type-checks one snippet as a one-file module that requires this
// repository through a local replace. A snippet that only builds for js/wasm is
// retried with GOOS=js GOARCH=wasm. It returns the first line of the output on
// failure.
func vetDocSnippet(goBin, rootDir, src string) (string, error) {
	dir, err := os.MkdirTemp("", "docsnippet-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	gomod := fmt.Sprintf("module docsnippet\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\nreplace github.com/monstercameron/GoWebFrameWerks => %s\n", rootDir)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "snippet.go"), []byte(src), 0o600); err != nil {
		return "", err
	}
	out, err := runDocVet(goBin, dir, nil)
	if err != nil && strings.Contains(out, "build constraints exclude all Go files") {
		out, err = runDocVet(goBin, dir, []string{"GOOS=js", "GOARCH=wasm"})
	}
	if err == nil {
		return "", nil
	}
	return firstVetError(out, err), errors.New("vet failed")
}

// firstVetError returns the first line of go vet output that names a problem,
// skipping the "# package" header.
func firstVetError(out string, err error) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			return line
		}
	}
	return err.Error()
}

// runDocVet runs go vet in dir with the module cache offline, so a snippet that
// names a missing module fails instead of reaching the network.
func runDocVet(goBin, dir string, extra []string) (string, error) {
	cmd := exec.Command(goBin, "vet", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOFLAGS=-mod=mod", "GOWORK=off", "CGO_ENABLED=0")
	cmd.Env = append(cmd.Env, extra...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func hasSnippetKey(snippets []docSnippet, key string) bool {
	for _, sn := range snippets {
		if fmt.Sprintf("%s#%d", sn.File, sn.Index) == key {
			return true
		}
	}
	return false
}
