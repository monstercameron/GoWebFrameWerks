package devserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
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

// devUpstreamWaitTimeout bounds how long a request waits for a managed upstream
// that is starting or restarting. It covers a normal server start (the readiness
// wait is upstreamReadyTimeout) before the request fails with 502.
const devUpstreamWaitTimeout = 3 * time.Second

// devUpstreamPollInterval is how often a waiting request re-reads the upstream address.
const devUpstreamPollInterval = 50 * time.Millisecond

func newAppProxyHandler(upstreamURLFn func() string, upstreamStartingFn func() bool, projectDir, publicDir, distDir, browserToken, devHost string, strictCSP, stateSnapshot bool, isolation string) http.Handler {
	rewrite := func(resp *http.Response) error {
		return rewriteDevHTMLResponse(resp, browserToken, devHost, strictCSP, stateSnapshot, isolation)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Public files win over the app server, as in app.WithPublicFiles,
		// so a stylesheet's relative font URL resolves the same way in dev.
		if serveDevPublicFile(w, r, projectDir, publicDir, isolation) {
			return
		}
		upstreamURL := ""
		if upstreamURLFn != nil {
			upstreamURL = upstreamURLFn()
		}
		if upstreamURL == "" && upstreamStartingFn != nil && upstreamStartingFn() {
			// A managed upstream exists but is not ready yet: wait for it rather
			// than serving the fallback shell.
			upstreamURL = waitForUpstreamURL(r.Context(), upstreamURLFn, devUpstreamWaitTimeout)
			if upstreamURL == "" {
				http.Error(w, "upstream dev server starting", http.StatusBadGateway)
				return
			}
		}
		if upstreamURL != "" {
			if target, err := url.Parse(upstreamURL); err == nil {
				proxy := httputil.NewSingleHostReverseProxy(target)
				proxy.ModifyResponse = rewrite
				proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
					retryUpstreamAfterRestart(w, r, upstreamURLFn, upstreamURL, rewrite)
				}
				proxy.ServeHTTP(w, r)
				return
			}
		}
		// Fallback static / dev shell handler when no upstream server is running.
		serveLocalDevFallback(w, r, projectDir, publicDir, distDir, browserToken, devHost, strictCSP, stateSnapshot, isolation)
	})
}

// waitForUpstreamURL returns the first non-empty upstream address that fn reports
// before timeout or ctx ends, or "" if neither happens first.
func waitForUpstreamURL(ctx context.Context, fn func() string, timeout time.Duration) string {
	if fn == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(devUpstreamPollInterval)
	defer ticker.Stop()
	for {
		if next := fn(); next != "" {
			return next
		}
		select {
		case <-ctx.Done():
			return ""
		case <-ticker.C:
		}
	}
}

