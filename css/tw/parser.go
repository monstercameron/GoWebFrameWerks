package tw

import (
	"strconv"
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

type variantWrapper func(...css.Rule) css.Rule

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

// parseArbitraryValue decodes a Tailwind '[...]' arbitrary value, converting
// unescaped '_' to space (while preserving '\_' as literal '_' and preserving
// '_' inside CSS custom property names in var(--foo_bar)), checking balanced
// quotes/parentheses, and validating against CSS injection via css.ValidateCSSValue.
func parseArbitraryValue(raw string) (string, bool) {
	if len(raw) < 3 || raw[0] != '[' || raw[len(raw)-1] != ']' {
		return "", false
	}
	inner := raw[1 : len(raw)-1]
	var b strings.Builder
	b.Grow(len(inner))

	var inSingle, inDouble bool
	parenDepth := 0
	inVarName := false
	varParenDepth := 0

	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c == '\\' {
			if i+1 < len(inner) && inner[i+1] == '_' {
				b.WriteByte('_')
				i++
				continue
			}
			return "", false
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			b.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			b.WriteByte(c)
			continue
		}
		if !inSingle && !inDouble {
			switch c {
			case '(':
				parenDepth++
				if i >= 3 && hasSuffixFoldASCII(inner[:i], "var") &&
					(i == 3 || !isCSSIdentByte(inner[i-4])) {
					inVarName = true
					varParenDepth = parenDepth
				}
			case ')':
				if inVarName && parenDepth == varParenDepth {
					inVarName = false
				}
				parenDepth--
				if parenDepth < 0 {
					return "", false
				}
			case ',':
				if inVarName && parenDepth == varParenDepth {
					inVarName = false
				}
			}
		}
		if c == '_' {
			if inVarName {
				b.WriteByte('_')
			} else {
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteByte(c)
	}
	if inSingle || inDouble || parenDepth != 0 {
		return "", false
	}
	decoded := strings.TrimSpace(b.String())
	if decoded == "" {
		return "", false
	}
	if err := css.ValidateCSSValue(decoded); err != nil {
		return "", false
	}
	return decoded, true
}

func isCSSIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
}

func hasPrefixFoldASCII(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		a, b := s[i], prefix[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

func hasSuffixFoldASCII(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	return hasPrefixFoldASCII(s[len(s)-len(suffix):], suffix)
}

func looksLikeCSSLength(val string) bool {
	if val == "" {
		return false
	}
	b0 := val[0]
	if (b0 >= '0' && b0 <= '9') || b0 == '.' {
		return true
	}
	if (b0 == '-' || b0 == '+') && len(val) > 1 && ((val[1] >= '0' && val[1] <= '9') || val[1] == '.') {
		return true
	}
	if hasPrefixFoldASCII(val, "calc(") ||
		hasPrefixFoldASCII(val, "clamp(") ||
		hasPrefixFoldASCII(val, "min(") ||
		hasPrefixFoldASCII(val, "max(") {
		return true
	}
	for _, suf := range []string{"px", "rem", "em", "%", "vw", "vh", "ch", "dvh", "svh", "lvh", "vmin", "vmax", "pt"} {
		if len(val) > len(suf) && hasSuffixFoldASCII(val, suf) {
			prev := val[len(val)-len(suf)-1]
			if prev >= '0' && prev <= '9' {
				return true
			}
		}
	}
	return false
}

func isNumericCSSValue(s string) bool {
	if s == "" {
		return false
	}
	hasDigit := false
	seenDot := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= '0' && b <= '9' {
			hasDigit = true
			continue
		}
		if b == '.' && !seenDot {
			seenDot = true
			continue
		}
		return false
	}
	return hasDigit
}

func negateArbitraryLength(arb string) string {
	if arb == "" {
		return arb
	}
	if ((arb[0] >= '0' && arb[0] <= '9') || arb[0] == '.') &&
		strings.IndexByte(arb, ' ') < 0 && strings.IndexByte(arb, '(') < 0 {
		return "-" + arb
	}
	return "calc((" + arb + ") * -1)"
}

func lookupVariant(name string) (variantWrapper, bool) {
	switch name {
	case "sm":
		return Sm, true
	case "md":
		return Md, true
	case "lg":
		return Lg, true
	case "xl":
		return Xl, true
	case "2xl":
		return Xl2, true
	case "dark":
		return Dark, true
	case "hover":
		return Hover, true
	case "focus":
		return Focus, true
	case "focus-visible":
		return FocusVisible, true
	case "focus-within":
		return css.FocusWithin, true
	case "active":
		return Active, true
	case "disabled":
		return Disabled, true
	case "motion-reduce":
		return css.ReducedMotion, true
	case "aria-expanded":
		return AriaExpanded, true
	case "aria-selected":
		return AriaSelected, true
	case "aria-disabled":
		return AriaDisabled, true
	case "aria-checked":
		return AriaChecked, true
	case "aria-current":
		return AriaCurrent, true
	case "aria-pressed":
		return AriaPressed, true
	case "aria-busy":
		return AriaBusy, true
	case "aria-hidden":
		return AriaHidden, true
	case "aria-readonly":
		return AriaReadOnly, true
	case "aria-required":
		return AriaRequired, true
	case "aria-invalid":
		return AriaInvalid, true
	default:
		if strings.HasPrefix(name, "aria-[") && strings.HasSuffix(name, "]") {
			return parseArbitraryAriaVariant(name)
		}
		return nil, false
	}
}

func parseArbitraryAriaVariant(raw string) (variantWrapper, bool) {
	inner := raw[len("aria-[") : len(raw)-1]
	if inner == "" {
		return nil, false
	}
	eq := strings.IndexByte(inner, '=')
	if eq < 0 {
		if !isSafeAriaAttrName(inner) {
			return nil, false
		}
		expr := "aria-" + inner
		return func(rules ...css.Rule) css.Rule {
			return css.AttrSel(expr, rules...)
		}, true
	}
	attr := inner[:eq]
	val := inner[eq+1:]
	if !isSafeAriaAttrName(attr) || val == "" {
		return nil, false
	}
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		val = val[1 : len(val)-1]
	}
	if !isSafeAriaAttrValue(val) {
		return nil, false
	}
	expr := `aria-` + attr + `="` + val + `"`
	return func(rules ...css.Rule) css.Rule {
		return css.AttrSel(expr, rules...)
	}, true
}

func isSafeAriaAttrName(s string) bool {
	if s == "" || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	hasLetter := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'a' && b <= 'z' {
			hasLetter = true
			continue
		}
		if (b >= '0' && b <= '9') || b == '-' {
			continue
		}
		return false
	}
	return hasLetter
}

