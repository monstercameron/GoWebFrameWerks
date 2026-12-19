package css

import (
	"hash/fnv"
	"math"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/simdfast"
)

const hexDigits = "0123456789abcdef"

// hashRule returns a deterministic 64-bit FNV-1a class/rule identifier formatted
// as "fw-<16-hex>" (all 64 bits) without using fmt. The full width keeps the
// accidental-collision probability negligible; a collision is not detected, and
// Sink keeps the first rule seen for a hash.
func hashRule(s string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	sum := h.Sum64()
	var out [19]byte
	out[0] = 'f'
	out[1] = 'w'
	out[2] = '-'
	for i := range 16 {
		shift := uint(60 - i*4)
		out[3+i] = hexDigits[(sum>>shift)&0xf]
	}
	return string(out[:])
}

// formatFloat formats a finite float64 concisely without scientific notation.
func formatFloat(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// isCSSGradientValue reports whether val contains a CSS gradient function
// (linear-gradient, radial-gradient, conic-gradient, or their repeating-*
// variants) using an ASCII case-insensitive scan (zero regexp).
func isCSSGradientValue(val string) bool {
	if len(val) < len("conic-gradient(") {
		return false
	}
	for i := 0; i < len(val); i++ {
		switch val[i] {
		case 'l', 'L':
			if hasPrefixFoldASCII(val[i:], "linear-gradient(") {
				return true
			}
		case 'r', 'R':
			if hasPrefixFoldASCII(val[i:], "radial-gradient(") ||
				hasPrefixFoldASCII(val[i:], "repeating-linear-gradient(") ||
				hasPrefixFoldASCII(val[i:], "repeating-radial-gradient(") ||
				hasPrefixFoldASCII(val[i:], "repeating-conic-gradient(") {
				return true
			}
		case 'c', 'C':
			if hasPrefixFoldASCII(val[i:], "conic-gradient(") {
				return true
			}
		}
	}
	return false
}

// EscapeCSS escapes "</" sequences as "<\/" so rendered CSS rules cannot
// prematurely close an enclosing <style> element during SSR.
func EscapeCSS(s string) string {
	if !strings.Contains(s, "</") {
		return s
	}
	return strings.ReplaceAll(s, "</", "<\\/")
}

// ValidateVarName validates that name matches ^--[a-zA-Z0-9_-]+$ using a
// manual ASCII byte check (zero regexp).
func ValidateVarName(name string) error {
	if len(name) < 3 || name[0] != '-' || name[1] != '-' {
		return errcode.New(errcode.SecRawCSSEscape, "css custom property name must start with '--' and be at least 3 bytes", nil)
	}
	for i := 2; i < len(name); i++ {
		b := name[i]
		isAlpha := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		if !isAlpha && !isDigit && b != '_' && b != '-' {
			return errcode.New(errcode.SecRawCSSEscape, "css custom property name contains invalid character", nil)
		}
	}
	return nil
}

// ValidateCSSValue validates a CSS property value using manual ASCII byte checks,
// rejecting ';', '{', '}', '\', '/*', '</style' (case-insensitive), unbalanced
// quotes/parentheses/brackets, newlines inside quotes, nul bytes, and 'url(',
// 'image-set(', and 'expression(' (case-insensitive).
func ValidateCSSValue(val string) error {
	if val == "" {
		return errcode.New(errcode.SecRawCSSEscape, "css value must not be empty", nil)
	}
	// Fast SIMD rejection check: when val contains no disallowed delimiter/quote/
	// escape/nul/'<' byte AND no '(', ')', '[', ']', '/', '\n', '\r', or '\f',
	// it is guaranteed valid without a per-byte scan.
	if simdfast.FindCSSUnsafeByte(val) < 0 && strings.IndexAny(val, "()[]/\n\r\f") < 0 {
		return nil
	}
	var inSingle, inDouble bool
	var stackBuf [16]byte
	stack := stackBuf[:0]
	n := len(val)
	for i := 0; i < n; i++ {
		b := val[i]
		if b == 0 {
			return errcode.New(errcode.SecRawCSSEscape, "css value contains nul byte", nil)
		}
		if b == '\\' {
			return errcode.New(errcode.SecRawCSSEscape, "css value contains disallowed backslash escape", nil)
		}
		switch b {
		case ';', '{', '}':
			return errcode.New(errcode.SecRawCSSEscape, "css value contains disallowed delimiter", nil)
		case '\n', '\r', '\f':
			if inSingle || inDouble {
				return errcode.New(errcode.SecRawCSSEscape, "css value contains newline inside quotes", nil)
			}
		case '/':
			if (i+1 < n && val[i+1] == '*') || (i > 0 && val[i-1] == '*') {
				return errcode.New(errcode.SecRawCSSEscape, "css value contains disallowed comment sequence", nil)
			}
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '(':
			if !inSingle && !inDouble {
				stack = append(stack, ')')
			}
		case '[':
			if !inSingle && !inDouble {
				stack = append(stack, ']')
			}
		case ')', ']':
			if !inSingle && !inDouble {
				if len(stack) == 0 || stack[len(stack)-1] != b {
					return errcode.New(errcode.SecRawCSSEscape, "css value contains unbalanced parentheses or brackets", nil)
				}
				stack = stack[:len(stack)-1]
			}
		case '<':
			if hasPrefixFoldASCII(val[i:], "</style") {
				return errcode.New(errcode.SecRawCSSEscape, "css value contains disallowed </style sequence", nil)
			}
		case 'u', 'U':
			if hasPrefixFoldASCII(val[i:], "url(") {
				return errcode.New(errcode.SecRawCSSEscape, "css value contains disallowed url() call", nil)
			}
		case 'i', 'I':
			if hasPrefixFoldASCII(val[i:], "image-set(") {
				return errcode.New(errcode.SecRawCSSEscape, "css value contains disallowed image-set() call", nil)
			}
		case 'e', 'E':
			if hasPrefixFoldASCII(val[i:], "expression(") {
				return errcode.New(errcode.SecRawCSSEscape, "css value contains disallowed expression() call", nil)
			}
		}
	}
	if inSingle || inDouble {
		return errcode.New(errcode.SecRawCSSEscape, "css value contains unbalanced quotes", nil)
	}
	if len(stack) != 0 {
		return errcode.New(errcode.SecRawCSSEscape, "css value contains unbalanced parentheses or brackets", nil)
	}
	return nil
}

func validatePropName(prop string) error {
	if len(prop) == 0 {
		return errcode.New(errcode.SecRawCSSEscape, "css property name must not be empty", nil)
	}
	for i := 0; i < len(prop); i++ {
		b := prop[i]
		isAlpha := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		if !isAlpha && !isDigit && b != '-' && b != '_' {
			return errcode.New(errcode.SecRawCSSEscape, "css property name contains invalid character", nil)
		}
	}
	return nil
}

func validateSelectorOrQuery(s string) error {
	if trimASCIIWS(s) == "" {
		return errcode.New(errcode.SecRawCSSEscape, "css selector or query must not be empty", nil)
	}
	// Why: fast path must also exclude (), [], /, and newlines so unbalanced
	// brackets/parens, CSS comments (/* and */), and newlines inside quotes
	// (<bad-string-token> breakouts) are never bypassed.
	if simdfast.FindCSSUnsafeByte(s) < 0 && strings.IndexAny(s, "()[]/\n\r\f") < 0 {
		return nil
	}
	var inSingle, inDouble bool
	var stackBuf [16]byte
	stack := stackBuf[:0]
	n := len(s)
	for i := 0; i < n; i++ {
		b := s[i]
		if b == 0 {
			return errcode.New(errcode.SecRawCSSEscape, "css selector or query contains nul byte", nil)
		}
		if b == '\\' {
			return errcode.New(errcode.SecRawCSSEscape, "css selector or query contains disallowed backslash escape", nil)
		}
		switch b {
		case ';', '{', '}':
			return errcode.New(errcode.SecRawCSSEscape, "css selector or query contains disallowed delimiter", nil)
		case '\n', '\r', '\f':
			if inSingle || inDouble {
				return errcode.New(errcode.SecRawCSSEscape, "css selector or query contains newline inside quotes", nil)
			}
		case '/':
			if (i+1 < n && s[i+1] == '*') || (i > 0 && s[i-1] == '*') {
				return errcode.New(errcode.SecRawCSSEscape, "css selector or query contains disallowed comment sequence", nil)
			}
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '(':
			if !inSingle && !inDouble {
				stack = append(stack, ')')
			}
		case '[':
			if !inSingle && !inDouble {
				stack = append(stack, ']')
			}
		case ')', ']':
			if !inSingle && !inDouble {
				if len(stack) == 0 || stack[len(stack)-1] != b {
					return errcode.New(errcode.SecRawCSSEscape, "css selector or query contains unbalanced parentheses or brackets", nil)
				}
				stack = stack[:len(stack)-1]
			}
		case '<':
			if hasPrefixFoldASCII(s[i:], "</style") {
				return errcode.New(errcode.SecRawCSSEscape, "css selector or query contains disallowed </style sequence", nil)
			}
		}
	}
	if inSingle || inDouble {
		return errcode.New(errcode.SecRawCSSEscape, "css selector or query has unbalanced quotes", nil)
	}
	if len(stack) != 0 {
		return errcode.New(errcode.SecRawCSSEscape, "css selector or query contains unbalanced parentheses or brackets", nil)
	}
	return nil
}

// normalizeAttrSel validates and canonicalizes a single CSS attribute selector
// (either `attr="val"` or `[attr="val"]`).
// Why: rejecting unquoted '[', ']', and ',' inside the attribute body guarantees
// no input can close the selector early and inject descendant/sibling/list
// selectors or break out of the surrounding rule.
func normalizeAttrSel(attrExpr string) (string, error) {
	if err := validateSelectorOrQuery(attrExpr); err != nil {
		return "", err
	}
	trimmed := trimASCIIWS(attrExpr)
	inner := trimmed
	if trimmed[0] == '[' {
		if trimmed[len(trimmed)-1] != ']' {
			return "", errcode.New(errcode.SecRawCSSEscape, "css attribute selector has trailing tokens after ']'", nil)
		}
		inner = trimmed[1 : len(trimmed)-1]
	}
	if trimASCIIWS(inner) == "" {
		return "", errcode.New(errcode.SecRawCSSEscape, "css attribute selector must not be empty", nil)
	}
	var inSingle, inDouble bool
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case ',', '[', ']':
			if !inSingle && !inDouble {
				return "", errcode.New(errcode.SecRawCSSEscape, "css attribute selector must not contain unquoted ',', '[', or ']'", nil)
			}
		}
	}
	return "[" + inner + "]", nil
}

