//go:build !js || !wasm

package app

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func TestIsStaticSubtree(t *testing.T) {
	staticStyle := css.Style(css.Padding(css.Px(4)))
	sig := rx.New("ok")
	flag := rx.New(true)

	staticTree := h.Thead(
		h.Tr(
			h.Th(staticStyle, h.T("ID")),
			h.Th(staticStyle, h.T("Name")),
			h.Th(h.Span(h.Attr("class", "badge"), h.T("Score"))),
		),
	)
	if !isStaticSubtree(staticTree, 0) {
		t.Fatal("expected static thead tree to classify as static")
	}

	if !isStaticSubtree(h.Fragment(h.Div(h.T("a")), h.Span(h.T("b"))), 0) {
		t.Fatal("expected static fragment to classify as static")
	}
	if !isStaticSubtree(h.Div(h.RawHTML(sanitize.TrustedHTML("<b>raw</b>"))), 0) {
		t.Fatal("expected element wrapping RawHTML to classify as static")
	}

	// Depth > 16 must conservatively return false to guarantee O(N).
	deep := h.Node(h.Span(h.T("leaf")))
	for i := 0; i < 20; i++ {
		deep = h.Div(deep)
	}
	if isStaticSubtree(deep, 0) {
		t.Fatal("expected tree deeper than 16 to return false conservatively")
	}

	dynamicCases := []struct {
		name string
		node view.Node
	}{
		{"BindText", h.Div(h.BindText(sig.Get))},
		{"BindInt", h.Div(h.BindInt(func(_ *rx.Track) int { return 1 }))},
		{"BindAttr", h.Div(h.BindAttr("data-x", sig.Get))},
		{"BindBool", h.Div(view.DynamicBoolAttr{Name: "disabled"})},
		{"Click", h.Button(h.Click(func() {}))},
		{"CSSWhen", h.Div(css.When(flag.Get, css.Color("#000")))},
		{"HeadDirective", h.Main(head.Title("Hello"), h.H1(h.T("Hi")))},
		{"FragmentHead", h.Fragment(head.Title("Hello"), h.Div(h.T("Hi")))},
		{"Cond", h.Div(h.If(flag.Get, func(context.Context) h.Node { return h.T("yes") }))},
		{"For", h.Ul(h.For(rx.NewKeyedList([]string{"a"}, func(s string) string { return s }), func(_ context.Context, _ rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Li(h.T("row"))
		}))},
		{"OnMount", h.Div(h.OnMount(func(context.Context, *h.ElRef) {}))},
	}
	for _, tc := range dynamicCases {
		if isStaticSubtree(tc.node, 0) {
			t.Errorf("%s: expected isStaticSubtree == false", tc.name)
		}
	}
}

