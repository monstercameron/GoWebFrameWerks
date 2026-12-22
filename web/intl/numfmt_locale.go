package intl

import "strings"

// Bidi and space characters that browsers insert into Arabic and Spanish
// output. They are written as escapes so the table reads without invisible
// glyphs.
const (
	nbsp  = "\u00a0" // no-break space: currency and percent separators
	nnbsp = "\u202f" // narrow no-break space: French digit grouping
	lrm   = "\u200e" // left-to-right mark
	rlm   = "\u200f" // right-to-left mark
	alm   = "\u061c" // Arabic letter mark
)

// numberProfile is the CLDR layout one locale uses in Intl.NumberFormat. Each
// field was read from Chromium's Intl output, not from the CLDR XML, so the
// table is what the browser prints.
//
// Currency templates use these placeholders: {s} the symbol, {n} the number,
// {-} the minus sign, and {_} a no-break space. When curSpaceLetters is set,
// a symbol that ends in an ASCII letter gets a no-break space before the
// digits, as ICU's currency spacing does ("CHF 12", but "$12").
type numberProfile struct {
	group, decimal  string
	minGroup        int    // minimumGroupingDigits: 2 leaves four-digit integers ungrouped
	arabicDigits    bool   // Arabic-Indic digits (the arab numbering system)
	minus           string // sign for negative numbers, including any bidi mark
	pctSep          string // between the digits and the percent sign
	pctSign         string
	pctTail         string    // after the percent sign (bidi marks in Arabic)
	symbols         [4]string // USD, EUR, GBP, JPY; other codes print as their ISO code
	curPos          string    // currency template for non-negative amounts
	curNeg          string    // currency template for negative amounts
	curSpaceLetters bool
	curDecimal      string // decimal mark for currency amounts when it differs (fr-CH)
}

const (
	tmplSymNum      = "{s}{n}"
	tmplNumSymSpace = "{n}{_}{s}"
	tmplSymSpaceNum = "{s}{_}{n}"
)

