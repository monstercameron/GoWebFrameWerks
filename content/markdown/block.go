package markdown

import "strings"

// maxNesting bounds how deeply block quotes and lists may nest. Beyond it a
// marker is ordinary paragraph text, so deeply nested input costs at most
// maxNesting passes over each line.
const maxNesting = 32

type blockKind uint8

const (
	blockParagraph blockKind = iota
	blockHeading
	blockFence
	blockIndentedCode
	blockRule
	blockQuote
	blockList
	blockTable
)

// block is one block-level element. Leaf blocks keep raw source text; the
// inline syntax is parsed when the document is rendered.
type block struct {
	kind     blockKind
	line     int      // line, within its container, where the parser started on it
	level    int      // heading level 1..6
	lines    []string // paragraph lines, code lines or the heading text
	info     string   // fenced code info string
	children []*block // block quote contents
	list     *listData
	table    *tableData
}

type listData struct {
	ordered bool
	start   int
	loose   bool
	items   [][]*block
}

type tableData struct {
	aligns []string // "", "left", "right" or "center" per column
	head   []string
	rows   [][]string
}

// parseBlocks parses lines into block elements. depth counts the containers
// around lines.
func parseBlocks(lines []string, depth int) []*block {
	var out []*block
	i := 0
	for i < len(lines) {
		line := lines[i]
		if isBlank(line) {
			i++
			continue
		}
		indent := leadingSpaces(line)
		rest := line[indent:]
		start, added := i, len(out)
		switch {
		case indent >= 4:
			var b *block
			b, i = parseIndentedCode(lines, i)
			out = append(out, b)
		case isFenceOpen(rest):
			var b *block
			b, i = parseFence(lines, i)
			out = append(out, b)
		case atxLevel(rest) > 0:
			level := atxLevel(rest)
			out = append(out, &block{kind: blockHeading, level: level, lines: []string{atxText(rest[level:])}})
			i++
		case indent <= 3 && isRule(rest):
			out = append(out, &block{kind: blockRule})
			i++
		case indent <= 3 && depth < maxNesting && rest[0] == '>':
			var b *block
			b, i = parseQuote(lines, i, depth)
			out = append(out, b)
		case indent <= 3 && depth < maxNesting && isListStart(rest):
			var b *block
			b, i = parseList(lines, i, depth)
			out = append(out, b)
		case indent <= 3 && isTableStart(lines, i):
			var b *block
			b, i = parseTable(lines, i)
			out = append(out, b)
		default:
			var bs []*block
			bs, i = parseParagraph(lines, i)
			out = append(out, bs...)
		}
		for _, b := range out[added:] {
			b.line = start
		}
	}
	return out
}

func parseIndentedCode(lines []string, i int) (*block, int) {
	b := &block{kind: blockIndentedCode}
	j := i
	for j < len(lines) {
		l := lines[j]
		if isBlank(l) {
			b.lines = append(b.lines, "")
		} else if leadingSpaces(l) >= 4 {
			b.lines = append(b.lines, l[4:])
		} else {
			break
		}
		j++
	}
	// Blank lines after the block are not part of it.
	for len(b.lines) > 0 && b.lines[len(b.lines)-1] == "" {
		b.lines = b.lines[:len(b.lines)-1]
		j--
	}
	return b, j
}

// parseFence reads a fenced code block. An unclosed fence runs to the end of
// the input, as CommonMark specifies.
func parseFence(lines []string, i int) (*block, int) {
	indent := leadingSpaces(lines[i])
	ch, n, info := fenceOpen(lines[i][indent:])
	b := &block{kind: blockFence, info: info}
	j := i + 1
	for ; j < len(lines); j++ {
		l := lines[j]
		li := leadingSpaces(l)
		if li <= 3 && isFenceClose(l[li:], ch, n) {
			j++
			return b, j
		}
		// Content loses up to the opening fence's indentation.
		strip := min(li, indent)
		b.lines = append(b.lines, l[strip:])
	}
	return b, j
}

func parseQuote(lines []string, i, depth int) (*block, int) {
	var inner []string
	j := i
	for j < len(lines) {
		l := lines[j]
		if isBlank(l) {
			break
		}
		li := leadingSpaces(l)
		if li <= 3 && li < len(l) && l[li] == '>' {
			c := l[li+1:]
			c = strings.TrimPrefix(c, " ")
			inner = append(inner, c)
			j++
			continue
		}
		// A paragraph continues lazily, without the marker.
		if len(inner) > 0 && lazyAllowed(inner[len(inner)-1]) && !startsBlock(l) {
			inner = append(inner, l)
			j++
			continue
		}
		break
	}
	return &block{kind: blockQuote, children: parseBlocks(inner, depth+1)}, j
}