func TestHydrateHTMLScannerPrimitives(t *testing.T) {
	// matchOpenTag + attrSpanHasDataFWParts
	html := `<tr title='data-fw="5:K:1.0"' data-row-id="1" data-label="a>b" data-fw="5:K:1.0"><td>ok</td></tr>`
	aStart, aEnd, after, ok := matchOpenTag(html, 0, len(html), "TR")
	if !ok {
		t.Fatal("expected matchOpenTag to match <tr ...> case-insensitively")
	}
	if html[after:] != "<td>ok</td></tr>" {
		t.Fatalf("unexpected remainder after open tag: %q", html[after:])
	}
	if !attrSpanHasDataFWParts(html[aStart:aEnd], "5", "1", 0) {
		t.Fatal("expected attrSpanHasDataFWParts to match data-fw=\"5:K:1.0\"")
	}
	if attrSpanHasDataFWParts(html[aStart:aEnd], "5", "1", 1) {
		t.Fatal("did not expect attrSpanHasDataFWParts to match wrong scope index")
	}

	// Spoofed data-fw inside another attribute value must NOT match.
	spoof := `<tr title='data-fw="5:K:1.0"'></tr>`
	sA, sE, _, ok := matchOpenTag(spoof, 0, len(spoof), "tr")
	if !ok {
		t.Fatal("expected matchOpenTag on spoof tag")
	}
	if attrSpanHasDataFWParts(spoof[sA:sE], "5", "1", 0) {
		t.Fatal("spoofed data-fw inside title attribute must not match")
	}

	// skipToClosingTag with nested same-name tags, void tags, comments, and '>' in attr.
	nested := `<div data-x=">"><span>a</span><br><div>inner<!--</div>--></div></div>TAIL`
	_, _, bodyStart, ok := matchOpenTag(nested, 0, len(nested), "div")
	if !ok {
		t.Fatal("expected outer div match")
	}
	afterClose := skipToClosingTag(nested, bodyStart, len(nested), "div")
	if afterClose < 0 || nested[afterClose:] != "TAIL" {
		t.Fatalf("skipToClosingTag got %d (%q), want TAIL", afterClose, nested[max(0, afterClose):])
	}

	// matchScopeComment
	slot := `<!--$5:K:row+1.12-->hello<!--/5:K:row+1.12-->`
	afterOpen, ok := matchScopeComment(slot, 0, len(slot), '$', "5", "row+1", 12)
	if !ok || !strings.HasPrefix(slot[afterOpen:], "hello") {
		t.Fatalf("matchScopeComment open failed: ok=%v rem=%q", ok, slot[afterOpen:])
	}
	closeIdx := afterOpen + len("hello")
	afterEnd, ok := matchScopeComment(slot, closeIdx, len(slot), '/', "5", "row+1", 12)
	if !ok || afterEnd != len(slot) {
		t.Fatalf("matchScopeComment close failed: ok=%v end=%d len=%d", ok, afterEnd, len(slot))
	}
	if _, ok := matchScopeComment(slot, 0, len(slot), '$', "5", "row+1", 13); ok {
		t.Fatal("expected matchScopeComment to reject wrong scope idx")
	}

	// unescapeInnerHTMLText
	if got := unescapeInnerHTMLText("plain-text-123"); got != "plain-text-123" {
		t.Fatalf("plain text mismatch: %q", got)
	}
	if got := unescapeInnerHTMLText("a &amp; b &lt;c&gt; &quot;d&quot; &#39;e&#x27; &nbsp;&#65;"); got != "a & b <c> \"d\" 'e' \u00a0A" {
		t.Fatalf("unescape mismatch: %q", got)
	}

	// intMatchesASCII
	for _, v := range []int{0, 1, -1, 42, 999999, -123456789} {
		s := strconv.Itoa(v)
		if !intMatchesASCII(v, s) {
			t.Errorf("intMatchesASCII(%d, %q) = false", v, s)
		}
		if intMatchesASCII(v+1, s) {
			t.Errorf("intMatchesASCII(%d, %q) = true", v+1, s)
		}
	}
	if intMatchesASCII(0, "") || intMatchesASCII(0, "00") {
		t.Fatal("intMatchesASCII accepted invalid strings")
	}

	// escapeQueryKey parity with net/url.QueryEscape
	keys := []string{"1", "row-42_ok.v~1", "hello world", "a>b&c=d/e?f", "日本語"}
	for _, k := range keys {
		got := escapeQueryKey(k)
		want := url.QueryEscape(k)
		if got != want {
			t.Errorf("escapeQueryKey(%q) = %q, want %q", k, got, want)
		}
	}
}