// numberProfiles is keyed by lowercase BCP 47 tags. A tag that is not listed
// falls back through its parent tags, so es-ES uses es, and ar-EG is listed
// on its own because its digits differ.
var numberProfiles = map[string]numberProfile{
	"en": {
		group: ",", decimal: ".", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"$", "€", "£", "¥"},
		curPos:  tmplSymNum, curNeg: "{-}" + tmplSymNum, curSpaceLetters: true,
	},
	"en-gb": {
		group: ",", decimal: ".", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"US$", "€", "£", "JP¥"},
		curPos:  tmplSymNum, curNeg: "{-}" + tmplSymNum, curSpaceLetters: true,
	},
	"es": {
		group: ".", decimal: ",", minGroup: 2, minus: "-", pctSep: nbsp, pctSign: "%",
		symbols: [4]string{"US$", "€", "GBP", "JPY"},
		curPos:  tmplNumSymSpace, curNeg: "{-}" + tmplNumSymSpace,
	},
	"es-gq": {
		group: ".", decimal: ",", minGroup: 2, minus: "-", pctSep: nbsp, pctSign: "%",
		symbols: [4]string{"US$", "€", "GBP", "JPY"},
		curPos:  tmplSymNum, curNeg: "{-}" + tmplSymNum, curSpaceLetters: true,
	},
	// Latin America: comma groups and point decimal, no grouping under 5 digits.
	"es-mx": {
		group: ",", decimal: ".", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"USD", "EUR", "GBP", "JPY"},
		curPos:  tmplSymSpaceNum, curNeg: "{-}" + tmplSymSpaceNum,
	},
	"es-419": {
		group: ",", decimal: ".", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"USD", "EUR", "GBP", "JPY"},
		curPos:  tmplSymSpaceNum, curNeg: "{-}" + tmplSymSpaceNum,
	},
	"es-us": {
		group: ",", decimal: ".", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"$", "EUR", "GBP", "¥"},
		curPos:  tmplSymNum, curNeg: "{-}" + tmplSymNum, curSpaceLetters: true,
	},
	// Point groups and comma decimal, grouping from 4 digits.
	"es-ar": {
		group: ".", decimal: ",", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"US$", "EUR", "GBP", "JPY"},
		curPos:  tmplSymSpaceNum, curNeg: "{-}" + tmplSymSpaceNum,
	},
	"es-co": {
		group: ".", decimal: ",", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"US$", "EUR", "GBP", "JPY"},
		curPos:  tmplSymSpaceNum, curNeg: "{-}" + tmplSymSpaceNum,
	},
	"es-cl": {
		group: ".", decimal: ",", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"US$", "EUR", "GBP", "JPY"},
		curPos:  tmplSymNum, curNeg: "{s}{-}{n}", curSpaceLetters: true,
	},
	"es-cr": {
		group: nbsp, decimal: ",", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"USD", "EUR", "GBP", "JPY"},
		curPos:  tmplSymSpaceNum, curNeg: "{-}" + tmplSymSpaceNum,
	},
	"de": {
		group: ".", decimal: ",", minGroup: 1, minus: "-", pctSep: nbsp, pctSign: "%",
		symbols: [4]string{"$", "€", "£", "¥"},
		curPos:  tmplNumSymSpace, curNeg: "{-}" + tmplNumSymSpace,
	},
	"fr": {
		group: nnbsp, decimal: ",", minGroup: 1, minus: "-", pctSep: nbsp, pctSign: "%",
		symbols: [4]string{"$US", "€", "£GB", "JPY"},
		curPos:  tmplNumSymSpace, curNeg: "{-}" + tmplNumSymSpace,
	},
	"fr-ca": {
		group: nbsp, decimal: ",", minGroup: 1, minus: "-", pctSep: nbsp, pctSign: "%",
		symbols: [4]string{"$\u00a0US", "€", "£", "¥"},
		curPos:  tmplNumSymSpace, curNeg: "{-}" + tmplNumSymSpace,
	},
	"fr-ch": {
		group: "'", decimal: ",", curDecimal: ".", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"$US", "€", "£GB", "JPY"},
		curPos:  tmplNumSymSpace, curNeg: "{-}" + tmplNumSymSpace,
	},
	"it": {
		group: ".", decimal: ",", minGroup: 2, minus: "-", pctSign: "%",
		symbols: [4]string{"USD", "€", "£", "JPY"},
		curPos:  tmplNumSymSpace, curNeg: "{-}" + tmplNumSymSpace,
	},
	"nl": {
		group: ".", decimal: ",", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"US$", "€", "£", "JP¥"},
		curPos:  tmplSymSpaceNum, curNeg: "{s}{_}{-}{n}",
	},
	"pt": {
		group: ".", decimal: ",", minGroup: 1, minus: "-", pctSign: "%",
		symbols: [4]string{"US$", "€", "£", "JP¥"},
		curPos:  tmplSymSpaceNum, curNeg: "{-}" + tmplSymSpaceNum,
	},
	"pt-pt": {
		group: nbsp, decimal: ",", minGroup: 2, minus: "-", pctSign: "%",
		symbols: [4]string{"US$", "€", "£", "JP¥"},
		curPos:  tmplNumSymSpace, curNeg: "{-}" + tmplNumSymSpace,
	},
	"pl": {
		group: nbsp, decimal: ",", minGroup: 2, minus: "-", pctSign: "%",
		symbols: [4]string{"USD", "€", "GBP", "JPY"},
		curPos:  tmplNumSymSpace, curNeg: "{-}" + tmplNumSymSpace,
	},
	// Arabic with Latin digits, as ICU uses for bare "ar" and for the
	// Maghreb regions, which group with a point and use a comma decimal.
	"ar":    arabicLatin(",", "."),
	"ar-ma": arabicLatin(".", ","),
	"ar-dz": arabicLatin(".", ","),
	"ar-tn": arabicLatin(".", ","),
	"ar-ly": arabicLatin(".", ","),
	// Arabic-Indic digits, the arab numbering system.
	"ar-eg": arabicIndic(),
	"ar-sa": arabicIndic(),
	"ar-iq": arabicIndic(),
	"ar-jo": arabicIndic(),
	"ar-lb": arabicIndic(),
	"ar-kw": arabicIndic(),
	"ar-sd": arabicIndic(),
	"ar-om": arabicIndic(),
	"ar-qa": arabicIndic(),
	"ar-bh": arabicIndic(),
	"ar-ye": arabicIndic(),
	"ar-sy": arabicIndic(),
	"ar-ps": arabicIndic(),
}