func isSafeAriaAttrValue(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		isAlpha := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		if !isAlpha && !isDigit && b != '-' && b != '_' && b != '.' {
			return false
		}
	}
	return true
}

func parseUtility(u string) (css.Rule, bool) {
	if r, ok := lookupStaticUtility(u); ok {
		return r, true
	}

	// Negative utilities (margins, inset/positioning, z-index, transforms, order).
	if len(u) > 1 && u[0] == '-' {
		return parseNegativeUtility(u[1:])
	}

	dash := strings.IndexByte(u, '-')
	if dash <= 0 || dash == len(u)-1 {
		return nil, false
	}
	prefix := u[:dash]
	val := u[dash+1:]

	switch prefix {
	case "p":
		return parseSpacingRule(val, false, css.Padding)
	case "px":
		return parseSpacingRule(val, false, css.PaddingX)
	case "py":
		return parseSpacingRule(val, false, css.PaddingY)
	case "pt":
		return parseSpacingRule(val, false, css.PaddingTop)
	case "pr":
		return parseSpacingRule(val, false, css.PaddingRight)
	case "pb":
		return parseSpacingRule(val, false, css.PaddingBottom)
	case "pl":
		return parseSpacingRule(val, false, css.PaddingLeft)
	case "m":
		return parseSpacingRule(val, true, css.Margin)
	case "mx":
		return parseSpacingRule(val, true, css.MarginX)
	case "my":
		return parseSpacingRule(val, true, css.MarginY)
	case "mt":
		return parseSpacingRule(val, true, func(l css.Length) css.Rule { return css.RawDecl("margin-top", string(l)) })
	case "mr":
		return parseSpacingRule(val, true, func(l css.Length) css.Rule { return css.RawDecl("margin-right", string(l)) })
	case "mb":
		return parseSpacingRule(val, true, func(l css.Length) css.Rule { return css.RawDecl("margin-bottom", string(l)) })
	case "ml":
		return parseSpacingRule(val, true, func(l css.Length) css.Rule { return css.RawDecl("margin-left", string(l)) })
	case "gap":
		return parseGap(val)
	case "w":
		return parseWidth(val)
	case "h":
		return parseHeight(val)
	case "size":
		return parseSize(val)
	case "min":
		return parseMinSize(val)
	case "max":
		return parseMaxSize(val)
	case "bg":
		if arb, ok := parseArbitraryValue(val); ok {
			return css.Bg(arb), true
		}
		if col, ok := LookupColor(val); ok {
			return css.Bg(col), true
		}
		return nil, false
	case "from":
		return parseGradientStop(val, gradientFromRule)
	case "via":
		if val == "none" {
			return css.RawDecl("--tw-gradient-via-stops", "initial"), true
		}
		return parseGradientStop(val, gradientViaRule)
	case "to":
		return parseGradientStop(val, gradientToRule)
	case "text":
		return parseText(val)
	case "border":
		return parseBorder(val)
	case "rounded":
		return parseRounded(val)
	case "ring":
		return parseRing(val)
	case "shadow":
		return parseShadow(val)
	case "font":
		return parseFont(val)
	case "leading":
		return parseLeading(val)
	case "tracking":
		return parseTracking(val)
	case "opacity":
		return parseOpacity(val)
	case "z":
		return parseZ(val, false)
	case "grid":
		return parseGrid(val)
	case "col":
		return parseCol(val)
	case "inset":
		return parseInset(val, false)
	case "top":
		return parsePositionEdge("top", val, false)
	case "right":
		return parsePositionEdge("right", val, false)
	case "bottom":
		return parsePositionEdge("bottom", val, false)
	case "left":
		return parsePositionEdge("left", val, false)
	case "overflow":
		return parseOverflow(val)
	case "cursor":
		return parseCursor(val)
	case "select":
		return parseSelect(val)
	case "pointer":
		return parsePointerEvents(val)
	case "transition":
		return parseTransition(val)
	case "duration":
		return parseDuration(val)
	case "ease":
		return parseEase(val)
	case "whitespace":
		return parseWhiteSpace(val)
	case "break":
		return parseBreak(val)
	case "list":
		return parseList(val)
	case "self":
		return parseSelf(val)
	case "items":
		return parseItems(val)
	case "justify":
		return parseJustify(val)
	case "flex":
		return parseFlex(val)
	case "outline":
		return parseOutline(val)
	case "box":
		return parseBox(val)
	case "translate":
		return parseTranslate(val, false)
	case "rotate":
		return parseRotate(val, false)
	case "scale":
		return parseScale(val, false)
	case "skew":
		return parseSkew(val, false)
	case "origin":
		return parseOrigin(val)
	case "order":
		return parseOrder(val, false)
	default:
		return nil, false
	}
}

func parseNegativeUtility(u string) (css.Rule, bool) {
	dash := strings.IndexByte(u, '-')
	if dash <= 0 || dash == len(u)-1 {
		return nil, false
	}
	prefix := u[:dash]
	val := u[dash+1:]
	switch prefix {
	case "m":
		return parseNegSpacingRule(val, css.Margin)
	case "mx":
		return parseNegSpacingRule(val, css.MarginX)
	case "my":
		return parseNegSpacingRule(val, css.MarginY)
	case "mt":
		return parseNegSpacingRule(val, func(l css.Length) css.Rule { return css.RawDecl("margin-top", string(l)) })
	case "mr":
		return parseNegSpacingRule(val, func(l css.Length) css.Rule { return css.RawDecl("margin-right", string(l)) })
	case "mb":
		return parseNegSpacingRule(val, func(l css.Length) css.Rule { return css.RawDecl("margin-bottom", string(l)) })
	case "ml":
		return parseNegSpacingRule(val, func(l css.Length) css.Rule { return css.RawDecl("margin-left", string(l)) })
	case "z":
		return parseZ(val, true)
	case "inset":
		return parseInset(val, true)
	case "top":
		return parsePositionEdge("top", val, true)
	case "right":
		return parsePositionEdge("right", val, true)
	case "bottom":
		return parsePositionEdge("bottom", val, true)
	case "left":
		return parsePositionEdge("left", val, true)
	case "translate":
		return parseTranslate(val, true)
	case "rotate":
		return parseRotate(val, true)
	case "scale":
		return parseScale(val, true)
	case "skew":
		return parseSkew(val, true)
	case "order":
		return parseOrder(val, true)
	default:
		return nil, false
	}
}