// retryUpstreamAfterRestart re-sends a request whose upstream connection failed,
// as happens when a restart stops the old process. It retries against the current
// upstream address until devUpstreamWaitTimeout passes or the request context ends,
// then answers 502.
func retryUpstreamAfterRestart(w http.ResponseWriter, r *http.Request, upstreamURLFn func() string, lastURL string, rewrite func(*http.Response) error) {
	ctx, cancel := context.WithTimeout(r.Context(), devUpstreamWaitTimeout)
	defer cancel()
	ticker := time.NewTicker(devUpstreamPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			http.Error(w, "upstream dev server restarting", http.StatusBadGateway)
			return
		case <-ticker.C:
		}
		curURL := lastURL
		if upstreamURLFn != nil {
			if next := upstreamURLFn(); next != "" {
				curURL = next
			}
		}
		if curURL == "" {
			continue
		}
		t2, err := url.Parse(curURL)
		if err != nil {
			continue
		}
		retryReq := r.Clone(ctx)
		retryReq.URL.Scheme = t2.Scheme
		retryReq.URL.Host = t2.Host
		retryReq.Host = t2.Host
		retryReq.RequestURI = ""
		resp, err := http.DefaultTransport.RoundTrip(retryReq)
		if err != nil {
			continue
		}
		defer resp.Body.Close()
		_ = rewrite(resp)
		copyHeaders(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}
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
		if dir == publicDir && !isDevPublicPath(relSlash) {
			_ = root.Close()
			continue
		}
		info, statErr := root.Stat(relSlash)
		if statErr == nil && !info.IsDir() {
			data, readErr := root.ReadFile(relSlash)
			_ = root.Close()
			if readErr == nil {
				if strings.HasSuffix(strings.ToLower(relSlash), ".html") {
					serveFallbackHTML(w, r, data, browserToken, devHost, strictCSP, stateSnapshot, isolation)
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
	serveFallbackHTML(w, r, buildDevFallbackHTML(projectDir, distDir), browserToken, devHost, strictCSP, stateSnapshot, isolation)
}

// serveFallbackHTML writes an HTML page served by the dev fallback. Each response
// gets a fresh style nonce. The client framework takes its nonce from an existing
// style[nonce] or script[nonce] element, so the page carries an empty
// <style data-fw-css> with that nonce, and the CSP allows exactly that nonce.
func serveFallbackHTML(w http.ResponseWriter, r *http.Request, page []byte, browserToken, devHost string, strictCSP, stateSnapshot bool, isolation string) {
	nonce, err := newCSPNonce()
	if err != nil {
		http.Error(w, "generate CSP nonce", http.StatusInternalServerError)
		return
	}
	body := injectDevMeta(page, browserToken, stateSnapshot)
	body = insertIntoHead(body, `<style data-fw-css nonce="`+html.EscapeString(nonce)+`"></style>`)
	applyDevFallbackCSPHeaders(w.Header(), devHost, strictCSP, nonce)
	applyDevIsolationHeaders(w.Header(), isolation)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// newCSPNonce returns 128 bits of crypto/rand entropy, base64 encoded.
func newCSPNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(b[:]), nil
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
// An empty browserToken means there is no dev session (the preview listener),
// so the HTML is returned unchanged.
func injectDevMeta(htmlBytes []byte, browserToken string, stateSnapshot bool) []byte {
	if browserToken == "" {
		return htmlBytes
	}
	snapVal := "0"
	if stateSnapshot {
		snapVal = "1"
	}
	metaTags := fmt.Sprintf(
		`<meta name="fw-dev" content="1"><meta name="fw-dev-session" content="%s"><meta name="fw-dev-state-snapshot" content="%s">`,
		browserToken,
		snapVal,
	)
	return insertIntoHead(htmlBytes, metaTags)
}

// insertIntoHead places tags just before </head>, else just after <head>, else at the start.
func insertIntoHead(htmlBytes []byte, tags string) []byte {
	lower := bytes.ToLower(htmlBytes)
	if idx := bytes.Index(lower, []byte("</head>")); idx >= 0 {
		return spliceAt(htmlBytes, idx, tags)
	}
	if idx := bytes.Index(lower, []byte("<head>")); idx >= 0 {
		return spliceAt(htmlBytes, idx+len("<head>"), tags)
	}
	return append([]byte(tags), htmlBytes...)
}

func spliceAt(htmlBytes []byte, pos int, tags string) []byte {
	out := make([]byte, 0, len(htmlBytes)+len(tags))
	out = append(out, htmlBytes[:pos]...)
	out = append(out, tags...)
	out = append(out, htmlBytes[pos:]...)
	return out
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

// applyDevCSPHeaders sets the dev CSP on responses proxied from the app server or
// served from dist. When a policy already exists, only connect-src is relaxed.
func applyDevCSPHeaders(h http.Header, devHost string, strictCSP bool) {
	applyDevCSPWithStyleNonce(h, devHost, strictCSP, "")
}

// applyDevFallbackCSPHeaders is applyDevCSPHeaders for HTML served by the dev
// fallback, whose style-src also allows the response's style nonce.
func applyDevFallbackCSPHeaders(h http.Header, devHost string, strictCSP bool, nonce string) {
	applyDevCSPWithStyleNonce(h, devHost, strictCSP, nonce)
}

// applyDevCSPWithStyleNonce builds the default dev policy. A non-empty styleNonce
// adds 'nonce-<styleNonce>' to style-src. Fallback responses never carry an
// upstream policy, so the nonce only reaches the built-in branch; a policy that
// already exists is relaxed for connect-src alone.
func applyDevCSPWithStyleNonce(h http.Header, devHost string, strictCSP bool, styleNonce string) {
	if !strictCSP && h.Get("Content-Security-Policy") == "" {
		return
	}
	connectExtra := "ws://127.0.0.1:* ws://localhost:*"
	if devHost != "" {
		connectExtra = fmt.Sprintf("'self' ws://%s http://%s ws://localhost:* ws://127.0.0.1:*", devHost, devHost)
	}
	existing := h.Get("Content-Security-Policy")
	if existing == "" {
		styleSrc := "'self'"
		if styleNonce != "" {
			styleSrc += " 'nonce-" + styleNonce + "'"
		}
		h.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src "+styleSrc+"; connect-src "+connectExtra+"; worker-src 'self'; object-src 'none'; base-uri 'self'")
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

// serveDevPublicFile serves an application public file (app.publicDir) for a GET
// or HEAD request, matching app.WithPublicFiles and the static export. It reports
// false without writing when the request is not a public file.
func serveDevPublicFile(w http.ResponseWriter, r *http.Request, projectDir, publicDir, isolation string) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if !isDevPublicPath(rel) {
		return false
	}
	absDir := resolveProjectDir(projectDir, publicDir)
	if absDir == "" {
		return false
	}
	root, err := os.OpenRoot(absDir)
	if err != nil {
		return false
	}
	defer root.Close()
	info, err := root.Stat(rel)
	if err != nil || info.IsDir() {
		return false
	}
	data, err := root.ReadFile(rel)
	if err != nil {
		return false
	}
	if ct := devAssetContentType(rel, data); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
	applyDevIsolationHeaders(w.Header(), isolation)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
	return true
}

// isDevPublicPath reports whether rel (slash-separated, no leading slash) may be
// served from app.publicDir. The rule mirrors app.WithPublicFiles and the
// export: the root document, the reserved /_fw/ namespace, hidden files and
// debug or symbol artifacts are never public.
func isDevPublicPath(rel string) bool {
	if rel == "" || rel == "." || rel == "index.html" || strings.HasPrefix(rel, "_fw/") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == ".." || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	lower := strings.ToLower(rel)
	for _, suffix := range []string{".map", ".sym", ".sym.json", ".debug.wasm"} {
		if strings.HasSuffix(lower, suffix) {
			return false
		}
	}
	return true
}
