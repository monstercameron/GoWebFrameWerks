package tools

import (
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strings"
)

// ImportResult summarizes a static HTML5/JSX conversion via `fw import`.
type ImportResult struct {
	SourceFile string   `json:"sourceFile"`
	GoCode     string   `json:"goCode"`
	Converted  int      `json:"convertedElements"`
	TodoCount  int      `json:"todoCount"`
	Todos      []string `json:"todos,omitempty"`
}

var htmlTagToH = map[string]string{
	"div": "h.Div", "span": "h.Span", "p": "h.P", "a": "h.A",
	"h1": "h.H1", "h2": "h.H2", "h3": "h.H3", "h4": "h.H4", "h5": "h.H5", "h6": "h.H6",
	"main": "h.Main", "header": "h.Header", "footer": "h.Footer", "nav": "h.Nav",
	"section": "h.Section", "article": "h.Article", "aside": "h.Aside",
	"ul": "h.Ul", "ol": "h.Ol", "li": "h.Li",
	"table": "h.Table", "thead": "h.Thead", "tbody": "h.Tbody", "tr": "h.Tr", "th": "h.Th", "td": "h.Td",
	"form": "h.Form", "label": "h.Label", "input": "h.Input", "button": "h.Button",
	"textarea": "h.Textarea", "select": "h.Select", "option": "h.Option",
	"img": "h.Img", "br": "h.Br", "hr": "h.Hr", "strong": "h.Strong", "em": "h.Em", "code": "h.Code", "pre": "h.Pre",
}

var voidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"source": true, "track": true, "wbr": true,
}

var knownUtilityCSS = map[string]string{
	"flex":            `css.Display("flex")`,
	"grid":            `css.Display("grid")`,
	"block":           `css.Display("block")`,
	"hidden":          `css.Display("none")`,
	"items-center":    `css.AlignItems("center")`,
	"justify-between": `css.JustifyContent("space-between")`,
	"gap-2":           `css.Gap("0.5rem")`,
	"gap-4":           `css.Gap("1rem")`,
	"p-2":             `css.Padding("0.5rem")`,
	"p-4":             `css.Padding("1rem")`,
	"m-4":             `css.Margin("1rem")`,
	"font-bold":       `css.FontWeight("700")`,
	"text-sm":         `css.FontSize("0.875rem")`,
	"text-lg":         `css.FontSize("1.125rem")`,
	"rounded":         `css.BorderRadius("0.25rem")`,
}

// ImportHTMLOrJSX converts static HTML5/JSX into Go `h.*` + `css.Style` code.
// Dynamic React hooks, JS expressions, and external components emit
// `// TODO(fw-import): ...` and are never hallucinated.
func ImportHTMLOrJSX(path string) (ImportResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ImportResult{}, fmt.Errorf("read %q: %w", path, err)
	}
	return ConvertMarkup(path, string(raw))
}

// ConvertMarkup converts HTML5/JSX source text into formatted Go component code.
func ConvertMarkup(sourceName, src string) (ImportResult, error) {
	res := ImportResult{SourceFile: filepath.ToSlash(sourceName)}

	// Detect React hooks / JS imports at top-level without hallucinating logic.
	for _, line := range strings.Split(src, "\n") {
		trim := strings.TrimSpace(line)
		if strings.Contains(trim, "useState(") || strings.Contains(trim, "useEffect(") ||
			strings.Contains(trim, "useMemo(") || strings.Contains(trim, "useCallback(") ||
			strings.Contains(trim, "useRef(") {
			msg := fmt.Sprintf("manual conversion required for React hook: %s", trim)
			res.Todos = append(res.Todos, msg)
		}
	}

	p := &markupParser{src: src}
	nodes := p.parseNodes("")

	var body strings.Builder
	if len(nodes) == 0 {
		body.WriteString("h.Fragment()")
	} else if len(nodes) == 1 {
		p.renderNode(&body, nodes[0], 1, &res)
	} else {
		body.WriteString("h.Fragment(\n")
		for _, n := range nodes {
			body.WriteString("\t\t")
			p.renderNode(&body, n, 2, &res)
			body.WriteString(",\n")
		}
		body.WriteString("\t)")
	}

	var out strings.Builder
	out.WriteString("package ui\n\nimport (\n\t\"context\"\n\n\t\"github.com/monstercameron/GoWebFrameWerks/css\"\n\t\"github.com/monstercameron/GoWebFrameWerks/h\"\n)\n\n")
	for _, td := range res.Todos {
		out.WriteString("// TODO(fw-import): " + td + "\n")
	}
	out.WriteString("func ImportedView(ctx context.Context) h.Node {\n\treturn ")
	out.WriteString(body.String())
	out.WriteString("\n}\n")

	formatted, err := format.Source([]byte(out.String()))
	if err != nil {
		res.GoCode = out.String()
	} else {
		res.GoCode = string(formatted)
	}
	res.TodoCount = len(res.Todos)
	return res, nil
}

