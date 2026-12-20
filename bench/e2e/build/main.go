//go:build !js || !wasm

package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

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

func main() {
	outDir := flag.String("out", "bench/e2e/dist", "output dist directory")
	clientPkg := flag.String("pkg", "./bench/e2e/client", "client wasm package")
	flag.Parse()

	if err := os.RemoveAll(*outDir); err != nil {
		log.Fatalf("clean outDir: %v", err)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatalf("mkdir outDir: %v", err)
	}

	rawWasm := filepath.Join(*outDir, "app.raw.wasm")
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", rawWasm, *clientPkg)
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOEXPERIMENT=nojsonv2")
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Fatalf("go build wasm failed: %v\n%s", err, string(out))
	}
	wasmBytes, err := os.ReadFile(rawWasm)
	if err != nil {
		log.Fatalf("read raw wasm: %v", err)
	}
	_ = os.Remove(rawWasm)

	wasmHash := shortSHA256(wasmBytes)
	wasmName := fmt.Sprintf("app.%s.wasm", wasmHash)
	if err := writeAndGzip(filepath.Join(*outDir, wasmName), wasmBytes); err != nil {
		log.Fatalf("write wasm: %v", err)
	}

	wasmExecBytes, err := readWasmExec()
	if err != nil {
		log.Fatalf("read wasm_exec.js: %v", err)
	}
	wasmExecName := fmt.Sprintf("wasm_exec.%s.js", shortSHA256(wasmExecBytes))
	if err := writeAndGzip(filepath.Join(*outDir, wasmExecName), wasmExecBytes); err != nil {
		log.Fatalf("write wasm_exec.js: %v", err)
	}

	loaderBytes := []byte(loaderJS())
	loaderName := fmt.Sprintf("loader.%s.js", shortSHA256(loaderBytes))
	if err := writeAndGzip(filepath.Join(*outDir, loaderName), loaderBytes); err != nil {
		log.Fatalf("write loader.js: %v", err)
	}

	mf := manifest{
		SchemaVersion: 1,
		BuildHash:     "e2e-v1",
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
		log.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(*outDir, "fw-manifest.json"), append(mfBytes, '\n'), 0o644); err != nil {
		log.Fatalf("write fw-manifest.json: %v", err)
	}

	fmt.Printf("Built %s (%d bytes), %s, %s\n", wasmName, len(wasmBytes), wasmExecName, loaderName)
}

func shortSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}

func sriSHA384(b []byte) string {
	sum := sha512.Sum384(b)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

func writeAndGzip(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := gz.Write(data); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return os.WriteFile(path+".gz", buf.Bytes(), 0o644)
}

func readWasmExec() ([]byte, error) {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, err
	}
	goRoot := strings.TrimSpace(string(out))
	for _, rel := range []string{filepath.Join("lib", "wasm", "wasm_exec.js"), filepath.Join("misc", "wasm", "wasm_exec.js")} {
		if b, err := os.ReadFile(filepath.Join(goRoot, rel)); err == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("wasm_exec.js not found under GOROOT %q", goRoot)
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
  const wasmSRI = meta("fw-wasm-sri");
  const wasmExecEl = document.querySelector('script[src*="/_fw/assets/wasm_exec."]');
  const wasmExecURL = wasmExecEl ? wasmExecEl.src : "";
  const loaderEl = document.currentScript || document.querySelector('script[src*="/_fw/assets/loader."]');
  const loaderURL = loaderEl ? loaderEl.src : "";

  const sriAlgs = { sha256: "SHA-256", sha384: "SHA-384", sha512: "SHA-512" };
  async function verifySRI(buf, sri) {
    const toks = [];
    String(sri).split(/\s+/).forEach((t) => {
      const m = /^(sha256|sha384|sha512)-([^?\s]+)/.exec(t);
      if (m) toks.push({ alg: m[1], b64: m[2].replace(/-/g, "+").replace(/_/g, "/").replace(/=+$/, "") });
    });
    if (!toks.length) return true;
    let best = toks[0].alg;
    toks.forEach((t) => { if (t.alg > best) best = t.alg; });
    const d = new Uint8Array(await crypto.subtle.digest(sriAlgs[best], buf));
    let s = "";
    for (let i = 0; i < d.length; i++) s += String.fromCharCode(d[i]);
    const got = btoa(s).replace(/=+$/, "");
    return toks.some((t) => t.alg === best && t.b64 === got);
  }

  async function boot() {
    if (!wasmURL) return;
    const go = new Go();
    // Mirrors the framework loader: fetch without integrity so Firefox reuses
    // the preload, then verify the digest here.
    const canVerify = wasmSRI && typeof crypto !== "undefined" && crypto.subtle && typeof crypto.subtle.digest === "function";
    const fetchOpts = wasmSRI && !canVerify ? { integrity: wasmSRI, credentials: "same-origin" } : { credentials: "same-origin" };
    let mod;
    if (WebAssembly.compileStreaming && !wasmSRI) {
      mod = await WebAssembly.compileStreaming(fetch(wasmURL, fetchOpts));
    } else {
      const resp = await fetch(wasmURL, fetchOpts);
      const buf = await resp.arrayBuffer();
      if (canVerify && !(await verifySRI(buf, wasmSRI))) {
        throw new TypeError("Failed to find a valid digest in the 'integrity' attribute for resource '" + wasmURL + "' with computed SHA digest");
      }
      mod = await WebAssembly.compile(buf);
    }
    window.__FW_LOADER__ = {
      loaderURL,
      module: mod,
      wasmExecURL
    };
    const inst = await WebAssembly.instantiate(mod, go.importObject);
    await go.run(inst);
  }

  boot();
})();
`
}
