package devserver

import (
	"bytes"
	"compress/gzip"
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

	"github.com/andybalholm/brotli"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// devUpstreamWaitTimeout bounds how long a request waits for a managed upstream
// that is starting or restarting. It covers a normal server start (the readiness
// wait is upstreamReadyTimeout) before the request fails with 502.
const devUpstreamWaitTimeout = 3 * time.Second

// devUpstreamPollInterval is how often a waiting request re-reads the upstream address.
const devUpstreamPollInterval = 50 * time.Millisecond

// buildStatusFunc reports the dev build state and its failure message, for the
// page the fallback serves before the app server exists.
type buildStatusFunc func() (state, message string)

func newAppProxyHandler(upstreamURLFn func() string, upstreamStartingFn func() bool, projectDir, publicDir, distDir, browserToken, devHost string, strictCSP, stateSnapshot bool, isolation string, status ...buildStatusFunc) http.Handler {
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
			if isDevDocumentRequest(r) {
				// Ask for identity so the app's HTML normally arrives decoded. An
				// upstream that compresses anyway is still handled by rewrite.
				r.Header.Set("Accept-Encoding", "identity")
			}
			if target, err := url.Parse(upstreamURL); err == nil {
				proxy := httputil.NewSingleHostReverseProxy(target)
				proxy.ModifyResponse = rewrite
				proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
					retryUpstreamAfterRestart(w, r, upstreamURLFn, upstreamURL, rewrite)
				}
				// An HTTP/1 server closes the request body once the response starts. An app
				// that answers before the proxy has passed the body on would then lose its
				// connection, and a new stream would fail. HTTP/2 needs no such call.
				_ = http.NewResponseController(w).EnableFullDuplex()
				proxy.ServeHTTP(w, r)
				return
			}
		}
		// Fallback static / dev shell handler when no upstream server is running.
		serveLocalDevFallback(w, r, projectDir, publicDir, distDir, browserToken, devHost, strictCSP, stateSnapshot, isolation, status...)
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

func serveLocalDevFallback(w http.ResponseWriter, r *http.Request, projectDir, publicDir, distDir, browserToken, devHost string, strictCSP, stateSnapshot bool, isolation string, status ...buildStatusFunc) {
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
					serveFallbackHTML(w, r, http.StatusOK, data, browserToken, devHost, strictCSP, stateSnapshot, isolation)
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
	state, message := "", ""
	if len(status) > 0 && status[0] != nil {
		state, message = status[0]()
	}
	if _, built := readDevManifest(projectDir, distDir); !built || state == "error" {
		// Without a dev build the shell's scripts would 404, and after a failure
		// they can be those of an earlier run. Say what is happening instead; the
		// page loads the app once the build is ready.
		code := http.StatusOK
		if state == "error" {
			code = http.StatusInternalServerError
		}
		serveFallbackHTML(w, r, code, buildDevStatusHTML(state, message), browserToken, devHost, strictCSP, stateSnapshot, isolation)
		return
	}
	serveFallbackHTML(w, r, http.StatusOK, buildDevFallbackHTML(projectDir, distDir), browserToken, devHost, strictCSP, stateSnapshot, isolation)
}

