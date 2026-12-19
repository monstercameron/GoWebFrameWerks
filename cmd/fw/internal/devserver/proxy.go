package devserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func newAppProxyHandler(upstreamURLFn func() string, projectDir, publicDir, distDir, browserToken, devHost string, strictCSP, stateSnapshot bool, isolation string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamURL := ""
		if upstreamURLFn != nil {
			upstreamURL = upstreamURLFn()
		}
		if upstreamURL != "" {
			if target, err := url.Parse(upstreamURL); err == nil {
				proxy := httputil.NewSingleHostReverseProxy(target)
				proxy.ModifyResponse = func(resp *http.Response) error {
					return rewriteDevHTMLResponse(resp, browserToken, devHost, strictCSP, stateSnapshot, isolation)
				}
				proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
					// Brief retry window during managed server restarts.
					for i := 0; i < 4; i++ {
						select {
						case <-r.Context().Done():
							return
						case <-time.After(100 * time.Millisecond):
						}
						curURL := upstreamURL
						if upstreamURLFn != nil {
							if next := upstreamURLFn(); next != "" {
								curURL = next
							}
						}
						t2, parseErr := url.Parse(curURL)
						if parseErr != nil {
							continue
						}
						retryReq := r.Clone(r.Context())
						retryReq.URL.Scheme = t2.Scheme
						retryReq.URL.Host = t2.Host
						retryReq.Host = t2.Host
						retryReq.RequestURI = ""
						resp, reqErr := http.DefaultTransport.RoundTrip(retryReq)
						if reqErr == nil {
							defer resp.Body.Close()
							_ = rewriteDevHTMLResponse(resp, browserToken, devHost, strictCSP, stateSnapshot, isolation)
							copyHeaders(w.Header(), resp.Header)
							w.WriteHeader(resp.StatusCode)
							_, _ = io.Copy(w, resp.Body)
							return
						}
					}
					http.Error(w, "upstream dev server restarting", http.StatusBadGateway)
				}
				proxy.ServeHTTP(w, r)
				return
			}
		}
		// Fallback static / dev shell handler when no upstream server is running.
		serveLocalDevFallback(w, r, projectDir, publicDir, distDir, browserToken, devHost, strictCSP, stateSnapshot, isolation)
	})
}

func resolveProjectDir(projectDir, sub string) string {
	if sub == "" {
		return ""
	}
	if !filepath.IsAbs(sub) && projectDir != "" {
		return filepath.Join(projectDir, sub)
	}
	return sub
}

func readDevManifest(projectDir, distDir string) (config.Manifest, bool) {
	absDist := resolveProjectDir(projectDir, distDir)
	if absDist == "" {
		return config.Manifest{}, false
	}
	root, err := os.OpenRoot(absDist)
	if err != nil {
		return config.Manifest{}, false
	}
	defer root.Close()

	for _, name := range []string{"fw-manifest.json", "manifest.json"} {
		raw, err := root.ReadFile(name)
		if err != nil {
			continue
		}
		var m config.Manifest
		if json.Unmarshal(raw, &m) == nil {
			return m, true
		}
	}
	return config.Manifest{}, false
}