// listMarker describes a list item's marker and the column where its content
// starts.
type listMarker struct {
	ordered bool
	num     int
	delim   byte // '.' or ')' for ordered lists, '-', '*' or '+' otherwise
	width   int  // columns from the line start to the item content
	content string
}

// parseListMarker reads a bullet or ordered list marker at the start of s,
// which has no leading indentation. The marker must be followed by a space or
// the end of the line.
func parseListMarker(s string) (listMarker, bool) {
	var m listMarker
	n := 0
	switch {
	case len(s) > 0 && (s[0] == '-' || s[0] == '*' || s[0] == '+'):
		m.delim = s[0]
		n = 1
	default:
		k := 0
		for k < len(s) && k < 9 && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k == 0 || k >= len(s) || (s[k] != '.' && s[k] != ')') {
			return m, false
		}
		m.ordered = true
		m.delim = s[k]
		for _, c := range s[:k] {
			m.num = m.num*10 + int(c-'0')
		}
		n = k + 1
	}
	if n < len(s) && s[n] != ' ' {
		return m, false
	}
	// The content starts after the marker and 1 to 4 spaces. Five or more
	// spaces make the content an indented code block, so only one space
	// belongs to the marker.
	rest := s[n:]
	sp := leadingSpaces(rest)
	switch {
	case isBlank(rest):
		m.width = n + 1
	case sp >= 5:
		m.width = n + 1
		m.content = rest[1:]
	default:
		m.width = n + sp
		m.content = rest[sp:]
	}
	return m, true
}

func isListStart(s string) bool {
	if isRule(s) {
		return false
	}
	_, ok := parseListMarker(s)
	return ok
}

// interruptsParagraph reports whether a list item may start in the middle of a
// paragraph. CommonMark allows only a non-empty bullet, or an ordered item that
// starts at 1.
func interruptsParagraph(s string) bool {
	m, ok := parseListMarker(s)
	if !ok || isBlank(m.content) {
		return false
	}
	return !m.ordered || m.num == 1
}

func parseList(lines []string, i, depth int) (*block, int) {
	first, _ := parseListMarker(lines[i][leadingSpaces(lines[i]):])
	ld := &listData{ordered: first.ordered, start: first.num}
	j := i
	for {
		m, _ := parseListMarker(lines[j][leadingSpaces(lines[j]):])
		item, next, endsBlank := collectItem(lines, j, m)
		ld.items = append(ld.items, parseBlocks(item, depth+1))
		if itemHasInternalBlank(item) {
			ld.loose = true
		}
		j = next
		if !endsBlank {
			if j >= len(lines) || !isSameListItem(lines[j], first) {
				break
			}
			continue
		}
		// Blank lines separate this item from a following item of the same
		// list, which makes the list loose. Anything else ends the list.
		k := j
		for k < len(lines) && isBlank(lines[k]) {
			k++
		}
		if k >= len(lines) || !isSameListItem(lines[k], first) {
			break
		}
		ld.loose = true
		j = k
	}
	return &block{kind: blockList, list: ld}, j
}

// isSameListItem reports whether line starts an item of the list whose first
// item has marker first: same kind and same delimiter, and not a rule.
func isSameListItem(line string, first listMarker) bool {
	rest := line[leadingSpaces(line):]
	m, ok := parseListMarker(rest)
	return ok && m.ordered == first.ordered && m.delim == first.delim && !isRule(rest)
}