func TestHydrateHTMLScannerMatchesActualSSRForOutput(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type row struct {
		ID       int
		Key      string
		Name     string
		Category string
		Active   bool
	}
	rows := make([]row, 25)
	for i := range rows {
		id := i + 1
		rows[i] = row{
			ID:       id,
			Key:      "k-" + strconv.Itoa(id),
			Name:     "node & <" + strconv.Itoa(id) + ">",
			Category: "cat",
			Active:   i%2 == 0,
		}
	}
	list := rx.NewKeyedList(rows, func(r row) string { return r.Key })
	cellStyle := css.Style(css.Padding(css.Px(4)))
	activeDecl := css.Color("#047857")

	tbodyNode := h.Tbody(
		h.For(list, func(_ context.Context, item rx.Read[row], _ rx.Read[int]) h.Node {
			r := item.Peek()
			return h.Tr(
				h.Attr("data-row-id", r.Key),
				h.BindAttr("data-name", func(tr *rx.Track) string { return item.Get(tr).Name }),
				css.When(func(tr *rx.Track) bool { return item.Get(tr).Active }, activeDecl),
				h.Td(cellStyle, h.BindInt(func(tr *rx.Track) int { return item.Get(tr).ID })),
				h.Td(cellStyle, h.BindText(func(tr *rx.Track) string { return item.Get(tr).Name })),
				h.Td(cellStyle, h.T(r.Category)),
			)
		}),
	)

	ssrHTML := RenderNodeSSR(ctx, tbodyNode, nil, nil, nil)
	if !strings.HasPrefix(ssrHTML, "<tbody><!--$0-->") || !strings.HasSuffix(ssrHTML, "<!--/0--></tbody>") {
		t.Fatalf("unexpected SSR HTML wrapper: %.80s ... %.40s", ssrHTML, ssrHTML[max(0, len(ssrHTML)-40):])
	}
	inner := ssrHTML[len("<tbody>") : len(ssrHTML)-len("</tbody>")]
	pos := len("<!--$0-->")
	endPos := len(inner) - len("<!--/0-->")
	for i, r := range rows {
		openRow := "<!--$0:K:" + escapeQueryKey(r.Key) + "-->"
		if !strings.HasPrefix(inner[pos:endPos], openRow) {
			t.Fatalf("row %d: missing open marker %q at %q", i, openRow, inner[pos:min(endPos, pos+40)])
		}
		pos += len(openRow)

		aS, aE, afterTr, ok := matchOpenTag(inner, pos, endPos, "tr")
		if !ok || !attrSpanHasDataFWParts(inner[aS:aE], "0", escapeQueryKey(r.Key), 0) {
			t.Fatalf("row %d: tr open tag or data-fw mismatch", i)
		}
		pos = afterTr

		// td 0: BindInt (scopeIdx 1)
		_, _, pos, ok = matchOpenTag(inner, pos, endPos, "td")
		if !ok {
			t.Fatalf("row %d: td0 open failed", i)
		}
		pos, ok = matchScopeComment(inner, pos, endPos, '$', "0", escapeQueryKey(r.Key), 1)
		if !ok {
			t.Fatalf("row %d: td0 bind open failed", i)
		}
		rel := strings.IndexByte(inner[pos:endPos], '<')
		if rel < 0 || !intMatchesASCII(r.ID, inner[pos:pos+rel]) {
			t.Fatalf("row %d: td0 int value mismatch", i)
		}
		pos, ok = matchScopeComment(inner, pos+rel, endPos, '/', "0", escapeQueryKey(r.Key), 1)
		if !ok {
			t.Fatalf("row %d: td0 bind close failed", i)
		}
		pos, ok = matchCloseTag(inner, pos, endPos, "td")
		if !ok {
			t.Fatalf("row %d: td0 close failed", i)
		}

		// td 1: BindText (scopeIdx 2) with HTML entities
		_, _, pos, ok = matchOpenTag(inner, pos, endPos, "td")
		if !ok {
			t.Fatalf("row %d: td1 open failed", i)
		}
		pos, ok = matchScopeComment(inner, pos, endPos, '$', "0", escapeQueryKey(r.Key), 2)
		if !ok {
			t.Fatalf("row %d: td1 bind open failed", i)
		}
		rel = strings.IndexByte(inner[pos:endPos], '<')
		if rel < 0 || unescapeInnerHTMLText(inner[pos:pos+rel]) != r.Name {
			t.Fatalf("row %d: td1 text mismatch: got %q want %q", i, unescapeInnerHTMLText(inner[pos:pos+rel]), r.Name)
		}
		pos, ok = matchScopeComment(inner, pos+rel, endPos, '/', "0", escapeQueryKey(r.Key), 2)
		if !ok {
			t.Fatalf("row %d: td1 bind close failed", i)
		}
		pos, ok = matchCloseTag(inner, pos, endPos, "td")
		if !ok {
			t.Fatalf("row %d: td1 close failed", i)
		}

		// td 2: static cell skipped via skipToClosingTag
		_, _, pos, ok = matchOpenTag(inner, pos, endPos, "td")
		if !ok {
			t.Fatalf("row %d: td2 open failed", i)
		}
		pos = skipToClosingTag(inner, pos, endPos, "td")
		if pos < 0 {
			t.Fatalf("row %d: td2 skip failed", i)
		}

		pos, ok = matchCloseTag(inner, pos, endPos, "tr")
		if !ok {
			t.Fatalf("row %d: tr close failed", i)
		}
		const rowClose = "<!--/0:K-->"
		if !strings.HasPrefix(inner[pos:endPos], rowClose) {
			t.Fatalf("row %d: missing row close marker", i)
		}
		pos += len(rowClose)
	}
	if pos != endPos {
		t.Fatalf("did not consume full tbody innerHTML: pos=%d endPos=%d", pos, endPos)
	}
}

