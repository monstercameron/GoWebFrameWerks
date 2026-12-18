package intl

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CollatorOptions configures locale-aware string comparison for Compare and
// SortStrings, mirroring browser Intl.Collator options.
type CollatorOptions struct {
	// Sensitivity controls which string differences produce non-zero results:
	// "base", "accent", "case", or "variant" (default when empty).
	Sensitivity string
	// Numeric enables natural numeric sorting for embedded ASCII digit runs
	// (for example "item2" < "item10").
	Numeric bool
	// IgnorePunctuation ignores punctuation and whitespace differences during
	// comparison.
	IgnorePunctuation bool
	// CaseFirst controls whether uppercase or lowercase sorts first when case
	// is significant: "upper", "lower", or "false" (locale default).
	CaseFirst string
}

// ListStyle controls the verbosity of FormatList output.
type ListStyle string

const (
	// ListLong formats lists in full form (e.g. "A, B, and C").
	ListLong ListStyle = "long"
	// ListShort formats lists in abbreviated form (e.g. "A, B, & C").
	ListShort ListStyle = "short"
	// ListNarrow formats lists in the most compact form (e.g. "A, B, C").
	ListNarrow ListStyle = "narrow"
)

// ListType controls the semantic conjunction of FormatList output.
type ListType string

const (
	// ListConjunction formats an "and"-style list.
	ListConjunction ListType = "conjunction"
	// ListDisjunction formats an "or"-style list.
	ListDisjunction ListType = "disjunction"
	// ListUnit formats a list of units without a conjunction word.
	ListUnit ListType = "unit"
)

// Granularity specifies the text segmentation level for Segment.
type Granularity string

const (
	// GranularityGrapheme splits text into user-perceived grapheme clusters.
	GranularityGrapheme Granularity = "grapheme"
	// GranularityWord splits text into word, whitespace, and punctuation segments.
	GranularityWord Granularity = "word"
	// GranularitySentence splits text into sentence segments.
	GranularitySentence Granularity = "sentence"
)

// Compare compares a and b according to locale and opts, returning -1 if a < b,
// 0 if a == b, and +1 if a > b.
func Compare(locale, a, b string, opts CollatorOptions) int {
	return comparePlatform(locale, a, b, opts)
}

// SortStrings sorts items in place according to locale and opts.
func SortStrings(locale string, items []string, opts CollatorOptions) {
	if len(items) < 2 {
		return
	}
	sortStringsPlatform(locale, items, opts)
}

// FormatList formats items as a localized list with the given listType and style.
// Empty listType defaults to ListConjunction; empty style defaults to ListLong.
func FormatList(locale string, items []string, listType ListType, style ListStyle) string {
	if listType == "" {
		listType = ListConjunction
	}
	if style == "" {
		style = ListLong
	}
	return formatListPlatform(locale, items, listType, style)
}

// Segment splits text into segments at the given granularity for locale.
// Empty granularity defaults to GranularityGrapheme.
func Segment(locale, text string, g Granularity) []string {
	if g == "" {
		g = GranularityGrapheme
	}
	if text == "" {
		return nil
	}
	return segmentPlatform(locale, text, g)
}

func normalizeCompareSign(v float64) int {
	if v < 0 {
		return -1
	}
	if v > 0 {
		return 1
	}
	return 0
}

func sortStringsFallback(locale string, items []string, opts CollatorOptions) {
	slices.SortFunc(items, func(a, b string) int {
		return compareFallback(locale, a, b, opts)
	})
}

func compareFallback(_ string, a, b string, opts CollatorOptions) int {
	if opts.IgnorePunctuation {
		a = stripPunctuation(a)
		b = stripPunctuation(b)
	}
	if a == b {
		return 0
	}

	sens := toLowerASCII(opts.Sensitivity)
	if sens == "" {
		sens = "variant"
	}
	caseFirst := toLowerASCII(opts.CaseFirst)

	// Pass 1: primary (base letters + optional numeric runs).
	if cmp := comparePass(a, b, opts.Numeric, func(ra, rb rune) int {
		ba := unicode.ToLower(stripLatinAccent(ra))
		bb := unicode.ToLower(stripLatinAccent(rb))
		if ba < bb {
			return -1
		}
		if ba > bb {
			return 1
		}
		return 0
	}); cmp != 0 {
		return cmp
	}
	if sens == "base" {
		return 0
	}

	// Pass 2: secondary (accents / diacritics, case-insensitive).
	if sens == "accent" || sens == "variant" {
		if cmp := comparePass(a, b, opts.Numeric, func(ra, rb rune) int {
			la := unicode.ToLower(ra)
			lb := unicode.ToLower(rb)
			if la < lb {
				return -1
			}
			if la > lb {
				return 1
			}
			return 0
		}); cmp != 0 {
			return cmp
		}
		if sens == "accent" {
			return 0
		}
	}

	// Pass 3: tertiary (case).
	if sens == "case" || sens == "variant" {
		if cmp := comparePass(a, b, opts.Numeric, func(ra, rb rune) int {
			ua := unicode.IsUpper(ra)
			ub := unicode.IsUpper(rb)
			if ua == ub {
				return 0
			}
			if caseFirst == "upper" {
				if ua {
					return -1
				}
				return 1
			}
			if ua {
				return 1
			}
			return -1
		}); cmp != 0 {
			return cmp
		}
	}

	return 0
}

