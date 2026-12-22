package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

// DepStatus describes one toolchain dependency checked by `fw doctor`.
type DepStatus struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Found    bool   `json:"found"`
	Path     string `json:"path,omitempty"`
	Version  string `json:"version,omitempty"`
	Note     string `json:"note,omitempty"`
}

// DoctorReport is the output of `fw doctor`.
type DoctorReport struct {
	OK           bool        `json:"ok"`
	Dependencies []DepStatus `json:"dependencies"`
	Fixes        []string    `json:"fixes,omitempty"`
}

// wasmOptStatus adds what a missing wasm-opt costs. It is optional: the release
// build ships the raw module when it is absent, and with it the build keeps the
// smaller of the two after brotli.
func wasmOptStatus(st DepStatus) DepStatus {
	if !st.Found {
		st.Note = "optional; not found in PATH. The release build ships the raw Wasm without it, and with it keeps whichever build is smaller after brotli. Install Binaryen to get wasm-opt (apt install binaryen, pacman -S binaryen, or brew install binaryen)"
	}
	return st
}

// RunDoctor inspects required and optional toolchain dependencies.
func RunDoctor(ctx context.Context) DoctorReport {
	deps := []DepStatus{
		checkBinary(ctx, "go", true, "version"),
		checkWasmExec(ctx),
		checkBinary(ctx, "node", false, "--version"),
		checkBinary(ctx, "tinygo", false, "version"),
		wasmOptStatus(checkBinary(ctx, "wasm-opt", false, "--version")),
		checkChromium(ctx),
		checkDlv(ctx),
	}

	ok := true
	for _, d := range deps {
		if d.Required && !d.Found {
			ok = false
		}
	}
	return DoctorReport{OK: ok, Dependencies: deps}
}

// RunDoctorWithOptions runs RunDoctor and, when fix is true, auto-creates a
// missing fw.json / dist/.gitkeep in projectDir.
func RunDoctorWithOptions(ctx context.Context, projectDir, configPath string, fix bool) DoctorReport {
	rep := RunDoctor(ctx)
	if !fix {
		return rep
	}
	if projectDir == "" {
		return rep
	}
	cfgTarget := configPath
	if cfgTarget == "" {
		cfgTarget = filepath.Join(projectDir, "fw.json")
	} else if !filepath.IsAbs(cfgTarget) {
		cfgTarget = filepath.Join(projectDir, cfgTarget)
	}
	if _, err := os.Stat(cfgTarget); os.IsNotExist(err) {
		if saveErr := config.Save(cfgTarget, config.Default()); saveErr == nil {
			rep.Fixes = append(rep.Fixes, "created default "+filepath.Base(cfgTarget))
		}
	}
	cfg, err := config.LoadProject(projectDir, cfgTarget)
	if err != nil {
		cfg = config.Default()
	}
	outDir := cfg.App.OutDir
	if outDir == "" {
		outDir = "dist"
	}
	if !filepath.IsAbs(outDir) {
		outDir = filepath.Join(projectDir, outDir)
	}
	keepPath := filepath.Join(outDir, ".gitkeep")
	if _, err := os.Stat(outDir); os.IsNotExist(err) {
		if mkErr := os.MkdirAll(outDir, 0o755); mkErr == nil {
			if wErr := os.WriteFile(keepPath, nil, 0o644); wErr == nil {
				rep.Fixes = append(rep.Fixes, "created "+filepath.ToSlash(filepath.Join(cfg.App.OutDir, ".gitkeep")))
			}
		}
	}
	return rep
}

func checkBinary(ctx context.Context, name string, required bool, verArg string) DepStatus {
	st := DepStatus{Name: name, Required: required}
	p, err := exec.LookPath(name)
	if err != nil {
		st.Note = "not found in PATH"
		return st
	}
	st.Found = true
	st.Path = p
	if verArg != "" {
		if out, err := exec.CommandContext(ctx, p, verArg).CombinedOutput(); err == nil {
			line := strings.Split(strings.TrimSpace(string(out)), "\n")[0]
			st.Version = strings.TrimSpace(line)
		}
	}
	return st
}

func checkWasmExec(ctx context.Context) DepStatus {
	st := DepStatus{Name: "wasm_exec.js", Required: true}
	out, err := exec.CommandContext(ctx, "go", "env", "GOROOT").Output()
	if err != nil {
		st.Note = "unable to resolve GOROOT"
		return st
	}
	goRoot := strings.TrimSpace(string(out))
	for _, rel := range []string{filepath.Join("lib", "wasm", "wasm_exec.js"), filepath.Join("misc", "wasm", "wasm_exec.js")} {
		p := filepath.Join(goRoot, rel)
		if _, err := os.Stat(p); err == nil {
			st.Found = true
			st.Path = p
			return st
		}
	}
	st.Note = "missing in GOROOT/lib/wasm or GOROOT/misc/wasm"
	return st
}

func checkChromium(ctx context.Context) DepStatus {
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			st := DepStatus{Name: "chromium", Required: false, Found: true, Path: p}
			if out, err := exec.CommandContext(ctx, p, "--version").CombinedOutput(); err == nil {
				st.Version = strings.TrimSpace(string(out))
			}
			return st
		}
	}
	// Check local Playwright cache directories (Windows/Linux/macOS).
	var roots []string
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		roots = append(roots, filepath.Join(la, "ms-playwright"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, filepath.Join(home, ".cache", "ms-playwright"), filepath.Join(home, "Library", "Caches", "ms-playwright"))
	}
	for _, root := range roots {
		for _, bin := range []string{"chrome.exe", "chrome"} {
			matches, _ := filepath.Glob(filepath.Join(root, "chromium-*", "chrome-*", bin))
			for _, m := range matches {
				if info, err := os.Stat(m); err == nil && !info.IsDir() {
					return DepStatus{Name: "chromium", Required: false, Found: true, Path: m}
				}
			}
		}
	}
	return DepStatus{Name: "chromium", Required: false, Note: "not found in PATH (optional for browser lane)"}
}

// checkDlv reports whether Delve is installed for fw debug and the fw_debug_*
// MCP tools. It is optional; when missing the note carries the install command.
func checkDlv(ctx context.Context) DepStatus {
	st := DepStatus{Name: "dlv", Required: false}
	p, err := delve.FindDlv()
	if err != nil {
		st.Note = "install with: " + delve.InstallHint + " (needed for fw debug and fw_debug_*)"
		if runtime.GOOS == "windows" && runtime.GOARCH == "arm64" {
			st.Note += "; Delve does not support windows/arm64"
		}
		return st
	}
	st.Found, st.Path = true, p
	if out, err := exec.CommandContext(ctx, p, "version").CombinedOutput(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Version:"); ok {
				st.Version = strings.TrimSpace(v)
				break
			}
		}
	}
	return st
}
