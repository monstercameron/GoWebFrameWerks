//go:build !js || !wasm

package app

import (
	"crypto/sha256"
	"encoding/hex"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

func (c *RouteCache) deriveKey(r *http.Request) string {
	if r == nil {
		return ""
	}
	if c.keyFunc != nil {
		return c.keyFunc(r)
	}
	cookies := r.Header.Values("Cookie")
	auths := r.Header.Values("Authorization")
	hasAuth := len(cookies) > 0 || len(auths) > 0
	if !c.allowAuthenticated && hasAuth {
		return ""
	}
	// Scope the default cache key by normalized Host, canonical URI, and a
	// SHA-256 digest of Cookie/Authorization when AllowAuthenticated is enabled
	// so distinct users, anonymous callers, and hosts never share cached HTML.
	var b strings.Builder
	writeFramedCacheKeyPart(&b, strings.ToLower(r.Host))
	writeFramedCacheKeyPart(&b, canonicalRouteURI(r))
	if hasAuth {
		b.WriteString("auth:")
		b.WriteString(hashAuthHeaders(cookies, auths))
	} else {
		b.WriteString("anon")
	}
	return b.String()
}

func hashAuthHeaders(cookies, auths []string) string {
	h := sha256.New()
	writeHashedSlice(h, "cookie", cookies)
	writeHashedSlice(h, "auth", auths)
	return hex.EncodeToString(h.Sum(nil))
}

func writeHashedSlice(h interface{ Write([]byte) (int, error) }, label string, vals []string) {
	_, _ = h.Write([]byte(label))
	_, _ = h.Write([]byte("="))
	_, _ = h.Write([]byte(strconv.Itoa(len(vals))))
	_, _ = h.Write([]byte(":"))
	for _, v := range vals {
		_, _ = h.Write([]byte(strconv.Itoa(len(v))))
		_, _ = h.Write([]byte(":"))
		_, _ = h.Write([]byte(v))
		_, _ = h.Write([]byte(";"))
	}
	_, _ = h.Write([]byte("|"))
}

func captureVarySnapshot(respHeader, reqHeader http.Header) []varyHeaderSnapshot {
	fields, _ := parseVaryHeaders(respHeader)
	if len(fields) == 0 {
		return nil
	}
	snap := make([]varyHeaderSnapshot, len(fields))
	for i, name := range fields {
		vals, present := reqHeader[name]
		var cp []string
		if len(vals) > 0 {
			cp = make([]string, len(vals))
			copy(cp, vals)
		}
		snap[i] = varyHeaderSnapshot{
			name:    name,
			present: present,
			values:  cp,
		}
	}
	return snap
}

func matchesVarySnapshot(snapshot []varyHeaderSnapshot, reqHeader http.Header) bool {
	for _, vh := range snapshot {
		vals, present := reqHeader[vh.name]
		if present != vh.present || !slices.Equal(vals, vh.values) {
			return false
		}
	}
	return true
}

func canonicalRoutePath(r *http.Request) string {
	if r == nil || r.URL == nil || r.URL.Path == "" {
		return "/"
	}
	return r.URL.Path
}

func canonicalRouteURI(r *http.Request) string {
	path := canonicalRoutePath(r)
	if r == nil || r.URL == nil || r.URL.RawQuery == "" {
		return path
	}
	// Parse explicitly instead of r.URL.Query() so malformed queries (such as
	// /?%zz=1 or semicolon separators) preserve RawQuery and never collapse onto
	// the clean path or a different valid query's cache key.
	vals, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return path + "?" + r.URL.RawQuery
	}
	// url.Values.Encode sorts query parameter keys lexicographically.
	encoded := vals.Encode()
	if encoded == "" {
		return path + "?" + r.URL.RawQuery
	}
	return path + "?" + encoded
}

func isCacheableHTMLResponse(h http.Header, body []byte) bool {
	ct := h.Get("Content-Type")
	if ct == "" {
		if len(body) == 0 {
			return false
		}
		ct = http.DetectContentType(body)
		h.Set("Content-Type", ct)
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mediaType = strings.TrimSpace(strings.Split(ct, ";")[0])
	}
	return strings.EqualFold(mediaType, "text/html") || strings.EqualFold(mediaType, "application/xhtml+xml")
}

func writeRouteCacheResponse(w http.ResponseWriter, isHead bool, header http.Header, body []byte, cacheStatus string) {
	dst := w.Header()
	for k, vals := range header {
		cp := make([]string, len(vals))
		copy(cp, vals)
		dst[k] = cp
	}
	dst.Set(headerFWCache, cacheStatus)
	w.WriteHeader(http.StatusOK)
	if !isHead && len(body) > 0 {
		_, _ = w.Write(body)
	}
}
