//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	stdhtml "html"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var owaspXSSPayloads = []string{
	`javascript:alert(1)`,
	"java\tscript:alert(1)",
	"java\nscript:alert(1)",
	"java\rscript:alert(1)",
	"  \x01javascript:alert(1)",
	`JaVaScRiPt:alert(1)`,
	`&#106;avascript:alert(1)`,
	`&#x6a;avascript:alert(1)`,
	`&#106;avascript&#58;alert(1)`,
	`data:text/html,<script>alert(1)</script>`,
	`data:image/svg+xml,<svg onload=alert(1)>`,
	`vbscript:msgbox(1)`,
	`</script><img src=x onerror=alert(1)>`,
	`"><svg/onload=alert(1)>`,
	`'><script>alert(1)</script>`,
	`expression(alert(1))`,
	`url(javascript:alert(1))`,
	`image-set(url("javascript:alert(1)") 1x)`,
	`</style><script>alert(1)</script>`,
	`red;background:url(javascript:alert(1))`,
	`red}body{background:url(javascript:alert(1))`,
	"\u2028\u2029</script><script>alert(1)</script>",
	`</textarea><script>alert(1)</script>`,
	`<!-- <script>alert(1)</script> -->`,
	`x" style="background:url(javascript:alert(1))" onerror="alert(1)`,
}

