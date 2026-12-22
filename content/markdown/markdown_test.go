//go:build !js || !wasm

package markdown

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/content"
)

func render(t *testing.T, src string, opts ...Option) (string, Meta) {
	t.Helper()
	h, meta, err := Render([]byte(src), opts...)
	if err != nil {
		t.Fatalf("Render(%q): %v", src, err)
	}
	return h.String(), meta
}

func TestSupportedSyntax(t *testing.T) {
	tests := []struct {
		name, src, want string
	}{
		{"atx heading", "# Hello\n", `<h1 id="hello"><a href="#hello">Hello</a></h1>` + "\n"},
		{"setext heading", "Title\n=====\n", `<h1 id="title"><a href="#title">Title</a></h1>` + "\n"},
		{"emphasis strong strike", "*a* **b** ~~c~~\n", "<p><em>a</em> <strong>b</strong> <del>c</del></p>\n"},
		{"single tilde strike", "~c~\n", "<p><del>c</del></p>\n"},
		{"triple tilde mid-paragraph is text", "a ~~~c~~~ b\n", "<p>a ~~~c~~~ b</p>\n"},
		{"underscore intraword", "snake_case_word\n", "<p>snake_case_word</p>\n"},
		{"code span", "`a` and ``b`c``\n", "<p><code>a</code> and <code>b`c</code></p>\n"},
		{"backslash escape", `a\*b` + "\n", "<p>a*b</p>\n"},
		{"entities", "&amp; &#35; &copy;\n", "<p>&amp; # ©</p>\n"},
		{"hard break", "a  \nb\n", "<p>a<br>\nb</p>\n"},
		{"soft break", "a\nb\n", "<p>a\nb</p>\n"},
		{"link with title", `[a](https://x.example/ "T")` + "\n",
			`<p><a href="https://x.example/" target="_blank" rel="noopener noreferrer" title="T">a</a></p>` + "\n"},
		{"relative link", "[a](/docs)\n", `<p><a href="/docs">a</a></p>` + "\n"},
		{"autolink", "<https://go.dev>\n",
			`<p><a href="https://go.dev" target="_blank" rel="noopener noreferrer">https://go.dev</a></p>` + "\n"},
		{"fenced code with language", "```go\nx := 1\n```\n", `<pre><code class="language-go">x := 1` + "\n</code></pre>\n"},
		{"fenced code without info", "~~~\nx\n~~~\n", "<pre><code>x\n</code></pre>\n"},
		{"indented code", "    x\n", "<pre><code>x\n</code></pre>\n"},
		{"bullet list", "- a\n- b\n", "<ul>\n<li>a</li>\n<li>b</li>\n</ul>\n"},
		{"ordered list from 3", "3. a\n4. b\n", "<ol start=\"3\">\n<li>a</li>\n<li>b</li>\n</ol>\n"},
		{"loose list", "- a\n\n- b\n", "<ul>\n<li><p>a</p>\n</li>\n<li><p>b</p>\n</li>\n</ul>\n"},
		{"block quote", "> q\n", "<blockquote>\n<p>q</p>\n</blockquote>\n"},
		{"thematic break", "***\n", "<hr>\n"},
		{"table with alignment", "| a | b |\n|:-|-:|\n| 1 | 2 |\n",
			"<table>\n<thead>\n<tr>\n<th align=\"left\">a</th>\n<th align=\"right\">b</th>\n</tr>\n</thead>\n" +
				"<tbody>\n<tr>\n<td align=\"left\">1</td>\n<td align=\"right\">2</td>\n</tr>\n</tbody>\n</table>\n"},
		{"raw html is text", "<b>x</b>\n", "<p>&lt;b&gt;x&lt;/b&gt;</p>\n"},
		{"image", "![alt](/p.png)\n",
			`<p><img src="/p.png" alt="alt" loading="lazy" decoding="async"></p>` + "\n"},
		{"image size attribute", "![alt](/p.png){width=10 height=20}\n",
			`<p><img src="/p.png" alt="alt" width="10" height="20" loading="lazy" decoding="async"></p>` + "\n"},
		{"unknown size attribute stays text", "![alt](/p.png){color=red}\n",
			`<p><img src="/p.png" alt="alt" loading="lazy" decoding="async">{color=red}</p>` + "\n"},
		{"crlf line endings", "a\r\nb\r\n", "<p>a\nb</p>\n"},
		{"empty input", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := render(t, tc.src)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLanguageClassRejectsUnsafeInfo(t *testing.T) {
	got, _ := render(t, "```a\"b\nx\n```\n")
	if strings.Contains(got, "class=") {
		t.Fatalf("unsafe info string became a class: %q", got)
	}
}

func TestHeadingIDsAreUnique(t *testing.T) {
	_, meta := render(t, "# Hello\n# Hello\n# Hello-1\n# Hello\n")
	want := []string{"hello", "hello-1", "hello-1-1", "hello-2"}
	if len(meta.TOC) != len(want) {
		t.Fatalf("got %d headings, want %d", len(meta.TOC), len(want))
	}
	for i, h := range meta.TOC {
		if h.ID != want[i] {
			t.Fatalf("heading %d: got id %q, want %q", i, h.ID, want[i])
		}
	}
}

func TestHeadingIDFromNonASCIIText(t *testing.T) {
	got, meta := render(t, "# Café Ü\n# 日本\n")
	if meta.TOC[0].ID != "caf" {
		t.Fatalf("id for Café Ü: got %q, want \"caf\"", meta.TOC[0].ID)
	}
	if meta.TOC[1].ID != "section" {
		t.Fatalf("id for 日本: got %q, want \"section\"", meta.TOC[1].ID)
	}
	if !strings.Contains(got, `<h1 id="section">`) {
		t.Fatalf("missing section id: %q", got)
	}
}

func TestHeadingWithLinkHasNoNestedAnchor(t *testing.T) {
	got, _ := render(t, "# [x](/y)\n")
	if strings.Count(got, "<a ") != 1 {
		t.Fatalf("heading with a link got nested anchors: %q", got)
	}
}

func TestTOCIncludesNestedHeadings(t *testing.T) {
	_, meta := render(t, "# A\n\n> ## B\n\n- ### C\n")
	if len(meta.TOC) != 3 {
		t.Fatalf("got %d TOC entries, want 3: %+v", len(meta.TOC), meta.TOC)
	}
	levels := []int{meta.TOC[0].Level, meta.TOC[1].Level, meta.TOC[2].Level}
	if levels[0] != 1 || levels[1] != 2 || levels[2] != 3 {
		t.Fatalf("levels %v, want [1 2 3]", levels)
	}
	if meta.TOC[1].Text != "B" || meta.TOC[1].ID != "b" {
		t.Fatalf("TOC[1] = %+v", meta.TOC[1])
	}
}

func TestExcerptAndWordCount(t *testing.T) {
	_, meta := render(t, "one two three four five six seven", WithExcerptLength(12))
	if meta.Excerpt != "one two..." {
		t.Fatalf("excerpt %q, want \"one two...\"", meta.Excerpt)
	}
	if meta.WordCount != 7 {
		t.Fatalf("word count %d, want 7", meta.WordCount)
	}
	if utf8Len(meta.Excerpt) > 12 {
		t.Fatalf("excerpt longer than 12 bytes: %q", meta.Excerpt)
	}
}

func utf8Len(s string) int { return len([]rune(s)) }

func TestExcerptIsShortDocumentUnchanged(t *testing.T) {
	_, meta := render(t, "Short *text*.")
	if meta.Excerpt != "Short text." {
		t.Fatalf("excerpt %q", meta.Excerpt)
	}
}

func TestExcerptRespectsRuneCount(t *testing.T) {
	_, meta := render(t, strings.Repeat("é", 300), WithExcerptLength(10))
	if utf8Len(meta.Excerpt) > 10 {
		t.Fatalf("excerpt has %d runes, want at most 10", utf8Len(meta.Excerpt))
	}
}

func TestCodeExcludedFromWordCount(t *testing.T) {
	_, meta := render(t, "words here\n\n```\na b c d e f g\n```\n")
	if meta.WordCount != 2 {
		t.Fatalf("word count %d, want 2 (code excluded)", meta.WordCount)
	}
}

func TestReadingMinutes(t *testing.T) {
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("w ", n)) }
	tests := []struct {
		name string
		src  string
		opts []Option
		want int
	}{
		{"empty", "", nil, 0},
		{"one word is one minute", "w", nil, 1},
		{"200 words", words(200), nil, 1},
		{"201 words", words(201), nil, 2},
		{"custom speed", words(25), []Option{WithWordsPerMinute(10)}, 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, meta := render(t, tc.src, tc.opts...)
			if meta.ReadingMinutes != tc.want {
				t.Fatalf("reading minutes %d, want %d (words %d)", meta.ReadingMinutes, tc.want, meta.WordCount)
			}
		})
	}
}