// collectItem gathers the lines of the list item that starts at lines[i]. It
// returns the item's lines with the content indentation removed, the index of
// the next line after the item, and whether the item ended with blank lines.
func collectItem(lines []string, i int, m listMarker) ([]string, int, bool) {
	// An item that starts with a blank line and is followed by another blank
	// line is empty, as CommonMark specifies.
	if isBlank(m.content) && i+1 < len(lines) && isBlank(lines[i+1]) {
		return nil, i + 1, true
	}
	item := []string{m.content}
	j := i + 1
	lastBlank := 0
	for j < len(lines) {
		l := lines[j]
		if isBlank(l) {
			item = append(item, "")
			lastBlank++
			j++
			continue
		}
		li := leadingSpaces(l)
		if li >= m.width {
			item = append(item, l[m.width:])
			lastBlank = 0
			j++
			continue
		}
		// A less indented line ends the item, unless it continues a paragraph
		// lazily or starts another item (handled by the caller).
		if lastBlank == 0 && lazyAllowed(item[len(item)-1]) && !startsBlock(l) {
			item = append(item, strings.TrimLeft(l, " "))
			j++
			continue
		}
		break
	}
	// Trailing blank lines belong to the list, not to the item.
	endsBlank := lastBlank > 0
	item = item[:len(item)-lastBlank]
	j -= lastBlank
	return item, j, endsBlank
}

func itemHasInternalBlank(item []string) bool {
	seenText := false
	blank := false
	for _, l := range item {
		if isBlank(l) {
			blank = true
			continue
		}
		if seenText && blank {
			return true
		}
		seenText = true
		blank = false
	}
	return false
}

// isTableStart reports whether lines[i] is a table header. The delimiter row
// must have a pipe, which keeps "text" over "---" a setext heading.
func isTableStart(lines []string, i int) bool {
	if i+1 >= len(lines) || !strings.Contains(lines[i+1], "|") {
		return false
	}
	aligns, ok := parseDelimiterRow(lines[i+1])
	return ok && len(aligns) == len(splitCells(lines[i]))
}

// lazyAllowed reports whether a line that follows last, with no marker or
// indentation, may continue last's paragraph. It may not when last is blank,
// an indented code line, a heading, a rule, a fence opener, or an empty
// container, because those have no open paragraph. A quote or list item is
// judged by its own content.
func lazyAllowed(last string) bool {
	if isBlank(last) || leadingSpaces(last) >= 4 {
		return false
	}
	rest := strings.TrimLeft(last, " ")
	if atxLevel(rest) > 0 || isRule(rest) || isFenceOpen(rest) {
		return false
	}
	if strings.HasPrefix(rest, ">") {
		return lazyAllowed(strings.TrimPrefix(rest[1:], " "))
	}
	if m, ok := parseListMarker(rest); ok {
		return lazyAllowed(m.content)
	}
	return true
}

func parseTable(lines []string, i int) (*block, int) {
	aligns, _ := parseDelimiterRow(lines[i+1])
	t := &tableData{aligns: aligns, head: splitCells(lines[i])}
	j := i + 2
	for j < len(lines) && !isBlank(lines[j]) && !startsBlock(lines[j]) {
		t.rows = append(t.rows, splitCells(lines[j]))
		j++
	}
	return &block{kind: blockTable, table: t}, j
}

// parseDelimiterRow reads a GFM table delimiter row such as "|:--|--:|".
func parseDelimiterRow(s string) ([]string, bool) {
	if !strings.Contains(s, "-") || leadingSpaces(s) > 3 {
		return nil, false
	}
	cells := splitCells(s)
	aligns := make([]string, 0, len(cells))
	for _, c := range cells {
		left := strings.HasPrefix(c, ":")
		right := strings.HasSuffix(c, ":")
		core := strings.TrimSuffix(strings.TrimPrefix(c, ":"), ":")
		if core == "" || strings.Trim(core, "-") != "" {
			return nil, false
		}
		switch {
		case left && right:
			aligns = append(aligns, "center")
		case right:
			aligns = append(aligns, "right")
		case left:
			aligns = append(aligns, "left")
		default:
			aligns = append(aligns, "")
		}
	}
	return aligns, len(aligns) > 0
}

// splitCells splits a table row on unescaped pipes. The outer pipes are
// optional. An escaped "\|" stays in the cell, and the inline parser turns it
// into a pipe.
func splitCells(s string) []string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, "\\|") {
		s = s[:len(s)-1]
	}
	var cells []string
	start := 0
	for k := 0; k < len(s); k++ {
		switch s[k] {
		case '\\':
			k++ // skip the escaped byte
		case '|':
			cells = append(cells, strings.TrimSpace(s[start:k]))
			start = k + 1
		}
	}
	return append(cells, strings.TrimSpace(s[start:]))
}

