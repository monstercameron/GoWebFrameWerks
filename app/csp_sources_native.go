//go:build !js || !wasm

package app

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// CSPSources lists sources to add to the default Content-Security-Policy. Each
// field names one directive. The sources are merged into the defaults and do
// not replace them, so the nonce, 'self' and the other default sources stay.
// Pass CSPSources to CSP for the whole app, or to CSPForPath for some paths.
//
// A directive that the defaults do not set falls back to default-src, as in the
// browser. So Img with "https:" yields img-src 'self' https:, which keeps the
// same-origin images that the fallback already allowed. Frame falls back to
// child-src, then default-src. A directive whose default is 'none' (object-src)
// drops the 'none' when a source is added, so Object: {"https://pdf.example"}
// yields object-src https://pdf.example and not a 'none' next to it.
//
// Each source is one token. It must not hold ';', ',', whitespace, a control
// character or a non-ASCII byte. CSP and CSPForPath panic with FW-APP-CSP-SOURCE
// for such a value, and Validate reports the same error without panicking.
type CSPSources struct {
	// Default lists sources for default-src, which every directive without its
	// own default falls back to.
	Default []string
	// Script lists sources for script-src. The nonce is added after 'self'.
	Script []string
	// Style lists sources for style-src. The nonce is added after 'self'.
	Style []string
	// Img lists sources for img-src.
	Img []string
	// Media lists sources for media-src.
	Media []string
	// Font lists sources for font-src.
	Font []string
	// Connect lists sources for connect-src.
	Connect []string
	// Frame lists sources for frame-src, for embedded players and frames.
	Frame []string
	// Object lists sources for object-src. Its default is 'none'.
	Object []string
	// Worker lists sources for worker-src.
	Worker []string
}

// cspSourceStep is one field of CSPSources, in the order it is merged.
type cspSourceStep struct {
	name    string
	sources []string
}

// steps lists the non-empty fields in merge order. default-src comes first, so
// the directives that fall back to it see the merged value.
func (s CSPSources) steps() []cspSourceStep {
	return []cspSourceStep{
		{"default-src", s.Default},
		{"script-src", s.Script},
		{"style-src", s.Style},
		{"img-src", s.Img},
		{"media-src", s.Media},
		{"font-src", s.Font},
		{"connect-src", s.Connect},
		{"frame-src", s.Frame},
		{"object-src", s.Object},
		{"worker-src", s.Worker},
	}
}

// Validate reports an FW-APP-CSP-SOURCE error for the first source that is empty
// or holds a byte that would let it escape its directive. It returns nil for a
// valid value.
func (s CSPSources) Validate() error {
	field, src, reason := s.firstProblem()
	if reason == "" {
		return nil
	}
	return errcode.New(errcode.AppCSPSource, cspSourceMessage(field, src, reason), nil)
}

// firstProblem returns the directive field, the source and the reason for the
// first invalid source, or an empty reason when all are valid.
func (s CSPSources) firstProblem() (field, src, reason string) {
	for _, st := range s.steps() {
		for _, v := range st.sources {
			if r := cspSourceProblem(v); r != "" {
				return st.name, v, r
			}
		}
	}
	return "", "", ""
}

func cspSourceMessage(field, src, reason string) string {
	return "app: " + field + " source " + strconv.Quote(src) + " " + reason
}

// cspSourceProblem returns why src cannot appear in a CSP directive, or "".
// Separators and whitespace are checked first, because they would let a value
// start a new directive.
func cspSourceProblem(src string) string {
	if src == "" {
		return "is empty"
	}
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == ';' || c == ',':
			return "contains a directive or list separator"
		case c <= 0x20:
			return "contains whitespace or a control character"
		case c >= 0x7f:
			return "is not ASCII"
		}
	}
	return ""
}

// CSP adds src to the Content-Security-Policy of every SSR page. It panics with
// FW-APP-CSP-SOURCE when a source is invalid, so a bad value fails at startup.
// Options are applied in order, and later ones add to earlier ones.
func CSP(src CSPSources) HandlerOption {
	mustValidCSPSources(src)
	return handlerOptFn(func(c *handlerConfig) {
		c.security.csp.app = append(c.security.csp.app, src)
	})
}

// CSPForPath adds src to the policy of SSR pages whose path is pathPrefix or
// starts with pathPrefix followed by "/". A prefix that ends in "/", such as
// "/blog/", matches every path under it. The router does not carry the policy,
// so this option is how a route gets its own sources. Every matching
// CSPForPath option is merged, in the order the options were given. The
// prefix must start with "/" and hold no whitespace or control characters,
// or the option panics with FW-APP-INVALID-CONFIG.
func CSPForPath(pathPrefix string, src CSPSources) HandlerOption {
	checkCSPPathPrefix(pathPrefix)
	mustValidCSPSources(src)
	return handlerOptFn(func(c *handlerConfig) {
		c.security.csp.routes = append(c.security.csp.routes, cspRoute{prefix: pathPrefix, src: src})
	})
}

func mustValidCSPSources(src CSPSources) {
	if field, v, reason := src.firstProblem(); reason != "" {
		panic(errcode.New(errcode.AppCSPSource, cspSourceMessage(field, v, reason), nil))
	}
}

