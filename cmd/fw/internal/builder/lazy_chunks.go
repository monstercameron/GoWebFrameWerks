package builder

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LazyDecl describes a Go function annotated with //fw:lazy or //fw:lazy chunk=<name>.
type LazyDecl struct {
	Chunk    string
	Kind     string // "component" or "rpc"
	PkgPath  string
	FuncName string
	File     string
	Line     int
}

// LazyChunkEntry describes a single lazy-loaded Wasm chunk in the chunk manifest.
type LazyChunkEntry struct {
	Name     string   `json:"name"`
	WasmFile string   `json:"wasmFile"`
	SRI      string   `json:"sri,omitempty"`
	Symbols  []string `json:"symbols"`
}

// LazyChunkManifest describes all lazy Wasm chunks emitted for an application.
type LazyChunkManifest struct {
	Version int              `json:"version"`
	Chunks  []LazyChunkEntry `json:"chunks"`
}

// ScanLazyDecls walks rootDir and finds functions annotated with //fw:lazy or
// //fw:lazy chunk=<name>, classifying each as "component" or "rpc".
func ScanLazyDecls(rootDir, modulePath string) ([]LazyDecl, error) {
	if strings.TrimSpace(rootDir) == "" {
		return nil, fmt.Errorf("lazy scan: rootDir must not be empty")
	}
	fset := token.NewFileSet()
	var decls []LazyDecl

	err := walkGoFiles(rootDir, func(filePath string, src []byte) error {
		file, err := parser.ParseFile(fset, filePath, src, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("lazy scan: parse %s: %w", filePath, err)
		}
		pkgPath := resolvePkgPath(rootDir, filePath, modulePath)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			found, kv := parseFWDirective(fn.Doc, "lazy")
			if !found {
				continue
			}
			chunk := kv["chunk"]
			if chunk == "" {
				chunk = kv["name"]
			}
			if chunk == "" {
				chunk = toKebabCase(fn.Name.Name)
			}
			if !isValidFWName(chunk) {
				return fmt.Errorf("lazy scan: invalid chunk name %q in %s:%d", chunk, filePath, fset.Position(fn.Pos()).Line)
			}
			kind := classifyLazyKind(fn, kv, pkgPath)
			decls = append(decls, LazyDecl{
				Chunk:    chunk,
				Kind:     kind,
				PkgPath:  pkgPath,
				FuncName: fn.Name.Name,
				File:     filePath,
				Line:     fset.Position(fn.Pos()).Line,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(decls, func(i, j int) bool {
		if decls[i].Chunk != decls[j].Chunk {
			return decls[i].Chunk < decls[j].Chunk
		}
		if decls[i].PkgPath != decls[j].PkgPath {
			return decls[i].PkgPath < decls[j].PkgPath
		}
		if decls[i].FuncName != decls[j].FuncName {
			return decls[i].FuncName < decls[j].FuncName
		}
		return decls[i].Line < decls[j].Line
	})

	return decls, nil
}

func classifyLazyKind(fn *ast.FuncDecl, kv map[string]string, pkgPath string) string {
	switch strings.ToLower(kv["kind"]) {
	case "rpc", "server", "action":
		return "rpc"
	case "component", "ui":
		return "component"
	}
	if fn.Doc != nil {
		for _, dir := range []string{"rpc", "server", "action"} {
			if ok, _ := parseFWDirective(fn.Doc, dir); ok {
				return "rpc"
			}
		}
	}
	if fn.Type != nil {
		hasNodeReturn := false
		hasErrorReturn := false
		if fn.Type.Results != nil {
			for _, r := range fn.Type.Results.List {
				ts := typeExprName(r.Type)
				if ts == "Node" || strings.HasSuffix(ts, ".Node") {
					hasNodeReturn = true
				}
				if ts == "error" {
					hasErrorReturn = true
				}
			}
		}
		if hasNodeReturn {
			return "component"
		}
		if hasErrorReturn {
			return "rpc"
		}
		if fn.Type.Params != nil && len(fn.Type.Params.List) > 0 {
			first := typeExprName(fn.Type.Params.List[0].Type)
			if first == "Context" || strings.HasSuffix(first, ".Context") {
				return "rpc"
			}
		}
	}
	for _, seg := range strings.Split(strings.ToLower(pkgPath), "/") {
		if seg == "rpc" || seg == "api" {
			return "rpc"
		}
	}
	return "component"
}

func typeExprName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return typeExprName(t.X) + "." + t.Sel.Name
	case *ast.StarExpr:
		return typeExprName(t.X)
	default:
		return ""
	}
}

// WriteLazyChunkManifest groups decls into chunks, computes SHA-384 SRI hashes for any
// prebuilt chunk .wasm files present under <outDir>/_fw/chunks/, and writes both
// <outDir>/_fw/chunks/manifest.json and <outDir>/_fw/chunks/loader.js.
func WriteLazyChunkManifest(outDir string, decls []LazyDecl) (*LazyChunkManifest, error) {
	if strings.TrimSpace(outDir) == "" {
		return nil, fmt.Errorf("lazy manifest: outDir must not be empty")
	}
	chunksDir := filepath.Join(outDir, "_fw", "chunks")
	if err := os.MkdirAll(chunksDir, 0o755); err != nil {
		return nil, fmt.Errorf("lazy manifest: mkdir %s: %w", chunksDir, err)
	}

	grouped := make(map[string]map[string]bool)
	for _, d := range decls {
		if !isValidFWName(d.Chunk) {
			return nil, fmt.Errorf("lazy manifest: invalid chunk name %q", d.Chunk)
		}
		if grouped[d.Chunk] == nil {
			grouped[d.Chunk] = make(map[string]bool)
		}
		sym := d.FuncName
		if d.PkgPath != "" {
			sym = d.PkgPath + "." + d.FuncName
		}
		if sym != "" {
			grouped[d.Chunk][sym] = true
		}
	}

	names := make([]string, 0, len(grouped))
	for name := range grouped {
		names = append(names, name)
	}
	sort.Strings(names)

	manifest := &LazyChunkManifest{
		Version: 1,
		Chunks:  make([]LazyChunkEntry, 0, len(names)),
	}
	for _, name := range names {
		syms := make([]string, 0, len(grouped[name]))
		for sym := range grouped[name] {
			syms = append(syms, sym)
		}
		sort.Strings(syms)

		fileName := name + ".wasm"
		var sri string
		wasmDiskPath := filepath.Join(chunksDir, fileName)
		if data, err := os.ReadFile(wasmDiskPath); err == nil {
			sri = sriSHA384(data)
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("lazy manifest: read %s: %w", wasmDiskPath, err)
		}

		manifest.Chunks = append(manifest.Chunks, LazyChunkEntry{
			Name:     name,
			WasmFile: "_fw/chunks/" + fileName,
			SRI:      sri,
			Symbols:  syms,
		})
	}

	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("lazy manifest: marshal: %w", err)
	}
	raw = append(raw, '\n')
	manifestPath := filepath.Join(chunksDir, "manifest.json")
	if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
		return nil, fmt.Errorf("lazy manifest: write %s: %w", manifestPath, err)
	}

	loaderJS := GenerateLazyLoaderJS(manifest)
	loaderPath := filepath.Join(chunksDir, "loader.js")
	if err := os.WriteFile(loaderPath, []byte(loaderJS), 0o644); err != nil {
		return nil, fmt.Errorf("lazy manifest: write %s: %w", loaderPath, err)
	}

	return manifest, nil
}