func comparePass(a, b string, numeric bool, cmpRune func(ra, rb rune) int) int {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		ra, sa := utf8.DecodeRuneInString(a[ia:])
		rb, sb := utf8.DecodeRuneInString(b[ib:])

		if numeric && isASCIIDigit(ra) && isASCIIDigit(rb) {
			endA := scanASCIIDigits(a, ia)
			endB := scanASCIIDigits(b, ib)
			if cmp := compareNumericStrings(a[ia:endA], b[ib:endB]); cmp != 0 {
				return cmp
			}
			ia = endA
			ib = endB
			continue
		}

		if cmp := cmpRune(ra, rb); cmp != 0 {
			return cmp
		}
		ia += sa
		ib += sb
	}
	if ia < len(a) {
		return 1
	}
	if ib < len(b) {
		return -1
	}
	return 0
}

func isASCIIDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func scanASCIIDigits(s string, start int) int {
	i := start
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

func compareNumericStrings(a, b string) int {
	ta := strings.TrimLeft(a, "0")
	tb := strings.TrimLeft(b, "0")
	if len(ta) != len(tb) {
		if len(ta) < len(tb) {
			return -1
		}
		return 1
	}
	return strings.Compare(ta, tb)
}

func stripPunctuation(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsPunct(r) || unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func stripLatinAccent(r rune) rune {
	switch r {
	case 'À', 'Á', 'Â', 'Ã', 'Ä', 'Å', 'Ā', 'Ă', 'Ą':
		return 'A'
	case 'à', 'á', 'â', 'ã', 'ä', 'å', 'ā', 'ă', 'ą':
		return 'a'
	case 'Ç', 'Ć', 'Ĉ', 'Ċ', 'Č':
		return 'C'
	case 'ç', 'ć', 'ĉ', 'ċ', 'č':
		return 'c'
	case 'Ď', 'Đ':
		return 'D'
	case 'ď', 'đ':
		return 'd'
	case 'È', 'É', 'Ê', 'Ë', 'Ē', 'Ĕ', 'Ė', 'Ę', 'Ě':
		return 'E'
	case 'è', 'é', 'ê', 'ë', 'ē', 'ĕ', 'ė', 'ę', 'ě':
		return 'e'
	case 'Ì', 'Í', 'Î', 'Ï', 'Ĩ', 'Ī', 'Ĭ', 'Į', 'İ':
		return 'I'
	case 'ì', 'í', 'î', 'ï', 'ĩ', 'ī', 'ĭ', 'į', 'ı':
		return 'i'
	case 'Ñ', 'Ń', 'Ņ', 'Ň':
		return 'N'
	case 'ñ', 'ń', 'ņ', 'ň':
		return 'n'
	case 'Ò', 'Ó', 'Ô', 'Õ', 'Ö', 'Ø', 'Ō', 'Ŏ', 'Ő':
		return 'O'
	case 'ò', 'ó', 'ô', 'õ', 'ö', 'ø', 'ō', 'ŏ', 'ő':
		return 'o'
	case 'Ŕ', 'Ŗ', 'Ř':
		return 'R'
	case 'ŕ', 'ŗ', 'ř':
		return 'r'
	case 'Ś', 'Ŝ', 'Ş', 'Š':
		return 'S'
	case 'ś', 'ŝ', 'ş', 'š':
		return 's'
	case 'Ţ', 'Ť', 'Ŧ':
		return 'T'
	case 'ţ', 'ť', 'ŧ':
		return 't'
	case 'Ù', 'Ú', 'Û', 'Ü', 'Ũ', 'Ū', 'Ŭ', 'Ů', 'Ű', 'Ų':
		return 'U'
	case 'ù', 'ú', 'û', 'ü', 'ũ', 'ū', 'ŭ', 'ů', 'ű', 'ų':
		return 'u'
	case 'Ý', 'Ŷ', 'Ÿ':
		return 'Y'
	case 'ý', 'ÿ', 'ŷ':
		return 'y'
	case 'Ź', 'Ż', 'Ž':
		return 'Z'
	case 'ź', 'ż', 'ž':
		return 'z'
	default:
		return r
	}
}

func formatListFallback(_ string, items []string, listType ListType, style ListStyle) string {
	n := len(items)
	if n == 0 {
		return ""
	}
	if n == 1 {
		return items[0]
	}

	if listType == ListUnit {
		if style == ListNarrow {
			return strings.Join(items, " ")
		}
		return strings.Join(items, ", ")
	}

	pairSep := " and "
	endSep := ", and "
	switch listType {
	case ListConjunction:
		switch style {
		case ListShort:
			pairSep = " & "
			endSep = ", & "
		case ListNarrow:
			pairSep = ", "
			endSep = ", "
		}
	case ListDisjunction:
		pairSep = " or "
		endSep = ", or "
	}

	if n == 2 {
		return items[0] + pairSep + items[1]
	}
	return strings.Join(items[:n-1], ", ") + endSep + items[n-1]
}

func segmentFallback(_ string, text string, g Granularity) []string {
	if text == "" {
		return nil
	}
	switch g {
	case GranularityWord:
		return segmentWords(text)
	case GranularitySentence:
		return segmentSentences(text)
	default:
		return segmentGraphemes(text)
	}
}

func segmentGraphemes(text string) []string {
	runes := []rune(text)
	out := make([]string, 0, len(runes))
	for i := 0; i < len(runes); {
		start := i
		r := runes[i]
		i++

		// Keep CRLF as a single grapheme cluster.
		if r == '\r' && i < len(runes) && runes[i] == '\n' {
			i++
			out = append(out, string(runes[start:i]))
			continue
		}

		// Pair regional indicator symbols (flag emoji).
		if isRegionalIndicator(r) && i < len(runes) && isRegionalIndicator(runes[i]) {
			i++
		}

		// Attach combining marks, variation selectors, skin-tone modifiers, and ZWJ sequences.
		for i < len(runes) {
			next := runes[i]
			if next == '\u200D' { // Zero Width Joiner
				i++
				if i < len(runes) {
					i++
				}
				continue
			}
			if isGraphemeExtend(next) {
				i++
				continue
			}
			break
		}

		out = append(out, string(runes[start:i]))
	}
	return out
}

func isRegionalIndicator(r rune) bool {
	return r >= 0x1F1E6 && r <= 0x1F1FF
}

func isGraphemeExtend(r rune) bool {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Mc, r) {
		return true
	}
	// Variation selectors & emoji skin-tone modifiers.
	if (r >= 0xFE00 && r <= 0xFE0F) ||
		(r >= 0xE0100 && r <= 0xE01EF) ||
		(r >= 0x1F3FB && r <= 0x1F3FF) {
		return true
	}
	return false
}

func segmentWords(text string) []string {
	runes := []rune(text)
	var out []string
	for i := 0; i < len(runes); {
		r := runes[i]
		switch {
		case isWordRune(r):
			start := i
			i++
			for i < len(runes) {
				cur := runes[i]
				if isWordRune(cur) {
					i++
					continue
				}
				// Keep contractions ("don't", "it’s") and decimal numbers ("3.14") intact.
				if (cur == '\'' || cur == '’') && i+1 < len(runes) && unicode.IsLetter(runes[i-1]) && unicode.IsLetter(runes[i+1]) {
					i++
					continue
				}
				if (cur == '.' || cur == ',') && i+1 < len(runes) && unicode.IsDigit(runes[i-1]) && unicode.IsDigit(runes[i+1]) {
					i++
					continue
				}
				break
			}
			out = append(out, string(runes[start:i]))

		case unicode.IsSpace(r):
			start := i
			if r == '\r' && i+1 < len(runes) && runes[i+1] == '\n' {
				i += 2
			} else if r == '\n' || r == '\r' {
				i++
			} else {
				i++
				for i < len(runes) && unicode.IsSpace(runes[i]) && runes[i] != '\n' && runes[i] != '\r' {
					i++
				}
			}
			out = append(out, string(runes[start:i]))

		default:
			out = append(out, string(r))
			i++
		}
	}
	return out
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' ||
		unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r)
}