func TestXSSSinksClosedByConstruction(t *testing.T) {
	ctx := context.Background()

	t.Run("RenderNodeSSR_and_FastElementHTML", func(t *testing.T) {
		for _, payload := range owaspXSSPayloads {
			// 1. Standard safe h.* builders -> app.RenderNodeSSR
			node := h.Div(
				h.Attr("title", payload),
				h.Data("x", payload),
				h.Aria("label", payload),
				h.A(h.Href(payload), h.T(payload)),
				h.Img(h.Src(payload), h.Srcset(payload)),
				h.Img(h.Srcset("https://cdn.example/ok.png 1x, "+payload+" 2x")),
				h.Form(
					h.Action(payload),
					h.Button(h.FormAction(payload), h.T(payload)),
				),
				h.Elem("video", h.Poster(payload)),
				h.Blockquote(h.Cite(payload), h.T(payload)),
				h.Elem("custom-card",
					h.Attr("href", payload),
					h.Attr("src", payload),
					h.Attr("action", payload),
					h.Attr("formaction", payload),
					h.Attr("poster", payload),
					h.Attr("cite", payload),
					h.Attr("srcset", payload),
					h.T(payload),
				),
				h.Textarea(h.T(payload)),
			)

			sink := css.NewSink()
			hc := head.NewCollector()
			ssrHTML := RenderNodeSSR(ctx, node, sink, hc, nil)
			assertXSSHTMLSinkClosed(t, "RenderNodeSSR", payload, ssrHTML)

			// 2. serializeFastElementHTML on the same view.ElementNode tree
			if el, ok := node.(*view.ElementNode); ok {
				fastHTML := serializeFastElementHTML(el)
				assertXSSHTMLSinkClosed(t, "serializeFastElementHTML", payload, fastHTML)
			}

			// 3. Direct unvalidated view.ElementNode passed to serializeFastElementHTML
			rawEl := &view.ElementNode{
				Tag: "div",
				Items: []view.Item{
					view.Attr{Name: "href", Value: payload, Set: true},
					view.Attr{Name: "src", Value: payload, Set: true},
					view.Attr{Name: "action", Value: payload, Set: true},
					view.Attr{Name: "formaction", Value: payload, Set: true},
					view.Attr{Name: "poster", Value: payload, Set: true},
					view.Attr{Name: "cite", Value: payload, Set: true},
					view.Attr{Name: "srcset", Value: "ok.png 1x, " + payload + " 2x", Set: true},
					view.Attr{Name: "data-x", Value: payload, Set: true},
					view.Attr{Name: "onerror", Value: payload, Set: true},
					view.Attr{Name: "onload", Value: payload, Set: true},
					view.Attr{Name: "style", Value: payload, Set: true},
					view.Attr{Name: "srcdoc", Value: payload, Set: true},
					view.TextNode{Content: payload},
				},
			}
			fastRaw := serializeFastElementHTML(rawEl)
			assertXSSHTMLSinkClosed(t, "serializeFastElementHTML(raw)", payload, fastRaw)
		}
	})

	t.Run("BlockedTagsAndAttrsRejected", func(t *testing.T) {
		blockedTags := []string{
			"script", "SCRIPT", "style", "iframe", "object", "embed",
			"base", "meta", "applet", "frame", "frameset",
			"div><script>", "div onclick=alert(1)", "",
		}
		blockedAttrs := []string{
			"onclick", "onerror", "onload", "OnMouseOver", "style", "STYLE",
			"srcdoc", "SRCDOC", `id="x" onclick="1"`, "a>b",
		}
		if !xssBlockedSinksPanic {
			assertBlockedSinksDroppedInProduction(t, blockedTags, blockedAttrs, []string{`x" onclick="1`, `a>b`, ""})
			return
		}
		for _, tag := range blockedTags {
			panicked := callPanics(func() {
				_ = h.Elem(tag, h.T("x"))
			})
			if !panicked {
				t.Errorf("h.Elem(%q) did not panic in dev build", tag)
			}
		}
		for _, attr := range blockedAttrs {
			panicked := callPanics(func() {
				_ = h.Attr(attr, "alert(1)")
			})
			if !panicked {
				t.Errorf("h.Attr(%q) did not panic in dev build", attr)
			}
		}

		for _, badKey := range []string{`x" onclick="1`, `a>b`, ""} {
			if !callPanics(func() { _ = h.Data(badKey, "v") }) {
				t.Errorf("h.Data(%q) did not panic in dev build", badKey)
			}
			if !callPanics(func() { _ = h.Aria(badKey, "v") }) {
				t.Errorf("h.Aria(%q) did not panic in dev build", badKey)
			}
		}
	})

	t.Run("EscapeBootJSON", func(t *testing.T) {
		for _, payload := range owaspXSSPayloads {
			// Raw payload bytes
			escRaw := EscapeBootJSON([]byte(payload))
			assertScriptContextClosed(t, "EscapeBootJSON(raw)", payload, escRaw)

			// JSON-marshaled payload bytes
			marshaled, err := json.Marshal(map[string]string{"payload": payload})
			if err != nil {
				t.Fatalf("json.Marshal(%q): %v", payload, err)
			}
			escJSON := EscapeBootJSON(marshaled)
			assertScriptContextClosed(t, "EscapeBootJSON(json)", payload, escJSON)
		}
	})

	t.Run("CSSStyle_BindProp_FontFace", func(t *testing.T) {
		mustRejectCSS := []string{
			`expression(alert(1))`,
			`url(javascript:alert(1))`,
			`image-set(url("javascript:alert(1)") 1x)`,
			`</style><script>alert(1)</script>`,
			`red;background:url(javascript:alert(1))`,
			`red}body{background:url(javascript:alert(1))`,
			`red\00003bcolor:blue`,
			`"unbalanced`,
		}
		for _, payload := range mustRejectCSS {
			if !callPanics(func() { _ = css.Style(css.RawDecl("color", payload)) }) {
				t.Errorf("css.Style(css.RawDecl) accepted dangerous CSS payload %q", payload)
			}
			if !callPanics(func() {
				sink := css.NewSink()
				node := h.Div(css.BindProp("--x", func(*rx.Track) string { return payload }))
				_ = RenderNodeSSR(ctx, node, sink, head.NewCollector(), nil)
			}) {
				t.Errorf("css.BindProp accepted dangerous CSS payload %q", payload)
			}
		}

		// Malicious custom property names must always be rejected.
		for _, badVar := range []string{"--x;color:red", "--x}", "color", "--x</style>"} {
			if !callPanics(func() { _ = css.BindProp(badVar, func(*rx.Track) string { return "red" }) }) {
				t.Errorf("css.BindProp(%q) accepted invalid var name", badVar)
			}
		}

		// Any payload accepted by css.Style / css.BindProp must render safely inside <style>.
		for _, payload := range owaspXSSPayloads {
			sink := css.NewSink()
			if !callPanics(func() {
				s := css.Style(css.RawDecl("color", payload))
				_ = RenderNodeSSR(ctx, h.Div(s), sink, head.NewCollector(), nil)
			}) {
				assertCSSSinkClosed(t, "css.Style", payload, sink.Render())
			}

			sink2 := css.NewSink()
			if !callPanics(func() {
				node := h.Div(css.BindProp("--user-val", func(*rx.Track) string { return payload }))
				_ = RenderNodeSSR(ctx, node, sink2, head.NewCollector(), nil)
			}) {
				assertCSSSinkClosed(t, "css.BindProp", payload, sink2.Render())
			}

			// FontFace must reject unsafe src schemes and breakout payloads.
			var ffOut string
			if !callPanics(func() {
				gr := css.FontFace(css.FontFaceDef{
					Family: "TestFont",
					Src:    payload,
				})
				ffOut = css.RenderGlobalCSS([]css.GlobalRule{gr})
			}) {
				assertCSSSinkClosed(t, "css.FontFace(src)", payload, ffOut)
				low := strings.ToLower(stripControlsAndSpaces(ffOut))
				if strings.Contains(low, "javascript:") || strings.Contains(low, "vbscript:") || strings.Contains(low, "data:text/html") {
					t.Fatalf("css.FontFace leaked unsafe scheme for %q: %q", payload, ffOut)
				}
			}

			var ffFamOut string
			if !callPanics(func() {
				gr := css.FontFace(css.FontFaceDef{
					Family: payload,
					Src:    `url("/fonts/inter.woff2") format("woff2")`,
				})
				ffFamOut = css.RenderGlobalCSS([]css.GlobalRule{gr})
			}) {
				assertCSSSinkClosed(t, "css.FontFace(family)", payload, ffFamOut)
			}
		}
	})

	t.Run("Head_JSONLD_Title_Meta", func(t *testing.T) {
		for _, payload := range owaspXSSPayloads {
			hc := head.NewCollector()
			node := h.Div(
				head.Title(payload),
				head.Meta(payload, payload),
				head.Property(payload, payload),
				head.Canonical(payload),
				head.JSONLD(payload),
			)
			_ = RenderNodeSSR(ctx, node, css.NewSink(), hc, nil)
			headHTML := hc.RenderHTML()

			// Extract and validate JSON-LD script body separately.
			const ldOpen = `<script type="application/ld+json" data-fw-head>`
			const ldClose = `</script>`
			ldIdx := strings.Index(headHTML, ldOpen)
			if ldIdx < 0 {
				t.Fatalf("head.RenderHTML missing JSON-LD script for %q: %q", payload, headHTML)
			}
			afterOpen := headHTML[ldIdx+len(ldOpen):]
			endIdx := strings.Index(afterOpen, ldClose)
			if endIdx < 0 || endIdx+len(ldClose) != len(afterOpen) {
				t.Fatalf("head.JSONLD broke out of <script> tag for %q: %q", payload, headHTML)
			}
			ldBody := afterOpen[:endIdx]
			assertScriptContextClosed(t, "head.JSONLD", payload, ldBody)

			// Validate title/meta/canonical portion before JSON-LD.
			prefix := headHTML[:ldIdx]
			if strings.Contains(strings.ToLower(prefix), "<script") {
				t.Fatalf("head prefix contained raw <script for %q: %q", payload, prefix)
			}
			assertHeadTagsClosed(t, payload, prefix)
		}
	})
}

