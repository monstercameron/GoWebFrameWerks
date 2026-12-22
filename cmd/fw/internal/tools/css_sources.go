package tools

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// CSS source names, in the order their rows are printed. Every byte of the
// served CSS lands in exactly one of them, so the rows sum to the total.
const (
	CSSSourceTokens    = "tokens"
	CSSSourceWidgets   = "widgets"
	CSSSourceAppGlobal = "appGlobals"
	CSSSourceOther     = "other"
)

// cssSourceOrder is the print order of the rows.
var cssSourceOrder = []string{CSSSourceTokens, CSSSourceWidgets, CSSSourceAppGlobal, CSSSourceOther}

// cssSourceLabels says in words what each row counts.
var cssSourceLabels = map[string]string{
	CSSSourceTokens:    "tokens (custom-property rules and the fw-tokens layer)",
	CSSSourceWidgets:   "widgets (css.Style classes, fw-<hash>)",
	CSSSourceAppGlobal: "app globals (css.Reset, css.Global, font-face, keyframes, @import)",
	CSSSourceOther:     "other (layer statements, layer wrappers, anything unrecognised)",
}

// cssWidgetClass matches the class css.Style gives every style rule: "fw-" and
// 16 hex digits of a hash of the rule. A selector with one of these belongs to
// a widget. Element and attribute selectors written by the app do not match.
var cssWidgetClass = regexp.MustCompile(`\.fw-[0-9a-f]{16}`)

