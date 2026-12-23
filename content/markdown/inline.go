package markdown

import (
	"html"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// maxLinkField bounds a link destination, title, autolink or size attribute in
// bytes. A longer candidate is not a link, so scanning stays bounded.
const maxLinkField = 2048

type tokKind uint8

const (
	tText tokKind = iota
	tCode
	tSoft
	tHard
	tDelim // a run of * _ or ~ that may become emphasis, strong or strikethrough
	tLinkOpen
	tLinkClose
	tImageOpen
	tImageClose
	tAutolink
)

// linkData is the destination of a link, image or autolink. href and safe are
// set by the parser, so rendering needs no second check.
type linkData struct {
	dest, title   string
	href          string
	safe          bool
	width, height int
}

// tok is one inline token. The token list is never spliced: emphasis is added
// by changing tags on delimiter tokens, and links by changing the bracket
// tokens. Rendering therefore walks the list once.
type tok struct {
	kind     tokKind
	text     string
	ch       byte
	count    int // delimiter: characters not yet matched
	orig     int // delimiter: length of the original run
	canOpen  bool
	canClose bool
	// prefix holds close tags, emitted before the remaining characters, in
	// match order. suffix holds open tags, emitted after them in reverse match
	// order, so the outermost tag comes first. Tags: e/E em, s/S strong,
	// d/D strikethrough, lower case open and upper case close.
	prefix       []byte
	suffix       []byte
	link         *linkData
	pair         int // link and image tokens: index of the other half
	dprev, dnext int // delimiter stack links, -1 when none
}

type bracket struct {
	tok         int
	image       bool
	active      bool
	delimBottom int // delimiter token before the bracket, -1 when none
}

type backtickRun struct{ pos, n int }

type inlineParser struct {
	src          string
	bare         bool // link bare URLs, see bareLinkAt
	noBareBefore int  // no bare link starts before this offset
	toks         []tok
	brackets     []bracket
	dhead, dtail int
	runs         []backtickRun
	byLen        map[int][]int // run indexes by run length, ascending
}

// parseInline turns the inline Markdown of one paragraph, heading or cell into
// tokens. bare turns on links for URLs without angle brackets.
func parseInline(src string, bare bool) []tok {
	p := &inlineParser{src: src, bare: bare, dhead: -1, dtail: -1}
	p.scanBackticks()
	p.run()
	p.processEmphasis(-1)
	return p.toks
}

func (p *inlineParser) add(t tok) int {
	p.toks = append(p.toks, t)
	return len(p.toks) - 1
}

func (p *inlineParser) run() {
	src := p.src
	var buf []byte
	flush := func() {
		if len(buf) > 0 {
			p.add(tok{kind: tText, text: string(buf)})
			buf = buf[:0]
		}
	}
	for pos := 0; pos < len(src); {
		c := src[pos]
		switch {
		case c == '\\':
			if pos+1 < len(src) && src[pos+1] == '\n' {
				flush()
				p.add(tok{kind: tHard})
				pos += 2
				continue
			}
			if pos+1 < len(src) && isASCIIPunct(src[pos+1]) {
				buf = append(buf, src[pos+1])
				pos += 2
				continue
			}
			buf = append(buf, c)
			pos++
		case c == '`':
			n := runLen(src, pos, '`')
			if end, text, ok := p.codeSpan(pos, n); ok {
				flush()
				p.add(tok{kind: tCode, text: text})
				pos = end
				continue
			}
			buf = append(buf, src[pos:pos+n]...)
			pos += n
		case c == '*' || c == '_' || (c == '~' && runLen(src, pos, '~') <= 2):
			// Tilde runs longer than two are text, as in GFM.
			n := runLen(src, pos, c)
			flush()
			canOpen, canClose := flanking(src, pos, n, c)
			p.addDelim(c, n, canOpen, canClose)
			pos += n
		case c == '~':
			n := runLen(src, pos, '~')
			buf = append(buf, src[pos:pos+n]...)
			pos += n
		case c == '[':
			flush()
			idx := p.add(tok{kind: tText, text: "["})
			p.brackets = append(p.brackets, bracket{tok: idx, active: true, delimBottom: p.dtail})
			pos++
		case c == '!' && pos+1 < len(src) && src[pos+1] == '[':
			flush()
			idx := p.add(tok{kind: tText, text: "!["})
			p.brackets = append(p.brackets, bracket{tok: idx, image: true, active: true, delimBottom: p.dtail})
			pos += 2
		case c == ']':
			flush()
			pos = p.closeBracket(pos)
		case c == '<':
			if dest, end, ok := autolinkAt(src, pos); ok {
				flush()
				ld := &linkData{dest: dest}
				ld.href, ld.safe = sanitizeHref(dest)
				p.add(tok{kind: tAutolink, text: dest, link: ld})
				pos = end
				continue
			}
			buf = append(buf, c)
			pos++
		case c == '&':
			if text, n, ok := entityAt(src, pos); ok {
				buf = append(buf, text...)
				pos += n
				continue
			}
			buf = append(buf, c)
			pos++
		case c == '\n':
			// Two or more spaces before a line end make a hard break. Either
			// way the spaces are dropped.
			spaces := 0
			for k := len(buf) - 1; k >= 0 && buf[k] == ' '; k-- {
				spaces++
			}
			buf = buf[:len(buf)-spaces]
			flush()
			if spaces >= 2 {
				p.add(tok{kind: tHard})
			} else {
				p.add(tok{kind: tSoft})
			}
			pos++
		case p.bare && (c == 'h' || c == 'H' || c == 'w' || c == 'W') && pos >= p.noBareBefore && len(p.brackets) == 0:
			end, scanned := bareLinkAt(src, pos)
			if end == 0 {
				p.noBareBefore = scanned
				buf = append(buf, c)
				pos++
				continue
			}
			flush()
			text := src[pos:end]
			ld := &linkData{dest: text}
			if c == 'w' || c == 'W' {
				ld.dest = "http://" + text
			}
			ld.href, ld.safe = sanitizeHref(ld.dest)
			p.add(tok{kind: tAutolink, text: text, link: ld})
			pos = end
		default:
			buf = append(buf, c)
			pos++
		}
	}
	flush()
}

func (p *inlineParser) addDelim(ch byte, n int, canOpen, canClose bool) {
	idx := p.add(tok{kind: tDelim, ch: ch, count: n, orig: n, canOpen: canOpen, canClose: canClose,
		dprev: p.dtail, dnext: -1})
	if p.dtail >= 0 {
		p.toks[p.dtail].dnext = idx
	} else {
		p.dhead = idx
	}
	p.dtail = idx
}

// unlink removes delimiter token x from the delimiter stack.
func (p *inlineParser) unlink(x int) {
	pr, nx := p.toks[x].dprev, p.toks[x].dnext
	if pr >= 0 {
		p.toks[pr].dnext = nx
	} else {
		p.dhead = nx
	}
	if nx >= 0 {
		p.toks[nx].dprev = pr
	} else {
		p.dtail = pr
	}
}

// processEmphasis matches closers with openers above bottom, following the
// CommonMark delimiter algorithm. openers_bottom keeps a failed search from
// being repeated, which keeps the work linear for long delimiter runs.
func (p *inlineParser) processEmphasis(bottom int) {
	var lower [3][2][3]int
	for a := range lower {
		for b := range lower[a] {
			for c := range lower[a][b] {
				lower[a][b][c] = bottom
			}
		}
	}
	closer := p.dhead
	if bottom >= 0 {
		closer = p.toks[bottom].dnext
	}
	for closer >= 0 {
		c := &p.toks[closer]
		if !c.canClose {
			closer = c.dnext
			continue
		}
		key := &lower[delimClass(c.ch)][boolIndex(c.canOpen)][c.orig%3]
		opener := -1
		for o := c.dprev; o >= 0 && o > *key; o = p.toks[o].dprev {
			op := &p.toks[o]
			if op.ch != c.ch || !op.canOpen || op.count == 0 {
				continue
			}
			// The rule of three applies when either run can both open and close.
			both := (op.canOpen && op.canClose) || (c.canOpen && c.canClose)
			if both && (op.orig+c.orig)%3 == 0 && (op.orig%3 != 0 || c.orig%3 != 0) {
				continue
			}
			// Strikethrough runs match only when they have the same length.
			if c.ch == '~' && (op.orig != c.orig || op.count != c.count) {
				continue
			}
			opener = o
			break
		}
		if opener < 0 {
			*key = c.dprev
			next := c.dnext
			if !c.canOpen {
				p.unlink(closer)
			}
			closer = next
			continue
		}
		op := &p.toks[opener]
		use, openTag, closeTag := 1, byte('e'), byte('E')
		switch {
		case c.ch == '~':
			use, openTag, closeTag = c.count, 'd', 'D'
		case op.count >= 2 && c.count >= 2:
			use, openTag, closeTag = 2, 's', 'S'
		}
		op.count -= use
		c.count -= use
		op.suffix = append(op.suffix, openTag)
		c.prefix = append(c.prefix, closeTag)
		// Delimiters between the pair can no longer match, so they are dropped
		// from the stack and stay as literal text.
		for x := op.dnext; x != closer; {
			nx := p.toks[x].dnext
			p.unlink(x)
			x = nx
		}
		if op.count == 0 {
			p.unlink(opener)
		}
		if c.count == 0 {
			next := c.dnext
			p.unlink(closer)
			closer = next
		}
	}
	// Whatever is still on the stack above bottom is literal text now.
	if bottom >= 0 {
		p.toks[bottom].dnext = -1
		p.dtail = bottom
	} else {
		p.dhead, p.dtail = -1, -1
	}
}

func delimClass(ch byte) int {
	switch ch {
	case '*':
		return 0
	case '_':
		return 1
	}
	return 2
}

func boolIndex(b bool) int {
	if b {
		return 1
	}
	return 0
}

// closeBracket handles "]" at pos. A link needs an inline destination, since
// reference-style links are not supported. It returns the position after the
// link, or after the "]" when it is literal.
func (p *inlineParser) closeBracket(pos int) int {
	n := len(p.brackets)
	literal := func() int {
		p.add(tok{kind: tText, text: "]"})
		return pos + 1
	}
	if n == 0 {
		return literal()
	}
	b := p.brackets[n-1]
	if !b.active {
		p.brackets = p.brackets[:n-1]
		return literal()
	}
	dest, title, end, ok := parseLinkTail(p.src, pos+1)
	if !ok {
		p.brackets = p.brackets[:n-1]
		return literal()
	}
	ld := &linkData{dest: dest, title: title}
	if b.image {
		if w, h, after, sized := parseSizeAttrs(p.src, end); sized {
			ld.width, ld.height, end = w, h, after
		}
	}
	ld.href, ld.safe = sanitizeHref(dest)
	p.processEmphasis(b.delimBottom)

	openKind, closeKind := tLinkOpen, tLinkClose
	if b.image {
		openKind, closeKind = tImageOpen, tImageClose
	}
	p.toks[b.tok].kind = openKind
	p.toks[b.tok].link = ld
	closeIdx := p.add(tok{kind: closeKind, pair: b.tok})
	p.toks[b.tok].pair = closeIdx
	p.brackets = p.brackets[:n-1]
	if !b.image {
		// Links may not contain links, so earlier link openers stop matching.
		for i := range p.brackets {
			if !p.brackets[i].image {
				p.brackets[i].active = false
			}
		}
	}
	return end
}

// scanBackticks records every maximal backtick run, for code span lookup.
func (p *inlineParser) scanBackticks() {
	if !strings.Contains(p.src, "`") {
		return
	}
	p.byLen = make(map[int][]int)
	for i := 0; i < len(p.src); {
		if p.src[i] != '`' {
			i++
			continue
		}
		n := runLen(p.src, i, '`')
		p.byLen[n] = append(p.byLen[n], len(p.runs))
		p.runs = append(p.runs, backtickRun{pos: i, n: n})
		i += n
	}
}

// codeSpan matches the backtick run of length n at pos with the next run of
// the same length. The run at pos may be the rest of a longer maximal run,
// when a backslash escaped its first backtick; the closer must then be a
// maximal run of length n after pos.
func (p *inlineParser) codeSpan(pos, n int) (int, string, bool) {
	k := sort.Search(len(p.runs), func(i int) bool { return p.runs[i].pos >= pos })
	list := p.byLen[n]
	li := sort.SearchInts(list, k)
	if li < len(list) && p.runs[list[li]].pos == pos {
		li++ // the opener itself
	}
	if li >= len(list) {
		return 0, "", false
	}
	closer := p.runs[list[li]]
	return closer.pos + closer.n, codeSpanText(p.src[pos+n : closer.pos]), true
}

// codeSpanText converts line endings to spaces, then strips one space from
// each end when both are present and the text is not all spaces.
func codeSpanText(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.Trim(s, " ") != "" {
		s = s[1 : len(s)-1]
	}
	return s
}

// parseLinkTail reads "(destination "title")" starting at the "(" at i. It
// returns the decoded destination and title, and the position after ")".
func parseLinkTail(src string, i int) (dest, title string, end int, ok bool) {
	if i >= len(src) || src[i] != '(' {
		return "", "", 0, false
	}
	i = skipLinkSpace(src, i+1)
	if i < len(src) && src[i] == '<' {
		j := i + 1
		for j < len(src) && src[j] != '>' && src[j] != '\n' && src[j] != '<' {
			if src[j] == '\\' && j+1 < len(src) {
				j++
			}
			j++
		}
		if j >= len(src) || src[j] != '>' {
			return "", "", 0, false
		}
		dest = unescapeText(src[i+1 : j])
		i = j + 1
	} else {
		start, depth := i, 0
		for i < len(src) {
			c := src[i]
			if c == '\\' && i+1 < len(src) && isASCIIPunct(src[i+1]) {
				i += 2
				continue
			}
			if c == '(' {
				depth++
				if depth > 32 {
					return "", "", 0, false
				}
			}
			if c == ')' {
				if depth == 0 {
					break
				}
				depth--
			}
			if c <= ' ' || c == 0x7f {
				break
			}
			i++
			if i-start > maxLinkField {
				return "", "", 0, false
			}
		}
		dest = unescapeText(src[start:i])
	}
	before := i
	i = skipLinkSpace(src, i)
	if i < len(src) && i > before && (src[i] == '"' || src[i] == '\'' || src[i] == '(') {
		closer := src[i]
		if closer == '(' {
			closer = ')'
		}
		start := i
		j := i + 1
		for j < len(src) && src[j] != closer {
			if src[j] == '\\' && j+1 < len(src) {
				j++
			}
			j++
			if j-start > maxLinkField {
				return "", "", 0, false
			}
		}
		if j >= len(src) {
			return "", "", 0, false
		}
		title = unescapeText(src[start+1 : j])
		i = skipLinkSpace(src, j+1)
	}
	if i >= len(src) || src[i] != ')' {
		return "", "", 0, false
	}
	return dest, title, i + 1, true
}

// skipLinkSpace skips spaces, tabs and at most one line ending.
func skipLinkSpace(s string, i int) int {
	newlines := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || (s[i] == '\n' && newlines == 0)) {
		if s[i] == '\n' {
			newlines++
		}
		i++
	}
	return i
}