// staticUtilities lists the utilities that need no parsing, in name order. A
// sorted slice avoids a map literal built at init; lookupStaticUtility binary-searches it.
var staticUtilities = [...]staticUtility{
	{"absolute", Absolute},
	{"antialiased", css.RawDecl("-webkit-font-smoothing", "antialiased")},
	{"bg-gradient-to-b", BgGradientToB},
	{"bg-gradient-to-bl", BgGradientToBL},
	{"bg-gradient-to-br", BgGradientToBR},
	{"bg-gradient-to-l", BgGradientToL},
	{"bg-gradient-to-r", BgGradientToR},
	{"bg-gradient-to-t", BgGradientToT},
	{"bg-gradient-to-tl", BgGradientToTL},
	{"bg-gradient-to-tr", BgGradientToTR},
	{"bg-none", BgNone},
	{"block", Block},
	{"border", Border},
	{"capitalize", Capitalize},
	{"container", Container},
	{"fixed", Fixed},
	{"flex", Flex},
	{"grid", Grid},
	{"grow", Grow},
	{"grow-0", css.RawDecl("flex-grow", "0")},
	{"hidden", Hidden},
	{"inline", Inline},
	{"inline-block", InlineBlock},
	{"inline-flex", InlineFlex},
	{"inline-grid", css.RawDecl("display", "inline-grid")},
	{"italic", css.RawDecl("font-style", "italic")},
	{"line-through", css.TextDecoration("line-through")},
	{"lowercase", Lowercase},
	{"no-underline", NoUnderline},
	{"normal-case", css.RawDecl("text-transform", "none")},
	{"not-italic", css.RawDecl("font-style", "normal")},
	{"not-sr-only", css.Style(
		css.Position("static"),
		css.Width(css.Auto),
		css.Height(css.Auto),
		css.Padding(css.Zero),
		css.Margin(css.Zero),
		css.Overflow("visible"),
		css.RawDecl("clip", "auto"),
		css.WhiteSpace("normal"),
	)},
	{"outline", css.RawDecl("outline-style", "solid")},
	{"overline", css.TextDecoration("overline")},
	{"relative", Relative},
	{"ring", ringRule(3)},
	{"rounded", Rounded},
	{"shadow", Shadow},
	{"shrink", css.RawDecl("flex-shrink", "1")},
	{"shrink-0", Shrink0},
	{"sr-only", SrOnly},
	{"static", css.Position("static")},
	{"sticky", Sticky},
	{"tabular-nums", css.RawDecl("font-variant-numeric", "tabular-nums")},
	{"transform", css.RawDecl("transform", twTransformValue)},
	{"transform-gpu", css.RawDecl("transform", twTransformGPUValue)},
	{"transform-none", css.RawDecl("transform", "none")},
	{"transition", TransitionColors},
	{"truncate", Truncate},
	{"underline", Underline},
	{"uppercase", Uppercase},
}

type staticUtility struct {
	name string
	rule css.Rule
}

// lookupStaticUtility returns the fixed rule for a utility name, if there is one.
func lookupStaticUtility(name string) (css.Rule, bool) {
	lo, hi := 0, len(staticUtilities)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		switch e := staticUtilities[mid].name; {
		case e < name:
			lo = mid + 1
		case e > name:
			hi = mid
		default:
			return staticUtilities[mid].rule, true
		}
	}
	return nil, false
}

func parseSpacingRule(val string, allowAuto bool, build func(css.Length) css.Rule) (css.Rule, bool) {
	if allowAuto && val == "auto" {
		return build(css.Auto), true
	}
	l, ok := parseSpacingLength(val, false)
	if !ok {
		return nil, false
	}
	return build(l), true
}

func parseNegSpacingRule(val string, build func(css.Length) css.Rule) (css.Rule, bool) {
	l, ok := parseSpacingLength(val, true)
	if !ok {
		return nil, false
	}
	return build(l), true
}

func parseSpacingLength(val string, neg bool) (css.Length, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if neg {
			return css.Length(negateArbitraryLength(arb)), true
		}
		return css.Length(arb), true
	}
	if val == "px" {
		if neg {
			return css.Px(-1), true
		}
		return css.Px(1), true
	}
	if val == "0" {
		return css.Zero, true
	}
	n, ok := parseSpacingNumber(val)
	if !ok {
		return "", false
	}
	if neg {
		n = -n
	}
	return Space(n), true
}

// parseSpacingNumber parses non-negative integers or ".5" half-step Tailwind
// spacing units (e.g. "0.5", "1", "2.5", "4", "12", "96") without regexp.
func parseSpacingNumber(s string) (float64, bool) {
	if s == "" || len(s) > 6 {
		return 0, false
	}
	dot := strings.IndexByte(s, '.')
	intPart := s
	half := false
	if dot >= 0 {
		intPart = s[:dot]
		fracPart := s[dot+1:]
		if fracPart != "5" || intPart == "" {
			return 0, false
		}
		half = true
	}
	n := 0
	for i := 0; i < len(intPart); i++ {
		c := intPart[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
		if n > 1000 {
			return 0, false
		}
	}
	out := float64(n)
	if half {
		out += 0.5
	}
	return out, true
}

func parsePositiveInt(s string) (int, bool) {
	if s == "" || len(s) > 6 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
		if n > 100000 {
			return 0, false
		}
	}
	return n, true
}

func parseFraction(s string, neg bool) (css.Length, bool) {
	slash := strings.IndexByte(s, '/')
	if slash <= 0 || slash == len(s)-1 {
		return "", false
	}
	num, ok1 := parsePositiveInt(s[:slash])
	den, ok2 := parsePositiveInt(s[slash+1:])
	if !ok1 || !ok2 || num == 0 || den == 0 || num > den || den > 12 {
		return "", false
	}
	pct := float64(num) * 100.0 / float64(den)
	if neg {
		pct = -pct
	}
	formatted := strconv.FormatFloat(pct, 'f', 6, 64)
	formatted = strings.TrimRight(formatted, "0")
	formatted = strings.TrimRight(formatted, ".")
	return css.Length(formatted + "%"), true
}