func segmentSentences(text string) []string {
	runes := []rune(text)
	var out []string
	start := 0
	for i := 0; i < len(runes); {
		r := runes[i]
		if isSentenceTerminator(r) {
			// Do not break inside decimal numbers like "3.14".
			if r == '.' && i > start && i+1 < len(runes) && unicode.IsDigit(runes[i-1]) && unicode.IsDigit(runes[i+1]) {
				i++
				continue
			}
			i++
			// Consume repeated terminators (e.g. "?!", "...").
			for i < len(runes) && isSentenceTerminator(runes[i]) {
				i++
			}
			// Consume closing quotes/brackets immediately following terminator.
			for i < len(runes) && isSentenceClose(runes[i]) {
				i++
			}
			// Consume trailing whitespace belonging to this sentence segment.
			for i < len(runes) && unicode.IsSpace(runes[i]) {
				if runes[i] == '\r' && i+1 < len(runes) && runes[i+1] == '\n' {
					i += 2
					break
				}
				if runes[i] == '\n' || runes[i] == '\r' {
					i++
					break
				}
				i++
			}
			out = append(out, string(runes[start:i]))
			start = i
			continue
		}
		if r == '\r' || r == '\n' {
			if r == '\r' && i+1 < len(runes) && runes[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			out = append(out, string(runes[start:i]))
			start = i
			continue
		}
		i++
	}
	if start < len(runes) {
		out = append(out, string(runes[start:]))
	}
	return out
}

func isSentenceTerminator(r rune) bool {
	switch r {
	case '.', '!', '?', '。', '！', '？', '…':
		return true
	default:
		return false
	}
}

func isSentenceClose(r rune) bool {
	switch r {
	case '"', '\'', ')', ']', '}', '”', '’', '»', '」', '』':
		return true
	default:
		return false
	}
}