// serveFallbackHTML writes an HTML page served by the dev fallback, with status code. Each response
// gets a fresh style nonce. The client framework takes its nonce from an existing
// style[nonce] or script[nonce] element, so the page carries an empty
// <style data-fw-css> with that nonce, and the CSP allows exactly that nonce.
func serveFallbackHTML(w http.ResponseWriter, r *http.Request, code int, page []byte, browserToken, devHost string, strictCSP, stateSnapshot bool, isolation string) {
	nonce, err := newCSPNonce()
	if err != nil {
		http.Error(w, "generate CSP nonce", http.StatusInternalServerError)
		return
	}
	if browserToken == "" {
		// The preview listener does not serve the dev client.
		page = bytes.Replace(page, []byte(devClientScript), nil, 1)
	}
	body := injectDevMeta(page, browserToken, stateSnapshot)
	body = insertIntoHead(body, `<style data-fw-css nonce="`+html.EscapeString(nonce)+`"></style>`)
	applyDevFallbackCSPHeaders(w.Header(), devHost, strictCSP, nonce)
	applyDevIsolationHeaders(w.Header(), isolation)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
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
%s</body>
</html>
`, headExtra.String(), html.EscapeString(wasmExec), html.EscapeString(loader), devClientScript))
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

// rewriteDevHTMLResponse adds the dev meta tags to an upstream HTML document and
// the dev CSP. It streams: the body is wrapped, not read whole, so a streamed
// document keeps flowing. An upstream document that is compressed is decoded
// first (gzip and br, the codings the dev proxy can read); a coding it cannot
// read is passed through untouched rather than injected into. Responses that
// have no whole document (204, 304, 206 and HEAD) are never given a body.
func rewriteDevHTMLResponse(resp *http.Response, browserToken, devHost string, strictCSP, stateSnapshot bool, isolation string) error {
	// Isolation headers apply to every upstream response, not only HTML: a
	// worker script must carry COEP itself to load under require-corp.
	applyDevIsolationHeaders(resp.Header, isolation)
	if !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return nil
	}
	applyDevCSPHeaders(resp.Header, devHost, strictCSP)
	if browserToken == "" || !devHTMLCanInject(resp) {
		return nil
	}
	coding, ok := devHTMLCoding(resp.Header.Get("Content-Encoding"))
	if !ok {
		return nil
	}
	headOnly := resp.Request != nil && resp.Request.Method == http.MethodHead
	var src io.Reader = resp.Body
	if !headOnly {
		switch coding {
		case "gzip":
			zr, err := gzip.NewReader(resp.Body)
			if err != nil {
				devHTMLBadGateway(resp, "dev proxy: upstream document has an invalid gzip header\n")
				return nil
			}
			src = zr
		case "br":
			src = brotli.NewReader(resp.Body)
		}
	}
	// The body is about to change, so the length and any strong validator no
	// longer describe it. A Vary entry keeps shared caches from mixing encodings.
	resp.Header.Del("Content-Length")
	resp.Header.Del("ETag")
	resp.ContentLength = -1
	addVaryAcceptEncoding(resp.Header)
	if coding != "" {
		resp.Header.Del("Content-Encoding")
	}
	if !headOnly {
		resp.Body = newDevHTMLInjector(src, resp.Body, devMetaTags(browserToken, stateSnapshot))
	}
	return nil
}

// devHTMLBadGateway replaces resp with a 502 that carries msg. It answers the
// client directly instead of returning an error, because an error from
// ModifyResponse sends the request down the retry path for a dropped upstream.
func devHTMLBadGateway(resp *http.Response, msg string) {
	_ = resp.Body.Close()
	resp.StatusCode = http.StatusBadGateway
	resp.Status = "502 Bad Gateway"
	resp.Header = http.Header{}
	resp.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp.Header.Set("X-Content-Type-Options", "nosniff")
	resp.Header.Set("Content-Length", strconv.Itoa(len(msg)))
	resp.ContentLength = int64(len(msg))
	resp.Body = io.NopCloser(strings.NewReader(msg))
}

// isDevDocumentRequest reports whether r asks for an HTML page, the requests the
// dev proxy rewrites.
func isDevDocumentRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return r.Header.Get("Sec-Fetch-Dest") == "document" || strings.Contains(r.Header.Get("Accept"), "text/html")
}

// devHTMLCanInject reports whether resp can carry an injected body. A 1xx,
// 204 or 304 response has none, and a 206 is a byte range of the document that
// an inserted tag would shift.
func devHTMLCanInject(resp *http.Response) bool {
	switch {
	case resp.StatusCode < 200, resp.StatusCode == http.StatusNoContent,
		resp.StatusCode == http.StatusNotModified, resp.StatusCode == http.StatusPartialContent:
		return false
	}
	return true
}

// devHTMLCoding maps a Content-Encoding value to the coding the dev proxy can
// decode: "" for identity, "gzip" or "br". Any other value, including a stacked
// list, reports false.
func devHTMLCoding(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "identity":
		return "", true
	case "gzip", "x-gzip":
		return "gzip", true
	case "br":
		return "br", true
	}
	return "", false
}

// addVaryAcceptEncoding appends Accept-Encoding to Vary unless it is already there.
func addVaryAcceptEncoding(h http.Header) {
	vary := strings.Join(h.Values("Vary"), ",")
	for _, tok := range strings.Split(vary, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "*" || strings.EqualFold(tok, "Accept-Encoding") {
			return
		}
	}
	if strings.TrimSpace(vary) == "" {
		h.Set("Vary", "Accept-Encoding")
		return
	}
	h.Set("Vary", strings.TrimSpace(vary)+", Accept-Encoding")
}

// devHTMLHoldLimit bounds how much of a document is held while looking for the
// insertion point. Past it the tags go after <head> (or at the start) and the
// rest streams.
const devHTMLHoldLimit = 256 << 10

// devHTMLChunkSize is the read size used while holding a document's head.
const devHTMLChunkSize = 32 << 10

// devHTMLInjector streams an HTML body with the dev meta tags inserted before
// the first </head>. Bytes before that point are held, since they cannot be
// emitted until the insertion point is known; the rest is passed through as it
// arrives, so streamed HTML keeps streaming. The insertion point matches
// insertIntoHead, including its fallbacks.
type devHTMLInjector struct {
	src   io.Reader
	close io.Closer
	tags  string
	tmp   []byte
	held  []byte // read but not yet ready to send
	ready []byte // rewritten bytes waiting to be returned
	done  bool   // the insertion point is known and tags are placed
	err   error  // the error from src, returned once ready is drained
}

func newDevHTMLInjector(src io.Reader, closer io.Closer, tags string) *devHTMLInjector {
	return &devHTMLInjector{src: src, close: closer, tags: tags, tmp: make([]byte, devHTMLChunkSize)}
}

// Read implements io.Reader.
func (in *devHTMLInjector) Read(p []byte) (int, error) {
	if !in.done {
		in.fill()
	}
	if len(in.ready) > 0 {
		n := copy(p, in.ready)
		in.ready = in.ready[n:]
		return n, nil
	}
	if in.err != nil {
		return 0, in.err
	}
	return in.src.Read(p)
}

// fill reads until the insertion point is known, the hold limit is reached, or
// src fails.
func (in *devHTMLInjector) fill() {
	for !in.done {
		n, err := in.src.Read(in.tmp)
		// Only the bytes that could start a match not yet seen need rescanning.
		from := max(0, len(in.held)-len("</head>")+1)
		in.held = append(in.held, in.tmp[:n]...)
		if idx := indexFoldASCIIFrom(in.held, "</head>", from); idx >= 0 {
			in.ready = spliceAt(in.held, idx, in.tags)
			in.finish()
		} else if err != nil || len(in.held) > devHTMLHoldLimit {
			in.ready = insertIntoHead(in.held, in.tags)
			in.finish()
		}
		if err != nil {
			in.err = err
		}
	}
}

func (in *devHTMLInjector) finish() {
	in.held = nil
	in.done = true
}

// Close closes the upstream body.
func (in *devHTMLInjector) Close() error {
	return in.close.Close()
}

// devMetaTags returns the dev meta tags for a session, or "" when there is none.
func devMetaTags(browserToken string, stateSnapshot bool) string {
	snapVal := "0"
	if stateSnapshot {
		snapVal = "1"
	}
	return fmt.Sprintf(
		`<meta name="fw-dev" content="1"><meta name="fw-dev-session" content="%s"><meta name="fw-dev-state-snapshot" content="%s">`,
		browserToken,
		snapVal,
	)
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
	return insertIntoHead(htmlBytes, devMetaTags(browserToken, stateSnapshot))
}

// insertIntoHead places tags just before </head>, else just after <head>, else at the start.
func insertIntoHead(htmlBytes []byte, tags string) []byte {
	if idx := indexFoldASCII(htmlBytes, "</head>"); idx >= 0 {
		return spliceAt(htmlBytes, idx, tags)
	}
	if idx := indexFoldASCII(htmlBytes, "<head>"); idx >= 0 {
		return spliceAt(htmlBytes, idx+len("<head>"), tags)
	}
	return append([]byte(tags), htmlBytes...)
}

// indexFoldASCII returns the index of the first occurrence of pat in b, with
// ASCII letters compared case-insensitively, or -1. pat must be lowercase.
func indexFoldASCII(b []byte, pat string) int {
	return indexFoldASCIIFrom(b, pat, 0)
}

// indexFoldASCIIFrom is indexFoldASCII for matches starting at or after from.
// bytes.ToLower is not used because it can change the byte length of some
// non-ASCII text, which would move the index.
func indexFoldASCIIFrom(b []byte, pat string, from int) int {
	for i := from; i+len(pat) <= len(b); i++ {
		j := 0
		for j < len(pat) {
			c := b[i+j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != pat[j] {
				break
			}
			j++
		}
		if j == len(pat) {
			return i
		}
	}
	return -1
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