// validateScopeID validates a Sink.AddVarRule scopeID interpolated into
// `[data-fw="<scopeID>"]`, allowing only safe ASCII identifier/scope bytes so
// no input can close the attribute value/selector or inject rules/comments/escapes.
func validateScopeID(scopeID string) error {
	if scopeID == "" {
		return errcode.New(errcode.SecRawCSSEscape, "css scopeID must not be empty", nil)
	}
	for i := 0; i < len(scopeID); i++ {
		b := scopeID[i]
		isAlpha := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		// '%', '+' and '~' come from URL-escaped keyed-row keys (app SSR scopes
		// are "<scope>:K:<url.QueryEscape(key)>"). None of them can end the
		// quoted [data-fw="..."] value or start a CSS escape, comment or rule.
		if !isAlpha && !isDigit && b != '-' && b != '_' && b != ':' && b != '.' && b != '%' && b != '+' && b != '~' {
			return errcode.New(errcode.SecRawCSSEscape, "css scopeID contains disallowed character", nil)
		}
	}
	return nil
}

func validateFontSrc(src string) error {
	if src == "" {
		return errcode.New(errcode.SecRawCSSEscape, "font src must not be empty", nil)
	}
	var inSingle, inDouble bool
	var stackBuf [16]byte
	stack := stackBuf[:0]
	n := len(src)
	for i := 0; i < n; i++ {
		b := src[i]
		if b == 0 {
			return errcode.New(errcode.SecRawCSSEscape, "font src contains nul byte", nil)
		}
		if b == '\\' {
			return errcode.New(errcode.SecRawCSSEscape, "font src contains disallowed backslash escape", nil)
		}
		if b == '{' || b == '}' {
			return errcode.New(errcode.SecRawCSSEscape, "font src contains disallowed brace", nil)
		}
		switch b {
		case '\n', '\r', '\f':
			if inSingle || inDouble {
				return errcode.New(errcode.SecRawCSSEscape, "font src contains newline inside quotes", nil)
			}
		case '/':
			if (i+1 < n && src[i+1] == '*') || (i > 0 && src[i-1] == '*') {
				return errcode.New(errcode.SecRawCSSEscape, "font src contains disallowed comment sequence", nil)
			}
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '(':
			if !inSingle && !inDouble {
				stack = append(stack, ')')
			}
		case '[':
			if !inSingle && !inDouble {
				stack = append(stack, ']')
			}
		case ')', ']':
			if !inSingle && !inDouble {
				if len(stack) == 0 || stack[len(stack)-1] != b {
					return errcode.New(errcode.SecRawCSSEscape, "font src contains unbalanced parenthesis or bracket", nil)
				}
				stack = stack[:len(stack)-1]
			}
		case '<':
			if hasPrefixFoldASCII(src[i:], "</style") {
				return errcode.New(errcode.SecRawCSSEscape, "font src contains disallowed </style sequence", nil)
			}
		case 'i', 'I':
			if hasPrefixFoldASCII(src[i:], "image-set(") {
				return errcode.New(errcode.SecRawCSSEscape, "font src contains disallowed image-set() call", nil)
			}
		case 'e', 'E':
			if hasPrefixFoldASCII(src[i:], "expression(") {
				return errcode.New(errcode.SecRawCSSEscape, "font src contains disallowed expression() call", nil)
			}
		}
	}
	if inSingle || inDouble || len(stack) != 0 {
		return errcode.New(errcode.SecRawCSSEscape, "font src contains unbalanced quotes, parentheses, or brackets", nil)
	}

	start := 0
	inSingle, inDouble = false, false
	parenDepth := 0
	for i := 0; i <= len(src); i++ {
		if i < len(src) {
			b := src[i]
			switch b {
			case '\'':
				if !inDouble {
					inSingle = !inSingle
				}
				continue
			case '"':
				if !inSingle {
					inDouble = !inDouble
				}
				continue
			case '(':
				if !inSingle && !inDouble {
					parenDepth++
				}
				continue
			case ')':
				if !inSingle && !inDouble && parenDepth > 0 {
					parenDepth--
				}
				continue
			}
			if b != ',' || inSingle || inDouble || parenDepth != 0 {
				continue
			}
		}
		if err := validateFontSrcItem(trimASCIIWS(src[start:i])); err != nil {
			return err
		}
		start = i + 1
	}
	return nil
}

