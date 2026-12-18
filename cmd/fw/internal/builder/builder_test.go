package builder

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestPrecompressFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "app.wasm")
	payload := bytes.Repeat([]byte("gowebframewerks-wasm-payload-"), 128)
	if err := os.WriteFile(src, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	stats, _, err := PrecompressFile(context.Background(), src, []string{"br", "gz"})
	if err != nil {
		t.Fatalf("PrecompressFile() err = %v", err)
	}
	if stats.BrotliBytes <= 0 || stats.GzipBytes <= 0 {
		t.Fatalf("expected positive compressed sizes, got %+v", stats)
	}

	// Verify gzip round-trip.
	gzRaw, err := os.ReadFile(src + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	gr, err := gzip.NewReader(bytes.NewReader(gzRaw))
	if err != nil {
		t.Fatal(err)
	}
	gotGZ, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || !bytes.Equal(gotGZ, payload) {
		t.Fatalf("gzip round-trip mismatch")
	}

	// Verify brotli round-trip.
	brRaw, err := os.ReadFile(src + ".br")
	if err != nil {
		t.Fatal(err)
	}
	gotBR, err := io.ReadAll(brotli.NewReader(bytes.NewReader(brRaw)))
	if err != nil || !bytes.Equal(gotBR, payload) {
		t.Fatalf("brotli round-trip mismatch")
	}
}

func TestExport(t *testing.T) {
	distDir := filepath.Join(t.TempDir(), "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.abc.wasm"), []byte("wasm"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.abc.wasm.br"), []byte("br"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "wasm_exec.def.js"), []byte("wasm_exec"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "loader.123.js"), []byte("loader"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.abc.sym.json"), []byte(`{"functions":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Simulate an accidentally present server binary in dist/; Export MUST exclude it.
	if err := os.WriteFile(filepath.Join(distDir, "server"), []byte("ELF-server-secret"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.EmitManifest(distDir, config.Manifest{
		SchemaVersion: config.SchemaVersionV1,
		BuildHash:     "abc",
		Assets: config.ManifestAssets{
			Wasm:     "app.abc.wasm",
			WasmExec: "wasm_exec.def.js",
			Loader:   "loader.123.js",
			SymMap:   "app.abc.sym.json",
		},
	}); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"

	outCF := filepath.Join(t.TempDir(), "cf-out")
	res, err := Export(ExportOptions{
		DistDir: distDir,
		OutDir:  outCF,
		Target:  "cloudflare",
		Config:  cfg,
	})
	if err != nil {
		t.Fatalf("Export(cloudflare) err = %v", err)
	}
	headersBytes, err := os.ReadFile(filepath.Join(outCF, "_headers"))
	if err != nil {
		t.Fatalf("missing _headers: %v", err)
	}
	if strings.Contains(string(headersBytes), "Content-Encoding") {
		t.Fatalf("_headers must not set Content-Encoding on raw .wasm")
	}
	// Assets MUST live under _fw/assets/, never root; server & sym.json MUST be excluded.
	for _, want := range []string{
		filepath.Join(outCF, "_fw", "assets", "app.abc.wasm"),
		filepath.Join(outCF, "_fw", "assets", "wasm_exec.def.js"),
		filepath.Join(outCF, "_fw", "assets", "loader.123.js"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("missing exported asset %s: %v", want, err)
		}
	}
	for _, unwanted := range []string{
		filepath.Join(outCF, "server"),
		filepath.Join(outCF, "_fw", "assets", "server"),
		filepath.Join(outCF, "_fw", "assets", "app.abc.sym.json"),
		filepath.Join(outCF, "_fw", "assets", "app.abc.wasm.br"),
		filepath.Join(outCF, "app.abc.wasm"),
	} {
		if _, err := os.Stat(unwanted); !os.IsNotExist(err) {
			t.Fatalf("unwanted file %s must not be exported", unwanted)
		}
	}
	indexBytes, err := os.ReadFile(filepath.Join(outCF, "index.html"))
	if err != nil {
		t.Fatalf("missing generated index.html: %v", err)
	}
	indexHTML := string(indexBytes)
	for _, want := range []string{"/_fw/assets/wasm_exec.def.js", "/_fw/assets/loader.123.js", "/_fw/assets/app.abc.wasm"} {
		if !strings.Contains(indexHTML, want) {
			t.Fatalf("index.html missing %q:\n%s", want, indexHTML)
		}
	}
	if len(res.Files) == 0 {
		t.Fatalf("expected exported files list")
	}

	// Verify SSRMode=stream without --allow-csr-fallback fails.
	cfgStream := config.Default()
	if _, err := Export(ExportOptions{
		DistDir: distDir,
		OutDir:  filepath.Join(t.TempDir(), "fail-out"),
		Target:  "nginx",
		Config:  cfgStream,
	}); err == nil {
		t.Fatalf("expected Export() to fail when ssrMode=stream without --allow-csr-fallback")
	}
}

func TestLoaderJSAndDockerfile(t *testing.T) {
	loader := LoaderJS()
	if !strings.Contains(loader, "WorkerGlobalScope") || !strings.Contains(loader, "instantiateStreaming") {
		t.Fatalf("LoaderJS missing worker or instantiateStreaming support")
	}
	if !strings.Contains(loader, "buildHash") || !strings.Contains(loader, "data-fw-build") || !strings.Contains(loader, `meta("fw-build") ||`) {
		t.Fatalf("LoaderJS must expose buildHash from meta(\"fw-build\"), data-fw-build, or wasm filename")
	}
	for _, want := range []string{"spawnWorker()", "wasmModule", "wasmExecURL", "buildHash"} {
		if !strings.Contains(loader, want) {
			t.Fatalf("LoaderJS missing %q in window.__FW_LOADER__", want)
		}
	}
	df := DockerfileTemplate("./cmd/server")
	if !strings.Contains(df, "FROM scratch") || !strings.Contains(df, "CGO_ENABLED=0") {
		t.Fatalf("DockerfileTemplate missing FROM scratch or CGO_ENABLED=0")
	}
}

func TestReleaseServerBinOutsideDistAndDockerForceGuard(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/reltest\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "client"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "server"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "client", "main.go"), []byte("//go:build js && wasm\n\npackage main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "server", "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Build.WasmOpt = "off"
	cfg.Build.Compress = nil

	// Write an existing custom Dockerfile first.
	dfPath := filepath.Join(dir, "Dockerfile")
	customDF := "FROM alpine:3.20\n# custom\n"
	if err := os.WriteFile(dfPath, []byte(customDF), 0o644); err != nil {
		t.Fatal(err)
	}

	// Without --force, Release --docker must refuse to overwrite existing Dockerfile.
	if _, err := Release(context.Background(), ReleaseOptions{
		ProjectDir: dir,
		Config:     cfg,
		Docker:     true,
		Force:      false,
	}); err == nil {
		t.Fatalf("expected Release with Docker=true and Force=false to refuse overwriting existing Dockerfile")
	}
	gotDF, _ := os.ReadFile(dfPath)
	if string(gotDF) != customDF {
		t.Fatalf("existing Dockerfile was overwritten without Force=true")
	}

	// With Force=true, Release succeeds, overwrites Dockerfile, and places server binary outside dist/.
	res, err := Release(context.Background(), ReleaseOptions{
		ProjectDir: dir,
		Config:     cfg,
		Docker:     true,
		Force:      true,
	})
	if err != nil {
		t.Fatalf("Release(Docker=true, Force=true) err = %v", err)
	}
	if strings.Contains(filepath.ToSlash(res.ServerBin), "/dist/") {
		t.Fatalf("ServerBin %q must NOT be inside dist/", res.ServerBin)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "server")); !os.IsNotExist(err) {
		t.Fatalf("dist/server must not exist")
	}
	if _, err := os.Stat(res.ServerBin); err != nil {
		t.Fatalf("expected ServerBin at %s: %v", res.ServerBin, err)
	}
	overwrittenDF, _ := os.ReadFile(dfPath)
	if !strings.Contains(string(overwrittenDF), "FROM scratch") {
		t.Fatalf("expected Dockerfile to be overwritten with Force=true")
	}
}

func TestExportRejectsDistSymlinkEscape(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	distDir := filepath.Join(t.TempDir(), "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkSub := filepath.Join(distDir, "leak")
	if err := os.Symlink(outside, linkSub); err != nil {
		if runtime.GOOS != "windows" {
			t.Skipf("os.Symlink unavailable on this host: %v", err)
		}
		if jErr := exec.Command("cmd", "/c", "mklink", "/J", linkSub, outside).Run(); jErr != nil {
			t.Skipf("symlink and junction unavailable on this host: %v / %v", err, jErr)
		}
	}

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	if _, err := Export(ExportOptions{
		DistDir: distDir,
		OutDir:  filepath.Join(t.TempDir(), "out"),
		Target:  "nginx",
		Config:  cfg,
	}); err == nil {
		t.Fatalf("expected Export() to reject symlink/junction inside distDir")
	}
}

func TestWasmBuildEnvSIMD(t *testing.T) {
	lookup := func(env []string, key string) (string, bool) {
		prefix := key + "="
		for _, entry := range env {
			if strings.HasPrefix(entry, prefix) {
				return strings.TrimPrefix(entry, prefix), true
			}
		}
		return "", false
	}

	base := []string{"PATH=/usr/bin", "GOOS=linux", "GOARCH=amd64"}

	// 1. Dev profile without SIMD: no GOEXPERIMENT.
	envDev := wasmBuildEnv(base, BuildOptions{Profile: ProfileDev})
	if v, ok := lookup(envDev, "GOEXPERIMENT"); ok {
		t.Fatalf("dev without SIMD should not set GOEXPERIMENT, got %q", v)
	}
	if v, _ := lookup(envDev, "GOOS"); v != "js" {
		t.Fatalf("GOOS = %q, want js", v)
	}
	if v, _ := lookup(envDev, "GOARCH"); v != "wasm" {
		t.Fatalf("GOARCH = %q, want wasm", v)
	}

	// 2. Dev profile with opts.SIMD: GOEXPERIMENT=simd.
	envDevSIMD := wasmBuildEnv(base, BuildOptions{Profile: ProfileDev, SIMD: true})
	if v, ok := lookup(envDevSIMD, "GOEXPERIMENT"); !ok || v != "simd" {
		t.Fatalf("dev + opts.SIMD GOEXPERIMENT = %q (%v), want simd", v, ok)
	}

	// 3. Dev profile with Config.Build.SIMD: GOEXPERIMENT=simd.
	cfgSIMD := config.Default()
	cfgSIMD.Build.SIMD = true
	envCfgSIMD := wasmBuildEnv(base, BuildOptions{Profile: ProfileDev, Config: cfgSIMD})
	if v, ok := lookup(envCfgSIMD, "GOEXPERIMENT"); !ok || v != "simd" {
		t.Fatalf("dev + config.Build.SIMD GOEXPERIMENT = %q (%v), want simd", v, ok)
	}

	// 4. Release profile with SIMD: merges nojsonv2 and simd cleanly.
	envRelSIMD := wasmBuildEnv(base, BuildOptions{Profile: ProfileRelease, SIMD: true})
	if v, ok := lookup(envRelSIMD, "GOEXPERIMENT"); !ok || v != "nojsonv2,simd" {
		t.Fatalf("release + SIMD GOEXPERIMENT = %q (%v), want nojsonv2,simd", v, ok)
	}

	// 5. Existing GOEXPERIMENT in base env merges cleanly without duplicates.
	baseWithExp := append(append([]string(nil), base...), "GOEXPERIMENT=arenas,simd")
	envMerged := wasmBuildEnv(baseWithExp, BuildOptions{Profile: ProfileRelease, SIMD: true})
	if v, ok := lookup(envMerged, "GOEXPERIMENT"); !ok || v != "arenas,simd,nojsonv2" {
		t.Fatalf("merged GOEXPERIMENT = %q (%v), want arenas,simd,nojsonv2", v, ok)
	}
}

func TestWasmOptArgsSharedFeatureFlags(t *testing.T) {
	hasFlag := func(args []string, want string) bool {
		for _, a := range args {
			if a == want {
				return true
			}
		}
		return false
	}

	shared := []string{
		"--enable-bulk-memory",
		"--enable-sign-ext",
		"--enable-mutable-globals",
		"--enable-nontrapping-float-to-int",
	}

	p1, p2 := wasmOptArgs(false, "app.sym", "raw.wasm", "dbg.wasm", "final.wasm")
	for _, flag := range shared {
		if !hasFlag(p1, flag) {
			t.Errorf("pass1 missing shared flag %q: %v", flag, p1)
		}
		if !hasFlag(p2, flag) {
			t.Errorf("pass2 missing shared flag %q: %v", flag, p2)
		}
	}
	if hasFlag(p1, "--enable-simd") || hasFlag(p2, "--enable-simd") {
		t.Errorf("unexpected --enable-simd when simdEnabled=false: p1=%v p2=%v", p1, p2)
	}

	p1SIMD, p2SIMD := wasmOptArgs(true, "app.sym", "raw.wasm", "dbg.wasm", "final.wasm")
	for _, flag := range append(append([]string(nil), shared...), "--enable-simd") {
		if !hasFlag(p1SIMD, flag) {
			t.Errorf("pass1 (SIMD) missing flag %q: %v", flag, p1SIMD)
		}
		if !hasFlag(p2SIMD, flag) {
			t.Errorf("pass2 (SIMD) missing flag %q: %v", flag, p2SIMD)
		}
	}
}
