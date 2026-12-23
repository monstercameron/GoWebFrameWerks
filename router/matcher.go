package router

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type segKind uint8

const (
	segLiteral segKind = iota
	segSingle
	segMulti
	segExactEnd
)

type segment struct {
	kind segKind
	val  string // literal text for segLiteral; param name for segSingle/segMulti
}

type parsedPattern struct {
	raw      string
	segs     []segment
	hasMulti bool
}

type compiledRoute struct {
	pattern           parsedPattern
	page              PageFunc
	layouts           []LayoutFunc
	layoutIDs         []uint64
	guards            []GuardFunc
	keepAlive         bool
	revalidateOnQuery []string
}

type patternRel uint8

const (
	relDisjoint patternRel = iota
	relEquiv
	relMore
	relLess
	relConflict
)

func joinPrefix(base, sub string) string {
	b := trimTrailingSlashes(base)
	s := trimTrailingSlashes(sub)
	if s == "" || s == "/" {
		return b
	}
	if b == "" || b == "/" {
		return s
	}
	return b + s
}

func joinPattern(prefix, pattern string) string {
	if strings.ContainsAny(pattern, " \t") || pattern == "" || pattern[0] != '/' {
		panic(errcode.New(errcode.RouterConflict, "invalid route pattern (method/host prefixes not allowed): "+pattern, nil))
	}
	if prefix == "" || prefix == "/" {
		return pattern
	}
	if pattern == "/" {
		return prefix
	}
	if pattern == "/{$}" {
		return prefix
	}
	return trimTrailingSlashes(prefix) + pattern
}

