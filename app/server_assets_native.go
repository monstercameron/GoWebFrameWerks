//go:build !js || !wasm

package app

import (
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
	if serveAssetFromFS(w, r, primary, cleaned) {
		return
	}
	if isRetainedStaticAsset(cleaned) && serveAssetFromAnyFS(w, r, prev, cleaned) {
		return
	}
	http.NotFound(w, r)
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
