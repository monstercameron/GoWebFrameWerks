package markdown

import (
	"context"
	"errors"
	"html"
	"slices"
	"strings"
	"testing"
)

// parityCorpus holds sources that together use every piece of the supported
// syntax, for tests that compare two ways to render the same document.
var parityCorpus = []string{
	"",
	"# Hello\n\nA *short* post with **strong**, ~~old~~ and `code`.\n\n## Hello\n\n# Hello-1\n",
	"Title\n=====\n\nSub [x](/y)\n---\n\n### Café Ü ###\n",
	"a  \nb\\\nc\nd\n",
	"***a** b* ~~c~ __d__ `e``f` *(**x**)*\n",
	"- a\n- b\n  - c\n    more\n\n    para\n- d\n",
	"- a\n\n- b\n\n3. three\n4. four\n\n0) zero\n",
	"> quote\nlazy\n> > deeper\n>\n> - item\n>\n> ```go\n> x := 1\n> ```\n",
	"```go title=x\nfunc main() {}\n\n\ta < b && c > d\n```\n\n~~~\n~~~\n\n    indented\n\n    more\n",
	"text\n| a | b | c |\n|:-|-:|:-:|\n| 1 | *2* |\n| `x` | \\| | 3 | cut |\n\n| only |\n|-|\n",
	"[a](https://x.example/?q=1&r=2 \"T \\\"q\\\"\") [b](/docs) [c](//cdn.example/x) <https://go.dev> <mailto:a@b.example>\n",
	"![alt *em*](/p.png \"t\"){width=10 height=20} ![](/q.png) [![in](/i.png)](/z) # not\n",
	"# ![logo](/l.png) Name\n\n# <https://go.dev>\n",
	"&amp; &#35; &copy; <b>x</b> \\* \"quotes\" 'single'\n",
	"See https://go.dev/doc, (www.example.com/a_(b)) and *http://localhost:8080*.\n",
	"***\n\nx\n\n---\n",
	"\r\nfoo\r\nbar\rbaz\x00\n",
}

// buildNodes returns the elements that Nodes renders for src.
func buildNodes(src string, opts ...Option) []*node {
	out := &nodeSink{}
	r := &renderer{cfg: newNodesConfig(opts), out: out, ids: newIDSet(nil)}
	r.renderBlocks(parseBlocks(normalizeLines(src), 0), false)
	return out.finish()
}

func nodesHTML(nodes []*node) string {
	var b strings.Builder
	var write func(n *node)
	write = func(n *node) {
		if n.tag == "" {
			b.WriteString(html.EscapeString(n.text))
			return
		}
		b.WriteString("<" + n.tag)
		for _, a := range n.attrs {
			b.WriteString(" " + a.name + `="` + html.EscapeString(a.value) + `"`)
		}
		b.WriteString(">")
		for _, k := range n.kids {
			write(k)
		}
		if !isVoid(n.tag) {
			b.WriteString("</" + n.tag + ">")
		}
	}
	for _, n := range nodes {
		write(n)
	}
	return b.String()
}

// structure lists the tags of an HTML document with their attributes in name
// order, and its text. It leaves out what the framework adds for hydration, text
// that is only white space, and what Nodes adds to a code block on purpose.
func structure(t *testing.T, src string) []string {
	t.Helper()
	var out []string
	var text strings.Builder
	flush := func() {
		if s := html.UnescapeString(text.String()); strings.TrimSpace(s) != "" {
			out = append(out, "text "+strings.TrimSpace(s))
		}
		text.Reset()
	}
	for i := 0; i < len(src); i++ {
		if src[i] != '<' {
			text.WriteByte(src[i])
			continue
		}
		if strings.HasPrefix(src[i:], "<!--") {
			i += strings.Index(src[i:], "-->") + 2
			continue
		}
		flush()
		name, attrs, end := parseTag(src, i)
		if end < 0 {
			t.Fatalf("unterminated tag in %q", src)
		}
		i = end
		var list []string
		for _, a := range attrs {
			if a.name == "data-fw" || name == "pre" && slices.Contains([]string{"tabindex", "role", "aria-label"}, a.name) {
				continue
			}
			list = append(list, a.name+"="+html.UnescapeString(a.value))
		}
		slices.Sort(list)
		out = append(out, "<"+name+"> "+strings.Join(list, " "))
	}
	flush()
	return out
}

func assertSameStructure(t *testing.T, src, got, want string) {
	t.Helper()
	g, w := structure(t, got), structure(t, want)
	for i := range max(len(g), len(w)) {
		if i >= len(g) || i >= len(w) || g[i] != w[i] {
			t.Fatalf("source %q differs from Render at item %d\ngot  %s\nwant %s", src, i, got, want)
		}
	}
}