// parseParagraph collects paragraph lines. A setext underline turns the
// paragraph into a heading. A table delimiter row turns its last line into the
// header of a table, which GFM allows to interrupt a paragraph.
func parseParagraph(lines []string, i int) ([]*block, int) {
	var text []string
	j := i
	for j < len(lines) {
		l := lines[j]
		if isBlank(l) {
			break
		}
		if len(text) > 0 {
			if level := setextLevel(l); level > 0 {
				return []*block{{kind: blockHeading, level: level, lines: text}}, j + 1
			}
			if isTableStart(lines, j-1) {
				var out []*block
				if len(text) > 1 {
					out = append(out, &block{kind: blockParagraph, lines: text[:len(text)-1]})
				}
				tb, end := parseTable(lines, j-1)
				return append(out, tb), end
			}
			if startsBlockInParagraph(l) {
				break
			}
		}
		text = append(text, strings.TrimLeft(l, " "))
		j++
	}
	return []*block{{kind: blockParagraph, lines: text}}, j
}

func startsBlockInParagraph(l string) bool {
	indent := leadingSpaces(l)
	if indent > 3 {
		return false
	}
	rest := l[indent:]
	return isFenceOpen(rest) || atxLevel(rest) > 0 || isRule(rest) ||
		rest[0] == '>' || interruptsParagraph(rest)
}

// startsBlock reports whether l begins a block that cannot be lazy paragraph
// continuation.
func startsBlock(l string) bool {
	indent := leadingSpaces(l)
	if indent > 3 {
		return false
	}
	rest := l[indent:]
	return isFenceOpen(rest) || atxLevel(rest) > 0 || isRule(rest) ||
		rest[0] == '>' || isListStart(rest)
}

func isBlank(s string) bool { return strings.TrimSpace(s) == "" }

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

// atxLevel returns the heading level of an ATX heading line with no leading
// indentation, or 0.
func atxLevel(s string) int {
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	if n == 0 || n > 6 {
		return 0
	}
	if n < len(s) && s[n] != ' ' && s[n] != '\t' {
		return 0
	}
	return n
}

// atxText returns an ATX heading's text without the optional closing
// sequence of hashes.
func atxText(s string) string {
	t := strings.Trim(s, " \t")
	k := len(t)
	for k > 0 && t[k-1] == '#' {
		k--
	}
	if k == len(t) {
		return t
	}
	if k == 0 {
		return ""
	}
	if t[k-1] == ' ' || t[k-1] == '\t' {
		return strings.TrimRight(t[:k], " \t")
	}
	return t
}

// setextLevel returns 1 or 2 when l is a setext underline, or 0.
func setextLevel(l string) int {
	indent := leadingSpaces(l)
	if indent > 3 {
		return 0
	}
	t := strings.TrimRight(l[indent:], " \t")
	if t == "" {
		return 0
	}
	if strings.Trim(t, "=") == "" {
		return 1
	}
	if strings.Trim(t, "-") == "" {
		return 2
	}
	return 0
}

func isRule(s string) bool {
	if len(s) == 0 || (s[0] != '-' && s[0] != '*' && s[0] != '_') {
		return false
	}
	count := 0
	for i := range len(s) {
		switch s[i] {
		case s[0]:
			count++
		case ' ', '\t':
		default:
			return false
		}
	}
	return count >= 3
}

func isFenceOpen(s string) bool {
	ch, n, _ := fenceOpen(s)
	return n > 0 && ch != 0
}

// fenceOpen reads a code fence opener: at least three backticks or tildes.
// A backtick fence's info string may not contain a backtick.
func fenceOpen(s string) (byte, int, string) {
	if len(s) < 3 || (s[0] != '`' && s[0] != '~') {
		return 0, 0, ""
	}
	ch := s[0]
	n := 0
	for n < len(s) && s[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, ""
	}
	info := strings.TrimSpace(s[n:])
	if ch == '`' && strings.Contains(info, "`") {
		return 0, 0, ""
	}
	return ch, n, info
}

// isFenceClose reports whether s (indentation removed) closes a fence opened
// with n characters of ch.
func isFenceClose(s string, ch byte, n int) bool {
	k := 0
	for k < len(s) && s[k] == ch {
		k++
	}
	return k >= n && strings.Trim(s[k:], " \t") == ""
}

// expandTabs replaces tabs with spaces to the next multiple of four columns.
func expandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := 0
	for i := range len(s) {
		if s[i] == '\t' {
			n := 4 - col%4
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteByte(s[i])
		col++
	}
	return b.String()
}
