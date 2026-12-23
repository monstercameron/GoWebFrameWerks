package markdown

import (
	"strconv"
	"strings"
	"unicode"
)

// renderer walks the parsed blocks and writes elements to out. Render gives it an
// htmlSink and Nodes a nodeSink, so both show the same document.
type renderer struct {
	cfg   config
	out   sink
	plain strings.Builder
	ids   *idSet
	toc   []Heading
	links int // links open around the current token
}

func (r *renderer) parse(src string) []tok { return parseInline(src, r.cfg.bareLinks) }

func (r *renderer) renderBlocks(bs []*block, tight bool) {
	for _, b := range bs {
		switch b.kind {
		case blockParagraph:
			toks := r.parse(strings.Join(b.lines, "\n"))
			r.addPlain(toks)
			if !tight {
				r.out.open("p", nil)
			}
			r.inline(toks)
			if !tight {
				r.out.close("p")
				r.out.newline()
			}
		case blockHeading:
			r.heading(b)
		case blockFence:
			r.code(b, languageClass(b.info))
		case blockIndentedCode:
			r.code(b, "")
		case blockRule:
			r.out.void("hr", nil)
			r.out.newline()
		case blockQuote:
			r.out.open("blockquote", nil)
			r.out.newline()
			r.renderBlocks(b.children, false)
			r.out.close("blockquote")
			r.out.newline()
		case blockList:
			r.list(b.list)
		case blockTable:
			r.table(b.table)
		}
	}
}

func (r *renderer) heading(b *block) {
	toks := r.parse(strings.Join(b.lines, "\n"))
	text := plainTokens(toks)
	id := r.ids.unique(r.cfg.idPrefix, text)
	level := min(b.level+r.cfg.headingShift, 6)
	r.toc = append(r.toc, Heading{Level: level, Text: normalizeSpace(text), ID: id})
	r.addPlain(toks)
	tag := "h" + strconv.Itoa(level)
	r.out.open(tag, []tagAttr{{"id", id}})
	// A link inside a link is not valid HTML, so headings with links are not
	// wrapped in an anchor.
	anchor := !hasLink(toks, r.cfg.images)
	if anchor {
		r.out.open("a", []tagAttr{{"href", "#" + id}})
	}
	r.inline(toks)
	if anchor {
		r.out.close("a")
	}
	r.out.close(tag)
	r.out.newline()
}

// code writes a fenced or indented code block. lang is a languageClass result.
func (r *renderer) code(b *block, lang string) {
	var preAttrs, attrs []tagAttr
	if r.cfg.focusCode {
		// A code block scrolls sideways when a line is long. The tab stop lets
		// the keyboard scroll it, and a tab stop needs a role and a name.
		label := r.cfg.codeLabel
		if label == nil {
			label = defaultCodeLabel
		}
		preAttrs = []tagAttr{{"tabindex", "0"}, {"role", "group"}, {"aria-label", label(lang)}}
	}
	if lang != "" {
		attrs = []tagAttr{{"class", "language-" + lang}}
	}
	r.out.open("pre", preAttrs)
	r.out.open("code", attrs)
	if len(b.lines) > 0 {
		r.out.text(strings.Join(b.lines, "\n") + "\n")
	}
	r.out.close("code")
	r.out.close("pre")
	r.out.newline()
}

func defaultCodeLabel(language string) string {
	if language == "" {
		return "Code"
	}
	return "Code: " + language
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
	tag := "ul"
	var attrs []tagAttr
	if ld.ordered {
		tag = "ol"
		if ld.start != 1 {
			attrs = []tagAttr{{"start", strconv.Itoa(ld.start)}}
		}
	}
	r.out.open(tag, attrs)
	r.out.newline()
	for _, item := range ld.items {
		r.out.open("li", nil)
		r.renderBlocks(item, !ld.loose)
		r.out.close("li")
		r.out.newline()
	}
	r.out.close(tag)
	r.out.newline()
}

func (r *renderer) table(t *tableData) {
	open := func(tag string) {
		r.out.open(tag, nil)
		r.out.newline()
	}
	closeTag := func(tag string) {
		r.out.close(tag)
		r.out.newline()
	}
	open("table")
	open("thead")
	open("tr")
	for i, cell := range t.head {
		r.cell("th", cell, t.aligns, i)
	}
	closeTag("tr")
	closeTag("thead")
	if len(t.rows) > 0 {
		open("tbody")
		for _, row := range t.rows {
			open("tr")
			// Rows shorter than the header are padded with empty cells, and
			// longer rows are cut, as GFM specifies.
			for i := range t.head {
				cell := ""
				if i < len(row) {
					cell = row[i]
				}
				r.cell("td", cell, t.aligns, i)
			}
			closeTag("tr")
		}
		closeTag("tbody")
	}
	closeTag("table")
}

func (r *renderer) cell(tag, text string, aligns []string, col int) {
	var attrs []tagAttr
	if col < len(aligns) && aligns[col] != "" {
		attrs = []tagAttr{{"align", aligns[col]}}
	}
	r.out.open(tag, attrs)
	toks := r.parse(text)
	r.addPlain(toks)
	r.inline(toks)
	r.out.close(tag)
	r.out.newline()
}