// TestNodeTreeMatchesRender holds the elements against the HTML of Render. It is
// portable, so it also runs in a js/wasm build.
func TestNodeTreeMatchesRender(t *testing.T) {
	for _, src := range slices.Concat(parityCorpus, hostileInputs) {
		want, _ := render(t, src, WithBareLinks(true))
		got := nodesHTML(buildNodes(src))
		assertSameStructure(t, src, got, want)
		if v := safetyViolations(got); v != "" {
			t.Fatalf("source %q: %s\n%s", src, v, got)
		}
	}
}

func TestNodesSyntax(t *testing.T) {
	pre := func(label string) string {
		return `<pre tabindex="0" role="group" aria-label="` + label + `">`
	}
	ext := func(href, text string) string {
		return `<a href="` + href + `" target="_blank" rel="noopener noreferrer">` + text + `</a>`
	}
	tests := []struct {
		name, src, want string
		opts            []Option
	}{
		{"html is text", "<b>x</b>", "<p>&lt;b&gt;x&lt;/b&gt;</p>", nil},
		{"html block is text", "<div>\n<script>x</script>", "<p>&lt;div&gt;\n&lt;script&gt;x&lt;/script&gt;</p>", nil},
		{"strikethrough", "~~a~~", "<p><del>a</del></p>", nil},
		{"soft and hard breaks", "a\nb  \nc", "<p>a\nb<br>\nc</p>", nil},
		{"ordered list start", "7. a\n8. b", `<ol start="7"><li>a</li><li>b</li></ol>`, nil},
		{"table", "|a|b|\n|:-:|-|\n|1|", `<table><thead><tr><th align="center">a</th><th>b</th></tr></thead>` +
			`<tbody><tr><td align="center">1</td><td></td></tr></tbody></table>`, nil},
		{"fenced code is a tab stop", "```go\nx\n```", pre("Code: go") + `<code class="language-go">x` + "\n</code></pre>", nil},
		{"indented code is a tab stop", "    x", pre("Code") + "<code>x\n</code></pre>", nil},
		{"code label", "```go\n```", pre("Quelltext go") + `<code class="language-go"></code></pre>`,
			[]Option{WithCodeLabel(func(lang string) string { return "Quelltext " + lang })}},
		{"bare link", "see https://go.dev.", "<p>see " + ext("https://go.dev", "https://go.dev") + ".</p>", nil},
		{"bare links off", "see https://go.dev.", "<p>see https://go.dev.</p>", []Option{WithBareLinks(false)}},
		{"unsafe link leaves its text", "[x](javascript:alert(1))", "<p>x</p>", nil},
		{"heading level", "# a\n\n##### b", `<h3 id="a"><a href="#a">a</a></h3><h6 id="b"><a href="#b">b</a></h6>`,
			[]Option{WithHeadingLevel(3)}},
		{"heading level out of range", "# a", `<h1 id="a"><a href="#a">a</a></h1>`, []Option{WithHeadingLevel(0), WithHeadingLevel(7)}},
		{"id prefix", "# a\n# a", `<h1 id="m1-a"><a href="#m1-a">a</a></h1><h1 id="m1-a-1"><a href="#m1-a-1">a</a></h1>`,
			[]Option{WithIDPrefix("m1-")}},
		{"unsafe id prefix is ignored", "# a", `<h1 id="a"><a href="#a">a</a></h1>`, []Option{WithIDPrefix(`x" y`)}},
		{"image", "![a](/x.png)", `<p><img src="/x.png" alt="a" loading="lazy" decoding="async"></p>`, nil},
		{"image as link", `![a](https://x.example/i.png "T")`,
			`<p><a href="https://x.example/i.png" target="_blank" rel="noopener noreferrer" title="T">a</a></p>`,
			[]Option{WithImages(ImagesAsLinks)}},
		{"image as link without alt", "![](/x.png)", `<p><a href="/x.png">/x.png</a></p>`, []Option{WithImages(ImagesAsLinks)}},
		{"image as link in a link", "[![a](/x.png)](/y)", `<p><a href="/y">a</a></p>`, []Option{WithImages(ImagesAsLinks)}},
		{"image as link in a heading", "# ![a](/x.png)", `<h1 id="a"><a href="/x.png">a</a></h1>`, []Option{WithImages(ImagesAsLinks)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := nodesHTML(buildNodes(tc.src, tc.opts...)); got != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestBareLinks(t *testing.T) {
	tests := []struct{ src, want string }{
		{"https://go.dev/a?b=1&c=2", "https://go.dev/a?b=1&c=2"},
		{"HTTPS://GO.dev", "HTTPS://GO.dev"},
		{"www.example.com/x.", "www.example.com/x"},
		{"(https://a.example/x_(y))", "https://a.example/x_(y)"},
		{"https://a.example/x))), ok", "https://a.example/x"},
		{"https://a.example/&amp;", "https://a.example/"},
		{"https://a.example/x;", "https://a.example/x"},
		{"https://a.example<b", "https://a.example"},
		{"**https://a.example**", "https://a.example"},
		{"http://localhost:8080/", "http://localhost:8080/"},
		{"https://日本.example/x", "https://日本.example/x"},
		{"xhttps://a.example", ""},
		{"https://", ""},
		{"http://a_b", ""},
		{"www.a_b", ""},
		{"www.", ""},
		{"www", ""},
		{"https://a..example", ""},
		{"ftp://a.example", ""},
		{"`https://a.example`", ""},
		{"https://a.example/" + strings.Repeat("x", maxLinkField), ""},
	}
	for _, tc := range tests {
		var got []string
		var find func(n *node)
		find = func(n *node) {
			if n.tag == "a" {
				got = append(got, n.onlyText())
			}
			for _, k := range n.kids {
				find(k)
			}
		}
		for _, n := range buildNodes(tc.src) {
			find(n)
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("source %.60q: got links %q, want %q", tc.src, got, tc.want)
		}
	}
	// A URL in the text of a link stays part of that link.
	if got, want := nodesHTML(buildNodes("[see https://a.example](/x)")), `<p><a href="/x">see https://a.example</a></p>`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := nodesHTML(buildNodes("www.a.example")), `href="http://www.a.example"`; !strings.Contains(got, want) {
		t.Errorf("got %s, want %s in it", got, want)
	}
}

func TestRenderSharesTheNewOptions(t *testing.T) {
	got, meta := render(t, "# a\n\n![i](/i.png) https://go.dev", WithHeadingLevel(2), WithIDPrefix("p-"), WithImages(ImagesAsLinks), WithBareLinks(true))
	want := `<h2 id="p-a"><a href="#p-a">a</a></h2>` + "\n" + `<p><a href="/i.png">i</a> ` +
		`<a href="https://go.dev" target="_blank" rel="noopener noreferrer">https://go.dev</a></p>` + "\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if meta.TOC[0] != (Heading{Level: 2, Text: "a", ID: "p-a"}) {
		t.Fatalf("got heading %+v", meta.TOC[0])
	}
}

func TestNodesMetaAndErrors(t *testing.T) {
	src := parityCorpus[1]
	_, want := render(t, src)
	_, got, err := Nodes(context.Background(), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.TOC, want.TOC) || got.Excerpt != want.Excerpt || got.WordCount != want.WordCount || got.ReadingMinutes != want.ReadingMinutes {
		t.Fatalf("got meta %+v, want %+v", got, want)
	}
	if _, _, err := Nodes(context.Background(), make([]byte, maxSourceBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got error %v, want ErrTooLarge", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Nodes(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}
	late := &lateCancel{Context: context.Background()}
	if _, _, err := Nodes(late, []byte("a\n\nb\n\nc")); !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v for a context canceled between blocks, want context.Canceled", err)
	}
}

// lateCancel is done from the third time it is asked.
type lateCancel struct {
	context.Context
	asked int
}

func (c *lateCancel) Err() error {
	if c.asked++; c.asked > 2 {
		return context.Canceled
	}
	return nil
}

// TestNodesDepthIsBounded checks that formatting nested deeper than the limit
// keeps its text.
func TestNodesDepthIsBounded(t *testing.T) {
	const n = 2000
	nodes := buildNodes(strings.Repeat("*a ", n) + strings.Repeat("b*", n))
	depth, text := 0, 0
	var walk func(n *node, d int)
	walk = func(n *node, d int) {
		depth = max(depth, d)
		text += strings.Count(n.text, "a") + strings.Count(n.text, "b")
		for _, k := range n.kids {
			walk(k, d+1)
		}
	}
	walk(nodes[0], 1)
	if depth <= maxTreeDepth/2 || depth > maxTreeDepth+1 {
		t.Fatalf("got depth %d, want close to %d", depth, maxTreeDepth)
	}
	if text != 2*n {
		t.Fatalf("got %d letters, want %d", text, 2*n)
	}
}
