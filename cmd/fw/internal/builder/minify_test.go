package builder

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestMinifyScriptKeepsLicenseAndShrinks(t *testing.T) {
	src := "// Copyright 2018 The Go Authors.\n// Use of this source code is governed by a BSD-style\n\n\"use strict\";\n\n(() => {\n  // a comment that must go\n  const greeting = \"h\u00e9llo\";\n  globalThis.Probe = { value: greeting };\n})();\n"
	out, err := minifyScript("probe.js", []byte(src))
	if err != nil {
		t.Fatalf("minifyScript: %v", err)
	}
	got := string(out)
	if !strings.HasPrefix(got, "/*! Copyright 2018 The Go Authors. Use of this source code is governed by a BSD-style */\n") {
		t.Fatalf("license header not kept as a block comment:\n%s", got)
	}
	if strings.Contains(got, "comment that must go") || strings.Contains(got, "\n  ") {
		t.Fatalf("comments or indentation survived:\n%s", got)
	}
	if !strings.Contains(got, "globalThis.Probe") {
		t.Fatalf("top-level global was renamed:\n%s", got)
	}
	for _, b := range out {
		if b >= 0x80 {
			t.Fatalf("minified output is not ASCII: %q", got)
		}
	}
	if !strings.Contains(strings.ToLower(got), `\xe9`) {
		t.Fatalf("non-ASCII string literal not escaped: %q", got)
	}
}

func TestMinifyScriptRejectsSyntaxError(t *testing.T) {
	if _, err := minifyScript("broken.js", []byte("function (")); err == nil {
		t.Fatal("minifyScript accepted a syntax error")
	}
}

func TestReleaseShipsMinifiedBootScriptsWithMatchingSRI(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/minify\n\ngo 1.25.0\n"), 0o644); err != nil {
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
	cfg.Build.Compress = []string{"br"}

	res, err := Release(context.Background(), ReleaseOptions{ProjectDir: dir, Config: cfg})
	if err != nil {
		t.Fatalf("Release err = %v", err)
	}
	outDir := res.Wasm.OutDir
	raw, err := os.ReadFile(filepath.Join(outDir, "fw-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m config.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{m.Assets.Loader, m.Assets.WasmExec} {
		data, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if got, want := sriSHA384(data), m.SRI[name]; got != want {
			t.Fatalf("SRI for %s = %q, manifest has %q", name, got, want)
		}
		if strings.Contains(string(data), "\n  ") {
			t.Fatalf("release %s is not minified", name)
		}
		if name == m.Assets.WasmExec && !strings.Contains(string(data), "Copyright 2018 The Go Authors") {
			t.Fatalf("release %s lost the Go license notice", name)
		}
		br, err := os.ReadFile(filepath.Join(outDir, name+".br"))
		if err != nil {
			t.Fatalf("read %s.br: %v", name, err)
		}
		plain, err := io.ReadAll(brotli.NewReader(bytes.NewReader(br)))
		if err != nil {
			t.Fatalf("decompress %s.br: %v", name, err)
		}
		if !bytes.Equal(plain, data) {
			t.Fatalf("%s.br does not decompress to the shipped %s", name, name)
		}
	}
}

func TestDevBuildKeepsReadableBootScripts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/devmin\n\ngo 1.25.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "client"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "client", "main.go"), []byte("//go:build js && wasm\n\npackage main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Build.WasmOpt = "off"
	res, err := BuildWasm(context.Background(), BuildOptions{ProjectDir: dir, Config: cfg, Profile: ProfileDev})
	if err != nil {
		t.Fatalf("BuildWasm(dev) err = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(res.OutDir, res.Loader))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != LoaderJS() {
		t.Fatal("dev build loader is not the readable LoaderJS source")
	}
}