func TestHydrateScannerZeroAllocs(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	attrSpan := ` class="fw-abc" data-row-id="42" data-status="active" data-fw="5:K:42.0"`
	if allocs := testing.AllocsPerRun(100, func() {
		if !attrSpanHasDataFWParts(attrSpan, "5", "42", 0) {
			t.Fatal("expected match")
		}
	}); allocs != 0 {
		t.Fatalf("attrSpanHasDataFWParts allocated %.1f times, want 0", allocs)
	}

	comment := `<!--$5:K:42.3-->hello<!--/5:K:42.3-->`
	if allocs := testing.AllocsPerRun(100, func() {
		if _, ok := matchScopeComment(comment, 0, len(comment), '$', "5", "42", 3); !ok {
			t.Fatal("expected match")
		}
	}); allocs != 0 {
		t.Fatalf("matchScopeComment allocated %.1f times, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		if !intMatchesASCII(12345, "12345") {
			t.Fatal("expected match")
		}
	}); allocs != 0 {
		t.Fatalf("intMatchesASCII allocated %.1f times, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		if escapeQueryKey("row-42") != "row-42" {
			t.Fatal("expected identity")
		}
	}); allocs != 0 {
		t.Fatalf("escapeQueryKey fast path allocated %.1f times, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		if unescapeInnerHTMLText("platform-node-42") != "platform-node-42" {
			t.Fatal("expected identity")
		}
	}); allocs != 0 {
		t.Fatalf("unescapeInnerHTMLText fast path allocated %.1f times, want 0", allocs)
	}

	prefix := string(appendScopePrefix(nil, "5", "42"))
	if allocs := testing.AllocsPerRun(100, func() {
		if !attrSpanHasDataFWPrefix(attrSpan, prefix, 0) {
			t.Fatal("expected prefix match")
		}
		if _, ok := matchScopeCommentPrefix(comment, 0, len(comment), '$', prefix, 3); !ok {
			t.Fatal("expected prefix comment match")
		}
	}); allocs != 0 {
		t.Fatalf("prefix scanner helpers allocated %.1f times, want 0", allocs)
	}

	for _, tag := range []string{"br", "BR", "input", "INPUT", "source", "SoUrCe"} {
		if !isVoidHTMLTag(tag) {
			t.Fatalf("isVoidHTMLTag(%q) = false, want true", tag)
		}
	}
	if isVoidHTMLTag("div") || isVoidHTMLTag("DIV") {
		t.Fatal("isVoidHTMLTag matched non-void tag")
	}
	for _, attr := range []string{"href", "HREF", "src", "SRC", "xlink:href", "FormAction"} {
		if !isURLAttrFast(attr) {
			t.Fatalf("isURLAttrFast(%q) = false, want true", attr)
		}
	}
	if isURLAttrFast("data-status") || isURLAttrFast("CLASS") {
		t.Fatal("isURLAttrFast matched non-URL attr")
	}
}

func BenchmarkHydrateScannerPrefix1000(b *testing.B) {
	prefixBuf := make([]byte, 0, 32)
	attrSpan := ` class="fw-abc" data-row-id="42" data-status="active" data-fw="0:K:42.0"`
	commentOpen := `<!--$0:K:42.1-->42<!--/0:K:42.1-->`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for r := 0; r < 1000; r++ {
			prefixBuf = appendScopePrefix(prefixBuf, "0", "42")
			prefix := string(prefixBuf)
			if !attrSpanHasDataFWPrefix(attrSpan, prefix, 0) {
				b.Fatal("attr mismatch")
			}
			pos, ok := matchScopeCommentPrefix(commentOpen, 0, len(commentOpen), '$', prefix, 1)
			if !ok {
				b.Fatal("open mismatch")
			}
			rel := strings.IndexByte(commentOpen[pos:], '<')
			if rel < 0 || !intMatchesASCII(42, commentOpen[pos:pos+rel]) {
				b.Fatal("int mismatch")
			}
			if _, ok := matchScopeCommentPrefix(commentOpen, pos+rel, len(commentOpen), '/', prefix, 1); !ok {
				b.Fatal("close mismatch")
			}
		}
	}
}
