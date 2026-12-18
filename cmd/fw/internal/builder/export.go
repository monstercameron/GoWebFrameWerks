package builder

import (
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// ExportOptions configures `fw export --out <dir> --target <host>`.
type ExportOptions struct {
	DistDir           string
	OutDir            string
	Target            string
	Config            config.Config
	PrecompressedEdge bool
	AllowCSRFallback  bool
	APIOrigin         string
}

// ExportResult summarizes files written by `fw export`.
type ExportResult struct {
	Target   string   `json:"target"`
	OutDir   string   `json:"outDir"`
	Files    []string `json:"files"`
	Warnings []string `json:"warnings,omitempty"`
}

// Export packages manifest-listed client assets under <outDir>/_fw/assets/,
// generates <outDir>/index.html, and writes host-specific static/CDN configuration using os.Root.
func Export(opts ExportOptions) (ExportResult, error) {
	var res ExportResult
	res.Target = opts.Target
	res.OutDir = opts.OutDir

	if opts.Config.Features.SSRMode != "csr" && !opts.AllowCSRFallback {
		return res, fmt.Errorf("fw export requires features.ssrMode=\"csr\" or --allow-csr-fallback (current ssrMode=%q)", opts.Config.Features.SSRMode)
	}
	if !isSupportedExportTarget(opts.Target) {
		return res, fmt.Errorf("unsupported export target %q (want nginx, caddy, cloudflare, netlify, vercel, s3, or github-pages)", opts.Target)
	}

	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return res, fmt.Errorf("create export outDir: %w", err)
	}
	root, err := os.OpenRoot(opts.OutDir)
	if err != nil {
		return res, fmt.Errorf("open export root: %w", err)
	}
	defer root.Close()

	includeSidecars := opts.Target == "nginx" || opts.Target == "caddy" || opts.PrecompressedEdge

	var manifest config.Manifest
	if opts.DistDir != "" {
		distRoot, err := os.OpenRoot(opts.DistDir)
		if err != nil {
			if !os.IsNotExist(err) {
				return res, err
			}
			return res, fmt.Errorf("dist directory %q does not exist; run fw build first", opts.DistDir)
		}
		defer distRoot.Close()

		// Reject any symlink/junction inside DistDir before reading assets, and
		// collect private debug/symbol artifacts so we can warn operators they are excluded.
		var skippedSymbols []string
		if err := fs.WalkDir(distRoot.FS(), ".", func(relSlash string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("symlink %q not allowed in export source directory", relSlash)
			}
			if !d.IsDir() && isPrivateSymbolFile(d.Name()) {
				skippedSymbols = append(skippedSymbols, relSlash)
			}
			return nil
		}); err != nil {
			return res, err
		}

		manifest, err = readExportManifest(distRoot)
		if err != nil {
			return res, err
		}
		if manifest.Assets.SymMap != "" {
			found := false
			for _, s := range skippedSymbols {
				if s == manifest.Assets.SymMap || path.Base(s) == path.Base(manifest.Assets.SymMap) {
					found = true
					break
				}
			}
			if !found {
				skippedSymbols = append(skippedSymbols, manifest.Assets.SymMap)
			}
		}
		for _, sym := range skippedSymbols {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"excluded private symbol/debug file %q from public export; keep symbols outside public web roots (e.g. .fw/symbols/)",
				sym,
			))
		}

		seen := make(map[string]bool)
		addAsset := func(name string) {
			if name == "" || seen[name] {
				return
			}
			seen[name] = true
		}
		addAsset(manifest.Assets.Wasm)
		addAsset(manifest.Assets.WasmSIMD)
		addAsset(manifest.Assets.WasmExec)
		addAsset(manifest.Assets.Loader)

		// Include unhashed wasm_exec.js if present in distDir.
		if info, statErr := distRoot.Stat("wasm_exec.js"); statErr == nil && !info.IsDir() {
			addAsset("wasm_exec.js")
		}

		exportOrder := make([]string, 0, 5)
		for _, cand := range []string{manifest.Assets.Wasm, manifest.Assets.WasmSIMD, manifest.Assets.WasmExec, manifest.Assets.Loader, "wasm_exec.js"} {
			if cand != "" && seen[cand] {
				exportOrder = append(exportOrder, cand)
				seen[cand] = false // emit once in deterministic order
			}
		}

		for _, name := range exportOrder {
			cleanName, ok := cleanExportAssetName(name)
			if !ok {
				return res, fmt.Errorf("invalid manifest asset name %q", name)
			}
			if isPrivateSymbolFile(cleanName) {
				return res, fmt.Errorf("refusing to export private symbol/debug file %q into public web root", cleanName)
			}
			data, readErr := distRoot.ReadFile(cleanName)
			if readErr != nil {
				return res, fmt.Errorf("read manifest asset %q: %w", cleanName, readErr)
			}
			destRel := "_fw/assets/" + cleanName
			if err := writeRootFile(root, destRel, data); err != nil {
				return res, err
			}
			res.Files = append(res.Files, destRel)

			if includeSidecars {
				for _, ext := range []string{".br", ".gz", ".zst"} {
					sidecar := cleanName + ext
					if isPrivateSymbolFile(sidecar) {
						continue
					}
					info, statErr := distRoot.Stat(sidecar)
					if statErr != nil || info.IsDir() {
						continue
					}
					scData, scErr := distRoot.ReadFile(sidecar)
					if scErr != nil {
						return res, scErr
					}
					scDest := "_fw/assets/" + sidecar
					if err := writeRootFile(root, scDest, scData); err != nil {
						return res, err
					}
					res.Files = append(res.Files, scDest)
				}
			}
		}
	}

	indexHTML := buildExportIndexHTML(manifest)
	if err := writeRootFile(root, "index.html", indexHTML); err != nil {
		return res, err
	}
	res.Files = append(res.Files, "index.html")

	extraFiles, err := hostConfigFiles(opts)
	if err != nil {
		return res, err
	}
	for name, content := range extraFiles {
		if err := writeRootFile(root, name, content); err != nil {
			return res, err
		}
		res.Files = append(res.Files, name)
	}
	return res, nil
}