func parseGap(val string) (css.Rule, bool) {
	if strings.HasPrefix(val, "x-") {
		l, ok := parseSpacingLength(val[2:], false)
		if !ok {
			return nil, false
		}
		return css.RawDecl("column-gap", string(l)), true
	}
	if strings.HasPrefix(val, "y-") {
		l, ok := parseSpacingLength(val[2:], false)
		if !ok {
			return nil, false
		}
		return css.RawDecl("row-gap", string(l)), true
	}
	l, ok := parseSpacingLength(val, false)
	if !ok {
		return nil, false
	}
	return css.Gap(l), true
}

func parseWidth(val string) (css.Rule, bool) {
	switch val {
	case "auto":
		return css.Width(css.Auto), true
	case "full":
		return WFull, true
	case "screen":
		return WScreen, true
	case "min":
		return css.Width(css.Length("min-content")), true
	case "max":
		return css.Width(css.Length("max-content")), true
	case "fit":
		return css.Width(css.Length("fit-content")), true
	}
	if frac, ok := parseFraction(val, false); ok {
		return css.Width(frac), true
	}
	if l, ok := parseSpacingLength(val, false); ok {
		return css.Width(l), true
	}
	return nil, false
}

func parseHeight(val string) (css.Rule, bool) {
	switch val {
	case "auto":
		return css.Height(css.Auto), true
	case "full":
		return HFull, true
	case "screen":
		return HScreen, true
	case "min":
		return css.Height(css.Length("min-content")), true
	case "max":
		return css.Height(css.Length("max-content")), true
	case "fit":
		return css.Height(css.Length("fit-content")), true
	}
	if frac, ok := parseFraction(val, false); ok {
		return css.Height(frac), true
	}
	if l, ok := parseSpacingLength(val, false); ok {
		return css.Height(l), true
	}
	return nil, false
}

func parseSize(val string) (css.Rule, bool) {
	w, okW := parseWidth(val)
	hRule, okH := parseHeight(val)
	if !okW || !okH {
		return nil, false
	}
	return css.Style(w, hRule), true
}

func parseMinSize(val string) (css.Rule, bool) {
	if strings.HasPrefix(val, "w-") {
		v := val[2:]
		switch v {
		case "0":
			return css.MinWidth(css.Zero), true
		case "full":
			return css.MinWidth(css.Full), true
		case "min":
			return css.MinWidth(css.Length("min-content")), true
		case "max":
			return css.MinWidth(css.Length("max-content")), true
		case "fit":
			return css.MinWidth(css.Length("fit-content")), true
		}
		if l, ok := parseSpacingLength(v, false); ok {
			return css.MinWidth(l), true
		}
		return nil, false
	}
	if strings.HasPrefix(val, "h-") {
		v := val[2:]
		switch v {
		case "0":
			return css.RawDecl("min-height", "0"), true
		case "full":
			return css.RawDecl("min-height", "100%"), true
		case "screen":
			return MinHScreen, true
		case "min":
			return css.RawDecl("min-height", "min-content"), true
		case "max":
			return css.RawDecl("min-height", "max-content"), true
		case "fit":
			return css.RawDecl("min-height", "fit-content"), true
		}
		if l, ok := parseSpacingLength(v, false); ok {
			return css.RawDecl("min-height", string(l)), true
		}
		return nil, false
	}
	return nil, false
}

func parseMaxSize(val string) (css.Rule, bool) {
	if strings.HasPrefix(val, "w-") {
		v := val[2:]
		if arb, ok := parseArbitraryValue(v); ok {
			return css.MaxWidth(css.Length(arb)), true
		}
		switch v {
		case "none":
			return css.MaxWidth(css.Length("none")), true
		case "0":
			return css.MaxWidth(css.Zero), true
		case "xs":
			return MaxWXS, true
		case "sm":
			return MaxWSM, true
		case "md":
			return MaxWMD, true
		case "lg":
			return MaxWLG, true
		case "xl":
			return MaxWXL, true
		case "2xl":
			return MaxW2XL, true
		case "3xl":
			return css.MaxWidth(css.Rem(48)), true
		case "4xl":
			return MaxW4XL, true
		case "5xl":
			return css.MaxWidth(css.Rem(64)), true
		case "6xl":
			return MaxW6XL, true
		case "7xl":
			return MaxW7XL, true
		case "full":
			return MaxWFull, true
		case "min":
			return css.MaxWidth(css.Length("min-content")), true
		case "max":
			return css.MaxWidth(css.Length("max-content")), true
		case "fit":
			return css.MaxWidth(css.Length("fit-content")), true
		case "prose":
			return css.MaxWidth(css.Length("65ch")), true
		case "screen-sm":
			return css.MaxWidth(css.Px(640)), true
		case "screen-md":
			return css.MaxWidth(css.Px(768)), true
		case "screen-lg":
			return css.MaxWidth(css.Px(1024)), true
		case "screen-xl":
			return css.MaxWidth(css.Px(1280)), true
		case "screen-2xl":
			return css.MaxWidth(css.Px(1536)), true
		default:
			return nil, false
		}
	}
	if strings.HasPrefix(val, "h-") {
		v := val[2:]
		switch v {
		case "none":
			return css.RawDecl("max-height", "none"), true
		case "full":
			return css.RawDecl("max-height", "100%"), true
		case "screen":
			return css.RawDecl("max-height", "100vh"), true
		case "min":
			return css.RawDecl("max-height", "min-content"), true
		case "max":
			return css.RawDecl("max-height", "max-content"), true
		case "fit":
			return css.RawDecl("max-height", "fit-content"), true
		}
		if l, ok := parseSpacingLength(v, false); ok {
			return css.RawDecl("max-height", string(l)), true
		}
		return nil, false
	}
	return nil, false
}

func parseText(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if strings.HasPrefix(arb, "length:") {
			v := strings.TrimSpace(arb[len("length:"):])
			if v == "" {
				return nil, false
			}
			return css.RawDecl("font-size", v), true
		}
		if strings.HasPrefix(arb, "color:") {
			v := strings.TrimSpace(arb[len("color:"):])
			if v == "" {
				return nil, false
			}
			return css.Color(v), true
		}
		if looksLikeCSSLength(arb) {
			return css.RawDecl("font-size", arb), true
		}
		return css.Color(arb), true
	}
	switch val {
	case "xs":
		return TextXS, true
	case "sm":
		return TextSM, true
	case "base":
		return TextBase, true
	case "lg":
		return TextLG, true
	case "xl":
		return TextXL, true
	case "2xl":
		return Text2XL, true
	case "3xl":
		return Text3XL, true
	case "4xl":
		return Text4XL, true
	case "5xl":
		return Text5XL, true
	case "6xl":
		return css.FontSize(css.Rem(3.75)), true
	case "7xl":
		return css.FontSize(css.Rem(4.5)), true
	case "8xl":
		return css.FontSize(css.Rem(6)), true
	case "9xl":
		return css.FontSize(css.Rem(8)), true
	case "left":
		return TextLeft, true
	case "center":
		return TextCenter, true
	case "right":
		return TextRight, true
	case "justify":
		return css.TextAlign("justify"), true
	case "start":
		return css.TextAlign("start"), true
	case "end":
		return css.TextAlign("end"), true
	}
	if col, ok := LookupColor(val); ok {
		return css.Color(col), true
	}
	return nil, false
}

