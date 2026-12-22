//go:build !js || !wasm

package app

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"strings"
)

// defaultPublicCacheControl is the Cache-Control of a public file unless
// PublicCache says otherwise. It revalidates on every request, which is safe for
// files that change without a rename.
const defaultPublicCacheControl = "public, max-age=0, must-revalidate"

// publicCacheOption is the HandlerOption that PublicCache returns. Handler reads
// it from its option list, so the handler config is left unchanged.
type publicCacheOption struct {
	policy func(path string) string
}

func (publicCacheOption) handlerOption() {}

// PublicCache sets the Cache-Control of the files that WithPublicFiles serves.
// policy receives the request path, such as "/fonts/x.woff2", and returns the
// header value, or "" to keep the default. The default revalidates on every
// request, and a revalidation is a 304 with no body, because every public file
// carries an ETag of its content and, when the file system has modification
// times, a Last-Modified header.
//
// A long policy such as "public, max-age=604800, stale-while-revalidate=86400"
// suits files that change rarely. Only pick one when a changed file is reached
// under a new URL or can wait out the max-age. Without fingerprinted names, a
// browser keeps serving the old file for that long.
func PublicCache(policy func(path string) string) HandlerOption {
	return publicCacheOption{policy: policy}
}

// publicCachePolicyFor returns the policy from opts, or nil when PublicCache is
// not among them.
func publicCachePolicyFor(opts []HandlerOption) func(path string) string {
	var policy func(path string) string
	for _, o := range opts {
		if c, ok := o.(publicCacheOption); ok {
			policy = c.policy
		}
	}
	return policy
}

// publicCacheControl returns the Cache-Control for the request path p.
func publicCacheControl(policy func(path string) string, p string) string {
	if policy != nil {
		if v := policy(p); v != "" {
			return v
		}
	}
	return defaultPublicCacheControl
}

// publicFileETag returns the hex digest that names a public file's content. It
// is cached per file like the asset digests, so a steady file is hashed once.
func publicFileETag(fsys fs.FS, rel string, info fs.FileInfo, rs io.ReadSeeker) (string, error) {
	fsID, cacheable := fsIdentityKey(fsys)
	var key assetETagKey
	if cacheable {
		key = assetETagKey{fsID: fsID, filePath: rel, size: info.Size(), modTime: info.ModTime().UnixNano()}
		if hashHex, ok := globalAssetETagCache.get(key); ok {
			return hashHex, nil
		}
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, rs); err != nil {
		return "", err
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hashHex := hex.EncodeToString(h.Sum(nil)[:8])
	if cacheable {
		globalAssetETagCache.set(key, hashHex)
	}
	return hashHex, nil
}

// publicETagMatches reports whether an If-None-Match value names the content
// with the digest hashHex. A tag with a coding suffix ("hashHex-gzip") names the
// same decoded content, so it matches too. A weak tag matches, as If-None-Match
// uses weak comparison. "*" matches any current representation.
func publicETagMatches(values []string, hashHex string) bool {
	for _, v := range values {
		for _, tag := range strings.Split(v, ",") {
			tag = strings.TrimSpace(tag)
			if tag == "*" {
				return true
			}
			tag = strings.TrimPrefix(tag, "W/")
			if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' {
				continue
			}
			inner := tag[1 : len(tag)-1]
			if inner == hashHex || strings.HasPrefix(inner, hashHex+"-") {
				return true
			}
		}
	}
	return false
}

// withCodingTag gives a strong entity tag the content coding it is sent with, so
// the gzip and identity representations of one file never share a tag. A weak or
// malformed tag is returned unchanged.
func withCodingTag(etag, coding string) string {
	if len(etag) < 2 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		return etag
	}
	return etag[:len(etag)-1] + "-" + coding + `"`
}
