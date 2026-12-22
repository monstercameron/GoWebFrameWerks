//go:build !js || !wasm

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

func cleanAssetRelPath(relPath string) (string, bool) {
	if relPath == "" || strings.Contains(relPath, "..") || strings.ContainsRune(relPath, '\\') {
		return "", false
	}
	cleaned := path.Clean("/" + relPath)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" || strings.HasPrefix(cleaned, "..") {
		return "", false
	}
	return cleaned, true
}

func serveAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, relPath string) {
	serveAssetWithFallback(w, r, fsys, nil, relPath)
}

func serveAssetWithFallback(w http.ResponseWriter, r *http.Request, primary fs.FS, prev []fs.FS, relPath string) {
	cleaned, ok := cleanAssetRelPath(relPath)
	if !ok {
		http.NotFound(w, r)
		return
	}
	// Symbol and source maps stay on disk for fw symbolicate and the dev tools.
	// They map the client's internals, so no URL serves them.
	if isServedSymbolArtifact(cleaned) {
		http.NotFound(w, r)
		return
	}
	if serveAssetFromFS(w, r, primary, cleaned) {
		return
	}
	if isRetainedStaticAsset(cleaned) && serveAssetFromAnyFS(w, r, prev, cleaned) {
		return
	}
	http.NotFound(w, r)
}

// isServedSymbolArtifact reports whether an asset name is a source map or a symbol
// map, including its precompressed sidecars (.br, .gz, .zst).
func isServedSymbolArtifact(rel string) bool {
	lower := strings.ToLower(rel)
	for _, ext := range []string{".br", ".gz", ".zst"} {
		lower = strings.TrimSuffix(lower, ext)
	}
	return strings.HasSuffix(lower, ".map") ||
		strings.HasSuffix(lower, ".sym") ||
		strings.HasSuffix(lower, ".sym.json") ||
		strings.HasSuffix(lower, ".debug.wasm")
}

func serveAssetFromAnyFS(w http.ResponseWriter, r *http.Request, fsysList []fs.FS, cleaned string) bool {
	for _, fsys := range fsysList {
		if serveAssetFromFS(w, r, fsys, cleaned) {
			return true
		}
	}
	return false
}

func setAssetCommonHeaders(h http.Header, etag, ct, enc string) {
	h.Set("Vary", "Accept-Encoding")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", etag)
	h.Set("Content-Type", ct)
	if enc != "" {
		h.Set("Content-Encoding", enc)
	}
}

func serveAssetFromFS(w http.ResponseWriter, r *http.Request, fsys fs.FS, cleaned string) bool {
	if fsys == nil {
		return false
	}

	// Verify base file exists (or at least one precompressed variant).
	// Combine all Accept-Encoding header lines per RFC 9110 §5.3 so a later
	// header line (e.g. gzip;q=0) is never ignored.
	enc, filePath := negotiateEncoding(strings.Join(r.Header.Values("Accept-Encoding"), ", "), fsys, cleaned)
	if filePath == "" {
		return false
	}

	f, err := fsys.Open(filePath)
	if err != nil {
		return false
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}

	fsID, cacheable := fsIdentityKey(fsys)
	var cacheKey assetETagKey
	var hashHex string
	var cached bool
	if cacheable {
		cacheKey = assetETagKey{
			fsID:     fsID,
			filePath: filePath,
			size:     info.Size(),
			modTime:  info.ModTime().UnixNano(),
		}
		hashHex, cached = globalAssetETagCache.get(cacheKey)
	}

	ct := assetContentTypeByExt(cleaned)

	if rs, ok := f.(io.ReadSeeker); ok {
		if !cached {
			h := sha256.New()
			if _, err := io.Copy(h, f); err != nil {
				http.Error(w, "failed to read asset", http.StatusInternalServerError)
				return true
			}
			hashHex = hex.EncodeToString(h.Sum(nil)[:8])
			if cacheable {
				globalAssetETagCache.set(cacheKey, hashHex)
			}
			if _, err := rs.Seek(0, io.SeekStart); err != nil {
				http.Error(w, "failed to read asset", http.StatusInternalServerError)
				return true
			}
		}

		if ct == "" {
			var sniff [512]byte
			n, err := io.ReadFull(f, sniff[:])
			if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				http.Error(w, "failed to read asset", http.StatusInternalServerError)
				return true
			}
			ct = http.DetectContentType(sniff[:n])
			if _, err := rs.Seek(0, io.SeekStart); err != nil {
				http.Error(w, "failed to read asset", http.StatusInternalServerError)
				return true
			}
		}

		setAssetCommonHeaders(w.Header(), formatAssetETag(hashHex, enc), ct, enc)
		http.ServeContent(w, r, cleaned, info.ModTime(), rs)
		return true
	}

	if cached && ct != "" {
		etag := formatAssetETag(hashHex, enc)
		setAssetCommonHeaders(w.Header(), etag, ct, enc)
		if writeIfNoneMatchStatus(w, r, etag) {
			return true
		}
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return true
		}
	}

	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "failed to read asset", http.StatusInternalServerError)
		return true
	}
	if !cached {
		sum := sha256.Sum256(data)
		hashHex = hex.EncodeToString(sum[:8])
		if cacheable {
			globalAssetETagCache.set(cacheKey, hashHex)
		}
	}
	if ct == "" {
		ct = http.DetectContentType(data)
	}

	etag := formatAssetETag(hashHex, enc)
	setAssetCommonHeaders(w.Header(), etag, ct, enc)

	if writeIfNoneMatchStatus(w, r, etag) {
		return true
	}

	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
	return true
}