// parseSizeAttrs reads an image size attribute such as {width=640 height=480}
// at i. Only width and height are accepted, as positive numbers of up to five
// digits. Anything else leaves the braces as literal text.
func parseSizeAttrs(src string, i int) (width, height, end int, ok bool) {
	if i >= len(src) || src[i] != '{' {
		return 0, 0, i, false
	}
	closing := strings.IndexByte(src[i:min(len(src), i+64)], '}')
	if closing < 0 {
		return 0, 0, i, false
	}
	for _, field := range strings.Fields(src[i+1 : i+closing]) {
		name, val, found := strings.Cut(field, "=")
		if !found || val == "" || len(val) > 5 || !allDigits(val) {
			return 0, 0, i, false
		}
		n, err := strconv.Atoi(val)
		if err != nil || n == 0 {
			return 0, 0, i, false
		}
		switch name {
		case "width":
			width = n
		case "height":
			height = n
		default:
			return 0, 0, i, false
		}
	}
	if width == 0 && height == 0 {
		return 0, 0, i, false
	}
	return width, height, i + closing + 1, true
}

// autolinkAt reads an autolink such as <https://example.com>. The scheme is
// letters, digits, "+", "." or "-", between 2 and 32 characters long.
func autolinkAt(src string, pos int) (string, int, bool) {
	j := pos + 1
	if j >= len(src) || !isASCIILetter(src[j]) {
		return "", 0, false
	}
	k := j + 1
	for k < len(src) && (isASCIIAlnum(src[k]) || src[k] == '+' || src[k] == '.' || src[k] == '-') {
		k++
	}
	if k >= len(src) || src[k] != ':' || k-j < 2 || k-j > 32 {
		return "", 0, false
	}
	e := k + 1
	for e < len(src) && src[e] != '>' {
		c := src[e]
		if c <= ' ' || c == '<' || c == 0x7f || e-pos > maxLinkField {
			return "", 0, false
		}
		e++
	}
	if e >= len(src) {
		return "", 0, false
	}
	return src[pos+1 : e], e + 1, true
}

