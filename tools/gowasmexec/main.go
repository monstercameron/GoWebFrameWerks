//go:build !js || !wasm

// Command gowasmexec is a shell-free go test -exec runner for GOOS=js GOARCH=wasm binaries.
//
// It invokes Node.js directly via os/exec without cmd.exe or /bin/sh so Windows
// caret characters in test filter flags (such as -test.run=^TestFoo$) are
// passed verbatim. It also prunes oversized environment variables to stay under
// wasm_exec's 8 KiB argv/env budget and locates wasm_exec.js from GOROOT.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	// maxEnvBytes caps the child environment size to stay well within wasm_exec's
	// 8 KiB combined argv + env + pointer-table budget.
	maxEnvBytes = 6 * 1024

	// maxSingleEnvBytes caps any single inherited variable when pruning.
	maxSingleEnvBytes = 3 * 1024
)

var essentialEnvKeys = map[string]bool{
	"HOME":        true,
	"PATH":        true,
	"SYSTEMROOT":  true,
	"TEMP":        true,
	"TMP":         true,
	"TMPDIR":      true,
	"USERPROFILE": true,
	"WINDIR":      true,
}

func main() {
	goRoot, err := getGoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "gowasmexec: %v\n", err)
		os.Exit(1)
	}

	scriptPath, err := findWasmExecNode(goRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gowasmexec: %v\n", err)
		os.Exit(1)
	}

	os.Exit(runWasmExec("node", scriptPath, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// runWasmExec invokes nodePath directly with scriptPath and verbatim args,
// returning the child process's exit code.
func runWasmExec(nodePath, scriptPath string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	resolvedNode, err := exec.LookPath(nodePath)
	if err != nil {
		fmt.Fprintf(stderr, "gowasmexec: resolve node: %v\n", err)
		return 1
	}

	cmdArgs := make([]string, 0, 1+len(args))
	cmdArgs = append(cmdArgs, scriptPath)
	cmdArgs = append(cmdArgs, args...)

	cmd := exec.Command(resolvedNode, cmdArgs...)
	cmd.Env = pruneEnv(resolvedNode, os.Environ(), maxEnvBytes)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		fmt.Fprintf(stderr, "gowasmexec: run node: %v\n", err)
		return 1
	}
	return 0
}

// pruneEnv filters environ so the total byte size does not exceed limit while
// preserving essential system, Go, and framework variables.
func pruneEnv(nodePath string, environ []string, limit int) []string {
	var essential []string
	var extra []string
	var systemRoot string
	var hasPath bool

	for _, entry := range environ {
		name, val, ok := strings.Cut(entry, "=")
		if !ok || name == "" {
			continue
		}
		upper := strings.ToUpper(name)
		if upper == "SYSTEMROOT" {
			systemRoot = val
		}
		if upper == "PATH" {
			hasPath = true
		}
		if isEssentialEnv(upper) {
			essential = append(essential, entry)
			continue
		}
		extra = append(extra, entry)
	}

	result := make([]string, 0, len(essential)+1)
	total := 0

	// Add essential variables first, falling back to a minimal PATH if the
	// inherited PATH is too large for the remaining budget.
	for _, entry := range essential {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, "PATH") {
			entry = ensureNodeInPath(entry, nodePath)
			if len(entry) > maxSingleEnvBytes || total+len(entry)+1 > limit {
				entry = minimalPathEnv(nodePath, systemRoot)
			}
		} else if len(entry) > maxSingleEnvBytes {
			continue
		}

		if total+len(entry)+1 > limit {
			continue
		}
		result = append(result, entry)
		total += len(entry) + 1
	}

	if !hasPath {
		pathEntry := minimalPathEnv(nodePath, systemRoot)
		if total+len(pathEntry)+1 <= limit {
			result = append(result, pathEntry)
			total += len(pathEntry) + 1
		}
	}

	// Fill any remaining budget with non-essential variables that are not oversized.
	for _, entry := range extra {
		if len(entry) > maxSingleEnvBytes {
			continue
		}
		if total+len(entry)+1 > limit {
			continue
		}
		result = append(result, entry)
		total += len(entry) + 1
	}

	return result
}

func isEssentialEnv(upperName string) bool {
	if essentialEnvKeys[upperName] {
		return true
	}
	return strings.HasPrefix(upperName, "FW_") || strings.HasPrefix(upperName, "GO")
}

func ensureNodeInPath(pathEntry, nodePath string) string {
	if nodePath == "" {
		return pathEntry
	}
	nodeDir := filepath.Dir(nodePath)
	if nodeDir == "" || nodeDir == "." {
		return pathEntry
	}
	name, val, _ := strings.Cut(pathEntry, "=")
	if val == "" {
		return name + "=" + nodeDir
	}
	for _, dir := range filepath.SplitList(val) {
		if strings.EqualFold(dir, nodeDir) {
			return pathEntry
		}
	}
	return name + "=" + nodeDir + string(os.PathListSeparator) + val
}

func minimalPathEnv(nodePath, systemRoot string) string {
	var parts []string
	if nodePath != "" {
		if dir := filepath.Dir(nodePath); dir != "" && dir != "." {
			parts = append(parts, dir)
		}
	}
	if systemRoot != "" {
		parts = append(parts, filepath.Join(systemRoot, "System32"))
	}
	return "PATH=" + strings.Join(parts, string(os.PathListSeparator))
}

// getGoRoot returns GOROOT from the environment or `go env GOROOT`.
func getGoRoot() (string, error) {
	if v := strings.TrimSpace(os.Getenv("GOROOT")); v != "" {
		return v, nil
	}
	cmd := exec.Command("go", "env", "GOROOT")
	// A blank GOROOT is skipped above, but the go command would still read the
	// variable and exit 2, so hide it from the child process.
	cmd.Env = withoutEnvVar(os.Environ(), "GOROOT")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go env GOROOT: %w", err)
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", errors.New("go env GOROOT returned empty path")
	}
	return root, nil
}

// findWasmExecJS locates wasm_exec.js inside goRoot, checking lib/wasm/wasm_exec.js
// (Go 1.24+) first and falling back to misc/wasm/wasm_exec.js.
func findWasmExecJS(goRoot string) (string, error) {
	candidates := []string{
		filepath.Join(goRoot, "lib", "wasm", "wasm_exec.js"),
		filepath.Join(goRoot, "misc", "wasm", "wasm_exec.js"),
	}
	for _, p := range candidates {
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("locate wasm_exec.js under %q (checked lib/wasm and misc/wasm)", goRoot)
}

// findWasmExecNode locates wasm_exec_node.js alongside wasm_exec.js in goRoot.
func findWasmExecNode(goRoot string) (string, error) {
	wasmExecJS, err := findWasmExecJS(goRoot)
	if err != nil {
		return "", err
	}
	nodeScript := filepath.Join(filepath.Dir(wasmExecJS), "wasm_exec_node.js")
	info, err := os.Stat(nodeScript)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("locate wasm_exec_node.js alongside %q", wasmExecJS)
	}
	return nodeScript, nil
}

// withoutEnvVar returns env with every entry for key removed. Keys compare
// case-insensitively, matching how Windows treats environment names.
func withoutEnvVar(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(name, key) {
			continue
		}
		out = append(out, kv)
	}
	return out
}