func parseBorder(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if strings.HasPrefix(arb, "length:") {
			v := strings.TrimSpace(arb[len("length:"):])
			if v == "" {
				return nil, false
			}
			return css.RawDecl("border-width", v), true
		}
		if strings.HasPrefix(arb, "color:") {
			v := strings.TrimSpace(arb[len("color:"):])
			if v == "" {
				return nil, false
			}
			return css.BorderColor(v), true
		}
		if looksLikeCSSLength(arb) {
			return css.RawDecl("border-width", arb), true
		}
		return css.BorderColor(arb), true
	}
	if len(val) > 2 && val[1] == '-' && val[2] == '[' {
		var side string
		switch val[0] {
		case 't':
			side = "top"
		case 'r':
			side = "right"
		case 'b':
			side = "bottom"
		case 'l':
			side = "left"
		}
		if side != "" {
			if arb, ok := parseArbitraryValue(val[2:]); ok {
				if looksLikeCSSLength(arb) {
					return css.RawDecl("border-"+side+"-width", arb), true
				}
				return css.RawDecl("border-"+side+"-color", arb), true
			}
		}
	}
	switch val {
	case "0":
		return Border0, true
	case "2":
		return Border2, true
	case "4":
		return css.Style(css.BorderWidth(css.Px(4)), css.RawDecl("border-style", "solid")), true
	case "8":
		return css.Style(css.BorderWidth(css.Px(8)), css.RawDecl("border-style", "solid")), true
	case "t":
		return css.Style(css.RawDecl("border-top-width", "1px"), css.RawDecl("border-top-style", "solid")), true
	case "r":
		return css.Style(css.RawDecl("border-right-width", "1px"), css.RawDecl("border-right-style", "solid")), true
	case "b":
		return css.Style(css.RawDecl("border-bottom-width", "1px"), css.RawDecl("border-bottom-style", "solid")), true
	case "l":
		return css.Style(css.RawDecl("border-left-width", "1px"), css.RawDecl("border-left-style", "solid")), true
	case "t-0":
		return css.RawDecl("border-top-width", "0px"), true
	case "r-0":
		return css.RawDecl("border-right-width", "0px"), true
	case "b-0":
		return css.RawDecl("border-bottom-width", "0px"), true
	case "l-0":
		return css.RawDecl("border-left-width", "0px"), true
	case "t-2":
		return css.Style(css.RawDecl("border-top-width", "2px"), css.RawDecl("border-top-style", "solid")), true
	case "r-2":
		return css.Style(css.RawDecl("border-right-width", "2px"), css.RawDecl("border-right-style", "solid")), true
	case "b-2":
		return css.Style(css.RawDecl("border-bottom-width", "2px"), css.RawDecl("border-bottom-style", "solid")), true
	case "l-2":
		return css.Style(css.RawDecl("border-left-width", "2px"), css.RawDecl("border-left-style", "solid")), true
	case "solid", "dashed", "dotted", "double", "none":
		return css.RawDecl("border-style", val), true
	}
	if col, ok := LookupColor(val); ok {
		return css.BorderColor(col), true
	}
	return parseSideBorder(val)
}

// parseSideBorder handles the per-side, axis and logical border utilities:
// border-{t,r,b,l,x,y,s,e} with an optional width of 0, 2, 4 or 8, and
// border-{side}-{color}. Widths map to the same 1px/2px/4px/8px steps as the
// base border utilities. Unknown sides, widths and empty suffixes are rejected.
func parseSideBorder(val string) (css.Rule, bool) {
	if len(val) == 0 {
		return nil, false
	}
	props := borderSideProps(val[0])
	if props == nil {
		return nil, false
	}
	switch {
	case len(val) == 1:
		return borderSideWidthRule(props, "1px"), true
	case val[1] != '-' || len(val) == 2:
		return nil, false
	}
	rest := val[2:]
	if width, ok := borderSideWidth(rest); ok {
		return borderSideWidthRule(props, width), true
	}
	col, ok := LookupColor(rest)
	if !ok {
		return nil, false
	}
	decls := make([]css.Rule, 0, len(props))
	for _, p := range props {
		decls = append(decls, css.RawDecl("border-"+p+"-color", col))
	}
	return css.Style(decls...), true
}

// borderSideProps returns the physical or logical edges a side letter covers,
// or nil for an unknown letter.
func borderSideProps(c byte) []string {
	switch c {
	case 't':
		return []string{"top"}
	case 'r':
		return []string{"right"}
	case 'b':
		return []string{"bottom"}
	case 'l':
		return []string{"left"}
	case 'x':
		return []string{"left", "right"}
	case 'y':
		return []string{"top", "bottom"}
	case 's':
		return []string{"inline-start"}
	case 'e':
		return []string{"inline-end"}
	}
	return nil
}

func borderSideWidth(s string) (string, bool) {
	switch s {
	case "0":
		return "0px", true
	case "2":
		return "2px", true
	case "4":
		return "4px", true
	case "8":
		return "8px", true
	}
	return "", false
}

func borderSideWidthRule(props []string, width string) css.Rule {
	decls := make([]css.Rule, 0, 2*len(props))
	for _, p := range props {
		decls = append(decls, css.RawDecl("border-"+p+"-width", width))
		if width != "0px" {
			decls = append(decls, css.RawDecl("border-"+p+"-style", "solid"))
		}
	}
	return css.Style(decls...)
}

func parseRounded(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.Radius(css.Length(arb)), true
	}
	switch val {
	case "none":
		return RoundedNone, true
	case "sm":
		return RoundedSM, true
	case "md":
		return RoundedMD, true
	case "lg":
		return RoundedLG, true
	case "xl":
		return RoundedXL, true
	case "2xl":
		return Rounded2XL, true
	case "3xl":
		return css.Radius(css.Rem(1.5)), true
	case "full":
		return RoundedFull, true
	default:
		return nil, false
	}
}