// GenerateLazyLoaderJS emits a Strict-CSP ES module that exposes loadChunk(name)
// with SHA-384 SRI verification and deduplicated in-flight promise caching.
func GenerateLazyLoaderJS(manifest *LazyChunkManifest) string {
	type jsChunkEntry struct {
		Name     string   `json:"name"`
		WasmFile string   `json:"wasmFile"`
		SRI      string   `json:"sri,omitempty"`
		Symbols  []string `json:"symbols"`
	}
	entries := make(map[string]jsChunkEntry)
	if manifest != nil {
		for _, c := range manifest.Chunks {
			syms := c.Symbols
			if syms == nil {
				syms = []string{}
			}
			entries[c.Name] = jsChunkEntry{
				Name:     c.Name,
				WasmFile: c.WasmFile,
				SRI:      c.SRI,
				Symbols:  syms,
			}
		}
	}
	encoded, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		encoded = []byte("{}")
	}

	var b strings.Builder
	b.WriteString("// Code generated by fw lazy-chunks. DO NOT EDIT.\n")
	b.WriteString("// Strict-CSP lazy Wasm chunk loader with SRI verification and promise deduplication.\n\n")
	b.WriteString("export const CHUNK_MANIFEST = Object.freeze(")
	b.Write(encoded)
	b.WriteString(");\n\n")
	b.WriteString(`const loadedChunks = new Map();
const inflightChunks = new Map();

function bytesToBase64(bytes) {
  let binary = "";
  const chunkSize = 0x8000;
  for (let i = 0; i < bytes.length; i += chunkSize) {
    binary += String.fromCharCode.apply(null, bytes.subarray(i, i + chunkSize));
  }
  return btoa(binary);
}

async function verifySRI(bytes, expectedSRI) {
  if (!expectedSRI) {
    return;
  }
  if (!expectedSRI.startsWith("sha384-")) {
    throw new Error("Unsupported SRI algorithm: " + expectedSRI);
  }
  if (!globalThis.crypto || !globalThis.crypto.subtle) {
    return;
  }
  const digest = await globalThis.crypto.subtle.digest("SHA-384", bytes);
  const actual = "sha384-" + bytesToBase64(new Uint8Array(digest));
  if (actual !== expectedSRI) {
    throw new Error("SRI mismatch: expected " + expectedSRI + ", got " + actual);
  }
}

export function hasChunk(name) {
  return typeof name === "string" && Object.prototype.hasOwnProperty.call(CHUNK_MANIFEST, name);
}

export function listChunks() {
  return Object.keys(CHUNK_MANIFEST);
}

export function loadChunk(name, options = {}) {
  if (!hasChunk(name)) {
    return Promise.reject(new Error("Unknown lazy chunk: " + String(name)));
  }
  if (loadedChunks.has(name)) {
    return Promise.resolve(loadedChunks.get(name));
  }
  if (inflightChunks.has(name)) {
    return inflightChunks.get(name);
  }

  const entry = CHUNK_MANIFEST[name];
  const baseURL = typeof options.baseURL === "string" ? options.baseURL : "/";
  const normalizedBase = baseURL.endsWith("/") ? baseURL : baseURL + "/";
  const url = entry.wasmFile.startsWith("/") ? entry.wasmFile : normalizedBase + entry.wasmFile;

  const task = (async () => {
    const fetchOpts = { credentials: "same-origin" };
    if (entry.sri) {
      fetchOpts.integrity = entry.sri;
    }
    const resp = await fetch(url, fetchOpts);
    if (!resp.ok) {
      throw new Error("Failed to load chunk \"" + name + "\": HTTP " + resp.status);
    }
    const buffer = await resp.arrayBuffer();
    await verifySRI(new Uint8Array(buffer), entry.sri);

    let instance = null;
    let module = null;
    if (typeof WebAssembly !== "undefined") {
      if (typeof globalThis.Go === "function") {
        const go = new globalThis.Go();
        const result = await WebAssembly.instantiate(buffer, go.importObject);
        module = result.module;
        instance = result.instance;
        if (options.run !== false) {
          Promise.resolve(go.run(instance)).catch(() => {});
        }
      } else {
        module = await WebAssembly.compile(buffer);
      }
    }

    const record = Object.freeze({
      name: entry.name,
      wasmFile: entry.wasmFile,
      sri: entry.sri || "",
      symbols: entry.symbols,
      module,
      instance,
    });
    loadedChunks.set(name, record);
    return record;
  })().finally(() => {
    inflightChunks.delete(name);
  });

  inflightChunks.set(name, task);
  return task;
}
`)
	return b.String()
}
