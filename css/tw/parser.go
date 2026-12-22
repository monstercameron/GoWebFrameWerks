package tw

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	maxClassCacheEntries    = 4096
	maxCachedClassLen       = 512
	maxDroppedTokenWarnings = 256

	twTransformValue    = "translate(var(--tw-translate-x,0),var(--tw-translate-y,0)) rotate(var(--tw-rotate,0)) skewX(var(--tw-skew-x,0)) skewY(var(--tw-skew-y,0)) scaleX(var(--tw-scale-x,1)) scaleY(var(--tw-scale-y,1))"
	twTransformGPUValue = "translate3d(var(--tw-translate-x,0),var(--tw-translate-y,0),0) rotate(var(--tw-rotate,0)) skewX(var(--tw-skew-x,0)) skewY(var(--tw-skew-y,0)) scaleX(var(--tw-scale-x,1)) scaleY(var(--tw-scale-y,1))"
)

// Cache holds the compiled-class cache and the dropped-token warning state for
// one scope, such as an application or a render tree. Two Caches never share
// entries or warnings. A Cache is
// safe for concurrent use. The zero value is ready to use; a nil *Cache is also
// valid and compiles without caching.
type Cache struct {
	classes      sync.Map // map[string]css.Sheet
	classCount   atomic.Int64
	dropped      sync.Map // map[string]struct{}
	droppedCount atomic.Int64
	// warn receives one message per distinct dropped token. Nil selects the
	// platform console.
	warn func(msg string)
}

// NewCache returns an empty Cache. Hold one per application or render scope and
// call its Class and ClassWhen methods so repeated class lists compile once.
func NewCache() *Cache { return &Cache{} }