// entityAt decodes a character reference such as &amp; or &#35; at pos. Names
// must be known to the html package, so an unknown name is left as text.
func entityAt(src string, pos int) (string, int, bool) {
	limit := min(len(src), pos+34)
	rel := strings.IndexByte(src[pos:limit], ';')
	if rel < 0 {
		return "", 0, false
	}
	end := pos + rel
	body := src[pos+1 : end]
	var valid bool
	switch {
	case len(body) >= 2 && body[0] == '#' && (body[1] == 'x' || body[1] == 'X'):
		valid = len(body) <= 8 && len(body) > 2 && allHexDigits(body[2:])
	case len(body) >= 1 && body[0] == '#':
		valid = len(body) <= 8 && len(body) > 1 && allDigits(body[1:])
	default:
		valid = len(body) >= 1 && len(body) <= 32 && isASCIILetter(body[0]) && allAlnumString(body)
	}
	if !valid {
		return "", 0, false
	}
	return html.UnescapeString(src[pos : end+1]), end + 1 - pos, true
}

// unescapeText decodes backslash escapes and character references in a link
// destination or title.
func unescapeText(s string) string {
	if !strings.ContainsAny(s, "\\&") {
		return s
	}
	var b []byte
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]):
			b = append(b, s[i+1])
			i += 2
		case c == '&':
			if text, n, ok := entityAt(s, i); ok {
				b = append(b, text...)
				i += n
			} else {
				b = append(b, c)
				i++
			}
		default:
			b = append(b, c)
			i++
		}
	}
	return string(b)
}

