//go:build !js || !wasm

package markdown

import (
	"html"
	"strconv"
	"strings"
	"unicode"
)

// renderer writes the raw HTML that Render then passes through sanitize.HTML.
// Every piece of text is escaped here, so raw HTML from the source is always
// shown as text.
type renderer struct {
	cfg   config
	sb    strings.Builder
	plain strings.Builder
	used  map[string]bool
	// nextSuffix holds, per base ID, the next "-n" suffix worth trying.
	nextSuffix map[string]int
	toc        []Heading
}

func (r *renderer) renderBlocks(bs []*block, tight bool) {
	for _, b := range bs {
		switch b.kind {
		case blockParagraph:
			toks := parseInline(strings.Join(b.lines, "\n"))
			r.addPlain(toks)
			if !tight {
				r.sb.WriteString("<p>")
			}
			r.inline(toks)
			if !tight {
				r.sb.WriteString("</p>\n")
			}
		case blockHeading:
			r.heading(b)
		case blockFence:
			r.fence(b)
		case blockIndentedCode:
			r.sb.WriteString("<pre><code>")
			r.escape(strings.Join(b.lines, "\n") + "\n")
			r.sb.WriteString("</code></pre>\n")
		case blockRule:
			r.sb.WriteString("<hr>\n")
		case blockQuote:
			r.sb.WriteString("<blockquote>\n")
			r.renderBlocks(b.children, false)
			r.sb.WriteString("</blockquote>\n")
		case blockList:
			r.list(b.list)
		case blockTable:
			r.table(b.table)
		}
	}
}

func (r *renderer) heading(b *block) {
	toks := parseInline(strings.Join(b.lines, "\n"))
	text := plainTokens(toks)
	id := r.uniqueID(text)
	r.toc = append(r.toc, Heading{Level: b.level, Text: normalizeSpace(text), ID: id})
	r.addPlain(toks)
	tag := "h" + strconv.Itoa(b.level)
	r.sb.WriteString("<" + tag + ` id="` + id + `">`)
	// A link inside a link is not valid HTML, so headings with links are not
	// wrapped in an anchor.
	anchor := !hasLink(toks)
	if anchor {
		r.sb.WriteString(`<a href="#` + id + `">`)
	}
	r.inline(toks)
	if anchor {
		r.sb.WriteString("</a>")
	}
	r.sb.WriteString("</" + tag + ">\n")
}

func (r *renderer) fence(b *block) {
	r.sb.WriteString("<pre><code")
	if lang := languageClass(b.info); lang != "" {
		r.sb.WriteString(` class="language-` + lang + `"`)
	}
	r.sb.WriteString(">")
	if len(b.lines) > 0 {
		r.escape(strings.Join(b.lines, "\n") + "\n")
	}
	r.sb.WriteString("</code></pre>\n")
}

// languageClass returns the first word of a fence info string when it is safe
// as a class name, or "". ProsePolicy allows language- classes with these
// characters only.
func languageClass(info string) string {
	word, _, _ := strings.Cut(strings.TrimSpace(info), " ")
	if word == "" {
		return ""
	}
	for i := range len(word) {
		c := word[i]
		if !isASCIIAlnum(c) && c != '_' && c != '+' && c != '#' && c != '-' {
			return ""
		}
	}
	return word
}

func (r *renderer) list(ld *listData) {
	if ld.ordered {
		r.sb.WriteString("<ol")
		if ld.start != 1 {
			r.sb.WriteString(` start="` + strconv.Itoa(ld.start) + `"`)
		}
		r.sb.WriteString(">\n")
	} else {
		r.sb.WriteString("<ul>\n")
	}
	for _, item := range ld.items {
		r.sb.WriteString("<li>")
		r.renderBlocks(item, !ld.loose)
		r.sb.WriteString("</li>\n")
	}
	if ld.ordered {
		r.sb.WriteString("</ol>\n")
	} else {
		r.sb.WriteString("</ul>\n")
	}
}

func (r *renderer) table(t *tableData) {
	r.sb.WriteString("<table>\n<thead>\n<tr>\n")
	for i, cell := range t.head {
		r.cell("th", cell, t.aligns, i)
	}
	r.sb.WriteString("</tr>\n</thead>\n")
	if len(t.rows) == 0 {
		r.sb.WriteString("</table>\n")
		return
	}
	r.sb.WriteString("<tbody>\n")
	for _, row := range t.rows {
		r.sb.WriteString("<tr>\n")
		// Rows shorter than the header are padded with empty cells, and
		// longer rows are cut, as GFM specifies.
		for i := range t.head {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			r.cell("td", cell, t.aligns, i)
		}
		r.sb.WriteString("</tr>\n")
	}
	r.sb.WriteString("</tbody>\n</table>\n")
}

func (r *renderer) cell(tag, text string, aligns []string, col int) {
	r.sb.WriteString("<" + tag)
	if col < len(aligns) && aligns[col] != "" {
		r.sb.WriteString(` align="` + aligns[col] + `"`)
	}
	r.sb.WriteString(">")
	toks := parseInline(text)
	r.addPlain(toks)
	r.inline(toks)
	r.sb.WriteString("</" + tag + ">\n")
}