func checkCSPPathPrefix(prefix string) {
	if !strings.HasPrefix(prefix, "/") {
		panic(errcode.New(errcode.AppInvalidConfig, "app: CSPForPath prefix "+strconv.Quote(prefix)+" must start with /", nil))
	}
	for i := 0; i < len(prefix); i++ {
		if c := prefix[i]; c <= 0x20 || c >= 0x7f {
			panic(errcode.New(errcode.AppInvalidConfig, "app: CSPForPath prefix "+strconv.Quote(prefix)+" holds whitespace, a control character or non-ASCII", nil))
		}
	}
}

// cspSettings records what the options asked for. The policy is compiled once
// in Handler, so a request does no option work.
type cspSettings struct {
	app    []CSPSources
	routes []cspRoute
}

type cspRoute struct {
	prefix string
	src    CSPSources
}

func (r cspRoute) matches(path string) bool {
	if strings.HasSuffix(r.prefix, "/") {
		return strings.HasPrefix(path, r.prefix)
	}
	return path == r.prefix || strings.HasPrefix(path, r.prefix+"/")
}

// compiledCSP holds the app-wide policy and the path overrides.
type compiledCSP struct {
	base   cspPolicy
	routes []cspRoute
}

// compile merges the app-wide sources into the defaults. Image previews add
// blob: to img-src here, so the policy is built in one pass.
func (s cspSettings) compile(imagePreviews bool) compiledCSP {
	p := defaultCSPPolicy()
	for _, src := range s.app {
		p = p.merge(src)
	}
	if imagePreviews {
		p = p.merge(CSPSources{Img: []string{"'self'", "blob:"}})
	}
	return compiledCSP{base: p, routes: s.routes}
}

// forPath returns the policy for a request path. Matching path options merge
// into a copy, and the base policy is returned as is when none match.
func (c compiledCSP) forPath(path string) cspPolicy {
	var p cspPolicy
	matched := false
	for _, r := range c.routes {
		if !r.matches(path) {
			continue
		}
		if !matched {
			p = c.base.clone()
			matched = true
		}
		p = p.merge(r.src)
	}
	if !matched {
		return c.base
	}
	return p
}

// cspDirective is one directive and its source list.
type cspDirective struct {
	name    string
	sources []string
}

// cspPolicy is an ordered list of directives. Its rendering order matches the
// order of the defaults, so the default header string does not change.
type cspPolicy []cspDirective

// defaultCSPPolicy is the strict policy every SSR page gets. Its sources are
// rendered without a nonce, which render inserts for script-src and style-src.
func defaultCSPPolicy() cspPolicy {
	return cspPolicy{
		{name: "default-src", sources: []string{"'self'"}},
		{name: "script-src", sources: []string{"'self'", "'wasm-unsafe-eval'"}},
		{name: "style-src", sources: []string{"'self'"}},
		{name: "worker-src", sources: []string{"'self'"}},
		{name: "object-src", sources: []string{"'none'"}},
		{name: "base-uri", sources: []string{"'none'"}},
		{name: "frame-ancestors", sources: []string{"'none'"}},
	}
}

func (p cspPolicy) clone() cspPolicy {
	out := make(cspPolicy, len(p))
	for i, d := range p {
		out[i] = cspDirective{name: d.name, sources: append([]string(nil), d.sources...)}
	}
	return out
}

func (p cspPolicy) index(name string) int {
	for i, d := range p {
		if d.name == name {
			return i
		}
	}
	return -1
}

// fallback returns the sources a directive that is not in p inherits. A frame
// falls back to child-src and then default-src. Other fetch directives fall back
// to default-src. It returns nil when nothing in the chain is set.
func (p cspPolicy) fallback(name string) []string {
	chain := []string{"default-src"}
	if name == "frame-src" {
		chain = []string{"child-src", "default-src"}
	}
	for _, n := range chain {
		if i := p.index(n); i >= 0 {
			return p[i].sources
		}
	}
	return nil
}

// merge returns a copy of p with the sources of src added. A directive that p
// lacks is created from its fallback, so it keeps the fallback's sources.
func (p cspPolicy) merge(src CSPSources) cspPolicy {
	out := p.clone()
	for _, st := range src.steps() {
		if len(st.sources) == 0 {
			continue
		}
		if i := out.index(st.name); i >= 0 {
			out[i].sources = mergeCSPSources(out[i].sources, st.sources)
			continue
		}
		out = append(out, cspDirective{name: st.name, sources: mergeCSPSources(out.fallback(st.name), st.sources)})
	}
	return out
}

// mergeCSPSources returns base followed by the sources of extra that base does
// not already hold. A base of 'none' is dropped, so it cannot sit next to a real
// source.
func mergeCSPSources(base, extra []string) []string {
	if len(base) == 1 && base[0] == "'none'" {
		base = nil
	}
	out := make([]string, 0, len(base)+len(extra))
	for _, list := range [2][]string{base, extra} {
		for _, s := range list {
			if !containsString(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// render returns the header value. With a non-empty nonce it is added as the
// first source after 'self' in script-src and style-src, which keeps the
// nonce-bearing form of the default header.
func (p cspPolicy) render(nonce string) string {
	var b strings.Builder
	for i, d := range p {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(d.name)
		for j, s := range d.sources {
			b.WriteByte(' ')
			b.WriteString(s)
			if j == 0 && nonce != "" && s != "'none'" && (d.name == "script-src" || d.name == "style-src") {
				b.WriteString(" 'nonce-")
				b.WriteString(nonce)
				b.WriteByte('\'')
			}
		}
	}
	return b.String()
}