type markupNode struct {
	isText   bool
	isExpr   bool
	text     string
	tag      string
	attrs    []markupAttr
	children []markupNode
}

type markupAttr struct {
	name   string
	value  string
	isExpr bool
}

type markupParser struct {
	src string
	pos int
}

func (p *markupParser) parseNodes(closingTag string) []markupNode {
	var nodes []markupNode
	for p.pos < len(p.src) {
		if closingTag != "" && strings.HasPrefix(p.src[p.pos:], "</"+closingTag) {
			end := strings.IndexByte(p.src[p.pos:], '>')
			if end >= 0 {
				p.pos += end + 1
			} else {
				p.pos = len(p.src)
			}
			return nodes
		}
		if p.src[p.pos] == '<' {
			if strings.HasPrefix(p.src[p.pos:], "<!--") {
				if end := strings.Index(p.src[p.pos:], "-->"); end >= 0 {
					p.pos += end + 3
					continue
				}
			}
			if strings.HasPrefix(p.src[p.pos:], "</") {
				// Unexpected closing tag: advance past it.
				if end := strings.IndexByte(p.src[p.pos:], '>'); end >= 0 {
					p.pos += end + 1
				} else {
					p.pos = len(p.src)
				}
				continue
			}
			if el, ok := p.parseElement(); ok {
				nodes = append(nodes, el)
				continue
			}
			// A truncated '<' is consumed by parseElement even when no element
			// results; stop here rather than index past the end of the source.
			if p.pos >= len(p.src) {
				break
			}
		}
		if p.src[p.pos] == '{' {
			expr := p.readBalanced('{', '}')
			trim := strings.TrimSpace(expr)
			if trim != "" && !strings.HasPrefix(trim, "/*") {
				nodes = append(nodes, markupNode{isExpr: true, text: trim})
			}
			continue
		}
		nextIdx := strings.IndexAny(p.src[p.pos:], "<{")
		var txt string
		if nextIdx < 0 {
			txt = p.src[p.pos:]
			p.pos = len(p.src)
		} else {
			txt = p.src[p.pos : p.pos+nextIdx]
			p.pos += nextIdx
		}
		txt = strings.TrimSpace(txt)
		if txt != "" {
			nodes = append(nodes, markupNode{isText: true, text: txt})
		}
	}
	return nodes
}

func (p *markupParser) parseElement() (markupNode, bool) {
	if p.pos >= len(p.src) || p.src[p.pos] != '<' {
		return markupNode{}, false
	}
	p.pos++ // skip '<'
	p.skipWS()
	start := p.pos
	for p.pos < len(p.src) && !strings.ContainsRune(" \t\r\n/>", rune(p.src[p.pos])) {
		p.pos++
	}
	tag := p.src[start:p.pos]
	if tag == "" {
		return markupNode{}, false
	}

	var attrs []markupAttr
	selfClosing := false
	for p.pos < len(p.src) {
		p.skipWS()
		if p.pos >= len(p.src) {
			break
		}
		if strings.HasPrefix(p.src[p.pos:], "/>") {
			p.pos += 2
			selfClosing = true
			break
		}
		if p.src[p.pos] == '>' {
			p.pos++
			break
		}
		aStart := p.pos
		for p.pos < len(p.src) && !strings.ContainsRune("= \t\r\n/>", rune(p.src[p.pos])) {
			p.pos++
		}
		name := p.src[aStart:p.pos]
		if name == "" {
			p.pos++
			continue
		}
		p.skipWS()
		val := ""
		isExpr := false
		if p.pos < len(p.src) && p.src[p.pos] == '=' {
			p.pos++
			p.skipWS()
			if p.pos < len(p.src) {
				switch p.src[p.pos] {
				case '"', '\'':
					q := p.src[p.pos]
					p.pos++
					vStart := p.pos
					for p.pos < len(p.src) && p.src[p.pos] != q {
						p.pos++
					}
					val = p.src[vStart:p.pos]
					if p.pos < len(p.src) {
						p.pos++
					}
				case '{':
					val = strings.TrimSpace(p.readBalanced('{', '}'))
					isExpr = true
				}
			}
		}
		attrs = append(attrs, markupAttr{name: name, value: val, isExpr: isExpr})
	}

	var children []markupNode
	if !selfClosing && !voidTags[strings.ToLower(tag)] {
		children = p.parseNodes(tag)
	}
	return markupNode{tag: tag, attrs: attrs, children: children}, true
}

