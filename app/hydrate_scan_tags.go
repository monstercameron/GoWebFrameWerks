package app

func isValidTagASCII(tag string) bool {
	if len(tag) == 0 || validTagByte[tag[0]]&2 == 0 {
		return false
	}
	for i := 1; i < len(tag); i++ {
		if validTagByte[tag[i]] == 0 {
			return false
		}
	}
	return true
}

func isValidAttrASCII(name string) bool {
	if len(name) == 0 || validAttrByte[name[0]]&2 == 0 {
		return false
	}
	for i := 1; i < len(name); i++ {
		if validAttrByte[name[i]] == 0 {
			return false
		}
	}
	return true
}

//go:noinline
func eqFoldASCII(a, lowerB string) bool {
	if len(a) != len(lowerB) {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerB[i] {
			return false
		}
	}
	return true
}

//go:noinline
func hydrateEqualFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca := a[i]
		cb := b[i]
		if ca == cb {
			continue
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func isBlockedAttrFast(name string) bool {
	// Precondition: name passed isValidAttrASCII (len > 0, no spaces/controls).
	c0 := name[0]
	if c0 == 'o' || c0 == 'O' {
		return len(name) >= 2 && (name[1] == 'n' || name[1] == 'N')
	}
	if c0 == 's' || c0 == 'S' {
		return len(name) == 6 && (name == "srcdoc" || eqFoldASCII(name, "srcdoc"))
	}
	return false
}

func isClassAttrFast(name string) bool {
	return len(name) == 5 && (name == "class" || ((name[0] == 'c' || name[0] == 'C') && eqFoldASCII(name, "class")))
}

func isStyleAttrFast(name string) bool {
	return len(name) == 5 && (name == "style" || ((name[0] == 's' || name[0] == 'S') && eqFoldASCII(name, "style")))
}

func hasUpperASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return true
		}
	}
	return false
}

func isURLAttrLower(name string) bool {
	switch name {
	case "src", "href", "cite", "action", "poster", "xlink:href", "formaction":
		return true
	default:
		return false
	}
}

//go:noinline
func isURLAttrSlow(name string) bool {
	if len(name) > 10 || !hasUpperASCII(name) {
		return false
	}
	var buf [10]byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return isURLAttrLower(string(buf[:len(name)]))
}

func isURLAttrFast(name string) bool {
	if isURLAttrLower(name) {
		return true
	}
	return len(name) >= 3 && len(name) <= 10 && isURLAttrSlow(name)
}

func isVoidHTMLTagLower(tag string) bool {
	switch tag {
	case "br", "hr", "img", "col", "wbr", "meta", "link", "area", "base",
		"input", "embed", "param", "track", "source":
		return true
	default:
		return false
	}
}

//go:noinline
func isVoidHTMLTagSlow(tag string) bool {
	if len(tag) > 6 || !hasUpperASCII(tag) {
		return false
	}
	var buf [6]byte
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return isVoidHTMLTagLower(string(buf[:len(tag)]))
}

func isVoidHTMLTag(tag string) bool {
	if isVoidHTMLTagLower(tag) {
		return true
	}
	return len(tag) >= 2 && len(tag) <= 6 && isVoidHTMLTagSlow(tag)
}

func hydrateIsRCDATAOrRAWTEXTTagLower(tag string) bool {
	switch tag {
	case "title", "style", "option", "script", "textarea":
		return true
	default:
		return false
	}
}

//go:noinline
func hydrateIsRCDATAOrRAWTEXTTagSlow(tag string) bool {
	if len(tag) > 8 || !hasUpperASCII(tag) {
		return false
	}
	var buf [8]byte
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return hydrateIsRCDATAOrRAWTEXTTagLower(string(buf[:len(tag)]))
}

func hydrateIsRCDATAOrRAWTEXTTag(tag string) bool {
	if hydrateIsRCDATAOrRAWTEXTTagLower(tag) {
		return true
	}
	return len(tag) >= 5 && len(tag) <= 8 && hydrateIsRCDATAOrRAWTEXTTagSlow(tag)
}

func hydrateIsVoidTag(tag string) bool {
	return isVoidHTMLTag(tag)
}

func hydrateIsValidHTMLTag(tag string) bool {
	return isValidTagASCII(tag)
}