func (r *renderer) inline(toks []tok) {
	for i := 0; i < len(toks); i++ {
		t := &toks[i]
		switch t.kind {
		case tText:
			r.escape(t.text)
		case tCode:
			r.sb.WriteString("<code>")
			r.escape(t.text)
			r.sb.WriteString("</code>")
		case tSoft:
			r.sb.WriteByte('\n')
		case tHard:
			r.sb.WriteString("<br>\n")
		case tDelim:
			for _, c := range t.prefix {
				r.sb.WriteString(closeTag(c))
			}
			r.sb.WriteString(strings.Repeat(string(t.ch), t.count))
			for k := len(t.suffix) - 1; k >= 0; k-- {
				r.sb.WriteString(openTag(t.suffix[k]))
			}
		case tLinkOpen:
			if t.link.safe {
				r.linkOpen(t.link)
			}
		case tLinkClose:
			if toks[t.pair].link.safe {
				r.sb.WriteString("</a>")
			}
		case tImageOpen:
			if t.link.safe {
				r.image(t.link, plainTokens(toks[i+1:t.pair]))
				i = t.pair
			}
		case tImageClose:
			// Reached only for an unsafe image, whose text is rendered as is.
		case tAutolink:
			if t.link.safe {
				r.linkOpen(t.link)
				r.escape(t.text)
				r.sb.WriteString("</a>")
			} else {
				r.escape(t.text)
			}
		}
	}
}

func (r *renderer) linkOpen(ld *linkData) {
	r.sb.WriteString(`<a href="` + html.EscapeString(ld.href) + `"`)
	if isExternal(ld.href) {
		r.sb.WriteString(` target="_blank" rel="noopener noreferrer"`)
	}
	if ld.title != "" {
		r.sb.WriteString(` title="` + html.EscapeString(ld.title) + `"`)
	}
	r.sb.WriteString(">")
}

// image writes an img element. Width and height come from the source's size
// attribute, or from the WithImageSize callback, and are omitted when unknown.
func (r *renderer) image(ld *linkData, alt string) {
	w, h := ld.width, ld.height
	if w == 0 && h == 0 && r.cfg.imageSize != nil {
		if cw, ch, ok := r.cfg.imageSize(ld.href); ok {
			w, h = cw, ch
		}
	}
	r.sb.WriteString(`<img src="` + html.EscapeString(ld.href) + `" alt="` + html.EscapeString(alt) + `"`)
	if w > 0 {
		r.sb.WriteString(` width="` + strconv.Itoa(w) + `"`)
	}
	if h > 0 {
		r.sb.WriteString(` height="` + strconv.Itoa(h) + `"`)
	}
	r.sb.WriteString(` loading="lazy" decoding="async"`)
	if ld.title != "" {
		r.sb.WriteString(` title="` + html.EscapeString(ld.title) + `"`)
	}
	r.sb.WriteString(">")
}

func (r *renderer) escape(s string) {
	r.sb.WriteString(html.EscapeString(s))
}

// uniqueID returns a heading ID for text that no earlier heading uses. A
// heading with no ASCII letters or digits gets "section".
func (r *renderer) uniqueID(text string) string {
	base := slugify(text)
	if base == "" {
		base = "section"
	}
	// IDs are never released, so the next suffix to try for base is remembered.
	// Rescanning from 1 for every repeated heading would be quadratic.
	id := base
	if r.used[id] {
		n := r.nextSuffix[base]
		if n == 0 {
			n = 1
		}
		for ; r.used[base+"-"+strconv.Itoa(n)]; n++ {
		}
		r.nextSuffix[base] = n + 1
		id = base + "-" + strconv.Itoa(n)
	}
	r.used[id] = true
	return id
}

// slugify keeps ASCII letters, digits and underscores, lower-cases them, and
// turns spaces and hyphens into single hyphens. Everything else is dropped, so
// the result always matches the ProsePolicy id rule.
func slugify(text string) string {
	var b strings.Builder
	pendingHyphen := false
	for _, c := range text {
		switch {
		case c < unicode.MaxASCII && unicode.IsLetter(c), c >= '0' && c <= '9', c == '_':
			if pendingHyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingHyphen = false
			b.WriteRune(unicode.ToLower(c))
		case c == ' ' || c == '-' || c == '\t':
			pendingHyphen = true
		}
	}
	return b.String()
}

func isExternal(href string) bool {
	lower := strings.ToLower(href)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(href, "//")
}

func closeTag(c byte) string {
	switch c {
	case 'E':
		return "</em>"
	case 'S':
		return "</strong>"
	}
	return "</del>"
}

func openTag(c byte) string {
	switch c {
	case 'e':
		return "<em>"
	case 's':
		return "<strong>"
	}
	return "<del>"
}

func hasLink(toks []tok) bool {
	for i := range toks {
		if toks[i].kind == tLinkOpen || toks[i].kind == tAutolink {
			return true
		}
	}
	return false
}