func ringRule(widthPx int) css.Rule {
	if widthPx == 0 {
		return css.Shadow("0 0 0 0px var(--tw-ring-color,transparent)")
	}
	return css.Shadow("0 0 0 " + strconv.Itoa(widthPx) + "px var(--tw-ring-color,rgb(59 130 246 / 50%))")
}

func parseRing(val string) (css.Rule, bool) {
	switch val {
	case "0":
		return ringRule(0), true
	case "1":
		return ringRule(1), true
	case "2":
		return ringRule(2), true
	case "4":
		return ringRule(4), true
	case "8":
		return ringRule(8), true
	case "inset":
		return css.Shadow("inset 0 0 0 3px var(--tw-ring-color,rgb(59 130 246 / 50%))"), true
	}
	if col, ok := LookupColor(val); ok {
		return css.RawDecl("--tw-ring-color", col), true
	}
	return nil, false
}

func parseShadow(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.Shadow(arb), true
	}
	switch val {
	case "none":
		return ShadowNone, true
	case "sm":
		return ShadowSM, true
	case "md":
		return ShadowMD, true
	case "lg":
		return ShadowLG, true
	case "xl":
		return ShadowXL, true
	case "2xl":
		return Shadow2XL, true
	case "inner":
		return css.Shadow("inset 0 2px 4px 0 rgb(0 0 0 / 5%)"), true
	default:
		return nil, false
	}
}

func parseFont(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if isNumericCSSValue(arb) {
			return css.RawDecl("font-weight", arb), true
		}
		return css.FontFamily(arb), true
	}
	switch val {
	case "thin":
		return css.RawDecl("font-weight", "100"), true
	case "extralight":
		return css.RawDecl("font-weight", "200"), true
	case "light":
		return css.RawDecl("font-weight", "300"), true
	case "normal":
		return FontNormal, true
	case "medium":
		return FontMedium, true
	case "semibold":
		return FontSemibold, true
	case "bold":
		return FontBold, true
	case "extrabold":
		return css.RawDecl("font-weight", "800"), true
	case "black":
		return css.RawDecl("font-weight", "900"), true
	case "sans":
		return FontSans, true
	case "serif":
		return css.RawDecl("font-family", "ui-serif,Georgia,Cambria,Times New Roman,Times,serif"), true
	case "mono":
		return FontMono, true
	default:
		return nil, false
	}
}

func parseLeading(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.LineHeight(arb), true
	}
	switch val {
	case "none":
		return LeadingNone, true
	case "tight":
		return LeadingTight, true
	case "snug":
		return css.LineHeight("1.375"), true
	case "normal":
		return LeadingNormal, true
	case "relaxed":
		return LeadingRelaxed, true
	case "loose":
		return css.LineHeight("2"), true
	}
	if n, ok := parsePositiveInt(val); ok && n >= 3 && n <= 12 {
		return css.LineHeight(string(Space(float64(n)))), true
	}
	return nil, false
}

func parseTracking(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.RawDecl("letter-spacing", arb), true
	}
	switch val {
	case "tighter":
		return css.RawDecl("letter-spacing", "-0.05em"), true
	case "tight":
		return TrackingTight, true
	case "normal":
		return TrackingNormal, true
	case "wide":
		return TrackingWide, true
	case "wider":
		return css.RawDecl("letter-spacing", "0.05em"), true
	case "widest":
		return css.RawDecl("letter-spacing", "0.1em"), true
	default:
		return nil, false
	}
}

func parseOpacity(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.RawDecl("opacity", arb), true
	}
	pct, ok := parseOpacityPercent(val)
	if !ok {
		return nil, false
	}
	return Opacity(pct), true
}

func parseZ(val string, neg bool) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if neg {
			return css.RawDecl("z-index", negateArbitraryLength(arb)), true
		}
		return css.RawDecl("z-index", arb), true
	}
	if !neg && val == "auto" {
		return css.RawDecl("z-index", "auto"), true
	}
	n, ok := parsePositiveInt(val)
	if !ok {
		return nil, false
	}
	if neg {
		n = -n
	}
	return Z(n), true
}

func parseGrid(val string) (css.Rule, bool) {
	if strings.HasPrefix(val, "cols-") {
		v := val[5:]
		if arb, ok := parseArbitraryValue(v); ok {
			return css.RawDecl("grid-template-columns", arb), true
		}
		if v == "none" {
			return css.RawDecl("grid-template-columns", "none"), true
		}
		n, ok := parsePositiveInt(v)
		if !ok || n < 1 || n > 12 {
			return nil, false
		}
		return GridCols(n), true
	}
	if strings.HasPrefix(val, "rows-") {
		v := val[5:]
		if arb, ok := parseArbitraryValue(v); ok {
			return css.RawDecl("grid-template-rows", arb), true
		}
		if v == "none" {
			return css.RawDecl("grid-template-rows", "none"), true
		}
		n, ok := parsePositiveInt(v)
		if !ok || n < 1 || n > 12 {
			return nil, false
		}
		return css.RawDecl("grid-template-rows", "repeat("+strconv.Itoa(n)+",minmax(0,1fr))"), true
	}
	return nil, false
}

func parseCol(val string) (css.Rule, bool) {
	if val == "auto" {
		return css.RawDecl("grid-column", "auto"), true
	}
	if !strings.HasPrefix(val, "span-") {
		return nil, false
	}
	v := val[5:]
	if v == "full" {
		return ColSpanFull, true
	}
	n, ok := parsePositiveInt(v)
	if !ok || n < 1 || n > 12 {
		return nil, false
	}
	return ColSpan(n), true
}

func parseInset(val string, neg bool) (css.Rule, bool) {
	if strings.HasPrefix(val, "x-") {
		l, ok := parseEdgeLength(val[2:], neg)
		if !ok {
			return nil, false
		}
		return css.Style(css.Left(l), css.Right(l)), true
	}
	if strings.HasPrefix(val, "y-") {
		l, ok := parseEdgeLength(val[2:], neg)
		if !ok {
			return nil, false
		}
		return css.Style(css.Top(l), css.Bottom(l)), true
	}
	if !neg && val == "0" {
		return Inset0, true
	}
	l, ok := parseEdgeLength(val, neg)
	if !ok {
		return nil, false
	}
	return css.RawDecl("inset", string(l)), true
}