// Parse converts a whitespace-separated Tailwind utility class string into
// strict-CSP css.Rule values.
//
// Stacked responsive and state variants are supported (e.g.
// "dark:md:hover:bg-blue-600/80"). Unknown tokens, invalid values, or CSS
// injection payloads (';', '{', '}', 'url(', 'expression(', '</style', etc.)
// return a descriptive error.
func Parse(classList string) ([]css.Rule, error) {
	tokens := strings.Fields(classList)
	if len(tokens) == 0 {
		return nil, nil
	}
	rules := make([]css.Rule, 0, len(tokens))
	for _, tok := range tokens {
		r, err := parseToken(tok)
		if err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	return rules, nil
}

// ValidateClassList validates every whitespace-separated token in classList
// and returns all offending tokens that fail parsing or CSS safety checks.
// Returns nil when every token is valid.
func ValidateClassList(classList string) []string {
	tokens := strings.Fields(classList)
	var bad []string
	for _, tok := range tokens {
		if _, err := parseToken(tok); err != nil {
			bad = append(bad, tok)
		}
	}
	return bad
}

// defaultCache backs the package-level Class and ClassWhen. It holds only
// immutable compiled sheets and once-per-token warning markers, both bounded, so
// it is a cache of pure output rather than runtime state: every caller gets the
// same value for the same input regardless of render or application scope (the
// same reasoning as the web/intl formatter cache). Use NewCache for an isolated
// scope.
var defaultCache Cache

// Class parses a Tailwind utility class list and compiles it into a cached,
// content-hashed css.Sheet backed by css.Style. Because css.Sheet implements
// both h.Item (view.StyleItem) and css.Rule, tw.Class(...) can be passed
// directly to any h.* element builder OR composed inside css.Style(...),
// css.When(...), css.Hover(...), tw.Md(...), etc.
//
// Results are cached by class string in a bounded package cache; lists longer
// than maxCachedClassLen bypass it. In development builds (!production),
// invalid or unknown tokens panic with a descriptive error. In production builds
// (-tags production), invalid or unknown tokens are skipped and logged once per
// unique token (bounded).
func Class(classList string) css.Sheet {
	return compileClassSheet(&defaultCache, classList)
}

// ClassWhen creates a reactive conditional style item from a Tailwind utility
// class list wired directly into css.When. It uses the same cache and
// dropped-token behaviour as Class.
func ClassWhen(cond rx.Getter[bool], classList string) h.Item {
	return css.When(cond, compileClassSheet(&defaultCache, classList))
}

// Class compiles classList through the cache, returning the stored sheet for a
// repeated list. Lists longer than maxCachedClassLen bypass the cache.
func (c *Cache) Class(classList string) css.Sheet {
	return compileClassSheet(c, classList)
}

// ClassWhen is the cached form of the package-level ClassWhen.
func (c *Cache) ClassWhen(cond rx.Getter[bool], classList string) h.Item {
	return css.When(cond, compileClassSheet(c, classList))
}

func compileClassSheet(c *Cache, classList string) css.Sheet {
	cacheable := c != nil && len(classList) <= maxCachedClassLen
	if cacheable {
		if cached, ok := c.classes.Load(classList); ok {
			return cached.(css.Sheet)
		}
	}
	var rules []css.Rule
	if isProduction {
		rules = c.parseLenient(classList)
	} else {
		var err error
		rules, err = Parse(classList)
		if err != nil {
			panic(err)
		}
	}
	sheet := css.Style(rules...)
	if !cacheable {
		return sheet
	}
	for {
		cur := c.classCount.Load()
		if cur >= maxClassCacheEntries {
			return sheet
		}
		if c.classCount.CompareAndSwap(cur, cur+1) {
			break
		}
	}
	actual, loaded := c.classes.LoadOrStore(classList, sheet)
	if loaded {
		c.classCount.Add(-1)
	}
	return actual.(css.Sheet)
}

// parseLenient drops unknown tokens, reporting each once through the cache. A
// nil receiver reports every drop without deduplication.
func (c *Cache) parseLenient(classList string) []css.Rule {
	tokens := strings.Fields(classList)
	if len(tokens) == 0 {
		return nil
	}
	rules := make([]css.Rule, 0, len(tokens))
	for _, tok := range tokens {
		r, err := parseToken(tok)
		if err != nil {
			c.warnDroppedTokenOnce(tok)
			continue
		}
		rules = append(rules, r)
	}
	return rules
}

func (c *Cache) warnDroppedTokenOnce(tok string) {
	msg := "fw/tw: dropped unknown utility token: " + tok
	if c == nil {
		defaultWarnDroppedToken(msg)
		return
	}
	if _, seen := c.dropped.Load(tok); seen {
		return
	}
	for {
		cur := c.droppedCount.Load()
		if cur >= maxDroppedTokenWarnings {
			return
		}
		if c.droppedCount.CompareAndSwap(cur, cur+1) {
			break
		}
	}
	if _, loaded := c.dropped.LoadOrStore(tok, struct{}{}); loaded {
		c.droppedCount.Add(-1)
		return
	}
	sink := c.warn
	if sink == nil {
		sink = defaultWarnDroppedToken
	}
	sink(msg)
}

func parseToken(tok string) (css.Rule, error) {
	if err := validateToken(tok); err != nil {
		return nil, err
	}

	var wrappers []variantWrapper
	rest := tok
	for {
		colon := indexVariantColon(rest)
		if colon < 0 {
			break
		}
		prefix := rest[:colon]
		rest = rest[colon+1:]
		if prefix == "" || rest == "" {
			return nil, errcode.New(errcode.TWInvalidToken, "tw: malformed variant prefix in token \""+tok+"\"", nil)
		}
		wrap, ok := lookupVariant(prefix)
		if !ok {
			return nil, errcode.New(errcode.TWInvalidToken, "tw: unknown variant \""+prefix+"\" in token \""+tok+"\"", nil)
		}
		wrappers = append(wrappers, wrap)
	}

	rule, ok := parseUtility(rest)
	if !ok {
		return nil, errcode.New(errcode.TWInvalidToken, "tw: unknown utility token \""+tok+"\"", nil)
	}

	for i := len(wrappers) - 1; i >= 0; i-- {
		rule = wrappers[i](rule)
	}
	return rule, nil
}

// indexVariantColon returns the index of the first ':' outside '[...]' brackets.
func indexVariantColon(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		case ':':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func validateToken(tok string) error {
	if tok == "" {
		return errcode.New(errcode.TWInvalidToken, "tw: empty utility token", nil)
	}
	bracketDepth := 0
	for i := 0; i < len(tok); i++ {
		b := tok[i]
		if b <= 0x20 || b == 0x7f {
			return errcode.New(errcode.SecRawCSSEscape, "tw: disallowed control character in token \""+tok+"\"", nil)
		}
		switch b {
		case ';', '{', '}', '<', '>':
			return errcode.New(errcode.SecRawCSSEscape, "tw: disallowed CSS syntax in token \""+tok+"\"", nil)
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth == 0 {
				return errcode.New(errcode.TWInvalidToken, "tw: unmatched ']' in token \""+tok+"\"", nil)
			}
			bracketDepth--
		case '\\':
			if bracketDepth == 0 || i+1 >= len(tok) || tok[i+1] != '_' {
				return errcode.New(errcode.SecRawCSSEscape, "tw: disallowed CSS syntax in token \""+tok+"\"", nil)
			}
			i++ // allow Tailwind '\_' escape inside [...]
		case '"', '\'', '(', ')':
			if bracketDepth == 0 {
				return errcode.New(errcode.SecRawCSSEscape, "tw: disallowed CSS syntax in token \""+tok+"\"", nil)
			}
		}
	}
	if bracketDepth != 0 {
		return errcode.New(errcode.TWInvalidToken, "tw: unclosed '[' in token \""+tok+"\"", nil)
	}
	return nil
}