func FuzzAllXSSSinks(f *testing.F) {
	for _, seed := range owaspXSSPayloads {
		f.Add(seed)
	}
	f.Add("")
	f.Add("https://example.com/path?a=1&b=2")
	f.Add("#javascript:fragment")
	f.Add("/relative/path.png 1x, https://cdn.example/img.png 2x")
	f.Add(`{"name":"Ada","bio":"</script><img src=x onerror=alert(1)>"}`)

	f.Fuzz(func(t *testing.T, s string) {
		ctx := context.Background()

		// 1. Standard h.* tree -> RenderNodeSSR + head + css
		div := h.Div(
			h.Href(s),
			h.Src(s),
			h.Srcset(s),
			h.Attr("action", s),
			h.Attr("formaction", s),
			h.Attr("poster", s),
			h.Attr("cite", s),
			h.Attr("data-x", s),
			h.Aria("label", s),
			h.T(s),
		)
		hc := head.NewCollector()
		sink := css.NewSink()
		tree := h.Fragment(
			head.Title(s),
			head.Meta("description", s),
			head.Canonical(s),
			head.JSONLD(s),
			div,
		)

		ssrHTML := RenderNodeSSR(ctx, tree, sink, hc, nil)
		assertXSSHTMLSinkClosed(t, "Fuzz/RenderNodeSSR", s, ssrHTML)

		// 2. Fast-mount serializer on the same ElementNode
		if el, ok := div.(*view.ElementNode); ok {
			fastHTML := serializeFastElementHTML(el)
			assertXSSHTMLSinkClosed(t, "Fuzz/serializeFastElementHTML", s, fastHTML)
		}

		// 3. EscapeBootJSON (raw + JSON-marshaled)
		assertScriptContextClosed(t, "Fuzz/EscapeBootJSON(raw)", s, EscapeBootJSON([]byte(s)))
		if jb, err := json.Marshal(s); err == nil {
			assertScriptContextClosed(t, "Fuzz/EscapeBootJSON(json)", s, EscapeBootJSON(jb))
		}

		// 4. Head rendering
		headHTML := hc.RenderHTML()
		const ldOpen = `<script type="application/ld+json" data-fw-head>`
		const ldClose = `</script>`
		if idx := strings.Index(headHTML, ldOpen); idx >= 0 {
			rest := headHTML[idx+len(ldOpen):]
			end := strings.Index(rest, ldClose)
			if end < 0 || end+len(ldClose) != len(rest) {
				t.Fatalf("Fuzz/head.JSONLD script breakout for %q: %q", s, headHTML)
			}
			assertScriptContextClosed(t, "Fuzz/head.JSONLD", s, rest[:end])
			assertHeadTagsClosed(t, s, headHTML[:idx])
		} else {
			assertHeadTagsClosed(t, s, headHTML)
		}

		// 5. CSS sink (must either reject via panic or emit closed CSS)
		var cssOut string
		if !callPanics(func() {
			cs := css.NewSink()
			node := h.Div(css.BindProp("--fuzz", func(*rx.Track) string { return s }))
			_ = RenderNodeSSR(ctx, node, cs, head.NewCollector(), nil)
			cssOut = cs.Render()
		}) {
			assertCSSSinkClosed(t, "Fuzz/css.BindProp", s, cssOut)
		}
	})
}