func serveLocalDevFallback(w http.ResponseWriter, r *http.Request, projectDir, publicDir, distDir, browserToken, devHost string, strictCSP, stateSnapshot bool, isolation string) {
	cleanPath := filepath.Clean(r.URL.Path)
	if cleanPath == "/" || cleanPath == "." || cleanPath == string(filepath.Separator) {
		cleanPath = "index.html"
	} else {
		cleanPath = strings.TrimPrefix(cleanPath, string(filepath.Separator))
	}

	for _, dir := range []string{distDir, publicDir} {
		absDir := resolveProjectDir(projectDir, dir)
		if absDir == "" {
			continue
		}
		root, err := os.OpenRoot(absDir)
		if err != nil {
			continue
		}
		relSlash := filepath.ToSlash(cleanPath)
		info, statErr := root.Stat(relSlash)
		if statErr == nil && !info.IsDir() {
			data, readErr := root.ReadFile(relSlash)
			_ = root.Close()
			if readErr == nil {
				if strings.HasSuffix(strings.ToLower(relSlash), ".html") {
					body := injectDevMeta(data, browserToken, stateSnapshot)
					applyDevCSPHeaders(w.Header(), devHost, strictCSP)
					applyDevIsolationHeaders(w.Header(), isolation)
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					w.WriteHeader(http.StatusOK)
					if r.Method != http.MethodHead {
						_, _ = w.Write(body)
					}
					return
				}
				if ct := devAssetContentType(relSlash, data); ct != "" {
					w.Header().Set("Content-Type", ct)
				}
				w.Header().Set("X-Content-Type-Options", "nosniff")
				applyDevIsolationHeaders(w.Header(), isolation)
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write(data)
				}
				return
			}
		} else {
			_ = root.Close()
		}
	}

	// Default dev HTML shell referencing wasm_exec.js, built loader from manifest, and /_fw/dev/client.js.
	shell := buildDevFallbackHTML(projectDir, distDir)
	body := injectDevMeta(shell, browserToken, stateSnapshot)
	applyDevCSPHeaders(w.Header(), devHost, strictCSP)
	applyDevIsolationHeaders(w.Header(), isolation)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func buildDevFallbackHTML(projectDir, distDir string) []byte {
	m, hasManifest := readDevManifest(projectDir, distDir)
	wasmExec := "wasm_exec.js"
	loader := ""
	wasmFile := ""
	if hasManifest {
		if m.Assets.WasmExec != "" {
			wasmExec = m.Assets.WasmExec
		}
		loader = m.Assets.Loader
		wasmFile = m.Assets.Wasm
	}
	if loader == "" {
		loader = "loader.js"
	}

	var headExtra strings.Builder
	if m.BuildHash != "" {
		fmt.Fprintf(&headExtra, `  <meta name="fw-build" content="%s">`+"\n", html.EscapeString(m.BuildHash))
	}
	if wasmFile != "" {
		escWasm := html.EscapeString("/_fw/assets/" + wasmFile)
		fmt.Fprintf(&headExtra, `  <link rel="preload" as="fetch" href="%s" crossorigin="anonymous">`+"\n", escWasm)
		fmt.Fprintf(&headExtra, `  <meta name="fw-wasm" content="%s">`+"\n", escWasm)
	}

	return []byte(fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>GoWebFrameWerks Dev</title>
%s</head>
<body>
  <div id="app"></div>
  <script src="/_fw/assets/%s" defer></script>
  <script src="/_fw/assets/%s" defer></script>
  <script src="/_fw/dev/client.js" defer></script>
</body>
</html>
`, headExtra.String(), html.EscapeString(wasmExec), html.EscapeString(loader)))
}

func serveDistAsset(w http.ResponseWriter, r *http.Request, projectDir, distDir, rawRel, isolation string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cleaned, ok := cleanDevAssetPath(rawRel)
	if !ok {
		http.NotFound(w, r)
		return
	}
	absDist := resolveProjectDir(projectDir, distDir)
	if absDist == "" {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(absDist)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()

	target := cleaned
	if _, err := root.Stat(target); err != nil {
		// Alias unhashed wasm_exec.js / loader.js to manifest-hashed files when present.
		if m, hasManifest := readDevManifest(projectDir, distDir); hasManifest {
			switch cleaned {
			case "wasm_exec.js":
				if m.Assets.WasmExec != "" {
					target = m.Assets.WasmExec
				}
			case "loader.js":
				if m.Assets.Loader != "" {
					target = m.Assets.Loader
				}
			}
		}
	}

	enc, filePath := negotiateDevEncoding(r.Header.Get("Accept-Encoding"), root, target)
	if filePath == "" {
		http.NotFound(w, r)
		return
	}

	data, err := root.ReadFile(filePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	ct := devAssetContentType(target, data)
	if ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Vary", "Accept-Encoding")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	applyDevIsolationHeaders(w.Header(), isolation)
	if enc != "" {
		w.Header().Set("Content-Encoding", enc)
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func cleanDevAssetPath(rel string) (string, bool) {
	if rel == "" || strings.Contains(rel, "..") || strings.ContainsRune(rel, '\\') || strings.ContainsRune(rel, 0) {
		return "", false
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if cleaned == "" || strings.HasPrefix(cleaned, "..") {
		return "", false
	}
	return cleaned, true
}

func negotiateDevEncoding(acceptHeader string, root *os.Root, basePath string) (string, string) {
	type encSpec struct {
		coding string
		ext    string
	}
	specs := []encSpec{
		{coding: "zstd", ext: ".zst"},
		{coding: "br", ext: ".br"},
		{coding: "gzip", ext: ".gz"},
	}
	for _, s := range specs {
		if !devEncodingAccepted(acceptHeader, s.coding) {
			continue
		}
		cand := basePath + s.ext
		if info, err := root.Stat(cand); err == nil && !info.IsDir() {
			return s.coding, cand
		}
	}
	if info, err := root.Stat(basePath); err == nil && !info.IsDir() {
		return "", basePath
	}
	return "", ""
}

// devEncodingAccepted reports whether an Accept-Encoding header lists coding
// with a non-zero quality. A coding listed as q=0 is explicitly refused
// (RFC 9110 section 12.5.3), so it must not be served.
func devEncodingAccepted(acceptHeader, coding string) bool {
	for _, item := range strings.Split(acceptHeader, ",") {
		parts := strings.Split(item, ";")
		if !strings.EqualFold(strings.TrimSpace(parts[0]), coding) {
			continue
		}
		q := 1.0
		for _, param := range parts[1:] {
			key, val, ok := strings.Cut(strings.TrimSpace(param), "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err == nil {
				q = parsed
			}
		}
		return q > 0
	}
	return false
}

func devAssetContentType(name string, data []byte) string {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".wasm":
		return "application/wasm"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".webmanifest":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".html":
		return "text/html; charset=utf-8"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	if len(data) > 0 {
		return http.DetectContentType(data)
	}
	return "application/octet-stream"
}

func rewriteDevHTMLResponse(resp *http.Response, browserToken, devHost string, strictCSP, stateSnapshot bool, isolation string) error {
	// Isolation headers apply to every upstream response, not only HTML: a
	// worker script must carry COEP itself to load under require-corp.
	applyDevIsolationHeaders(resp.Header, isolation)
	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(strings.ToLower(ct), "text/html") {
		return nil
	}
	raw, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return err
	}
	modified := injectDevMeta(raw, browserToken, stateSnapshot)
	resp.Body = io.NopCloser(bytes.NewReader(modified))
	resp.ContentLength = int64(len(modified))
	resp.Header.Set("Content-Length", strconv.Itoa(len(modified)))
	applyDevCSPHeaders(resp.Header, devHost, strictCSP)
	return nil
}

// injectDevMeta injects ONLY <meta name="fw-dev" content="1">,
// <meta name="fw-dev-session" content="<token>">, and
// <meta name="fw-dev-state-snapshot" content="1|0"> — zero inline <script> or <style>.
func injectDevMeta(htmlBytes []byte, browserToken string, stateSnapshot bool) []byte {
	snapVal := "0"
	if stateSnapshot {
		snapVal = "1"
	}
	metaTags := fmt.Sprintf(
		`<meta name="fw-dev" content="1"><meta name="fw-dev-session" content="%s"><meta name="fw-dev-state-snapshot" content="%s">`,
		browserToken,
		snapVal,
	)
	lower := bytes.ToLower(htmlBytes)
	if idx := bytes.Index(lower, []byte("</head>")); idx >= 0 {
		out := make([]byte, 0, len(htmlBytes)+len(metaTags))
		out = append(out, htmlBytes[:idx]...)
		out = append(out, []byte(metaTags)...)
		out = append(out, htmlBytes[idx:]...)
		return out
	}
	if idx := bytes.Index(lower, []byte("<head>")); idx >= 0 {
		pos := idx + len("<head>")
		out := make([]byte, 0, len(htmlBytes)+len(metaTags))
		out = append(out, htmlBytes[:pos]...)
		out = append(out, []byte(metaTags)...)
		out = append(out, htmlBytes[pos:]...)
		return out
	}
	return append([]byte(metaTags), htmlBytes...)
}

// applyDevIsolationHeaders sets the headers for security.crossOriginIsolation,
// mirroring app.WithCrossOriginIsolation: COOP same-origin, COEP set to the
// configured mode, and CORP same-origin so same-origin assets load under COEP.
// Mode "off" or any unrecognised value sets nothing.
func applyDevIsolationHeaders(h http.Header, isolation string) {
	switch isolation {
	case "credentialless", "require-corp":
	default:
		return
	}
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Embedder-Policy", isolation)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

func applyDevCSPHeaders(h http.Header, devHost string, strictCSP bool) {
	if !strictCSP && h.Get("Content-Security-Policy") == "" {
		return
	}
	connectExtra := "ws://127.0.0.1:* ws://localhost:*"
	if devHost != "" {
		connectExtra = fmt.Sprintf("'self' ws://%s http://%s ws://localhost:* ws://127.0.0.1:*", devHost, devHost)
	}
	existing := h.Get("Content-Security-Policy")
	if existing == "" {
		h.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; connect-src "+connectExtra+"; worker-src 'self'; object-src 'none'; base-uri 'self'")
		return
	}
	// Relax ONLY connect-src in existing CSP without touching script-src or style-src.
	parts := strings.Split(existing, ";")
	foundConnect := false
	for i, p := range parts {
		trimmed := strings.TrimSpace(p)
		if strings.HasPrefix(strings.ToLower(trimmed), "connect-src") {
			parts[i] = " connect-src " + connectExtra
			foundConnect = true
			break
		}
	}
	if !foundConnect {
		parts = append(parts, " connect-src "+connectExtra)
	}
	h.Set("Content-Security-Policy", strings.Join(parts, ";"))
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}
