//go:build !js || !wasm

// Package assets builds and serves content-hashed client Wasm assets from each
// example's ignored dist/ directory for native example servers.
//
// Why this helper exists instead of per-example fw.json + //go:embed all:dist:
//   - cmd/fw/internal/devserver/upstream.go gates both client Wasm builds and
//     upstream server startup on a local go.mod in projectDir, which in-repo
//     example directories under the root module do not have.
//   - The root .gitignore ignores dist/, so an embedded //go:embed all:dist
//     pattern breaks `go test ./examples/...` on a fresh checkout.
package assets

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const rootModuleLine = "module github.com/monstercameron/GoWebFrameWerks"

type manifest struct {
	SchemaVersion int               `json:"schemaVersion"`
	BuildHash     string            `json:"buildHash"`
	Assets        manifestAssets    `json:"assets"`
	SRI           map[string]string `json:"sri"`
}

type manifestAssets struct {
	Wasm     string `json:"wasm"`
	WasmExec string `json:"wasmExec"`
	Loader   string `json:"loader"`
}

// Addr returns the HTTP listen address from ADDR, falling back to PORT
// (prefixed with ":"), and finally defaultAddr.
func Addr(defaultAddr string) string {
	if v := strings.TrimSpace(os.Getenv("ADDR")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("PORT")); v != "" {
		if strings.Contains(v, ":") {
			return v
		}
		return ":" + v
	}
	return defaultAddr
}

// MustOpen calls Open and terminates the process with log.Fatal on error.
func MustOpen(exampleRel string) fs.FS {
	fsys, err := Open(exampleRel)
	if err != nil {
		log.Fatalf("prepare example assets for %s: %v", exampleRel, err)
	}
	return fsys
}

