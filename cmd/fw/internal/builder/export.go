package builder

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// ExportOptions configures `fw export --out <dir> --target <host>`.
type ExportOptions struct {
	DistDir string
	// PublicDir is the explicitly configured application asset directory copied to the export root.
	PublicDir         string
	OutDir            string
	Target            string
	Config            config.Config
	PrecompressedEdge bool
	AllowCSRFallback  bool
	APIOrigin         string
	// BasePath is the URL path the export is served under, such as "/repo/"
	// for a GitHub Pages project site. Empty or "/" means the domain root.
	BasePath string
	// SSR prerenders the application's server-rendered pages. It needs Target
	// "static" and ProjectDir, and takes the client files from the server.
	SSR bool
	// ProjectDir is the project whose ServerPkg an SSR export builds and runs.
	ProjectDir string

	// publicFiles lists the public files copied into the export, set by Export
	// so host config files can carry per-file cache rules.
	publicFiles []string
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

	if opts.SSR {
		return exportSSR(context.Background(), opts)
	}
	if opts.Target == "static" {
		return res, fmt.Errorf("--target static prerenders server-rendered pages: add --ssr")
	}
	if opts.Config.Features.SSRMode != "csr" && !opts.AllowCSRFallback {
		return res, fmt.Errorf("fw export requires features.ssrMode=\"csr\" or --allow-csr-fallback (current ssrMode=%q)", opts.Config.Features.SSRMode)
	}
	base, err := normalizeBasePath(opts.BasePath)
	if err != nil {
		return res, err
	}
	opts.BasePath = base
	if opts.Target == "github-pages" && !opts.Config.Features.HashMode {
		res.Warnings = append(res.Warnings, "github-pages cannot serve history-mode routes: deep links redirect to the base path. Use features.hashMode or host the export on a server with an SPA fallback.")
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

	publicFiles, publicWarnings, err := copyPublicAssets(root, opts.PublicDir)
	if err != nil {
		return res, err
	}
	res.Files = append(res.Files, publicFiles...)
	res.Warnings = append(res.Warnings, publicWarnings...)
	opts.publicFiles = publicFiles
	if exportTargetHasCacheRules(opts.Target) {
		_, skipped := publicCacheRules(publicFiles)
		for _, name := range skipped {
			res.Warnings = append(res.Warnings, fmt.Sprintf("public path %q has characters a host config cannot express safely: no cache rule was generated for it", name))
		}
	}

	extraFiles, err := hostConfigFiles(opts)
	if err != nil {
		return res, err
	}
	collisionWarnings, err := resolveGeneratedCollisions(opts, publicFiles, extraFiles)
	if err != nil {
		return res, err
	}
	res.Warnings = append(res.Warnings, collisionWarnings...)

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

	assetPrefix := exportAssetPrefix(opts.Target)
	if opts.BasePath != "/" {
		// The base href written into index.html resolves these relative URLs under the project path.
		assetPrefix = "./_fw/assets/"
	}
	indexHTML := buildExportIndexHTMLAt(manifest, assetPrefix, opts.BasePath)
	if err := writeRootFile(root, "index.html", indexHTML); err != nil {
		return res, err
	}
	res.Files = append(res.Files, "index.html")

	extraNames := make([]string, 0, len(extraFiles))
	for name := range extraFiles {
		extraNames = append(extraNames, name)
	}
	sort.Strings(extraNames)
	for _, name := range extraNames {
		content := extraFiles[name]
		if err := writeRootFile(root, name, content); err != nil {
			return res, err
		}
		res.Files = append(res.Files, name)
	}
	return res, nil
}

// copyPublicAssets copies the application public directory into the export
// root at the same relative paths, so CSS url() references and nested fonts
// keep resolving. The contract matches the production handler's
// app.WithPublicFiles and the dev server: hidden files, private symbol/debug
// files and symlinks are never exported, "_fw/" is reserved for framework
// assets, and a root index.html is replaced by the generated document.
// A missing directory exports nothing, because app.publicDir defaults to
// "./public" whether or not a project has one.
func copyPublicAssets(root *os.Root, publicDir string) ([]string, []string, error) {
	var files []string
	warnings, err := walkPublicAssets(publicDir, func(name string, data []byte) error {
		if err := writeRootFile(root, name, data); err != nil {
			return err
		}
		files = append(files, name)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return files, warnings, nil
}

// walkPublicAssets calls visit with every exportable file of publicDir and
// returns the warnings.
func walkPublicAssets(publicDir string, visit func(name string, data []byte) error) ([]string, error) {
	if publicDir == "" {
		return nil, nil
	}
	info, err := os.Stat(publicDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat public directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("public directory %q is not a directory", publicDir)
	}
	publicRoot, err := os.OpenRoot(publicDir)
	if err != nil {
		return nil, fmt.Errorf("open public directory: %w", err)
	}
	var warnings []string
	walkErr := fs.WalkDir(publicRoot.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink %q not allowed in public directory", name)
		}
		if strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if name == "_fw" {
				return fmt.Errorf("public asset path %q is reserved for framework assets", name)
			}
			return nil
		}
		if strings.HasPrefix(name, "_fw/") {
			return fmt.Errorf("public asset path %q is reserved for framework assets", name)
		}
		if isPrivateSymbolFile(entry.Name()) {
			return nil
		}
		if name == "index.html" {
			warnings = append(warnings, "public index.html was not exported: the generated index.html owns the document root")
			return nil
		}
		data, readErr := publicRoot.ReadFile(name)
		if readErr != nil {
			return readErr
		}
		return visit(name, data)
	})
	closeErr := publicRoot.Close()
	if walkErr != nil {
		return nil, walkErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return warnings, nil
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

// exportAssetPrefix returns the URL prefix of the client assets in the exported
// index.html. GitHub Pages project sites serve the export under /<repo>/, so
// that target uses a prefix relative to the page; other targets keep the
// root-absolute prefix they were built for.
func exportAssetPrefix(target string) string {
	if target == "github-pages" {
		return "./_fw/assets/"
	}
	return "/_fw/assets/"
}

// buildExportIndexHTML renders the exported index.html; assetPrefix is the URL
// prefix of the assets directory, ending in a slash.
func buildExportIndexHTML(m config.Manifest, assetPrefix string) []byte {
	return buildExportIndexHTMLAt(m, assetPrefix, "/")
}

// buildExportIndexHTMLAt renders index.html for an export served under basePath
// (normalized, with leading and trailing slash). A base other than "/" adds a
// base href so relative asset URLs resolve under the project path.
func buildExportIndexHTMLAt(m config.Manifest, assetPrefix, basePath string) []byte {
	wasmExec := m.Assets.WasmExec
	if wasmExec == "" {
		wasmExec = "wasm_exec.js"
	}
	loader := m.Assets.Loader
	if loader == "" {
		loader = "loader.js"
	}

	var headTags strings.Builder
	if basePath != "/" {
		fmt.Fprintf(&headTags, `  <base href="%s">`+"\n", html.EscapeString(basePath))
	}
	if m.BuildHash != "" {
		fmt.Fprintf(&headTags, `  <meta name="fw-build" content="%s">`+"\n", html.EscapeString(m.BuildHash))
	}
	if m.Assets.Wasm != "" {
		wasmHref := assetPrefix + m.Assets.Wasm
		// The preload carries no integrity: a preload whose integrity differs
		// from the loader's fetch makes browsers download the module twice.
		// The loader verifies the module against fw-wasm-sri instead.
		fmt.Fprintf(&headTags, `  <link rel="preload" as="fetch" href="%s" crossorigin="anonymous">`+"\n",
			html.EscapeString(wasmHref))
		if sri := m.SRI[m.Assets.Wasm]; sri != "" {
			fmt.Fprintf(&headTags, `  <meta name="fw-wasm-sri" content="%s">`+"\n", html.EscapeString(sri))
		}
		if size := m.Sizes[m.Assets.Wasm]; size > 0 {
			fmt.Fprintf(&headTags, `  <meta name="fw-wasm-size" content="%d">`+"\n", size)
		}
	}
	if m.Assets.WasmSIMD != "" {
		simdHref := assetPrefix + m.Assets.WasmSIMD
		fmt.Fprintf(&headTags, `  <meta name="fw-wasm-simd" content="%s">`+"\n", html.EscapeString(simdHref))
		simdSRI := m.Assets.WasmSIMDIntegrity
		if simdSRI == "" {
			simdSRI = m.SRI[m.Assets.WasmSIMD]
		}
		if simdSRI != "" {
			fmt.Fprintf(&headTags, `  <meta name="fw-wasm-simd-sri" content="%s">`+"\n", html.EscapeString(simdSRI))
		}
		if size := m.Sizes[m.Assets.WasmSIMD]; size > 0 {
			fmt.Fprintf(&headTags, `  <meta name="fw-wasm-simd-size" content="%d">`+"\n", size)
		}
	}

	scriptTag := func(assetName string) string {
		src := assetPrefix + assetName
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
	coep := crossOriginIsolationCOEP(opts.Config.Security.CrossOriginIsolation)
	rules, _ := publicCacheRules(opts.publicFiles)
	switch opts.Target {
	case "nginx":
		// nginx replaces inherited add_header directives inside a location, so the
		// isolation lines are repeated in the asset location.
		iso := nginxIsolationLines(coep)
		files["nginx.conf"] = []byte(iso + `location /_fw/assets/ {
  types { application/wasm wasm; application/javascript js; text/css css; }
  brotli_static on;
  gzip_static on;
  add_header Cache-Control "public, max-age=31536000, immutable";
  add_header Vary "Accept-Encoding";
` + iso + `}
` + nginxCacheLocations(rules, iso))
	case "caddy":
		files["Caddyfile"] = []byte(`:8080 {
  root * .
  file_server {
    precompressed br gzip
  }
  @assets path /_fw/assets/*
  header @assets Cache-Control "public, max-age=31536000, immutable"
  header @assets Vary "Accept-Encoding"
` + caddyIsolationLines(coep) + caddyCacheLines(rules) + `}
`)
	case "cloudflare", "netlify":
		// Never emit Content-Encoding in _headers for raw .wasm.
		files["_headers"] = []byte(headersIsolationBlock(coep) + `/_fw/assets/*.wasm
  Content-Type: application/wasm
  Cache-Control: public, max-age=31536000, immutable

/_fw/assets/*.js
  Content-Type: application/javascript; charset=utf-8
  Cache-Control: public, max-age=31536000, immutable
` + headersCacheBlocks(rules))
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
  "headers": [` + vercelIsolationEntry(coep) + `
    {
      "source": "/_fw/assets/(.*)\\.wasm",
      "headers": [
        { "key": "Content-Type", "value": "application/wasm" },
        { "key": "Cache-Control", "value": "public, max-age=31536000, immutable" }
      ]
    }` + vercelCacheEntries(rules) + `
  ]
}
`)
	case "s3":
		plan := map[string]any{
			"cacheControlImmutable": "public, max-age=31536000, immutable",
			"cacheControlPublic":    exportPublicCacheControl,
			"cacheControlEntry":     exportEntryCacheControl,
			"wasmContentType":       "application/wasm",
			"apiOrigin":             opts.APIOrigin,
		}
		if coep != "" {
			// S3 has no per-response header config; the uploader must set these on the objects.
			plan["crossOriginHeaders"] = crossOriginIsolationHeaders(coep)
		}
		raw, err := json.MarshalIndent(plan, "", "  ")
		if err != nil {
			return nil, err
		}
		files["upload-plan.json"] = append(raw, '\n')
	case "github-pages":
		files[".nojekyll"] = []byte{}
		files["404.html"] = github404HTML(opts.BasePath)
	}
	return files, nil
}

// crossOriginIsolationCOEP returns the Cross-Origin-Embedder-Policy value for a
// security.crossOriginIsolation mode, or "" when isolation is off. It matches the
// dev server and app.WithCrossOriginIsolation.
func crossOriginIsolationCOEP(mode string) string {
	switch mode {
	case "credentialless", "require-corp":
		return mode
	}
	return ""
}

// crossOriginIsolationHeaders returns the COOP, COEP and CORP values that
// isolated HTML routes and their assets must send.
func crossOriginIsolationHeaders(coep string) map[string]string {
	return map[string]string{
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Embedder-Policy": coep,
		"Cross-Origin-Resource-Policy": "same-origin",
	}
}

// nginxIsolationLines emits server-scope add_header directives; nginx drops
// inherited add_header lines inside a location that sets its own, so the asset
// location repeats them.
func nginxIsolationLines(coep string) string {
	if coep == "" {
		return ""
	}
	return fmt.Sprintf("add_header Cross-Origin-Opener-Policy \"same-origin\" always;\n"+
		"add_header Cross-Origin-Embedder-Policy \"%s\" always;\n"+
		"add_header Cross-Origin-Resource-Policy \"same-origin\" always;\n", coep)
}

// caddyIsolationLines emits site-scope header directives that apply to every route.
func caddyIsolationLines(coep string) string {
	if coep == "" {
		return ""
	}
	return fmt.Sprintf("  header Cross-Origin-Opener-Policy \"same-origin\"\n"+
		"  header Cross-Origin-Embedder-Policy \"%s\"\n"+
		"  header Cross-Origin-Resource-Policy \"same-origin\"\n", coep)
}

// headersIsolationBlock emits a Cloudflare/Netlify _headers rule for every path.
// Worker scripts under /_fw/assets/ get COEP from it, which require-corp needs.
func headersIsolationBlock(coep string) string {
	if coep == "" {
		return ""
	}
	return fmt.Sprintf("/*\n  Cross-Origin-Opener-Policy: same-origin\n"+
		"  Cross-Origin-Embedder-Policy: %s\n"+
		"  Cross-Origin-Resource-Policy: same-origin\n\n", coep)
}

// vercelIsolationEntry emits a vercel.json headers entry for every path. It
// ends with a comma so it can be placed before the existing asset entry.
func vercelIsolationEntry(coep string) string {
	if coep == "" {
		return ""
	}
	return fmt.Sprintf("\n    {\n      \"source\": \"/(.*)\",\n      \"headers\": [\n"+
		"        { \"key\": \"Cross-Origin-Opener-Policy\", \"value\": \"same-origin\" },\n"+
		"        { \"key\": \"Cross-Origin-Embedder-Policy\", \"value\": \"%s\" },\n"+
		"        { \"key\": \"Cross-Origin-Resource-Policy\", \"value\": \"same-origin\" }\n"+
		"      ]\n    },", coep)
}