// arabicLatin is the layout for Arabic written with Latin digits. Its minus
// and currency strings carry bidi marks, which browsers insert.
func arabicLatin(group, decimal string) numberProfile {
	return numberProfile{
		group: group, decimal: decimal, minGroup: 1,
		minus:  lrm + "-",
		pctSep: lrm, pctSign: "%", pctTail: lrm,
		symbols: [4]string{"US$", "€", "UK£", "JP¥"},
		curPos:  rlm + tmplNumSymSpace,
		curNeg:  rlm + "{-}" + tmplNumSymSpace,
	}
}

// arabicIndic is the layout for Arabic with Arabic-Indic digits. Its
// separators are the Arabic thousands and decimal marks, and its percent sign
// is the Arabic one.
func arabicIndic() numberProfile {
	return numberProfile{
		group: "\u066c", decimal: "\u066b", minGroup: 1, arabicDigits: true,
		minus:   alm + "-",
		pctSign: "\u066a", pctTail: alm,
		symbols: [4]string{"US$", "€", "UK£", "JP¥"},
		curPos:  rlm + tmplNumSymSpace,
		curNeg:  "{-}" + rlm + tmplNumSymSpace,
	}
}

// profileFor returns the layout for locale, following parent tags, and
// falls back to English when nothing matches.
func profileFor(locale string) numberProfile {
	tag := toLowerASCII(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
	for tag != "" {
		if p, ok := numberProfiles[tag]; ok {
			return p
		}
		idx := strings.LastIndexByte(tag, '-')
		if idx < 0 {
			break
		}
		tag = tag[:idx]
	}
	return numberProfiles["en"]
}

// symbol returns the currency symbol the profile prints for an ISO 4217 code.
// Codes without a symbol in the table print as the code itself.
func (p numberProfile) symbol(code string) string {
	switch code {
	case "USD":
		return p.symbols[0]
	case "EUR":
		return p.symbols[1]
	case "GBP":
		return p.symbols[2]
	case "JPY":
		return p.symbols[3]
	}
	return code
}

// expandCurrency fills a currency template with the symbol, the number, and
// the minus sign.
func (p numberProfile) expandCurrency(tmpl, sym, num, minus string) string {
	var b strings.Builder
	for i := 0; i < len(tmpl); {
		switch {
		case strings.HasPrefix(tmpl[i:], "{s}"):
			b.WriteString(sym)
			i += len("{s}")
			if p.curSpaceLetters && strings.HasPrefix(tmpl[i:], "{n}") && endsWithASCIILetter(sym) {
				b.WriteString(nbsp)
			}
		case strings.HasPrefix(tmpl[i:], "{n}"):
			b.WriteString(num)
			i += len("{n}")
		case strings.HasPrefix(tmpl[i:], "{-}"):
			b.WriteString(minus)
			i += len("{-}")
		case strings.HasPrefix(tmpl[i:], "{_}"):
			b.WriteString(nbsp)
			i += len("{_}")
		default:
			b.WriteByte(tmpl[i])
			i++
		}
	}
	return b.String()
}

func endsWithASCIILetter(s string) bool {
	if s == "" {
		return false
	}
	c := s[len(s)-1]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// localizeDigits maps ASCII digits to Arabic-Indic digits when the profile
// uses them. Other bytes are left as they are.
func (p numberProfile) localizeDigits(s string) string {
	if !p.arabicDigits {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			b.WriteRune(rune(0x0660 + int(c-'0')))
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// groupDigits inserts the profile's group separator into the integer digits
// once the integer has at least 3+minGroup digits.
func (p numberProfile) groupDigits(intPart string) string {
	if len(intPart) < 3+p.minGroup {
		return intPart
	}
	return insertGrouping(intPart, p.group)
}