// Open ensures the client Wasm bundle exists under <exampleRel>/dist
// (building ./<exampleRel>/client with GOOS=js GOARCH=wasm when missing or
// older than the example's Go source files) and returns an fs.FS suitable for
// app.WithAssets.
//
// Set FW_ASSETS_DIR to serve a prebuilt directory without invoking go build.
// Set FW_REBUILD=1 to force rebuilding dist/ even when it looks up to date.
func Open(exampleRel string) (fs.FS, error) {
	if override := strings.TrimSpace(os.Getenv("FW_ASSETS_DIR")); override != "" {
		info, err := os.Stat(override)
		if err != nil {
			return nil, fmt.Errorf("FW_ASSETS_DIR %q: %w", override, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("FW_ASSETS_DIR %q is not a directory", override)
		}
		return os.DirFS(override), nil
	}

	root, err := findRepoRoot()
	if err != nil {
		return nil, err
	}
	return OpenInRoot(root, exampleRel)
}

// OpenInRoot ensures the client Wasm bundle exists under <root>/<exampleRel>/dist
// and returns an fs.FS rooted at that dist/ directory.
func OpenInRoot(root, exampleRel string) (fs.FS, error) {
	rel := filepath.ToSlash(strings.TrimSpace(exampleRel))
	rel = strings.TrimPrefix(rel, "./")
	rel = strings.Trim(rel, "/")
	if rel == "" || strings.Contains(rel, "..") {
		return nil, fmt.Errorf("invalid example relative path %q", exampleRel)
	}

	exampleDir := filepath.Join(root, filepath.FromSlash(rel))
	if info, err := os.Stat(exampleDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("example directory %q not found", exampleDir)
	}
	distDir := filepath.Join(exampleDir, "dist")

	forceRebuild := os.Getenv("FW_REBUILD") == "1"
	if !forceRebuild && isDistFresh(exampleDir, distDir) {
		return os.DirFS(distDir), nil
	}

	if err := buildClientBundle(root, rel, distDir); err != nil {
		return nil, err
	}
	return os.DirFS(distDir), nil
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get working directory: %w", err)
	}
	for {
		goModPath := filepath.Join(dir, "go.mod")
		if data, readErr := os.ReadFile(goModPath); readErr == nil {
			for line := range strings.SplitSeq(string(data), "\n") {
				if strings.TrimSpace(line) == rootModuleLine {
					return dir, nil
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("could not locate GoWebFrameWerks module root (run from inside the repo)")
		}
		dir = parent
	}
}

func isDistFresh(exampleDir, distDir string) bool {
	mfPath := filepath.Join(distDir, "fw-manifest.json")
	mfInfo, err := os.Stat(mfPath)
	if err != nil {
		return false
	}
	raw, err := os.ReadFile(mfPath)
	if err != nil {
		return false
	}
	var mf manifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		return false
	}
	if mf.Assets.Wasm == "" || mf.Assets.WasmExec == "" || mf.Assets.Loader == "" {
		return false
	}
	for _, name := range []string{mf.Assets.Wasm, mf.Assets.WasmExec, mf.Assets.Loader} {
		if _, statErr := os.Stat(filepath.Join(distDir, name)); statErr != nil {
			return false
		}
	}
	newest, err := newestSourceTime(exampleDir)
	if err != nil {
		return false
	}
	return !newest.After(mfInfo.ModTime())
}

func newestSourceTime(exampleDir string) (time.Time, error) {
	var newest time.Time
	err := filepath.WalkDir(exampleDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if d.IsDir() {
			if name == "dist" || name == ".fw" || name == "server" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return nil
	})
	return newest, err
}

func buildClientBundle(root, rel, distDir string) error {
	clientPkg := "./" + rel + "/client"
	buildDir := root
	// An example with its own go.mod (the restaurant, which depends on the
	// widget library) is built inside that module, not the root one.
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel), "go.mod")); err == nil {
		clientPkg = "./client"
		buildDir = filepath.Join(root, filepath.FromSlash(rel))
	}
	log.Printf("building Wasm client %s -> %s", clientPkg, filepath.Join(rel, "dist"))

	tmpFile, err := os.CreateTemp("", "fw-example-*.wasm")
	if err != nil {
		return fmt.Errorf("create temp wasm file: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", tmpPath, clientPkg)
	cmd.Dir = buildDir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build %s (js/wasm): %w\n%s", clientPkg, err, strings.TrimSpace(string(out)))
	}

	wasmBytes, err := os.ReadFile(tmpPath)
	if err != nil {
		return fmt.Errorf("read built wasm: %w", err)
	}
	wasmExecBytes, err := readWasmExec()
	if err != nil {
		return err
	}
	loaderBytes := []byte(loaderJS())

	wasmHash := shortSHA256(wasmBytes)
	wasmName := "app." + wasmHash + ".wasm"
	wasmExecName := "wasm_exec." + shortSHA256(wasmExecBytes) + ".js"
	loaderName := "loader." + shortSHA256(loaderBytes) + ".js"

	if err := os.MkdirAll(distDir, 0o755); err != nil {
		return fmt.Errorf("create dist dir %q: %w", distDir, err)
	}
	if err := cleanStaleAssets(distDir, wasmName, wasmExecName, loaderName); err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		data []byte
	}{
		{wasmName, wasmBytes},
		{wasmExecName, wasmExecBytes},
		{loaderName, loaderBytes},
	} {
		if err := os.WriteFile(filepath.Join(distDir, f.name), f.data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", f.name, err)
		}
	}

	mf := manifest{
		SchemaVersion: 1,
		BuildHash:     wasmHash,
		Assets: manifestAssets{
			Wasm:     wasmName,
			WasmExec: wasmExecName,
			Loader:   loaderName,
		},
		SRI: map[string]string{
			wasmName:     sriSHA384(wasmBytes),
			wasmExecName: sriSHA384(wasmExecBytes),
			loaderName:   sriSHA384(loaderBytes),
		},
	}
	mfBytes, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal fw-manifest.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "fw-manifest.json"), append(mfBytes, '\n'), 0o644); err != nil {
		return fmt.Errorf("write fw-manifest.json: %w", err)
	}
	return nil
}