var (
	cssStyleBlock = regexp.MustCompile(`(?is)<style\b[^>]*>(.*?)</style\s*>`)
	cssLinkTag    = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	cssRelAttr    = regexp.MustCompile(`(?i)\brel\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	cssHrefAttr   = regexp.MustCompile(`(?i)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

// cssPageTimeout bounds each fetch when the page is a URL.
const cssPageTimeout = 15 * time.Second

// cssMaxBytes bounds one page or sheet, so a hostile server cannot exhaust memory.
const cssMaxBytes = 16 << 20

// CSSSourceRow is the raw and gzip size of one CSS source.
type CSSSourceRow struct {
	Source    string  `json:"source"`
	Label     string  `json:"label"`
	RawBytes  int64   `json:"rawBytes"`
	GzipBytes int64   `json:"gzipBytes"`
	SharePct  float64 `json:"sharePct"`
}

// CSSFileRow is one served stylesheet: the inline <style> blocks of the page, or
// an external sheet the page links.
type CSSFileRow struct {
	Name      string `json:"name"`
	Role      string `json:"role"`
	RawBytes  int64  `json:"rawBytes"`
	GzipBytes int64  `json:"gzipBytes"`
}

// CSSSourceReport is the CSS a page serves, split by source. Rows sum to
// TotalRawBytes. TotalGzipBytes is the sum of each served file's gzip size; the
// row gzip sizes are measured per source and do not add to it exactly.
type CSSSourceReport struct {
	Page           string         `json:"page,omitempty"`
	Rows           []CSSSourceRow `json:"rows,omitempty"`
	Files          []CSSFileRow   `json:"files,omitempty"`
	TotalRawBytes  int64          `json:"totalRawBytes"`
	TotalGzipBytes int64          `json:"totalGzipBytes"`
	// Complete is false when a linked sheet could not be read, so the total is
	// short of the CSS the page serves. Rows are then not shown.
	Complete bool     `json:"complete"`
	Notes    []string `json:"notes,omitempty"`
}

// cssAttr accumulates the bytes of each source and their text, for gzip.
type cssAttr struct {
	raw  map[string]int64
	text map[string]*bytes.Buffer
}

func newCSSAttr() *cssAttr {
	a := &cssAttr{raw: map[string]int64{}, text: map[string]*bytes.Buffer{}}
	for _, s := range cssSourceOrder {
		a.text[s] = &bytes.Buffer{}
	}
	return a
}

func (a *cssAttr) add(source, s string) {
	if s == "" {
		return
	}
	a.raw[source] += int64(len(s))
	a.text[source].WriteString(s)
}

// ClassifyCSS splits one stylesheet's bytes by source. The returned map holds a
// count for every source, and the counts add up to len(css) exactly.
func ClassifyCSS(css string) map[string]int64 {
	a := newCSSAttr()
	cssWalk(a, css, 0, len(css), "")
	out := make(map[string]int64, len(cssSourceOrder))
	for _, s := range cssSourceOrder {
		out[s] = a.raw[s]
	}
	return out
}

// cssWalk attributes every byte of s[from:to] once. layer is the @layer the
// range sits in, or "" at the top level.
func cssWalk(a *cssAttr, s string, from, to int, layer string) {
	i := from
	for i < to {
		j := cssScanTo(s, i, to, "{;")
		if j == to {
			a.add(CSSSourceOther, s[i:to])
			return
		}
		prelude := strings.TrimSpace(s[i:j])
		if s[j] == ';' {
			if strings.HasPrefix(prelude, "@import") {
				a.add(CSSSourceAppGlobal, s[i:j+1])
			} else {
				a.add(CSSSourceOther, s[i:j+1])
			}
			i = j + 1
			continue
		}
		close := cssMatchClose(s, j, to)
		if close < 0 {
			a.add(CSSSourceOther, s[i:to])
			return
		}
		switch {
		case strings.HasPrefix(prelude, "@layer"):
			// Why: a layer wrapper is framework structure, so its brackets count as
			// other, and the rules inside it are classified by their own layer.
			a.add(CSSSourceOther, s[i:j+1])
			a.add(CSSSourceOther, s[close:close+1])
			name := strings.TrimSpace(strings.TrimPrefix(prelude, "@layer"))
			cssWalk(a, s, j+1, close, name)
		case strings.HasPrefix(prelude, "@media"), strings.HasPrefix(prelude, "@supports"),
			strings.HasPrefix(prelude, "@container"), strings.HasPrefix(prelude, "@scope"):
			a.add(CSSSourceOther, s[i:j+1])
			a.add(CSSSourceOther, s[close:close+1])
			cssWalk(a, s, j+1, close, layer)
		case strings.HasPrefix(prelude, "@"):
			source := CSSSourceAppGlobal
			if layer == "fw-tokens" {
				source = CSSSourceTokens
			}
			a.add(source, s[i:close+1])
		default:
			a.add(cssRuleSource(prelude, s[j+1:close], layer), s[i:close+1])
		}
		i = close + 1
	}
}

// cssRuleSource says which source a style rule belongs to.
func cssRuleSource(selector, body, layer string) string {
	if layer == "fw-tokens" || cssOnlyCustomProps(body) {
		return CSSSourceTokens
	}
	if cssWidgetClass.MatchString(selector) {
		return CSSSourceWidgets
	}
	return CSSSourceAppGlobal
}

// cssOnlyCustomProps reports whether a declaration block holds only custom
// properties (--name: value), as :root and the SSR initial-value rules do.
func cssOnlyCustomProps(body string) bool {
	n := 0
	for _, decl := range strings.Split(body, ";") {
		decl = strings.TrimSpace(decl)
		if decl == "" {
			continue
		}
		if !strings.HasPrefix(decl, "--") {
			return false
		}
		n++
	}
	return n > 0
}

// cssScanTo returns the index of the first byte in stops that is outside a
// string and a comment, or to when there is none.
func cssScanTo(s string, i, to int, stops string) int {
	for i < to {
		c := s[i]
		switch {
		case c == '/' && i+1 < to && s[i+1] == '*':
			end := strings.Index(s[i+2:to], "*/")
			if end < 0 {
				return to
			}
			i += 2 + end + 2
			continue
		case c == '"' || c == '\'':
			i = cssSkipString(s, i, to)
			continue
		case strings.IndexByte(stops, c) >= 0:
			return i
		}
		i++
	}
	return to
}

// cssMatchClose returns the index of the '}' that closes the '{' at open, or -1.
func cssMatchClose(s string, open, to int) int {
	depth := 0
	for i := open; i < to; {
		c := s[i]
		switch {
		case c == '/' && i+1 < to && s[i+1] == '*':
			end := strings.Index(s[i+2:to], "*/")
			if end < 0 {
				return -1
			}
			i += 2 + end + 2
			continue
		case c == '"' || c == '\'':
			i = cssSkipString(s, i, to)
			continue
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// cssSkipString returns the index just past the string that starts at i.
func cssSkipString(s string, i, to int) int {
	quote := s[i]
	for j := i + 1; j < to; {
		switch s[j] {
		case '\\':
			j += 2
		case quote:
			return j + 1
		default:
			j++
		}
	}
	return to
}

// MeasureCSSPage measures the CSS a page serves. page is an exported or built
// directory (its index.html is read), an HTML file, or the URL of a running app.
// The inline <style> blocks and every linked stylesheet are counted. An empty
// page reports what to pass and no rows, so nothing is printed as measured.
func MeasureCSSPage(ctx context.Context, page string) CSSSourceReport {
	rep := CSSSourceReport{Page: page, Complete: true}
	page = strings.TrimSpace(page)
	if page == "" {
		rep.Complete = false
		rep.Notes = []string{"CSS by source not measured: no page given; pass --page <dist directory, index.html, or the URL of a running app>"}
		return rep
	}
	var (
		html     string
		files    []CSSFileRow
		texts    []string
		fetchErr error
	)
	if strings.HasPrefix(page, "http://") || strings.HasPrefix(page, "https://") {
		html, fetchErr = cssFetchPage(ctx, page)
		if fetchErr != nil {
			rep.Complete = false
			rep.Notes = []string{fmt.Sprintf("CSS by source not measured: %v", fetchErr)}
			return rep
		}
		base, _ := url.Parse(page)
		for _, m := range cssLinkTag.FindAllString(html, -1) {
			href, ok := cssStylesheetHref(m)
			if !ok {
				continue
			}
			ref, err := base.Parse(href)
			if err != nil {
				rep.Complete = false
				rep.Notes = append(rep.Notes, fmt.Sprintf("linked sheet %q is not a URL: %v", href, err))
				continue
			}
			body, err := cssFetch(ctx, ref.String())
			if err != nil {
				rep.Complete = false
				rep.Notes = append(rep.Notes, fmt.Sprintf("linked sheet %s not read: %v; its CSS is not in the total", ref.String(), err))
				continue
			}
			texts = append(texts, body)
			files = append(files, CSSFileRow{Name: ref.String(), Role: "external"})
		}
	} else {
		dir, pagePath := page, filepath.Join(page, "index.html")
		if fi, err := os.Stat(page); err == nil && !fi.IsDir() {
			dir, pagePath = filepath.Dir(page), page
		}
		raw, err := os.ReadFile(pagePath)
		if err != nil {
			rep.Complete = false
			rep.Notes = []string{fmt.Sprintf("CSS by source not measured: read %s: %v; pass a directory with index.html, an HTML file, or a URL", pagePath, err)}
			return rep
		}
		html = string(raw)
		for _, m := range cssLinkTag.FindAllString(html, -1) {
			href, ok := cssStylesheetHref(m)
			if !ok {
				continue
			}
			clean := cssLocalPath(href)
			if clean == "" {
				rep.Complete = false
				rep.Notes = append(rep.Notes, fmt.Sprintf("linked sheet %q is outside the page directory; it is not measured", href))
				continue
			}
			body, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(clean)))
			if err != nil {
				rep.Complete = false
				rep.Notes = append(rep.Notes, fmt.Sprintf("linked sheet %q not found in %s; its CSS is not in the total", href, dir))
				continue
			}
			texts = append(texts, string(body))
			files = append(files, CSSFileRow{Name: clean, Role: "external"})
		}
	}

	// Inline blocks come first, then the external sheets, in document order.
	var inline []string
	for _, m := range cssStyleBlock.FindAllStringSubmatch(html, -1) {
		inline = append(inline, m[1])
	}
	all := make([]CSSFileRow, 0, len(inline)+len(files))
	allText := make([]string, 0, len(inline)+len(texts))
	for i, t := range inline {
		all = append(all, CSSFileRow{Name: fmt.Sprintf("inline <style> %d", i+1), Role: "inline"})
		allText = append(allText, t)
	}
	for i := range files {
		all = append(all, files[i])
		allText = append(allText, texts[i])
	}
	rep.Files = all
	if len(allText) == 0 {
		rep.Complete = false
		rep.Notes = append(rep.Notes, "the page has no inline <style> and no stylesheet link: no CSS was served by it")
		return rep
	}

	a := newCSSAttr()
	for i, t := range allText {
		rep.Files[i].RawBytes = int64(len(t))
		rep.Files[i].GzipBytes = cssGzipLen(t)
		rep.TotalRawBytes += int64(len(t))
		rep.TotalGzipBytes += rep.Files[i].GzipBytes
		cssWalk(a, t, 0, len(t), "")
	}
	var rowSum int64
	for _, s := range cssSourceOrder {
		raw := a.raw[s]
		rowSum += raw
		rep.Rows = append(rep.Rows, CSSSourceRow{
			Source:    s,
			Label:     cssSourceLabels[s],
			RawBytes:  raw,
			GzipBytes: cssGzipLen(a.text[s].String()),
		})
	}
	for i := range rep.Rows {
		if rep.TotalRawBytes > 0 {
			rep.Rows[i].SharePct = float64(rep.Rows[i].RawBytes) * 100 / float64(rep.TotalRawBytes)
		}
	}
	if rowSum != rep.TotalRawBytes {
		// Unreachable by construction; kept so a broken classifier cannot pass silently.
		rep.Complete = false
		rep.Notes = append(rep.Notes, fmt.Sprintf("internal: CSS rows sum to %d but the page serves %d bytes", rowSum, rep.TotalRawBytes))
	}
	return rep
}

// cssStylesheetHref returns the href of a <link> that is a stylesheet.
func cssStylesheetHref(tag string) (string, bool) {
	rel := cssRelAttr.FindStringSubmatch(tag)
	if rel == nil || !strings.Contains(strings.ToLower(firstNonEmpty(rel[1:]...)), "stylesheet") {
		return "", false
	}
	href := cssHrefAttr.FindStringSubmatch(tag)
	if href == nil {
		return "", false
	}
	return firstNonEmpty(href[1:]...), true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// cssLocalPath turns an href of a local page into a path under the page
// directory. It returns "" when the href leaves that directory.
func cssLocalPath(href string) string {
	if i := strings.IndexAny(href, "?#"); i >= 0 {
		href = href[:i]
	}
	href = strings.TrimPrefix(href, "./")
	href = strings.TrimPrefix(href, "/")
	if href == "" {
		return ""
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(href)))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || filepath.IsAbs(clean) {
		return ""
	}
	return clean
}

func cssFetchPage(ctx context.Context, rawURL string) (string, error) {
	body, err := cssFetch(ctx, rawURL)
	if err != nil {
		return "", fmt.Errorf("fetch page %s: %w", rawURL, err)
	}
	return body, nil
}

// cssFetch GETs one URL and returns its body, bounded by cssMaxBytes.
func cssFetch(ctx context.Context, rawURL string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, cssPageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, cssMaxBytes+1))
	if err != nil {
		return "", err
	}
	if len(body) > cssMaxBytes {
		return "", fmt.Errorf("larger than %d bytes", cssMaxBytes)
	}
	return string(body), nil
}

// cssGzipLen is the gzip size of s at the level the dev server uses for sheets.
func cssGzipLen(s string) int64 {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return 0
	}
	_, _ = zw.Write([]byte(s))
	_ = zw.Close()
	return int64(buf.Len())
}
