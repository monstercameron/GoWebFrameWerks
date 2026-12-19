//go:build !js || !wasm

package app

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

var cspNonceHeaderNames = [...]string{
	"Content-Security-Policy",
	"Content-Security-Policy-Report-Only",
}

func indexFoldNoncePrefix(s string) int {
	const prefixLen = 7 // len("'nonce-")
	for i := 0; i+prefixLen <= len(s); i++ {
		if s[i] == '\'' && equalFoldASCII(s[i+1:i+prefixLen], "nonce-") {
			return i
		}
	}
	return -1
}

// extractCSPNonces extracts unique non-empty nonce values from CSP headers.
func extractCSPNonces(h http.Header) []string {
	var nonces []string
	var seen map[string]struct{}
	for _, hdrName := range cspNonceHeaderNames {
		for _, raw := range h.Values(hdrName) {
			s := raw
			for len(s) > 0 {
				idx := indexFoldNoncePrefix(s)
				if idx < 0 {
					break
				}
				rest := s[idx+7:]
				end := strings.IndexByte(rest, '\'')
				if end < 0 {
					break
				}
				val := rest[:end]
				if val != "" {
					if seen == nil {
						seen = make(map[string]struct{}, 2)
					}
					if _, dup := seen[val]; !dup {
						seen[val] = struct{}{}
						nonces = append(nonces, val)
					}
				}
				s = rest[end+1:]
			}
		}
	}
	if len(nonces) > 1 {
		// Replace longer nonces first to prevent partial substring collisions.
		slices.SortFunc(nonces, func(a, b string) int {
			if len(a) != len(b) {
				return len(b) - len(a)
			}
			return strings.Compare(a, b)
		})
	}
	return nonces
}

func newCSPNoncePlaceholder(h http.Header, body []byte) string {
	var b [16]byte
	for {
		_, _ = rand.Read(b[:])
		ph := "__FW_CSP_NONCE_" + hex.EncodeToString(b[:]) + "__"
		if bytes.Contains(body, []byte(ph)) {
			continue
		}
		collided := false
		for _, hdrName := range cspNonceHeaderNames {
			for _, v := range h.Values(hdrName) {
				if strings.Contains(v, ph) {
					collided = true
					break
				}
			}
			if collided {
				break
			}
		}
		if !collided {
			return ph
		}
	}
}

func replaceCSPHeaderNonce(raw, orig, replacement string) string {
	var out strings.Builder
	s := raw
	for len(s) > 0 {
		idx := indexFoldNoncePrefix(s)
		if idx < 0 {
			if out.Len() == 0 {
				return raw
			}
			out.WriteString(s)
			return out.String()
		}
		rest := s[idx+7:]
		end := strings.IndexByte(rest, '\'')
		if end < 0 {
			if out.Len() == 0 {
				return raw
			}
			out.WriteString(s)
			return out.String()
		}
		val := rest[:end]
		if val == orig {
			out.WriteString(s[:idx+7])
			out.WriteString(replacement)
			out.WriteByte('\'')
		} else {
			out.WriteString(s[:idx+7+end+1])
		}
		s = rest[end+1:]
	}
	if out.Len() == 0 {
		return raw
	}
	return out.String()
}

// prepareCacheableCSPNonces strips per-request CSP nonces from cached headers
// and body, replacing each unique nonce with a high-entropy internal sentinel
// placeholder so every cache hit can mint a fresh cryptographic nonce.
// Returns ok=false if the response carries a CSP nonce alongside Content-Encoding
// (cannot safely rotate nonces inside precompressed bytes).
func prepareCacheableCSPNonces(header http.Header, body []byte) (placeholders []string, preparedBody []byte, ok bool) {
	nonces := extractCSPNonces(header)
	if len(nonces) == 0 {
		return nil, body, true
	}
	if hasNonEmptyHeaderValue(header, "Content-Encoding") {
		return nil, nil, false
	}

	// ETag computed over a previous nonce-bearing body would be stale after rotation.
	header.Del("ETag")

	outBody := body
	placeholders = make([]string, 0, len(nonces))
	for _, orig := range nonces {
		ph := newCSPNoncePlaceholder(header, outBody)
		for _, hdrName := range cspNonceHeaderNames {
			vals := header.Values(hdrName)
			if len(vals) == 0 {
				continue
			}
			updated := make([]string, len(vals))
			for i, v := range vals {
				updated[i] = replaceCSPHeaderNonce(v, orig, ph)
			}
			header[http.CanonicalHeaderKey(hdrName)] = updated
		}
		if len(outBody) > 0 {
			outBody = bytes.ReplaceAll(outBody, []byte(orig), []byte(ph))
		}
		placeholders = append(placeholders, ph)
	}
	return placeholders, outBody, true
}

