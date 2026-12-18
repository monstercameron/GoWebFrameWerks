package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ASTVerifyCode is the canonical MCP error code for AST verification failures.
const ASTVerifyCode = "FW-MCP-AST-VERIFY"

// ASTVerifyError is a structured FW-MCP-AST-VERIFY error returned when a
// proposed Go source edit fails syntax validation or dual-target compilation.
type ASTVerifyError struct {
	Code    string `json:"code"`
	Target  string `json:"target"`
	File    string `json:"file"`
	Message string `json:"message"`
	Details string `json:"details,omitempty"`
}

// Error implements the error interface.
func (e *ASTVerifyError) Error() string {
	if e.Details != "" {
		return fmt.Sprintf("%s (%s %s): %s: %s", e.Code, e.Target, e.File, e.Message, e.Details)
	}
	return fmt.Sprintf("%s (%s %s): %s", e.Code, e.Target, e.File, e.Message)
}

type goOverlayFile struct {
	Replace map[string]string `json:"Replace"`
}

// VerifyDualTargetGoFile validates newSource with go/parser and go/format.Source,
// then type-checks and vets the proposed edit against the module at projectDir
// for both native (!wasm) and js/wasm using Go's -overlay flag without
// modifying any working-tree files on disk.
func VerifyDualTargetGoFile(ctx context.Context, projectDir, relPath string, newSource []byte) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "context",
			File:    relPath,
			Message: "verification canceled",
			Details: err.Error(),
		}
	}

	if projectDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return &ASTVerifyError{
				Code:    ASTVerifyCode,
				Target:  "path",
				File:    relPath,
				Message: "resolve working directory",
				Details: err.Error(),
			}
		}
		projectDir = wd
	}

	absProject, err := filepath.Abs(projectDir)
	if err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "path",
			File:    relPath,
			Message: "resolve project directory",
			Details: err.Error(),
		}
	}
	realProject, err := filepath.EvalSymlinks(absProject)
	if err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "path",
			File:    relPath,
			Message: "resolve project directory symlinks",
			Details: err.Error(),
		}
	}

	var absTarget string
	if filepath.IsAbs(relPath) {
		absTarget = filepath.Clean(relPath)
	} else {
		absTarget = filepath.Join(absProject, filepath.FromSlash(relPath))
	}
	rel, err := filepath.Rel(absProject, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "path",
			File:    relPath,
			Message: "target path escapes project directory",
		}
	}

	realTarget, err := evalSymlinksWithMissingTail(absTarget)
	if err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "path",
			File:    relPath,
			Message: "resolve target path symlinks",
			Details: err.Error(),
		}
	}
	realRel, err := filepath.Rel(realProject, realTarget)
	if err != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) || filepath.IsAbs(realRel) {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "path",
			File:    relPath,
			Message: "target path escapes project directory via symlink",
		}
	}
	// Also inspect each relative component under realProject for symlinks or
	// Windows NTFS junctions/reparse points (which report ModeIrregular and are
	// not always expanded by filepath.EvalSymlinks).
	if err := verifyComponentsConfined(realProject, realRel); err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "path",
			File:    relPath,
			Message: "target path escapes project directory via symlink",
			Details: err.Error(),
		}
	}
	absProject = realProject
	absTarget = realTarget
	rel = realRel
	relSlash := filepath.ToSlash(rel)

	// 1. Fast syntax and formatting check before invoking the Go toolchain.
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, relSlash, newSource, parser.ParseComments); err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "syntax",
			File:    relSlash,
			Message: "go/parser failed",
			Details: err.Error(),
		}
	}
	if _, err := format.Source(newSource); err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "syntax",
			File:    relSlash,
			Message: "go/format.Source failed",
			Details: err.Error(),
		}
	}

	// 2. Stage proposed bytes in a temporary overlay so working-tree files stay untouched.
	tmpDir, err := os.MkdirTemp("", "fw-ast-verify-*")
	if err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "overlay",
			File:    relSlash,
			Message: "create temporary overlay directory",
			Details: err.Error(),
		}
	}
	defer os.RemoveAll(tmpDir)

	stagedPath := filepath.Join(tmpDir, "staged.go")
	if err := os.WriteFile(stagedPath, newSource, 0o600); err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "overlay",
			File:    relSlash,
			Message: "write staged source file",
			Details: err.Error(),
		}
	}

	overlayBytes, err := json.Marshal(goOverlayFile{
		Replace: map[string]string{
			absTarget: stagedPath,
		},
	})
	if err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "overlay",
			File:    relSlash,
			Message: "marshal overlay JSON",
			Details: err.Error(),
		}
	}

	overlayPath := filepath.Join(tmpDir, "overlay.json")
	if err := os.WriteFile(overlayPath, overlayBytes, 0o600); err != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "overlay",
			File:    relSlash,
			Message: "write overlay JSON",
			Details: err.Error(),
		}
	}

	pkgDir := filepath.ToSlash(filepath.Dir(rel))
	pkgPattern := "."
	if pkgDir != "." && pkgDir != "" {
		pkgPattern = "./" + pkgDir
	}

	// 3. Verify native (!wasm) target.
	nativeExcluded, nativeDetails, nativeErr := runGoVetOverlay(ctx, absProject, overlayPath, pkgPattern, runtime.GOOS, runtime.GOARCH)
	if nativeErr != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "native",
			File:    relSlash,
			Message: "native verification failed",
			Details: nativeDetails,
		}
	}

	// 4. Verify js/wasm target when the package has wasm-compatible code.
	wasmExcluded, wasmDetails, wasmErr := runGoVetOverlay(ctx, absProject, overlayPath, pkgPattern, "js", "wasm")
	if wasmErr != nil {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "js/wasm",
			File:    relSlash,
			Message: "js/wasm verification failed",
			Details: wasmDetails,
		}
	}

	if nativeExcluded && wasmExcluded {
		return &ASTVerifyError{
			Code:    ASTVerifyCode,
			Target:  "build",
			File:    relSlash,
			Message: "build constraints excluded all Go files on both native and js/wasm",
		}
	}

	return nil
}