func (r *renderer) inline(toks []tok) {
	for i := 0; i < len(toks); i++ {
		t := &toks[i]
		switch t.kind {
		case tText:
			r.out.text(t.text)
		case tCode:
			r.out.open("code", nil)
			r.out.text(t.text)
			r.out.close("code")
		case tSoft:
			r.out.text("\n")
		case tHard:
			r.out.void("br", nil)
			r.out.text("\n")
		case tDelim:
			for _, c := range t.prefix {
				r.out.close(emphasisTag(c))
			}
			r.out.text(strings.Repeat(string(t.ch), t.count))
			for k := len(t.suffix) - 1; k >= 0; k-- {
				r.out.open(emphasisTag(t.suffix[k]), nil)
			}
		case tLinkOpen:
			if t.link.safe {
				r.linkOpen(t.link)
			}
		case tLinkClose:
			if toks[t.pair].link.safe {
				r.linkClose()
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
				r.out.text(t.text)
				r.linkClose()
			} else {
				r.out.text(t.text)
			}
		}
	}
}

func (r *renderer) linkOpen(ld *linkData) {
	attrs := make([]tagAttr, 0, 4)
	attrs = append(attrs, tagAttr{"href", ld.href})
	if isExternal(ld.href) {
		attrs = append(attrs, tagAttr{"target", "_blank"}, tagAttr{"rel", "noopener noreferrer"})
	}
	if ld.title != "" {
		attrs = append(attrs, tagAttr{"title", ld.title})
	}
	r.out.open("a", attrs)
	r.links++
}

func (r *renderer) linkClose() {
	r.links--
	r.out.close("a")
}

// image writes an img element, or a link to the image with ImagesAsLinks. Width
// and height come from the source's size attribute, or from the WithImageSize
// callback, and are omitted when unknown.
func (r *renderer) image(ld *linkData, alt string) {
	if r.cfg.images == ImagesAsLinks {
		if alt == "" {
			alt = ld.href
		}
		// Links do not nest, so an image inside a link leaves its text.
		if r.links > 0 {
			r.out.text(alt)
			return
		}
		r.linkOpen(ld)
		r.out.text(alt)
		r.linkClose()
		return
	}
	w, h := ld.width, ld.height
	if w == 0 && h == 0 && r.cfg.imageSize != nil {
		if cw, ch, ok := r.cfg.imageSize(ld.href); ok {
			w, h = cw, ch
		}
	}
	attrs := make([]tagAttr, 0, 7)
	attrs = append(attrs, tagAttr{"src", ld.href}, tagAttr{"alt", alt})
	if w > 0 {
		attrs = append(attrs, tagAttr{"width", strconv.Itoa(w)})
	}
	if h > 0 {
		attrs = append(attrs, tagAttr{"height", strconv.Itoa(h)})
	}
	attrs = append(attrs, tagAttr{"loading", "lazy"}, tagAttr{"decoding", "async"})
	if ld.title != "" {
		attrs = append(attrs, tagAttr{"title", ld.title})
	}
	r.out.void("img", attrs)
}

// idSet records the heading IDs in use. A set with a parent adds to it without
// changing it.
type idSet struct {
	parent *idSet
	used   map[string]bool
	// next holds, per base ID, the next "-n" suffix worth trying.
	next map[string]int
}

func newIDSet(parent *idSet) *idSet {
	return &idSet{parent: parent, used: make(map[string]bool), next: make(map[string]int)}
}

func (s *idSet) has(id string) bool {
	return s != nil && (s.used[id] || s.parent.has(id))
}

func (s *idSet) nextSuffix(base string) int {
	if s == nil {
		return 1
	}
	if n, ok := s.next[base]; ok {
		return n
	}
	return s.parent.nextSuffix(base)
}

// unique returns a heading ID for text that no earlier heading uses. A
// heading with no ASCII letters or digits gets "section".
func (s *idSet) unique(prefix, text string) string {
	base := slugify(text)
	if base == "" {
		base = "section"
	}
	base = prefix + base
	// IDs are never released, so the next suffix to try for base is remembered.
	// Rescanning from 1 for every repeated heading would be quadratic.
	id := base
	if s.has(id) {
		n := s.nextSuffix(base)
		for ; s.has(base + "-" + strconv.Itoa(n)); n++ {
		}
		s.next[base] = n + 1
		id = base + "-" + strconv.Itoa(n)
	}
	s.used[id] = true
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

// emphasisTag names the element of a delimiter tag: e/E em, s/S strong and d/D
// del.
func emphasisTag(c byte) string {
	switch c {
	case 'e', 'E':
		return "em"
	case 's', 'S':
		return "strong"
	}
	return "del"
}

// hasLink reports whether toks render a link. With ImagesAsLinks an image is
// one too.
func hasLink(toks []tok, images ImageMode) bool {
	for i := range toks {
		switch toks[i].kind {
		case tLinkOpen, tAutolink:
			return true
		case tImageOpen:
			if images == ImagesAsLinks {
				return true
			}
		}
	}
	return false
}