// sanitizeHref returns the destination when it passes the URL policy.
func sanitizeHref(dest string) (string, bool) {
	return sanitize.URL(dest)
}

// flanking reports whether a delimiter run can open and close emphasis, from
// the characters on either side of it (CommonMark section 6.2).
func flanking(src string, pos, n int, ch byte) (canOpen, canClose bool) {
	before, after := ' ', ' '
	if pos > 0 {
		before, _ = utf8.DecodeLastRuneInString(src[:pos])
	}
	if pos+n < len(src) {
		after, _ = utf8.DecodeRuneInString(src[pos+n:])
	}
	left := !unicode.IsSpace(after) && (!isPunctRune(after) || unicode.IsSpace(before) || isPunctRune(before))
	right := !unicode.IsSpace(before) && (!isPunctRune(before) || unicode.IsSpace(after) || isPunctRune(after))
	if ch == '_' {
		return left && (!right || isPunctRune(before)), right && (!left || isPunctRune(after))
	}
	return left, right
}

func isPunctRune(r rune) bool {
	return unicode.IsPunct(r) || unicode.IsSymbol(r)
}

func runLen(s string, pos int, ch byte) int {
	n := 0
	for pos+n < len(s) && s[pos+n] == ch {
		n++
	}
	return n
}

func isASCIIPunct(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

func isASCIILetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isASCIIAlnum(c byte) bool {
	return isASCIILetter(c) || c >= '0' && c <= '9'
}

func allAlnumString(s string) bool {
	for i := range len(s) {
		if !isASCIIAlnum(s[i]) {
			return false
		}
	}
	return true
}

func allDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func allHexDigits(s string) bool {
	for i := range len(s) {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}
