//go:build !js || !wasm

package markdown

import (
	"errors"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// maxSourceBytes caps the source Render accepts, so one request cannot make it
// build an unbounded document.
const maxSourceBytes = 4 << 20

// ErrTooLarge is returned by Render when the source exceeds 4 MiB.
var ErrTooLarge = errors.New("markdown: source exceeds 4 MiB")

// Heading is one heading in document order.
type Heading struct {
	Level int    // 1 to 6
	Text  string // plain text of the heading
	ID    string // the id attribute on the rendered heading
}

// Meta describes a rendered document.
type Meta struct {
	// TOC lists every heading in document order, including headings inside
	// block quotes and list items. Nesting follows Level.
	TOC []Heading
	// Excerpt is the start of the plain text, at most the excerpt length in
	// runes. It ends with "..." when it was cut. Code blocks are excluded.
	Excerpt string
	// WordCount counts whitespace-separated words of plain text, without code
	// blocks.
	WordCount int
	// ReadingMinutes is WordCount divided by the words per minute, rounded up.
	// It is 0 for an empty document and at least 1 otherwise.
	ReadingMinutes int
}

type config struct {
	excerptRunes   int
	wordsPerMinute int
	imageSize      func(src string) (width, height int, ok bool)
}

// Option configures Render.
type Option func(*config)

// WithExcerptLength sets the maximum excerpt length in runes. The default is 160.
// Values below 4 are ignored.
func WithExcerptLength(n int) Option {
	return func(c *config) {
		if n >= 4 {
			c.excerptRunes = n
		}
	}
}

// WithWordsPerMinute sets the reading speed used for ReadingMinutes. The default
// is 200. Values below 1 are ignored.
func WithWordsPerMinute(n int) Option {
	return func(c *config) {
		if n >= 1 {
			c.wordsPerMinute = n
		}
	}
}

// WithImageSize supplies the width and height of an image when its source has no
// size attribute. src is the image's sanitized destination. Return ok false to
// leave the attributes out.
func WithImageSize(fn func(src string) (width, height int, ok bool)) Option {
	return func(c *config) {
		c.imageSize = fn
	}
}

// Render converts Markdown source to sanitized HTML and document metadata.
//
// Supported syntax:
//
// Blocks: ATX headings (# to ######, closing hashes optional) and setext
// headings (text over === or ---); paragraphs; block quotes, including lazy
// continuation lines; bullet lists (-, * or +) and ordered lists (1. or 1)),
// tight or loose; fenced code blocks with ``` or ~~~ and an info string whose
// first word becomes a language-WORD class when it uses only letters, digits,
// "_", "+", "#" or "-"; indented code blocks; thematic breaks (---, ***, ___);
// GFM tables with alignment rows.
//
// Inline: backslash escapes; character references such as &amp; and &#35;;
// code spans; *emphasis*, _emphasis_, **strong** and __strong__, using the
// CommonMark flanking rules; ~strikethrough~ and ~~strikethrough~~ (an opening and a closing run of the same length); inline
// links [text](destination "title") and images ![alt](src "title"), with an
// optional {width=N height=N} after an image; autolinks such as
// <https://example.com>; hard breaks (two spaces or a backslash at a line end)
// and soft breaks.
//
// Not supported, and kept as literal text: raw HTML, both block and inline (it
// is escaped and shown as written); reference-style links and link reference
// definitions; email autolinks; bare URLs without angle brackets; task list
// boxes; footnotes; HTML entities outside the named set of the html package.
//
// Links are checked with sanitize.URL. A destination that fails, such as
// javascript:, is dropped, and its text is kept. External http and https links
// get target="_blank" and rel="noopener noreferrer". Headings get an id from
// their ASCII text (non-ASCII letters are dropped), made unique with -2, -3 and so
// on, and an anchor link to themselves unless the heading holds a link.
//
// Images get loading="lazy" and decoding="async". The output is passed through
// sanitize.HTML with sanitize.ProsePolicy, so the attributes and classes above
// survive and everything else is checked. Source larger than 4 MiB returns
// ErrTooLarge.
func Render(src []byte, opts ...Option) (sanitize.SafeHTML, Meta, error) {
	if len(src) > maxSourceBytes {
		return sanitize.SafeHTML{}, Meta{}, ErrTooLarge
	}
	cfg := config{excerptRunes: 160, wordsPerMinute: 200}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	lines := normalizeLines(string(src))
	blocks := parseBlocks(lines, 0)
	r := &renderer{cfg: cfg, used: make(map[string]bool), nextSuffix: make(map[string]int)}
	r.renderBlocks(blocks, false)
	meta := r.meta()
	return sanitize.HTML(r.sb.String(), sanitize.ProsePolicy()), meta, nil
}

// normalizeLines splits the source into lines, converting CRLF and CR to LF,
// replacing NUL with U+FFFD and expanding tabs.
func normalizeLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "\uFFFD")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = expandTabs(l)
	}
	return lines
}