func validateFontSrcItem(item string) error {
	if item == "" {
		return errcode.New(errcode.SecRawCSSEscape, "font src contains empty source item", nil)
	}
	if hasPrefixFoldASCII(item, "local(") {
		end := findClosingParen(item, len("local("))
		if end < 0 || trimASCIIWS(item[end+1:]) != "" {
			return errcode.New(errcode.SecRawCSSEscape, "font src local() syntax is invalid", nil)
		}
		arg := unwrapCSSQuotes(trimASCIIWS(item[len("local("):end]))
		if arg == "" || strings.ContainsRune(arg, ';') || containsFoldASCII(arg, "url(") {
			return errcode.New(errcode.SecRawCSSEscape, "font src local() argument is invalid", nil)
		}
		return nil
	}
	if !hasPrefixFoldASCII(item, "url(") {
		return errcode.New(errcode.SecRawCSSEscape, "font src item must begin with local() or url()", nil)
	}
	end := findClosingParen(item, len("url("))
	if end < 0 {
		return errcode.New(errcode.SecRawCSSEscape, "font src url() is unclosed", nil)
	}
	rawURL := unwrapCSSQuotes(trimASCIIWS(item[len("url("):end]))
	if !isSafeFontURL(rawURL) {
		return errcode.New(errcode.SecRawCSSEscape, "font src url() scheme or characters are disallowed", nil)
	}
	rest := trimASCIIWS(item[end+1:])
	for rest != "" {
		var prefixLen int
		switch {
		case hasPrefixFoldASCII(rest, "format("):
			prefixLen = len("format(")
		case hasPrefixFoldASCII(rest, "tech("):
			prefixLen = len("tech(")
		default:
			return errcode.New(errcode.SecRawCSSEscape, "font src contains unexpected trailing modifier", nil)
		}
		modEnd := findClosingParen(rest, prefixLen)
		if modEnd < 0 {
			return errcode.New(errcode.SecRawCSSEscape, "font src modifier is unclosed", nil)
		}
		modArg := unwrapCSSQuotes(trimASCIIWS(rest[prefixLen:modEnd]))
		if modArg == "" || strings.ContainsRune(modArg, ';') || containsFoldASCII(modArg, "url(") {
			return errcode.New(errcode.SecRawCSSEscape, "font src modifier argument is invalid", nil)
		}
		rest = trimASCIIWS(rest[modEnd+1:])
	}
	return nil
}