func callPanics(fn func()) (panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	fn()
	return false
}

// assertBlockedSinksDroppedInProduction asserts the production contract for
// blocked sinks: the constructor neither panics nor emits the sink (h.None for
// tags, nil for attributes and data/aria keys).
func assertBlockedSinksDroppedInProduction(t *testing.T, tags, attrs, keys []string) {
	t.Helper()
	for _, tag := range tags {
		var got h.Node
		if callPanics(func() { got = h.Elem(tag, h.T("x")) }) {
			t.Errorf("h.Elem(%q) panicked in production build, want dropped", tag)
			continue
		}
		if got != h.None() {
			t.Errorf("h.Elem(%q) = %#v, want h.None() in production", tag, got)
		}
	}
	for _, attr := range attrs {
		var got h.Item
		if callPanics(func() { got = h.Attr(attr, "alert(1)") }) {
			t.Errorf("h.Attr(%q) panicked in production build, want dropped", attr)
			continue
		}
		if got != nil {
			t.Errorf("h.Attr(%q) = %#v, want nil in production", attr, got)
		}
	}
	for _, key := range keys {
		var dataItem, ariaItem h.Item
		if callPanics(func() {
			dataItem = h.Data(key, "v")
			ariaItem = h.Aria(key, "v")
		}) {
			t.Errorf("h.Data/h.Aria(%q) panicked in production build, want dropped", key)
			continue
		}
		if dataItem != nil || ariaItem != nil {
			t.Errorf("h.Data(%q) = %#v, h.Aria(%q) = %#v, want nil in production", key, dataItem, key, ariaItem)
		}
	}
}