func parsePositionEdge(prop, val string, neg bool) (css.Rule, bool) {
	l, ok := parseEdgeLength(val, neg)
	if !ok {
		return nil, false
	}
	return css.RawDecl(prop, string(l)), true
}

func parseEdgeLength(val string, neg bool) (css.Length, bool) {
	if !neg && val == "auto" {
		return css.Auto, true
	}
	if val == "full" {
		if neg {
			return css.Pct(-100), true
		}
		return css.Full, true
	}
	if frac, ok := parseFraction(val, neg); ok {
		return frac, true
	}
	return parseSpacingLength(val, neg)
}

func parseOverflow(val string) (css.Rule, bool) {
	switch val {
	case "auto":
		return OverflowAuto, true
	case "hidden":
		return OverflowHidden, true
	case "scroll":
		return OverflowScroll, true
	case "visible":
		return css.Overflow("visible"), true
	case "clip":
		return css.Overflow("clip"), true
	case "x-auto":
		return css.RawDecl("overflow-x", "auto"), true
	case "x-hidden":
		return css.RawDecl("overflow-x", "hidden"), true
	case "x-scroll":
		return css.RawDecl("overflow-x", "scroll"), true
	case "y-auto":
		return css.RawDecl("overflow-y", "auto"), true
	case "y-hidden":
		return css.RawDecl("overflow-y", "hidden"), true
	case "y-scroll":
		return css.RawDecl("overflow-y", "scroll"), true
	default:
		return nil, false
	}
}

func parseCursor(val string) (css.Rule, bool) {
	switch val {
	case "pointer":
		return CursorPointer, true
	case "not-allowed":
		return CursorNotAllowed, true
	case "auto", "default", "wait", "text", "move", "grab", "grabbing", "help", "crosshair":
		return css.RawDecl("cursor", val), true
	default:
		return nil, false
	}
}

func parseSelect(val string) (css.Rule, bool) {
	switch val {
	case "none":
		return SelectNone, true
	case "text", "all", "auto":
		return css.UserSelect(val), true
	default:
		return nil, false
	}
}

func parsePointerEvents(val string) (css.Rule, bool) {
	switch val {
	case "events-none":
		return PointerEventsNone, true
	case "events-auto":
		return css.PointerEvents("auto"), true
	default:
		return nil, false
	}
}

func parseTransition(val string) (css.Rule, bool) {
	switch val {
	case "none":
		return css.Transition("none"), true
	case "all":
		return TransitionAll, true
	case "colors":
		return TransitionColors, true
	case "opacity":
		return css.Transition("opacity 150ms cubic-bezier(0.4,0,0.2,1)"), true
	case "shadow":
		return css.Transition("box-shadow 150ms cubic-bezier(0.4,0,0.2,1)"), true
	case "transform":
		return TransitionTransform, true
	default:
		return nil, false
	}
}

func parseDuration(val string) (css.Rule, bool) {
	ms, ok := parsePositiveInt(val)
	if !ok {
		return nil, false
	}
	return Duration(ms), true
}

func parseEase(val string) (css.Rule, bool) {
	switch val {
	case "linear":
		return css.RawDecl("transition-timing-function", "linear"), true
	case "in":
		return css.RawDecl("transition-timing-function", "cubic-bezier(0.4,0,1,1)"), true
	case "out":
		return css.RawDecl("transition-timing-function", "cubic-bezier(0,0,0.2,1)"), true
	case "in-out":
		return css.RawDecl("transition-timing-function", "cubic-bezier(0.4,0,0.2,1)"), true
	default:
		return nil, false
	}
}

func parseWhiteSpace(val string) (css.Rule, bool) {
	switch val {
	case "normal", "nowrap", "pre", "pre-line", "pre-wrap", "break-spaces":
		return css.WhiteSpace(val), true
	default:
		return nil, false
	}
}

func parseBreak(val string) (css.Rule, bool) {
	switch val {
	case "normal":
		return css.Style(css.RawDecl("overflow-wrap", "normal"), css.RawDecl("word-break", "normal")), true
	case "words":
		return css.RawDecl("overflow-wrap", "break-word"), true
	case "all":
		return css.RawDecl("word-break", "break-all"), true
	default:
		return nil, false
	}
}

func parseList(val string) (css.Rule, bool) {
	switch val {
	case "none", "disc", "decimal":
		return css.ListStyle(val), true
	default:
		return nil, false
	}
}

func parseSelf(val string) (css.Rule, bool) {
	switch val {
	case "auto":
		return css.RawDecl("align-self", "auto"), true
	case "start":
		return css.RawDecl("align-self", "flex-start"), true
	case "center":
		return css.RawDecl("align-self", "center"), true
	case "end":
		return css.RawDecl("align-self", "flex-end"), true
	case "stretch":
		return css.RawDecl("align-self", "stretch"), true
	default:
		return nil, false
	}
}

func parseItems(val string) (css.Rule, bool) {
	switch val {
	case "start":
		return ItemsStart, true
	case "center":
		return ItemsCenter, true
	case "end":
		return ItemsEnd, true
	case "stretch":
		return ItemsStretch, true
	case "baseline":
		return css.RawDecl("align-items", "baseline"), true
	default:
		return nil, false
	}
}

func parseJustify(val string) (css.Rule, bool) {
	switch val {
	case "start":
		return JustifyStart, true
	case "center":
		return JustifyCenter, true
	case "end":
		return JustifyEnd, true
	case "between":
		return JustifyBetween, true
	case "around":
		return JustifyAround, true
	case "evenly":
		return JustifyEvenly, true
	default:
		return nil, false
	}
}

func parseFlex(val string) (css.Rule, bool) {
	switch val {
	case "row":
		return FlexRow, true
	case "row-reverse":
		return css.RawDecl("flex-direction", "row-reverse"), true
	case "col":
		return FlexCol, true
	case "col-reverse":
		return css.RawDecl("flex-direction", "column-reverse"), true
	case "wrap":
		return FlexWrap, true
	case "wrap-reverse":
		return css.RawDecl("flex-wrap", "wrap-reverse"), true
	case "nowrap":
		return css.RawDecl("flex-wrap", "nowrap"), true
	case "1":
		return Flex1, true
	case "auto":
		return css.RawDecl("flex", "1 1 auto"), true
	case "initial":
		return css.RawDecl("flex", "0 1 auto"), true
	case "none":
		return FlexNone, true
	default:
		return nil, false
	}
}