func assetContentTypeByExt(name string) string {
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
	}
	return mime.TypeByExtension(ext)
}

func assetContentType(name string, data []byte) string {
	if ct := assetContentTypeByExt(name); ct != "" {
		return ct
	}
	return http.DetectContentType(data)
}

// isPublicFileExcluded reports whether a public-directory path must never be
// served: hidden files and directories, and debug or symbol artifacts. The
// export (fw export) applies the same rule, so both delivery paths agree.
func isPublicFileExcluded(rel string) bool {
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	lower := strings.ToLower(rel)
	return strings.HasSuffix(lower, ".map") ||
		strings.HasSuffix(lower, ".sym") ||
		strings.HasSuffix(lower, ".sym.json") ||
		strings.HasSuffix(lower, ".debug.wasm")
}

// servePublicFile serves a GET or HEAD request for an application public file
// at its URL path, preserving relative paths so CSS url() references resolve.
// It reports false, without writing, when the request is not a public file, so
// the caller falls through to the application. The root document and the
// reserved /_fw/ namespace are never public. Public files revalidate on every
// request because they are not content-hashed.
func servePublicFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, p string, coiEnabled bool, coepMode COEPMode, cachePolicy func(path string) string) bool {
	if fsys == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return false
	}
	if p == "/" || strings.HasPrefix(p, "/_fw/") {
		return false
	}
	rel, ok := cleanAssetRelPath(strings.TrimPrefix(p, "/"))
	if !ok || rel == "index.html" || isPublicFileExcluded(rel) {
		return false
	}
	f, err := fsys.Open(rel)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}

	rs, ok := f.(io.ReadSeeker)
	if !ok {
		data, readErr := io.ReadAll(f)
		if readErr != nil {
			http.Error(w, "failed to read asset", http.StatusInternalServerError)
			return true
		}
		rs = bytes.NewReader(data)
	}
	ct := assetContentTypeByExt(rel)
	if ct == "" {
		var sniff [512]byte
		n, readErr := io.ReadFull(rs, sniff[:])
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			http.Error(w, "failed to read asset", http.StatusInternalServerError)
			return true
		}
		ct = http.DetectContentType(sniff[:n])
		if _, seekErr := rs.Seek(0, io.SeekStart); seekErr != nil {
			http.Error(w, "failed to read asset", http.StatusInternalServerError)
			return true
		}
	}

	etag, err := publicFileETag(fsys, rel, info, rs)
	if err != nil {
		http.Error(w, "failed to read asset", http.StatusInternalServerError)
		return true
	}
	applyAssetIsolationHeaders(w.Header(), coiEnabled, coepMode)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", publicCacheControl(cachePolicy, p))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+etag+`"`)
	if !info.ModTime().IsZero() {
		w.Header().Set("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))
	}
	// If-None-Match takes precedence over If-Modified-Since (RFC 9110 13.2.2), so
	// a matching tag answers 304 here, and anything else goes to ServeContent for
	// Range, If-Range and the If-Modified-Since check.
	if publicETagMatches(r.Header.Values("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	http.ServeContent(w, r, rel, info.ModTime(), rs)
	return true
}