func assertScriptContextClosed(t *testing.T, sink, payload, out string) {
	t.Helper()
	if strings.ContainsAny(out, "<>&") {
		t.Fatalf("%s leaked raw HTML/script delimiter (<, >, or &) for %q: %q", sink, payload, out)
	}
	if strings.Contains(out, "\u2028") || strings.Contains(out, "\u2029") {
		t.Fatalf("%s leaked raw U+2028/U+2029 line separator for %q: %q", sink, payload, out)
	}
	if strings.Contains(strings.ToLower(out), "</script") {
		t.Fatalf("%s leaked </script breakout for %q: %q", sink, payload, out)
	}
}

func assertCSSSinkClosed(t *testing.T, sink, payload, cssOut string) {
	t.Helper()
	low := strings.ToLower(cssOut)
	// Inside HTML5 RAWTEXT <style>, any unescaped "</" (especially "</style")
	// can break out into HTML; css.EscapeCSS must neutralize every "</" as "<\/".
	for _, forbidden := range []string{"</", "</style", "expression(", "image-set("} {
		if strings.Contains(low, forbidden) {
			t.Fatalf("%s leaked %q for payload %q in CSS %q", sink, forbidden, payload, cssOut)
		}
	}
	if sink != "css.FontFace(src)" && sink != "css.FontFace(family)" && strings.Contains(low, "url(") {
		t.Fatalf("%s leaked url( for payload %q in CSS %q", sink, payload, cssOut)
	}
}

func assertHeadTagsClosed(t *testing.T, payload, prefix string) {
	t.Helper()
	i := 0
	n := len(prefix)
	for i < n {
		if prefix[i] != '<' {
			for i < n && prefix[i] != '<' {
				if prefix[i] == '>' {
					t.Fatalf("head HTML leaked raw '>' in text for %q: %q", payload, prefix)
				}
				i++
			}
			continue
		}
		closeIdx := strings.IndexByte(prefix[i+1:], '>')
		if closeIdx < 0 {
			t.Fatalf("head HTML has unclosed tag for %q: %q", payload, prefix)
		}
		inner := prefix[i+1 : i+1+closeIdx]
		if strings.ContainsRune(inner, '<') {
			t.Fatalf("head HTML has nested '<' in tag for %q: %q", payload, prefix)
		}
		i += closeIdx + 2

		if strings.HasPrefix(inner, "/") {
			if !strings.EqualFold(inner[1:], "title") {
				t.Fatalf("head HTML had unexpected closing tag </%s> for %q: %q", inner[1:], payload, prefix)
			}
			continue
		}

		sp := strings.IndexByte(inner, ' ')
		tag := inner
		attrPart := ""
		if sp >= 0 {
			tag = inner[:sp]
			attrPart = inner[sp:]
		}
		switch strings.ToLower(tag) {
		case "title", "meta", "link":
		default:
			t.Fatalf("head HTML emitted disallowed tag <%s> for %q: %q", tag, payload, prefix)
		}
		assertTagAttrsSafe(t, "head", payload, attrPart, prefix)
	}
}

func assertXSSHTMLSinkClosed(t *testing.T, sink, payload, htmlOut string) {
	t.Helper()
	i := 0
	n := len(htmlOut)
	for i < n {
		if htmlOut[i] != '<' {
			for i < n && htmlOut[i] != '<' {
				if htmlOut[i] == '>' {
					t.Fatalf("%s leaked raw '>' outside tag for %q: %q", sink, payload, htmlOut)
				}
				i++
			}
			continue
		}
		// Allow framework scope comments <!--$...--> / <!--/...--> / <!--$-->
		if strings.HasPrefix(htmlOut[i:], "<!--") {
			end := strings.Index(htmlOut[i+4:], "-->")
			if end < 0 {
				t.Fatalf("%s emitted unclosed comment for %q: %q", sink, payload, htmlOut)
			}
			i += 4 + end + 3
			continue
		}
		closeIdx := -1
		for j := i + 1; j < n; j++ {
			if htmlOut[j] == '<' {
				t.Fatalf("%s leaked nested '<' inside tag for %q: %q", sink, payload, htmlOut)
			}
			if htmlOut[j] == '>' {
				closeIdx = j
				break
			}
		}
		if closeIdx < 0 {
			t.Fatalf("%s emitted unclosed '<' for %q: %q", sink, payload, htmlOut)
		}

		inner := htmlOut[i+1 : closeIdx]
		i = closeIdx + 1

		if strings.HasPrefix(inner, "/") {
			closeTag := inner[1:]
			if !isValidFastTag(closeTag) {
				t.Fatalf("%s emitted blocked/invalid closing tag </%s> for %q: %q", sink, closeTag, payload, htmlOut)
			}
			continue
		}

		sp := strings.IndexByte(inner, ' ')
		tagName := inner
		attrPart := ""
		if sp >= 0 {
			tagName = inner[:sp]
			attrPart = inner[sp:]
		}
		if !isValidFastTag(tagName) {
			t.Fatalf("%s emitted blocked/invalid opening tag <%s> for %q: %q", sink, tagName, payload, htmlOut)
		}
		assertTagAttrsSafe(t, sink, payload, attrPart, htmlOut)
	}
}