// materializeCachedCSPNonces replaces every stored CSP nonce placeholder with a
// fresh cryptographically random 128-bit nonce in both headers and body copy.
func materializeCachedCSPNonces(header http.Header, body []byte, hasBody bool, placeholders []string) (http.Header, []byte) {
	if len(placeholders) == 0 {
		return header, body
	}
	outHeader := header.Clone()
	outBody := body
	for _, ph := range placeholders {
		fresh := defaultCSPNonce(nil)
		for _, hdrName := range cspNonceHeaderNames {
			vals := outHeader.Values(hdrName)
			if len(vals) == 0 {
				continue
			}
			updated := make([]string, len(vals))
			for i, v := range vals {
				updated[i] = strings.ReplaceAll(v, ph, fresh)
			}
			outHeader[http.CanonicalHeaderKey(hdrName)] = updated
		}
		if len(outBody) > 0 {
			outBody = bytes.ReplaceAll(outBody, []byte(ph), []byte(fresh))
		}
	}
	if outHeader.Get("Content-Length") != "" {
		if hasBody {
			outHeader.Set("Content-Length", strconv.Itoa(len(outBody)))
		} else {
			outHeader.Del("Content-Length")
		}
	}
	return outHeader, outBody
}

// routeCacheRequestIDSentinel stands in for the stored request's correlation id
// inside cached bodies, so each HIT or STALE response can carry its own id.
const routeCacheRequestIDSentinel = "__fw_cache_request_id__"

// stripCacheableRequestID removes the correlation id of the request that produced
// a response before it is cached: the X-FW-Request-ID header is dropped and the
// fw-request-id meta content is replaced with a sentinel. Only the exact meta
// tag is rewritten, so short ids cannot match unrelated body text.
func stripCacheableRequestID(header http.Header, body []byte) []byte {
	id := header.Get(HeaderFWRequestID)
	header.Del(HeaderFWRequestID)
	if id == "" {
		return body
	}
	from := []byte(`<meta name="fw-request-id" content="` + id + `">`)
	to := []byte(`<meta name="fw-request-id" content="` + routeCacheRequestIDSentinel + `">`)
	out := bytes.ReplaceAll(body, from, to)
	if header.Get("Content-Length") != "" {
		header.Set("Content-Length", strconv.Itoa(len(out)))
	}
	return out
}

// materializeRouteCacheEntry returns the headers and body to replay for a cached
// entry. Each replay carries the id of the current request (or a fresh one when
// the client sent none) instead of the id of the request that filled the cache.
func materializeRouteCacheEntry(r *http.Request, entry *routeCacheEntry) (http.Header, []byte) {
	hdr, body := materializeCachedCSPNonces(entry.header, entry.body, entry.hasBody, entry.noncePlaceholders)
	reqID := resolveRequestID(r)
	hdr = hdr.Clone()
	hdr.Set(HeaderFWRequestID, reqID)
	if entry.hasBody {
		from := []byte(`<meta name="fw-request-id" content="` + routeCacheRequestIDSentinel + `">`)
		to := []byte(`<meta name="fw-request-id" content="` + reqID + `">`)
		body = bytes.ReplaceAll(body, from, to)
		if hdr.Get("Content-Length") != "" {
			hdr.Set("Content-Length", strconv.Itoa(len(body)))
		}
	}
	return hdr, body
}
