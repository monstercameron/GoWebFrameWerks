//go:build !js || !wasm

package app

import (
	"io/fs"
	"math"
	"net/http"
	"strconv"
	"strings"
)

type encodingSpec struct {
	coding string
	ext    string
}

var preferredEncodings = []encodingSpec{
	{coding: "zstd", ext: ".zst"},
	{coding: "br", ext: ".br"},
	{coding: "gzip", ext: ".gz"},
}

// writeIfNoneMatchStatus evaluates RFC 9110 §13.1.2 If-None-Match across all
// header lines using weak comparison and '*' wildcard semantics (avoiding
// substring false positives and missed wildcards from strings.Contains).
func writeIfNoneMatchStatus(w http.ResponseWriter, r *http.Request, etag string) bool {
	if !ifNoneMatchMatches(r.Header.Values("If-None-Match"), etag) {
		return false
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		w.WriteHeader(http.StatusNotModified)
	} else {
		w.WriteHeader(http.StatusPreconditionFailed)
	}
	return true
}

func ifNoneMatchMatches(headers []string, etag string) bool {
	if len(headers) == 0 {
		return false
	}
	targetOpaque, targetOK := extractETagOpaque(etag)
	for _, raw := range headers {
		s := trimHTTPOWS(raw)
		if s == "" {
			continue
		}
		if s == "*" {
			return true
		}
		if !targetOK {
			continue
		}
		for len(s) > 0 {
			s = trimHTTPOWS(s)
			if s == "" {
				break
			}
			if s[0] == ',' {
				s = s[1:]
				continue
			}
			candOpaque, rest, ok := scanETagOpaque(s)
			if !ok {
				break
			}
			rest = trimHTTPOWS(rest)
			if rest != "" {
				if rest[0] != ',' {
					break
				}
				rest = rest[1:]
			}
			// RFC 9110 §13.1.2 mandates weak comparison: opaque-tags match
			// byte-for-byte regardless of optional W/ weak prefix.
			if candOpaque == targetOpaque {
				return true
			}
			s = rest
		}
	}
	return false
}

func trimHTTPOWS(s string) string {
	return strings.Trim(s, " \t")
}

func extractETagOpaque(etag string) (string, bool) {
	opaque, rest, ok := scanETagOpaque(trimHTTPOWS(etag))
	if !ok || trimHTTPOWS(rest) != "" {
		return "", false
	}
	return opaque, true
}

// scanETagOpaque scans one RFC 9110 §8.8.3 entity-tag ([ "W/" ] DQUOTE *etagc DQUOTE)
// from the start of s and returns its quoted opaque-tag and the remaining suffix.
func scanETagOpaque(s string) (opaque, rest string, ok bool) {
	start := 0
	if strings.HasPrefix(s, "W/") {
		start = 2
	}
	if len(s)-start < 2 || s[start] != '"' {
		return "", "", false
	}
	for i := start + 1; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			return s[start : i+1], s[i+1:], true
		}
		// RFC 9110 §8.8.3: etagc = %x21 / %x23-7E / obs-text (%x80-FF).
		if c != 0x21 && (c < 0x23 || c > 0x7e) && c < 0x80 {
			return "", "", false
		}
	}
	return "", "", false
}

func negotiateEncoding(acceptHeader string, fsys fs.FS, basePath string) (encoding string, filePath string) {
	// RFC 9110 §12.5.3: rank available representations by client q-value (breaking
	// ties with server preference zstd > br > gzip > identity) and honor q=0.
	qMap, wildcardQ, hasWildcard := parseAcceptEncoding(acceptHeader)

	var bestEnc, bestPath string
	var bestQ float64

	for _, spec := range preferredEncodings {
		var q float64
		if explicitQ, ok := qMap[spec.coding]; ok {
			q = explicitQ
		} else if hasWildcard {
			q = wildcardQ
		}
		if q <= 0 || q <= bestQ {
			continue
		}
		cand := basePath + spec.ext
		if info, err := fs.Stat(fsys, cand); err == nil && !info.IsDir() {
			bestEnc = spec.coding
			bestPath = cand
			bestQ = q
		}
	}

	// If the client explicitly gave identity a strictly higher q-value than the
	// best available compressed variant, prefer identity when the base file exists.
	if idQ, explicit := qMap["identity"]; explicit {
		if idQ > 0 && idQ > bestQ {
			if info, err := fs.Stat(fsys, basePath); err == nil && !info.IsDir() {
				return "", basePath
			}
		}
		if bestPath != "" {
			return bestEnc, bestPath
		}
		if idQ <= 0 {
			return "", ""
		}
		if info, err := fs.Stat(fsys, basePath); err == nil && !info.IsDir() {
			return "", basePath
		}
		return "", ""
	}

	if bestPath != "" {
		return bestEnc, bestPath
	}

	// Identity fallback unless explicitly rejected via *;q=0.
	if hasWildcard && wildcardQ <= 0 {
		return "", ""
	}
	if info, err := fs.Stat(fsys, basePath); err == nil && !info.IsDir() {
		return "", basePath
	}
	return "", ""
}

func parseAcceptEncoding(header string) (qMap map[string]float64, wildcardQ float64, hasWildcard bool) {
	if strings.TrimSpace(header) == "" {
		return make(map[string]float64), 0, false
	}
	return parseAcceptEncodingValues([]string{header})
}

func parseAcceptEncodingValues(values []string) (qMap map[string]float64, wildcardQ float64, hasWildcard bool) {
	qMap = make(map[string]float64)
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			fields := strings.Split(part, ";")
			coding := strings.ToLower(strings.TrimSpace(fields[0]))
			if coding == "" {
				continue
			}
			q := 1.0
			for _, param := range fields[1:] {
				k, v, ok := strings.Cut(param, "=")
				if !ok {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(k), "q") {
					if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
						if parsed > 1.0 {
							parsed = 1.0
						}
						q = parsed
					}
				}
			}
			if coding == "*" {
				hasWildcard = true
				wildcardQ = q
				continue
			}
			qMap[coding] = q
		}
	}
	return qMap, wildcardQ, hasWildcard
}