func cleanStaleAssets(distDir string, keep ...string) error {
	keepSet := make(map[string]struct{}, len(keep)+1)
	for _, k := range keep {
		keepSet[k] = struct{}{}
	}
	keepSet["fw-manifest.json"] = struct{}{}

	entries, err := os.ReadDir(distDir)
	if err != nil {
		return fmt.Errorf("read dist dir %q: %w", distDir, err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if _, ok := keepSet[name]; ok {
			continue
		}
		isGenerated := (strings.HasPrefix(name, "app.") && strings.HasSuffix(name, ".wasm")) ||
			(strings.HasPrefix(name, "wasm_exec.") && strings.HasSuffix(name, ".js")) ||
			(strings.HasPrefix(name, "loader.") && strings.HasSuffix(name, ".js"))
		if isGenerated {
			_ = os.Remove(filepath.Join(distDir, name))
		}
	}
	return nil
}

func readWasmExec() ([]byte, error) {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, fmt.Errorf("go env GOROOT: %w", err)
	}
	goRoot := strings.TrimSpace(string(out))
	for _, rel := range []string{
		filepath.Join("lib", "wasm", "wasm_exec.js"),
		filepath.Join("misc", "wasm", "wasm_exec.js"),
	} {
		if b, readErr := os.ReadFile(filepath.Join(goRoot, rel)); readErr == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("wasm_exec.js not found under GOROOT %q", goRoot)
}

func shortSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}

func sriSHA384(b []byte) string {
	sum := sha512.Sum384(b)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

func loaderJS() string {
	return `(() => {
  "use strict";
  const isWorker = typeof WorkerGlobalScope !== "undefined" && self instanceof WorkerGlobalScope;

  if (isWorker) {
    self.onmessage = async (ev) => {
      const msg = ev && ev.data;
      if (!msg || msg.type !== "fw-init") return;
      importScripts(msg.wasmExecURL);
      const go = new Go();
      go.argv = ["js", "worker"];
      const inst = await WebAssembly.instantiate(msg.module, go.importObject);
      go.run(inst);
    };
    return;
  }

  const meta = (n) => (document.querySelector('meta[name="' + n + '"]') || {}).content || "";
  const preload = document.querySelector('link[rel="preload"][as="fetch"][href*="/_fw/assets/"]');
  const wasmURL = meta("fw-wasm") || (preload ? preload.getAttribute("href") : "");
  const wasmSRI = meta("fw-wasm-sri") || (preload ? preload.getAttribute("integrity") || "" : "");
  const wasmExecEl = document.querySelector('script[src*="/_fw/assets/wasm_exec."]');
  const wasmExecURL = wasmExecEl ? wasmExecEl.src : "";
  const loaderEl = document.currentScript || document.querySelector('script[src*="/_fw/assets/loader."]');
  const loaderURL = loaderEl ? loaderEl.src : "";

  async function boot() {
    if (!wasmURL) return;
    const go = new Go();
    const fetchOpts = wasmSRI ? { integrity: wasmSRI, credentials: "same-origin" } : { credentials: "same-origin" };
    let mod;
    if (WebAssembly.compileStreaming && !wasmSRI) {
      mod = await WebAssembly.compileStreaming(fetch(wasmURL, fetchOpts));
    } else {
      const resp = await fetch(wasmURL, fetchOpts);
      if (!resp.ok) {
        throw new Error("failed to fetch wasm: " + resp.status);
      }
      mod = await WebAssembly.compile(await resp.arrayBuffer());
    }
    window.__FW_LOADER__ = {
      loaderURL,
      module: mod,
      wasmExecURL
    };
    const inst = await WebAssembly.instantiate(mod, go.importObject);
    await go.run(inst);
  }

  boot().catch((err) => {
    console.error("fw example loader failed:", err);
  });
})();
`
}