func readExportManifest(distRoot *os.Root) (config.Manifest, error) {
	for _, name := range []string{"fw-manifest.json", "manifest.json"} {
		raw, err := distRoot.ReadFile(name)
		if err != nil {
			continue
		}
		var m config.Manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return config.Manifest{}, fmt.Errorf("parse %s: %w", name, err)
		}
		return m, nil
	}
	return config.Manifest{}, fmt.Errorf("missing fw-manifest.json in dist directory; run fw build first")
}

func cleanExportAssetName(name string) (string, bool) {
	if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return "", false
	}
	cleaned := path.Clean(name)
	if cleaned == "." || cleaned == "" || strings.Contains(cleaned, "/") {
		return "", false
	}
	return cleaned, true
}

// isPrivateSymbolFile reports whether name is a debug/symbolication artifact
// that must never be copied into a public web root.
func isPrivateSymbolFile(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.HasSuffix(lower, ".sym.json") ||
		strings.HasSuffix(lower, ".wasm.map") ||
		strings.HasSuffix(lower, ".sym") ||
		strings.HasSuffix(lower, ".debug.wasm") ||
		strings.HasSuffix(lower, ".js.map") ||
		strings.HasSuffix(lower, ".css.map")
}

func buildExportIndexHTML(m config.Manifest) []byte {
	wasmExec := m.Assets.WasmExec
	if wasmExec == "" {
		wasmExec = "wasm_exec.js"
	}
	loader := m.Assets.Loader
	if loader == "" {
		loader = "loader.js"
	}

	var headTags strings.Builder
	if m.BuildHash != "" {
		fmt.Fprintf(&headTags, `  <meta name="fw-build" content="%s">`+"\n", html.EscapeString(m.BuildHash))
	}
	if m.Assets.Wasm != "" {
		wasmHref := "/_fw/assets/" + m.Assets.Wasm
		if sri := m.SRI[m.Assets.Wasm]; sri != "" {
			fmt.Fprintf(&headTags, `  <link rel="preload" as="fetch" href="%s" integrity="%s" crossorigin="anonymous">`+"\n",
				html.EscapeString(wasmHref), html.EscapeString(sri))
			fmt.Fprintf(&headTags, `  <meta name="fw-wasm-sri" content="%s">`+"\n", html.EscapeString(sri))
		} else {
			fmt.Fprintf(&headTags, `  <link rel="preload" as="fetch" href="%s" crossorigin="anonymous">`+"\n",
				html.EscapeString(wasmHref))
		}
	}
	if m.Assets.WasmSIMD != "" {
		simdHref := "/_fw/assets/" + m.Assets.WasmSIMD
		fmt.Fprintf(&headTags, `  <meta name="fw-wasm-simd" content="%s">`+"\n", html.EscapeString(simdHref))
		simdSRI := m.Assets.WasmSIMDIntegrity
		if simdSRI == "" {
			simdSRI = m.SRI[m.Assets.WasmSIMD]
		}
		if simdSRI != "" {
			fmt.Fprintf(&headTags, `  <meta name="fw-wasm-simd-sri" content="%s">`+"\n", html.EscapeString(simdSRI))
		}
	}

	scriptTag := func(assetName string) string {
		src := "/_fw/assets/" + assetName
		if sri := m.SRI[assetName]; sri != "" {
			return fmt.Sprintf(`  <script src="%s" integrity="%s" crossorigin="anonymous" defer></script>`,
				html.EscapeString(src), html.EscapeString(sri))
		}
		return fmt.Sprintf(`  <script src="%s" defer></script>`, html.EscapeString(src))
	}

	return []byte(fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>GoWebFrameWerks</title>
%s</head>
<body>
  <div id="app"></div>
%s
%s
</body>
</html>
`, headTags.String(), scriptTag(wasmExec), scriptTag(loader)))
}

func isSupportedExportTarget(t string) bool {
	switch t {
	case "nginx", "caddy", "cloudflare", "netlify", "vercel", "s3", "github-pages":
		return true
	default:
		return false
	}
}

func writeRootFile(root *os.Root, relPath string, data []byte) error {
	dir := filepath.Dir(filepath.FromSlash(relPath))
	if dir != "." && dir != "" {
		parts := strings.Split(filepath.ToSlash(dir), "/")
		curr := ""
		for _, p := range parts {
			if curr == "" {
				curr = p
			} else {
				curr = curr + "/" + p
			}
			_ = root.Mkdir(curr, 0o755)
		}
	}
	f, err := root.OpenFile(relPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func hostConfigFiles(opts ExportOptions) (map[string][]byte, error) {
	files := make(map[string][]byte)
	switch opts.Target {
	case "nginx":
		files["nginx.conf"] = []byte(`location /_fw/assets/ {
  types { application/wasm wasm; application/javascript js; text/css css; }
  brotli_static on;
  gzip_static on;
  add_header Cache-Control "public, max-age=31536000, immutable";
  add_header Vary "Accept-Encoding";
}
`)
	case "caddy":
		files["Caddyfile"] = []byte(`:8080 {
  root * .
  file_server {
    precompressed br gzip
  }
  @assets path /_fw/assets/*
  header @assets Cache-Control "public, max-age=31536000, immutable"
  header @assets Vary "Accept-Encoding"
}
`)
	case "cloudflare", "netlify":
		// Never emit Content-Encoding in _headers for raw .wasm.
		files["_headers"] = []byte(`/_fw/assets/*.wasm
  Content-Type: application/wasm
  Cache-Control: public, max-age=31536000, immutable

/_fw/assets/*.js
  Content-Type: application/javascript; charset=utf-8
  Cache-Control: public, max-age=31536000, immutable
`)
		if opts.PrecompressedEdge {
			files["functions/_middleware.js"] = []byte(`export async function onRequest(context) {
  const url = new URL(context.request.url);
  const ae = context.request.headers.get("Accept-Encoding") || "";
  if (url.pathname.startsWith("/_fw/assets/") && ae.includes("br")) {
    const brUrl = new URL(url.pathname + ".br", url.origin);
    const resp = await context.env.ASSETS.fetch(brUrl);
    if (resp.ok) {
      const h = new Headers(resp.headers);
      h.set("Content-Encoding", "br");
      h.set("Vary", "Accept-Encoding");
      if (url.pathname.endsWith(".wasm")) h.set("Content-Type", "application/wasm");
      return new Response(resp.body, { status: 200, headers: h });
    }
  }
  return context.next();
}
`)
		}
	case "vercel":
		files["vercel.json"] = []byte(`{
  "headers": [
    {
      "source": "/_fw/assets/(.*)\\.wasm",
      "headers": [
        { "key": "Content-Type", "value": "application/wasm" },
        { "key": "Cache-Control", "value": "public, max-age=31536000, immutable" }
      ]
    }
  ]
}
`)
	case "s3":
		plan := map[string]any{
			"cacheControlImmutable": "public, max-age=31536000, immutable",
			"wasmContentType":       "application/wasm",
			"apiOrigin":             opts.APIOrigin,
		}
		raw, err := json.MarshalIndent(plan, "", "  ")
		if err != nil {
			return nil, err
		}
		files["upload-plan.json"] = append(raw, '\n')
	case "github-pages":
		files[".nojekyll"] = []byte{}
		files["404.html"] = []byte(`<!doctype html><html><head><meta charset="utf-8"><title>Redirecting</title></head><body><script>location.replace("/");</script></body></html>
`)
	}
	return files, nil
}