func TestWithImageSizeFillsMissingDimensions(t *testing.T) {
	got, _ := render(t, "![a](/x.png)\n", WithImageSize(func(src string) (int, int, bool) {
		if src != "/x.png" {
			t.Errorf("callback got src %q", src)
		}
		return 640, 480, true
	}))
	if !strings.Contains(got, `width="640" height="480"`) {
		t.Fatalf("missing dimensions from callback: %q", got)
	}
}

func TestSizeAttributeWinsOverCallback(t *testing.T) {
	got, _ := render(t, "![a](/x.png){width=10}\n", WithImageSize(func(string) (int, int, bool) {
		return 640, 480, true
	}))
	if !strings.Contains(got, `width="10"`) || strings.Contains(got, "640") {
		t.Fatalf("attribute should win: %q", got)
	}
}

func TestRenderRejectsOversizedSource(t *testing.T) {
	_, _, err := Render([]byte(strings.Repeat("a", maxSourceBytes+1)))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got err %v, want ErrTooLarge", err)
	}
}

func TestLoaderWithLoadCollection(t *testing.T) {
	fsys := fstest.MapFS{
		"posts/hello.md": {Data: []byte("---\ntitle: Hello\n---\n# Intro\n\nA *short* post with words.\n")},
		"posts/bye.md":   {Data: []byte("---\ntitle: Bye\n---\nGoodbye.\n")},
	}
	type post struct{ Title string }
	type page = Page[post]
	decode := func(fm map[string]any) (post, error) {
		title, _ := fm["title"].(string)
		if title == "" {
			return post{}, errors.New("missing title")
		}
		return post{Title: title}, nil
	}
	coll, err := content.LoadCollection(fsys, "posts", Loader(decode), nil)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := coll.Get("hello")
	if !ok {
		t.Fatal("hello not loaded")
	}
	var p page = e.Data
	if p.Data.Title != "Hello" {
		t.Fatalf("title %q", p.Data.Title)
	}
	if !strings.Contains(p.HTML.String(), "<em>short</em>") {
		t.Fatalf("html %q", p.HTML.String())
	}
	if len(p.Meta.TOC) != 1 || p.Meta.TOC[0].ID != "intro" {
		t.Fatalf("toc %+v", p.Meta.TOC)
	}
	if e.Body != "# Intro\n\nA *short* post with words.\n" {
		t.Fatalf("entry body %q", e.Body)
	}
}

func TestLoaderPropagatesDecodeError(t *testing.T) {
	fsys := fstest.MapFS{"posts/x.md": {Data: []byte("body only\n")}}
	_, err := content.LoadCollection(fsys, "posts", Loader(func(map[string]any) (int, error) {
		return 0, errors.New("bad frontmatter")
	}), nil)
	if err == nil || !strings.Contains(err.Error(), "bad frontmatter") {
		t.Fatalf("got err %v", err)
	}
}

func TestLoaderNilDecoder(t *testing.T) {
	_, _, err := Loader[int](nil)("x.md", []byte("body"))
	if err == nil {
		t.Fatal("nil decoder accepted")
	}
}