func runGoVetOverlay(ctx context.Context, projectDir, overlayPath, pkgPattern, goos, goarch string) (excluded bool, details string, err error) {
	cmd := exec.CommandContext(ctx, "go", "vet", "-overlay="+overlayPath, pkgPattern)
	cmd.Dir = projectDir
	cmd.Env = withTargetEnv(os.Environ(), goos, goarch)

	out, err := cmd.CombinedOutput()
	if err == nil {
		return false, "", nil
	}
	msg := strings.TrimSpace(string(out))
	if strings.Contains(msg, "build constraints exclude all Go files") {
		return true, msg, nil
	}
	if msg == "" {
		msg = err.Error()
	}
	return false, msg, err
}

func withTargetEnv(base []string, goos, goarch string) []string {
	out := make([]string, 0, len(base)+2)
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(k, "GOOS") || strings.EqualFold(k, "GOARCH") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GOOS="+goos, "GOARCH="+goarch)
	return out
}

func evalSymlinksWithMissingTail(p string) (string, error) {
	cur := filepath.Clean(p)
	var tail []string
	symlinkHops := 0
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if fi, lerr := os.Lstat(cur); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			symlinkHops++
			if symlinkHops > 40 {
				return "", fmt.Errorf("too many symlink levels resolving %q", p)
			}
			linkTarget, rerr := os.Readlink(cur)
			if rerr != nil {
				return "", rerr
			}
			if !filepath.IsAbs(linkTarget) {
				linkTarget = filepath.Join(filepath.Dir(cur), linkTarget)
			}
			cur = filepath.Clean(linkTarget)
			continue
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func verifyComponentsConfined(realProject, rel string) error {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	cur := realProject
	for i, part := range parts {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
			continue
		}
		linkTarget, err := os.Readlink(cur)
		if err != nil {
			return fmt.Errorf("unresolvable link/reparse point %q: %w", cur, err)
		}
		if !filepath.IsAbs(linkTarget) {
			linkTarget = filepath.Join(filepath.Dir(cur), linkTarget)
		}
		resolved, err := evalSymlinksWithMissingTail(linkTarget)
		if err != nil {
			return err
		}
		if i+1 < len(parts) {
			resolved = filepath.Join(append([]string{resolved}, parts[i+1:]...)...)
		}
		r, err := filepath.Rel(realProject, resolved)
		if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
			return fmt.Errorf("link %q resolves outside project directory to %q", cur, resolved)
		}
	}
	return nil
}
