//go:build !js || !wasm

package app

import (
	"io"
	"io/fs"
	"net/http"
	"strings"
)

// serveEncodedPublicFile serves a precompressed sibling (name.br, name.gz or
// name.zst, as chosen by negotiateEncoding) of a text public file. It reports
// false when no sibling applies, so the caller falls through to servePublicFile,
// which serves the identity file.
//
// The sibling carries the original file's headers: the same Content-Type,
// Cache-Control, Last-Modified and isolation headers, and an ETag with the
// coding suffix, so its validator never matches the identity copy. Range
// requests are not served from a sibling, because a range applies to the
// identity representation.
func serveEncodedPublicFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, p string, coi bool, coep COEPMode, cachePolicy func(string) string) bool {
	if fsys == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.Header.Get("Range") != "" {
		return false
	}
	if p == "/" || strings.HasPrefix(p, "/_fw/") {
		return false
	}
	rel, ok := cleanAssetRelPath(strings.TrimPrefix(p, "/"))
	if !ok || rel == "index.html" || isPublicFileExcluded(rel) {
		return false
	}
	ct := assetContentTypeByExt(rel)
	if !isCompressibleContentType(ct) {
		return false
	}
	enc, encPath := negotiateEncoding(strings.Join(r.Header.Values("Accept-Encoding"), ", "), fsys, rel)
	if enc == "" || encPath == rel {
		return false
	}

	orig, err := fsys.Open(rel)
	if err != nil {
		return false
	}
	defer orig.Close()
	info, err := orig.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	rs, ok := orig.(io.ReadSeeker)
	if !ok {
		return false
	}
	etag, err := publicFileETag(fsys, rel, info, rs)
	if err != nil {
		return false
	}

	sib, err := fsys.Open(encPath)
	if err != nil {
		return false
	}
	defer sib.Close()
	sibInfo, err := sib.Stat()
	if err != nil || sibInfo.IsDir() {
		return false
	}
	sibRS, ok := sib.(io.ReadSeeker)
	if !ok {
		return false
	}

	h := w.Header()
	applyAssetIsolationHeaders(h, coi, coep)
	h.Set("Content-Type", ct)
	h.Set("Content-Encoding", enc)
	h.Set("Cache-Control", publicCacheControl(cachePolicy, p))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", withCodingTag(`"`+etag+`"`, enc))
	if !info.ModTime().IsZero() {
		h.Set("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))
	}
	appendVaryHeader(h, "Accept-Encoding")
	// ServeContent answers If-None-Match and If-Modified-Since from the headers
	// above, and sizes the body from the sibling.
	http.ServeContent(w, r, rel, info.ModTime(), sibRS)
	return true
}
