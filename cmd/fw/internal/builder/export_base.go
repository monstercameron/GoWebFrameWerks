package builder

import (
	"fmt"
	"strings"
)

// normalizeBasePath validates an export base path and returns it with a leading
// and trailing slash. Only unreserved path characters are accepted, so the value
// can be written into HTML attributes and the 404 redirect script unescaped.
func normalizeBasePath(raw string) (string, error) {
	if raw == "" || raw == "/" {
		return "/", nil
	}
	if !strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("export base path %q must start with /", raw)
	}
	if !strings.HasSuffix(raw, "/") {
		raw += "/"
	}
	for _, r := range raw {
		if isBasePathRune(r) {
			continue
		}
		return "", fmt.Errorf("export base path %q contains %q; use only letters, digits and -._~/", raw, r)
	}
	if strings.Contains(raw, "..") || strings.Contains(raw, "//") {
		return "", fmt.Errorf("export base path %q must not contain \"..\" or \"//\"", raw)
	}
	return raw, nil
}

func isBasePathRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	case r == '/', r == '-', r == '.', r == '_', r == '~':
		return true
	}
	return false
}

// github404HTML renders the 404.html that GitHub Pages serves for unknown paths.
// It returns to the export's base path rather than the domain root, and keeps
// the requested path as a hash route so hash-mode apps can resolve it. basePath
// must come from normalizeBasePath.
func github404HTML(basePath string) []byte {
	return []byte(`<!doctype html><html><head><meta charset="utf-8"><title>Redirecting</title></head><body><script>(function(){var b="` +
		basePath + `";var p=location.pathname;var r=p.indexOf(b)===0?p.slice(b.length):"";location.replace(b+(r?"#/"+r:"")+location.search);})();</script></body></html>
`)
}