func parseOutline(val string) (css.Rule, bool) {
	switch val {
	case "none":
		return css.Style(css.Outline("2px solid transparent"), css.RawDecl("outline-offset", "2px")), true
	default:
		return nil, false
	}
}

func parseBox(val string) (css.Rule, bool) {
	switch val {
	case "border":
		return css.BoxSizing("border-box"), true
	case "content":
		return css.BoxSizing("content-box"), true
	default:
		return nil, false
	}
}

func transformRule(decls ...css.Rule) css.Rule {
	all := make([]css.Rule, 0, len(decls)+1)
	all = append(all, decls...)
	all = append(all, css.RawDecl("transform", twTransformValue))
	return css.Style(all...)
}

func parseTranslate(val string, neg bool) (css.Rule, bool) {
	var prop, v string
	if strings.HasPrefix(val, "x-") {
		prop = "--tw-translate-x"
		v = val[2:]
	} else if strings.HasPrefix(val, "y-") {
		prop = "--tw-translate-y"
		v = val[2:]
	} else {
		return nil, false
	}
	if v == "auto" {
		return nil, false
	}
	l, ok := parseEdgeLength(v, neg)
	if !ok {
		return nil, false
	}
	return transformRule(css.RawDecl(prop, string(l))), true
}

func isNonNegDecimal(s string) bool {
	if s == "" || len(s) > 8 || s[0] == '.' || s[len(s)-1] == '.' {
		return false
	}
	seenDot := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			continue
		}
		if c == '.' && !seenDot {
			seenDot = true
			continue
		}
		return false
	}
	return true
}

func isZeroDecimal(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' && s[i] != '.' {
			return false
		}
	}
	return true
}

func parseRotate(val string, neg bool) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if neg {
			arb = negateArbitraryLength(arb)
		}
		return transformRule(css.RawDecl("--tw-rotate", arb)), true
	}
	if !isNonNegDecimal(val) {
		return nil, false
	}
	deg := val + "deg"
	if neg && !isZeroDecimal(val) {
		deg = "-" + deg
	}
	return transformRule(css.RawDecl("--tw-rotate", deg)), true
}

func parseScale(val string, neg bool) (css.Rule, bool) {
	axis := byte(0)
	v := val
	if strings.HasPrefix(val, "x-") {
		axis = 'x'
		v = val[2:]
	} else if strings.HasPrefix(val, "y-") {
		axis = 'y'
		v = val[2:]
	}
	var scaleStr string
	if arb, ok := parseArbitraryValue(v); ok {
		if neg {
			arb = negateArbitraryLength(arb)
		}
		scaleStr = arb
	} else {
		n, ok := parsePositiveInt(v)
		if !ok {
			return nil, false
		}
		f := float64(n) / 100.0
		if neg && n != 0 {
			f = -f
		}
		scaleStr = strconv.FormatFloat(f, 'f', -1, 64)
	}
	switch axis {
	case 'x':
		return transformRule(css.RawDecl("--tw-scale-x", scaleStr)), true
	case 'y':
		return transformRule(css.RawDecl("--tw-scale-y", scaleStr)), true
	default:
		return transformRule(
			css.RawDecl("--tw-scale-x", scaleStr),
			css.RawDecl("--tw-scale-y", scaleStr),
		), true
	}
}

func parseSkew(val string, neg bool) (css.Rule, bool) {
	var prop, v string
	if strings.HasPrefix(val, "x-") {
		prop = "--tw-skew-x"
		v = val[2:]
	} else if strings.HasPrefix(val, "y-") {
		prop = "--tw-skew-y"
		v = val[2:]
	} else {
		return nil, false
	}
	if arb, ok := parseArbitraryValue(v); ok {
		if neg {
			arb = negateArbitraryLength(arb)
		}
		return transformRule(css.RawDecl(prop, arb)), true
	}
	n, ok := parsePositiveInt(v)
	if !ok {
		return nil, false
	}
	deg := strconv.Itoa(n) + "deg"
	if neg && n != 0 {
		deg = "-" + deg
	}
	return transformRule(css.RawDecl(prop, deg)), true
}

func parseOrigin(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.RawDecl("transform-origin", arb), true
	}
	switch val {
	case "center", "top", "right", "bottom", "left":
		return css.RawDecl("transform-origin", val), true
	case "top-right":
		return css.RawDecl("transform-origin", "top right"), true
	case "bottom-right":
		return css.RawDecl("transform-origin", "bottom right"), true
	case "bottom-left":
		return css.RawDecl("transform-origin", "bottom left"), true
	case "top-left":
		return css.RawDecl("transform-origin", "top left"), true
	default:
		return nil, false
	}
}

func parseOrder(val string, neg bool) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if neg {
			arb = negateArbitraryLength(arb)
		}
		return css.RawDecl("order", arb), true
	}
	if !neg {
		switch val {
		case "first":
			return css.RawDecl("order", "-9999"), true
		case "last":
			return css.RawDecl("order", "9999"), true
		case "none":
			return css.RawDecl("order", "0"), true
		}
	}
	n, ok := parsePositiveInt(val)
	if !ok || n < 1 {
		return nil, false
	}
	if neg {
		n = -n
	}
	return css.RawDecl("order", strconv.Itoa(n)), true
}

func parseGradientStop(val string, build func(string) css.Rule) (css.Rule, bool) {
	col, ok := parseGradientColor(val)
	if !ok {
		return nil, false
	}
	return build(col), true
}

func parseGradientColor(val string) (string, bool) {
	if len(val) > 4 && val[0] == '[' {
		if idx := strings.LastIndex(val, "]/"); idx > 1 {
			pct, okPct := parseOpacityPercent(val[idx+2:])
			arb, okArb := parseArbitraryColor(val[:idx+1])
			if okPct && okArb {
				return "color-mix(in srgb," + arb + " " + strconv.Itoa(pct) + "%,transparent)", true
			}
			return "", false
		}
	}
	if arb, ok := parseArbitraryColor(val); ok {
		return arb, true
	}
	return LookupColor(val)
}

func parseArbitraryColor(raw string) (string, bool) {
	arb, ok := parseArbitraryValue(raw)
	if !ok {
		return "", false
	}
	if strings.HasPrefix(arb, "color:") {
		v := strings.TrimSpace(arb[len("color:"):])
		if v == "" {
			return "", false
		}
		return v, true
	}
	return arb, true
}