func trimTrailingSlashes(s string) string {
	if s == "" || s == "/" {
		return s
	}
	for len(s) > 1 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

// normalizePath applies canonical path cleaning (collapsing repeated slashes,
// resolving "." and ".." segments), trailing-slash folding, and index.html
// normalization: "/dashboard/" -> "/dashboard", "/" stays "/", "" -> "/",
// "/index.html" -> "/", "/sub/index.html" -> "/sub" (case-insensitive).
func normalizePath(p string) string {
	if p == "" {
		return "/"
	}
	if p[0] != '/' {
		p = "/" + p
	}
	p = cleanAbsPath(p)
	const indexSeg = "/index.html"
	for len(p) >= len(indexSeg) && strings.EqualFold(p[len(p)-len(indexSeg):], indexSeg) {
		p = p[:len(p)-len(indexSeg)]
	}
	if p == "" {
		return "/"
	}
	return p
}

// cleanAbsPath is path.Clean for slash-rooted inputs: it collapses repeated
// slashes, drops "." segments, resolves ".." segments (never above the root)
// and removes any trailing slash. It exists so minimal Wasm bundles do not link
// the path package. The fast path returns p unchanged when it is already clean.
func cleanAbsPath(p string) string {
	// A single trailing slash is the common non-clean input; trimming it keeps
	// the zero-allocation fast path (the result is a substring of p).
	if len(p) > 1 && p[len(p)-1] == '/' {
		if t := p[:len(p)-1]; isCleanAbsPath(t) {
			return t
		}
	}
	if isCleanAbsPath(p) {
		return p
	}
	out := make([]byte, 0, len(p))
	out = append(out, '/')
	for i := 1; i < len(p); {
		j := i
		for j < len(p) && p[j] != '/' {
			j++
		}
		seg := p[i:j]
		i = j + 1
		switch seg {
		case "", ".":
		case "..":
			k := len(out) - 1
			for k > 0 && out[k] != '/' {
				k--
			}
			if k < 1 {
				k = 1
			}
			out = out[:k]
			if len(out) > 1 && out[len(out)-1] == '/' {
				out = out[:len(out)-1]
			}
		default:
			if len(out) > 1 {
				out = append(out, '/')
			}
			out = append(out, seg...)
		}
	}
	return string(out)
}

func isCleanAbsPath(p string) bool {
	if p == "/" {
		return true
	}
	if p == "" || p[0] != '/' || p[len(p)-1] == '/' {
		return false
	}
	for i := 1; i < len(p); {
		j := i
		for j < len(p) && p[j] != '/' {
			j++
		}
		switch p[i:j] {
		case "", ".", "..":
			return false
		}
		i = j + 1
	}
	return true
}

func parsePattern(raw string) parsedPattern {
	if raw == "" || raw[0] != '/' || strings.ContainsAny(raw, " \t\r\n") {
		panic(errcode.New(errcode.RouterConflict, "invalid route pattern: "+raw, nil))
	}
	if strings.Contains(raw, "//") {
		panic(errcode.New(errcode.RouterConflict, "empty path segment in route pattern: "+raw, nil))
	}
	if raw == "/{$}" {
		return parsedPattern{
			raw:  "/{$}",
			segs: []segment{{kind: segExactEnd}},
		}
	}
	if raw == "/" {
		return parsedPattern{
			raw:      "/",
			segs:     []segment{{kind: segMulti}},
			hasMulti: true,
		}
	}

	norm := trimTrailingSlashes(raw)
	if norm == "/" {
		return parsedPattern{
			raw:      "/",
			segs:     []segment{{kind: segMulti}},
			hasMulti: true,
		}
	}

	parts := strings.Split(norm[1:], "/")
	segs := make([]segment, 0, len(parts))
	seenParams := make(map[string]struct{})
	hasMulti := false

	for i, part := range parts {
		if part == "" {
			panic(errcode.New(errcode.RouterConflict, "empty path segment in route pattern: "+raw, nil))
		}
		isLast := i == len(parts)-1
		if part == "{$}" {
			if !isLast {
				panic(errcode.New(errcode.RouterConflict, "{$}"+" must be at the end of route pattern: "+raw, nil))
			}
			// /foo/{$} is canonically equivalent to /foo.
			if len(segs) == 0 {
				segs = append(segs, segment{kind: segExactEnd})
			}
			continue
		}

		openIdx := strings.IndexByte(part, '{')
		closeIdx := strings.IndexByte(part, '}')
		if openIdx >= 0 || closeIdx >= 0 {
			if openIdx != 0 || closeIdx != len(part)-1 {
				panic(errcode.New(errcode.RouterConflict, "wildcard must span entire segment in route pattern: "+raw, nil))
			}
			inner := part[1 : len(part)-1]
			if strings.ContainsAny(inner, "{}") {
				panic(errcode.New(errcode.RouterConflict, "nested braces in route pattern: "+raw, nil))
			}
			if strings.HasSuffix(inner, "...") {
				if !isLast {
					panic(errcode.New(errcode.RouterConflict, "multi-segment wildcard must be final segment: "+raw, nil))
				}
				name := inner[:len(inner)-3]
				if name == "" {
					panic(errcode.New(errcode.RouterConflict, "empty wildcard name in route pattern: "+raw, nil))
				}
				if _, dup := seenParams[name]; dup {
					panic(errcode.New(errcode.RouterConflict, "duplicate wildcard name "+name+" in route pattern: "+raw, nil))
				}
				seenParams[name] = struct{}{}
				segs = append(segs, segment{kind: segMulti, val: name})
				hasMulti = true
				continue
			}
			if inner == "" {
				panic(errcode.New(errcode.RouterConflict, "empty wildcard name in route pattern: "+raw, nil))
			}
			if _, dup := seenParams[inner]; dup {
				panic(errcode.New(errcode.RouterConflict, "duplicate wildcard name "+inner+" in route pattern: "+raw, nil))
			}
			seenParams[inner] = struct{}{}
			segs = append(segs, segment{kind: segSingle, val: inner})
			continue
		}

		if part == "." || part == ".." {
			panic(errcode.New(errcode.RouterConflict, "dot segment not allowed in route pattern: "+raw, nil))
		}
		segs = append(segs, segment{kind: segLiteral, val: unescapePathSegment(part)})
	}

	return parsedPattern{
		raw:      norm,
		segs:     segs,
		hasMulti: hasMulti,
	}
}

func (p parsedPattern) prefix() []segment {
	if len(p.segs) == 1 && p.segs[0].kind == segExactEnd {
		return nil
	}
	if p.hasMulti {
		return p.segs[:len(p.segs)-1]
	}
	return p.segs
}

func comparePatterns(a, b parsedPattern) patternRel {
	ap := a.prefix()
	bp := b.prefix()
	minLen := len(ap)
	if len(bp) < minLen {
		minLen = len(bp)
	}

	var aWins, bWins bool
	for i := 0; i < minLen; i++ {
		sa, sb := ap[i], bp[i]
		switch {
		case sa.kind == segLiteral && sb.kind == segLiteral:
			if sa.val != sb.val {
				return relDisjoint
			}
		case sa.kind == segLiteral && sb.kind == segSingle:
			aWins = true
		case sa.kind == segSingle && sb.kind == segLiteral:
			bWins = true
		}
	}

	switch {
	case len(ap) == len(bp):
		if a.hasMulti && !b.hasMulti {
			bWins = true
		} else if !a.hasMulti && b.hasMulti {
			aWins = true
		}
	case len(ap) > len(bp):
		if !b.hasMulti {
			return relDisjoint
		}
		aWins = true
	case len(bp) > len(ap):
		if !a.hasMulti {
			return relDisjoint
		}
		bWins = true
	}

	if aWins && bWins {
		return relConflict
	}
	if !aWins && !bWins {
		return relEquiv
	}
	if aWins {
		return relMore
	}
	return relLess
}

func patternsConflict(a, b parsedPattern) bool {
	rel := comparePatterns(a, b)
	return rel == relConflict || rel == relEquiv
}

func (p parsedPattern) match(pathSegs []string) (map[string]string, bool) {
	if len(p.segs) == 1 && p.segs[0].kind == segExactEnd {
		if len(pathSegs) == 0 {
			return nil, true
		}
		return nil, false
	}

	var params map[string]string
	for i, seg := range p.segs {
		switch seg.kind {
		case segMulti:
			if seg.val != "" {
				if params == nil {
					params = make(map[string]string, 1)
				}
				if i < len(pathSegs) {
					params[seg.val] = strings.Join(pathSegs[i:], "/")
				} else {
					params[seg.val] = ""
				}
			}
			return params, true
		case segSingle:
			if i >= len(pathSegs) {
				return nil, false
			}
			if params == nil {
				params = make(map[string]string, 2)
			}
			params[seg.val] = pathSegs[i]
		case segLiteral:
			if i >= len(pathSegs) || pathSegs[i] != seg.val {
				return nil, false
			}
		}
	}

	if len(pathSegs) != len(p.segs) {
		return nil, false
	}
	return params, true
}

func splitPathSegments(normPath string) []string {
	if normPath == "/" || normPath == "" {
		return nil
	}
	return strings.Split(normPath[1:], "/")
}

func (r *muxRoot) match(normPath string) (*compiledRoute, map[string]string) {
	if r == nil || len(r.routes) == 0 {
		return nil, nil
	}
	segs := splitPathSegments(normPath)
	if strings.IndexByte(normPath, '%') >= 0 {
		decoded := make([]string, len(segs))
		for i, s := range segs {
			decoded[i] = unescapePathSegment(s)
		}
		segs = decoded
	}
	var best *compiledRoute
	var bestParams map[string]string
	for _, candidate := range r.routes {
		params, ok := candidate.pattern.match(segs)
		if !ok {
			continue
		}
		if best == nil || comparePatterns(candidate.pattern, best.pattern) == relMore {
			best = candidate
			bestParams = params
		}
	}
	return best, bestParams
}