func validateImportURL(u string) error {
	if !isSafeImportURL(u) {
		return errcode.New(errcode.SecRawCSSEscape, "css import url scheme or characters are disallowed", nil)
	}
	return nil
}

func isSafeImportURL(u string) bool {
	if u == "" {
		return false
	}
	for i := 0; i < len(u); i++ {
		c := u[i]
		if c <= 0x20 || c == 0x7f || c == ';' || c == '{' || c == '}' || c == '\\' || c == '<' || c == '>' || c == '"' || c == '\'' {
			return false
		}
	}
	return hasPrefixFoldASCII(u, "https://") ||
		hasPrefixFoldASCII(u, "http://") ||
		strings.HasPrefix(u, "/") ||
		strings.HasPrefix(u, "./") ||
		strings.HasPrefix(u, "../")
}

func isSafeFontURL(u string) bool {
	if u == "" {
		return false
	}
	for i := 0; i < len(u); i++ {
		c := u[i]
		if c <= 0x20 || c == 0x7f || c == '{' || c == '}' || c == '\\' || c == '<' || c == '>' || c == '"' || c == '\'' {
			return false
		}
	}
	if hasPrefixFoldASCII(u, "data:font/") {
		comma := strings.IndexByte(u, ',')
		if comma <= len("data:font/") {
			return false
		}
		hdr := u[len("data:font/"):comma]
		data := u[comma+1:]
		if strings.ContainsRune(data, ';') {
			return false
		}
		semi := strings.IndexByte(hdr, ';')
		if semi >= 0 {
			subtype := hdr[:semi]
			param := hdr[semi+1:]
			if subtype == "" || !strings.EqualFold(param, "base64") {
				return false
			}
		} else if hdr == "" {
			return false
		}
		return true
	}
	if strings.ContainsRune(u, ';') {
		return false
	}
	return hasPrefixFoldASCII(u, "https://") ||
		hasPrefixFoldASCII(u, "http://") ||
		strings.HasPrefix(u, "/") ||
		strings.HasPrefix(u, "./") ||
		strings.HasPrefix(u, "../")
}

func findClosingParen(s string, start int) int {
	var inSingle, inDouble bool
	depth := 1
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '(':
			if !inSingle && !inDouble {
				depth++
			}
		case ')':
			if !inSingle && !inDouble {
				depth--
				if depth == 0 {
					return i
				}
			}
		}
	}
	return -1
}

func unwrapCSSQuotes(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return trimASCIIWS(s[1 : len(s)-1])
	}
	return s
}

func trimASCIIWS(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r' || s[start] == '\f') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r' || s[end-1] == '\f') {
		end--
	}
	return s[start:end]
}

func containsFoldASCII(s, substr string) bool {
	if len(substr) == 0 {
		return true
	}
	for i := 0; i+len(substr) <= len(s); i++ {
		if hasPrefixFoldASCII(s[i:], substr) {
			return true
		}
	}
	return false
}

func hasPrefixFoldASCII(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		a := s[i]
		b := prefix[i]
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

func mustValidCSSValue(val string) {
	if err := ValidateCSSValue(val); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
}

func mustValidVarName(name string) {
	if err := ValidateVarName(name); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
}

func mustValidScopeID(scopeID string) {
	if err := validateScopeID(scopeID); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
}