func (p *markupParser) readBalanced(open, close byte) string {
	if p.pos >= len(p.src) || p.src[p.pos] != open {
		return ""
	}
	p.pos++
	depth := 1
	start := p.pos
	for p.pos < len(p.src) && depth > 0 {
		switch p.src[p.pos] {
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				res := p.src[start:p.pos]
				p.pos++
				return res
			}
		}
		p.pos++
	}
	return p.src[start:p.pos]
}

func (p *markupParser) skipWS() {
	for p.pos < len(p.src) && strings.ContainsRune(" \t\r\n", rune(p.src[p.pos])) {
		p.pos++
	}
}

func (p *markupParser) renderNode(b *strings.Builder, n markupNode, indent int, res *ImportResult) {
	if n.isText {
		fmt.Fprintf(b, "h.T(%q)", n.text)
		return
	}
	if n.isExpr {
		msg := fmt.Sprintf("dynamic JSX expression {%s}", n.text)
		res.Todos = append(res.Todos, msg)
		fmt.Fprintf(b, "/* TODO(fw-import): %s */ h.T(\"\")", msg)
		return
	}

	lowerTag := strings.ToLower(n.tag)
	hFn, known := htmlTagToH[lowerTag]
	if !known {
		// External React component (PascalCase) or unknown tag.
		msg := fmt.Sprintf("external or custom component <%s>", n.tag)
		res.Todos = append(res.Todos, msg)
		fmt.Fprintf(b, "/* TODO(fw-import): %s */ h.Div()", msg)
		return
	}

	res.Converted++
	var args []string
	for _, a := range n.attrs {
		if a.isExpr {
			msg := fmt.Sprintf("dynamic prop %s={%s} on <%s>", a.name, a.value, n.tag)
			res.Todos = append(res.Todos, msg)
			continue
		}
		switch strings.ToLower(a.name) {
		case "class", "classname":
			args = append(args, convertClasses(a.value)...)
		case "id":
			args = append(args, fmt.Sprintf("h.ID(%q)", a.value))
		case "href":
			args = append(args, fmt.Sprintf("h.Href(%q)", a.value))
		case "src":
			args = append(args, fmt.Sprintf("h.Src(%q)", a.value))
		case "type":
			args = append(args, fmt.Sprintf("h.Type(%q)", a.value))
		case "placeholder":
			args = append(args, fmt.Sprintf("h.Placeholder(%q)", a.value))
		case "alt":
			args = append(args, fmt.Sprintf("h.Alt(%q)", a.value))
		case "style":
			res.Todos = append(res.Todos, fmt.Sprintf("inline style %q on <%s>", a.value, n.tag))
		default:
			args = append(args, fmt.Sprintf("h.Attr(%q, %q)", a.name, a.value))
		}
	}

	for _, c := range n.children {
		var cb strings.Builder
		p.renderNode(&cb, c, indent+1, res)
		args = append(args, cb.String())
	}

	if len(args) == 0 {
		b.WriteString(hFn + "()")
		return
	}
	b.WriteString(hFn + "(\n")
	pad := strings.Repeat("\t", indent+1)
	for _, arg := range args {
		b.WriteString(pad + arg + ",\n")
	}
	b.WriteString(strings.Repeat("\t", indent) + ")")
}

func convertClasses(val string) []string {
	var styles []string
	var unknown []string
	for _, cls := range strings.Fields(val) {
		if decl, ok := knownUtilityCSS[cls]; ok {
			styles = append(styles, decl)
		} else {
			unknown = append(unknown, cls)
		}
	}
	var out []string
	if len(styles) > 0 {
		out = append(out, "css.Style("+strings.Join(styles, ", ")+")")
	}
	for _, u := range unknown {
		out = append(out, fmt.Sprintf("css.UnsafeExternalClass(%q)", u))
	}
	return out
}