func assertTagAttrsSafe(t *testing.T, sink, payload, attrPart, fullHTML string) {
	t.Helper()
	p := 0
	for p < len(attrPart) {
		if attrPart[p] != ' ' {
			t.Fatalf("%s malformed attr separator for %q in %q", sink, payload, fullHTML)
		}
		p++
		if p >= len(attrPart) {
			t.Fatalf("%s trailing space in tag for %q in %q", sink, payload, fullHTML)
		}
		nameStart := p
		for p < len(attrPart) && attrPart[p] != '=' && attrPart[p] != ' ' {
			p++
		}
		attrName := attrPart[nameStart:p]
		if !isValidFastAttr(attrName) {
			t.Fatalf("%s emitted unsafe/blocked attr %q for %q in %q", sink, attrName, payload, fullHTML)
		}
		if p < len(attrPart) && attrPart[p] == '=' {
			p++
			if p >= len(attrPart) || attrPart[p] != '"' {
				t.Fatalf("%s unquoted attr breakout on %q for %q in %q", sink, attrName, payload, fullHTML)
			}
			p++
			valStart := p
			for p < len(attrPart) && attrPart[p] != '"' {
				c := attrPart[p]
				if c == '<' || c == '>' || c == '\'' {
					t.Fatalf("%s unescaped %q inside attr %q for %q in %q", sink, c, attrName, payload, fullHTML)
				}
				p++
			}
			if p >= len(attrPart) || attrPart[p] != '"' {
				t.Fatalf("%s unterminated quoted attr %q for %q in %q", sink, attrName, payload, fullHTML)
			}
			rawVal := attrPart[valStart:p]
			p++
			if p < len(attrPart) && attrPart[p] != ' ' {
				t.Fatalf("%s missing space after attr %q for %q in %q", sink, attrName, payload, fullHTML)
			}

			if isSensitiveFastURLAttr(attrName) {
				decoded := stdhtml.UnescapeString(rawVal)
				if strings.EqualFold(attrName, "srcset") {
					assertSrcsetValueSafe(t, sink, payload, decoded, fullHTML)
				} else {
					assertSingleURLValueSafe(t, sink, attrName, payload, decoded, fullHTML)
				}
			}
		}
	}
}

func assertSingleURLValueSafe(t *testing.T, sink, attrName, payload, decoded, fullHTML string) {
	t.Helper()
	norm := stripControlsAndSpaces(strings.ToLower(decoded))
	if strings.HasPrefix(norm, "javascript:") || strings.HasPrefix(norm, "vbscript:") || strings.HasPrefix(norm, "data:") {
		t.Fatalf("%s leaked dangerous URL scheme in %s=%q for payload %q (%q)", sink, attrName, decoded, payload, fullHTML)
	}
}

func assertSrcsetValueSafe(t *testing.T, sink, payload, decoded, fullHTML string) {
	t.Helper()
	for _, cand := range strings.Split(decoded, ",") {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		fields := strings.Fields(cand)
		if len(fields) == 0 {
			continue
		}
		norm := stripControlsAndSpaces(strings.ToLower(fields[0]))
		if strings.HasPrefix(norm, "javascript:") || strings.HasPrefix(norm, "vbscript:") || strings.HasPrefix(norm, "data:") {
			t.Fatalf("%s leaked dangerous srcset candidate %q for payload %q (%q)", sink, cand, payload, fullHTML)
		}
	}
}
