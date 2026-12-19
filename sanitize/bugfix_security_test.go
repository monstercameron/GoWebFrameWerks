//go:build !js || !wasm

package sanitize

import (
	stdhtml "html"
	"strings"
	"testing"
)

func TestBugfixSrcsetObfuscatedSchemes(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "tab_in_data_scheme_does_not_leak_payload",
			raw:  "\tda\tta:text/html,<script>1</script> 1x, /ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "lf_in_data_scheme_does_not_leak_payload",
			raw:  "da\nta:text/html,https://evil.example/a.png 1x, /ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "cr_in_data_scheme_does_not_leak_payload",
			raw:  "da\rta:text/html,https://evil.example/a.png 1x, /ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "ff_in_data_scheme_does_not_leak_payload",
			raw:  "da\fta:text/html,https://evil.example/a.png 1x, /ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "tab_lf_in_data_mediatype_and_after_comma",
			raw:  "da\tta:text/\nhtml,\thttps://evil.example/a.png 1x, /ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "data_scheme_trailing_comma_before_newline",
			raw:  "da\tta:image/png;base64,abc,\n/ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "data_scheme_tab_before_descriptor",
			raw:  "data:image/png;base64,abc\t1x, /ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "data_scheme_upper_mixed_controls",
			raw:  "D\x00A\tT\nA\r\f:image/svg+xml,<svg/onload=alert(1)> 1x, https://cdn.example/ok.png 2x",
			want: "https://cdn.example/ok.png 2x",
		},
		{
			name: "javascript_obfuscated_tab_lf_cr_ff",
			raw:  "ja\tva\nsc\rri\fpt:alert(1) 1x, /ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "javascript_ff_in_scheme",
			raw:  "java\fscript:alert(1) 1x, /ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "vbscript_obfuscated_tab",
			raw:  "vb\tscript:msgbox(1) 1x, /ok.png 2x",
			want: "/ok.png 2x",
		},
		{
			name: "short_non_data_token_preserved",
			raw:  "da 1x, /ok.png 2x",
			want: "da 1x, /ok.png 2x",
		},
		{
			name: "descriptors_valid_and_invalid_boundaries",
			raw:  "/a.png 100h, /b.png 1.5x, /c.png 1..5x, /d.png .x, /e.png x, /f.png 1a2x, /g.png 10p, /h.png 1x (a,b), /i.png 2X",
			want: "/a.png 100h, /b.png 1.5x, /i.png 2X",
		},
		{
			name: "unclosed_paren_descriptor_drops_tail",
			raw:  "/a.png 1x (unclosed, /b.png 2x",
			want: "",
		},
		{
			name: "trailing_commas_and_empty_candidates",
			raw:  " , , /a.png 1x, , ",
			want: "/a.png 1x",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Srcset(tc.raw); got != tc.want {
				t.Errorf("Srcset(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestBugfixHTMLUnquotedTrailingSlash(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "unquoted_https_url_trailing_slash",
			raw:  `<a href=https://example.com/>link</a>`,
			want: `<a href="https://example.com/">link</a>`,
		},
		{
			name: "unquoted_root_slash",
			raw:  `<a href=/>home</a>`,
			want: `<a href="/">home</a>`,
		},
		{
			name: "unquoted_img_src_trailing_slash",
			raw:  `<img src=/assets/logo/>`,
			want: `<img src="/assets/logo/">`,
		},
		{
			name: "unquoted_url_with_space_before_slash",
			raw:  `<a href=https://example.com />link</a>`,
			want: `<a href="https://example.com">link</a>`,
		},
		{
			name: "unquoted_title_trailing_slash",
			raw:  `<p title=foo/>ok</p>`,
			want: `<p title="foo/">ok</p>`,
		},
		{
			name: "unquoted_javascript_trailing_slash_blocked",
			raw:  `<a href=javascript:alert(1)/>bad</a>`,
			want: `<a href="about:blank">bad</a>`,
		},
		{
			name: "quoted_url_followed_by_self_closing_slash",
			raw:  `<a href="https://example.com"/>ok</a>`,
			want: `<a href="https://example.com">ok</a>`,
		},
		{
			name: "boolean_attr_followed_by_slash",
			raw:  `<a href/>ok</a>`,
			want: `<a href>ok</a>`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := HTML(tc.raw, DefaultPolicy()).String()
			if got != tc.want {
				t.Errorf("HTML(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			if got2 := HTML(got, DefaultPolicy()).String(); got2 != got {
				t.Errorf("HTML not idempotent for %q: pass1=%q, pass2=%q", tc.raw, got, got2)
			}
		})
	}
}

func TestBugfixHTMLRawTextAndRCDATANeverSelfClosing(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "script_self_closing_syntax_opens_raw_text",
			raw:  `<script/><a href="https://example.com">inside</a></script><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "style_self_closing_syntax_opens_raw_text",
			raw:  `<style/>body{display:none}</style><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "textarea_self_closing_syntax_opens_rcdata",
			raw:  `<textarea/><img src=x onerror=alert(1)></textarea><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "title_self_closing_syntax_opens_rcdata",
			raw:  `<title/><a href="https://example.com">t</a></title><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "xmp_self_closing_syntax_opens_raw_text",
			raw:  `<xmp/><p>inside</p></xmp><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "iframe_self_closing_syntax_opens_raw_text",
			raw:  `<iframe src="https://evil.example"/>fallback</iframe><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "noembed_self_closing_syntax_opens_raw_text",
			raw:  `<noembed/><img src=x onerror=alert(1)></noembed><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "noframes_self_closing_syntax_opens_raw_text",
			raw:  `<noframes/><p>inside</p></noframes><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "plaintext_self_closing_consumes_to_eof",
			raw:  `<p>before</p><plaintext/>raw</plaintext><p>after</p>`,
			want: `<p>before</p>`,
		},
		{
			name: "plaintext_normal_consumes_to_eof_past_closing_tag",
			raw:  `<p>before</p><plaintext>raw</plaintext><script>alert(1)</script><p>after</p>`,
			want: `<p>before</p>`,
		},
		{
			name: "noscript_self_closing_syntax_opens_container",
			raw:  `<noscript/><p>inside</p></noscript><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "object_and_template_never_self_closing",
			raw:  `<object/><p>a</p></object><template/><p>b</p></template><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "foreign_svg_self_closing_with_quoted_and_bool_attrs",
			raw:  `<svg id="x" focusable/>` + `<svg data-a='1' />` + `<svg disabled/>` + `<math/>` + `<p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "foreign_svg_unquoted_attr_trailing_slash_is_not_self_closing",
			raw:  `<svg href=https://example.com/><p>inside</p></svg><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "foreign_svg_space_after_slash_is_not_self_closing",
			raw:  `<svg/ ><p>inside</p></svg><p>after</p>`,
			want: `<p>after</p>`,
		},
		{
			name: "raw_text_end_tag_prefix_and_missing_gt",
			raw:  `<script>a</scriptx>b</script><style>c</style   `,
			want: ``,
		},
		{
			name: "xmp_noembed_noframes_blocked_under_hostile_policy",
			raw:  `<xmp>a</xmp><noembed>b</noembed><noframes>c</noframes><p>ok</p>`,
			want: `<p>ok</p>`,
		},
	}

	hostilePol := Policy{
		AllowedTags: map[string]bool{
			"p": true, "a": true, "img": true,
			"script": true, "style": true, "textarea": true, "title": true,
			"xmp": true, "iframe": true, "noembed": true, "noframes": true,
			"plaintext": true, "noscript": true, "svg": true, "math": true,
			"object": true, "template": true,
		},
		AllowedAttrs: map[string]bool{
			"href": true, "src": true, "title": true, "onclick": true, "onerror": true, "style": true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HTML(tc.raw, DefaultPolicy()).String(); got != tc.want {
				t.Errorf("DefaultPolicy HTML(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			if got := HTML(tc.raw, hostilePol).String(); got != tc.want {
				t.Errorf("HostilePolicy HTML(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestBugfixURLEdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantSafe string
		wantOK   bool
	}{
		{name: "leading_ctrl_then_tabs_only", raw: "\x01\t\r\n\x02", wantSafe: "", wantOK: true},
		{name: "ff_in_javascript_scheme", raw: "java\fscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "ff_in_data_scheme", raw: "da\fta:text/html,hi", wantSafe: "about:blank", wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotSafe, gotOK := URL(tc.raw)
			if gotSafe != tc.wantSafe || gotOK != tc.wantOK {
				t.Errorf("URL(%q) = (%q, %v), want (%q, %v)", tc.raw, gotSafe, gotOK, tc.wantSafe, tc.wantOK)
			}
		})
	}
}

// html5Token is a token emitted by the spec-following HTML5 tokenizer below.
type html5Token struct {
	kind  string // "start", "end", "comment", "text"
	name  string
	attrs map[string]string
	data  string
}

// tokenizeHTML5 implements an independent HTML5-spec-following tokenizer
// (WHATWG HTML §13.2.5) covering Data, Tag open, End tag open, Tag name,
// Attribute name/value (double-quoted, single-quoted, unquoted), Self-closing
// start tag, Comments, RAWTEXT/RCDATA/Script-data, and PLAINTEXT states.
func tokenizeHTML5(input string) []html5Token {
	const (
		stateData = iota
		stateTagOpen
		stateEndTagOpen
		stateTagName
		stateBeforeAttrName
		stateAttrName
		stateAfterAttrName
		stateBeforeAttrVal
		stateAttrValDouble
		stateAttrValSingle
		stateAttrValUnquoted
		stateSelfClosing
		stateRawText
		statePlaintext
	)

	var tokens []html5Token
	state := stateData
	rawTag := ""

	var curKind string
	var curName strings.Builder
	var curAttrs map[string]string
	var attrName strings.Builder
	var attrVal strings.Builder
	var textBuf strings.Builder

	flushText := func() {
		if textBuf.Len() > 0 {
			tokens = append(tokens, html5Token{kind: "text", data: textBuf.String()})
			textBuf.Reset()
		}
	}
	commitAttr := func() {
		if attrName.Len() == 0 {
			return
		}
		if curAttrs == nil {
			curAttrs = make(map[string]string)
		}
		name := strings.ToLower(attrName.String())
		if _, dup := curAttrs[name]; !dup {
			curAttrs[name] = stdhtml.UnescapeString(attrVal.String())
		}
		attrName.Reset()
		attrVal.Reset()
	}
	emitTag := func() {
		commitAttr()
		name := strings.ToLower(curName.String())
		tokens = append(tokens, html5Token{
			kind:  curKind,
			name:  name,
			attrs: curAttrs,
		})
		curName.Reset()
		curAttrs = nil
		if curKind == "start" {
			switch name {
			case "plaintext":
				state = statePlaintext
				return
			case "script", "style", "textarea", "title", "xmp", "iframe", "noembed", "noframes", "noscript":
				rawTag = name
				state = stateRawText
				return
			}
		}
		state = stateData
	}

	isHTMLSpace := func(b byte) bool {
		return b == '\t' || b == '\n' || b == '\f' || b == ' '
	}
	isASCIIAlpha := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
	}

	n := len(input)
	for i := 0; i < n; i++ {
		c := input[i]
		switch state {
		case statePlaintext:
			textBuf.WriteByte(c)

		case stateRawText:
			if c == '<' && i+2+len(rawTag) < n && input[i+1] == '/' &&
				strings.EqualFold(input[i+2:i+2+len(rawTag)], rawTag) {
				after := input[i+2+len(rawTag)]
				if isHTMLSpace(after) || after == '/' || after == '>' {
					flushText()
					curKind = "end"
					curName.Reset()
					curName.WriteString(rawTag)
					curAttrs = nil
					i += 1 + len(rawTag)
					state = stateTagName
					continue
				}
			}
			textBuf.WriteByte(c)

		case stateData:
			if c == '<' {
				if strings.HasPrefix(input[i:], "<!--") {
					flushText()
					end := strings.Index(input[i+4:], "-->")
					if end < 0 {
						tokens = append(tokens, html5Token{kind: "comment", data: input[i+4:]})
						i = n
					} else {
						tokens = append(tokens, html5Token{kind: "comment", data: input[i+4 : i+4+end]})
						i += 4 + end + 2
					}
					continue
				}
				state = stateTagOpen
			} else {
				textBuf.WriteByte(c)
			}

		case stateTagOpen:
			if c == '/' {
				state = stateEndTagOpen
			} else if isASCIIAlpha(c) {
				flushText()
				curKind = "start"
				curName.Reset()
				curAttrs = nil
				curName.WriteByte(c)
				state = stateTagName
			} else {
				textBuf.WriteByte('<')
				i--
				state = stateData
			}

		case stateEndTagOpen:
			if isASCIIAlpha(c) {
				flushText()
				curKind = "end"
				curName.Reset()
				curAttrs = nil
				curName.WriteByte(c)
				state = stateTagName
			} else if c == '>' {
				state = stateData
			} else {
				gt := strings.IndexByte(input[i:], '>')
				if gt < 0 {
					tokens = append(tokens, html5Token{kind: "comment", data: input[i:]})
					i = n
				} else {
					tokens = append(tokens, html5Token{kind: "comment", data: input[i : i+gt]})
					i += gt
					state = stateData
				}
			}

		case stateTagName:
			if isHTMLSpace(c) {
				state = stateBeforeAttrName
			} else if c == '/' {
				state = stateSelfClosing
			} else if c == '>' {
				emitTag()
			} else {
				curName.WriteByte(c)
			}

		case stateBeforeAttrName:
			if isHTMLSpace(c) {
				continue
			} else if c == '/' {
				state = stateSelfClosing
			} else if c == '>' {
				emitTag()
			} else {
				attrName.Reset()
				attrVal.Reset()
				attrName.WriteByte(c)
				state = stateAttrName
			}

		case stateAttrName:
			if isHTMLSpace(c) {
				state = stateAfterAttrName
			} else if c == '/' {
				commitAttr()
				state = stateSelfClosing
			} else if c == '=' {
				state = stateBeforeAttrVal
			} else if c == '>' {
				emitTag()
			} else {
				attrName.WriteByte(c)
			}

		case stateAfterAttrName:
			if isHTMLSpace(c) {
				continue
			} else if c == '/' {
				commitAttr()
				state = stateSelfClosing
			} else if c == '=' {
				state = stateBeforeAttrVal
			} else if c == '>' {
				emitTag()
			} else {
				commitAttr()
				attrName.WriteByte(c)
				state = stateAttrName
			}

		case stateBeforeAttrVal:
			if isHTMLSpace(c) {
				continue
			} else if c == '"' {
				state = stateAttrValDouble
			} else if c == '\'' {
				state = stateAttrValSingle
			} else if c == '>' {
				emitTag()
			} else {
				attrVal.WriteByte(c)
				state = stateAttrValUnquoted
			}

		case stateAttrValDouble:
			if c == '"' {
				commitAttr()
				state = stateBeforeAttrName
			} else {
				attrVal.WriteByte(c)
			}

		case stateAttrValSingle:
			if c == '\'' {
				commitAttr()
				state = stateBeforeAttrName
			} else {
				attrVal.WriteByte(c)
			}

		case stateAttrValUnquoted:
			if isHTMLSpace(c) {
				commitAttr()
				state = stateBeforeAttrName
			} else if c == '>' {
				emitTag()
			} else {
				// Per HTML5 §13.2.5.38, '/' is part of the unquoted value!
				attrVal.WriteByte(c)
			}

		case stateSelfClosing:
			if c == '>' {
				emitTag()
			} else {
				i--
				state = stateBeforeAttrName
			}
		}
	}
	flushText()
	return tokens
}

func assertSpecTokenizerSafe(t *testing.T, label, raw, out string, pol Policy) {
	t.Helper()
	toks := tokenizeHTML5(out)
	for _, tok := range toks {
		if tok.kind == "comment" {
			t.Fatalf("%s: spec tokenizer found HTML comment %q in output %q (raw=%q)", label, tok.data, out, raw)
		}
		if tok.kind != "start" {
			continue
		}
		if isForbiddenTag(tok.name) || isRawTextTag(tok.name) {
			t.Fatalf("%s: spec tokenizer found forbidden/raw-text tag <%s> in output %q (raw=%q)", label, tok.name, out, raw)
		}
		if !pol.AllowedTags[tok.name] {
			t.Fatalf("%s: spec tokenizer found disallowed tag <%s> in output %q (raw=%q)", label, tok.name, out, raw)
		}
		for attrName, attrVal := range tok.attrs {
			if strings.HasPrefix(attrName, "on") || attrName == "srcdoc" || attrName == "style" {
				t.Fatalf("%s: spec tokenizer found blocked attr %q=%q on <%s> in output %q (raw=%q)", label, attrName, attrVal, tok.name, out, raw)
			}
			if !pol.AllowedAttrs[attrName] {
				t.Fatalf("%s: spec tokenizer found disallowed attr %q on <%s> in output %q (raw=%q)", label, attrName, tok.name, out, raw)
			}
			if attrName == "srcset" {
				for _, cand := range strings.Split(attrVal, ",") {
					cand = strings.TrimSpace(cand)
					if cand == "" {
						continue
					}
					u := cand
					if sp := strings.IndexAny(cand, " \t\n\r\f"); sp >= 0 {
						u = cand[:sp]
					}
					if hasDangerousScheme(u) {
						t.Fatalf("%s: spec tokenizer found dangerous srcset URL %q in output %q (raw=%q)", label, cand, out, raw)
					}
				}
			} else if IsURLAttr(attrName) {
				if hasDangerousScheme(attrVal) {
					t.Fatalf("%s: spec tokenizer found dangerous URL %q in %s on <%s> in output %q (raw=%q)", label, attrVal, attrName, tok.name, out, raw)
				}
			}
		}
	}
}

func TestBugfixSpecTokenizerSelfCheck(t *testing.T) {
	// Verify tokenizeHTML5 accurately detects script/style/event-handler/unquoted-slash
	// constructs on unsanitized inputs so the mXSS property test is non-vacuous.
	toks := tokenizeHTML5(`<script/>alert(1)</script><a href=https://example.com/ onclick="x">hi</a>`)
	foundScript := false
	foundOnclick := false
	foundHref := ""
	for _, tok := range toks {
		if tok.kind == "start" && tok.name == "script" {
			foundScript = true
		}
		if tok.kind == "start" && tok.name == "a" {
			if _, ok := tok.attrs["onclick"]; ok {
				foundOnclick = true
			}
			foundHref = tok.attrs["href"]
		}
	}
	if !foundScript || !foundOnclick || foundHref != "https://example.com/" {
		t.Fatalf("spec tokenizer self-check failed: script=%v onclick=%v href=%q", foundScript, foundOnclick, foundHref)
	}
}

func TestBugfixHTMLMXSSIdempotenceAndSpecTokenizer(t *testing.T) {
	corpus := append([]mxssCase{}, buildMXSSCorpus()...)
	extra := []mxssCase{
		{Name: "self_closing_script_exploit", Raw: `<script/><img src=x onerror=alert(1)></script><p>ok</p>`},
		{Name: "self_closing_style_exploit", Raw: `<style/>body{background:url(javascript:alert(1))}</style><p>ok</p>`},
		{Name: "self_closing_textarea_exploit", Raw: `<textarea/><script>alert(1)</script></textarea><p>ok</p>`},
		{Name: "self_closing_title_exploit", Raw: `<title/><img src=x onerror=alert(1)></title><p>ok</p>`},
		{Name: "self_closing_xmp_exploit", Raw: `<xmp/><img src=x onerror=alert(1)></xmp><p>ok</p>`},
		{Name: "self_closing_iframe_exploit", Raw: `<iframe/><script>alert(1)</script></iframe><p>ok</p>`},
		{Name: "self_closing_noembed_exploit", Raw: `<noembed/><img src=x onerror=alert(1)></noembed><p>ok</p>`},
		{Name: "self_closing_noframes_exploit", Raw: `<noframes/><script>alert(1)</script></noframes><p>ok</p>`},
		{Name: "self_closing_plaintext_exploit", Raw: `<plaintext/><script>alert(1)</script></plaintext><img src=x onerror=alert(1)>`},
		{Name: "self_closing_noscript_exploit", Raw: `<noscript/><img src=x onerror=alert(1)></noscript><p>ok</p>`},
		{Name: "unquoted_trailing_slash_href", Raw: `<a href=https://example.com/>link</a><a href=/>root</a>`},
		{Name: "unquoted_trailing_slash_js", Raw: `<a href=javascript:alert(1)/>bad</a>`},
		{Name: "srcset_obfuscated_data_tab_lf_cr_ff", Raw: `<img srcset="da&#x09;ta:text/html,<script>1</script> 1x, da&#x0a;ta:text/html,https://evil.example/a.png 1x, da&#x0d;ta:text/html,https://evil.example/b.png 1x, da&#x0c;ta:text/html,https://evil.example/c.png 1x, /ok.png 2x">`},
		{Name: "srcset_obfuscated_javascript_tab_lf_cr_ff", Raw: `<img srcset="ja&#x09;va&#x0a;sc&#x0d;ri&#x0c;pt:alert(1) 1x, /ok.png 2x">`},
		{Name: "svg_unquoted_slash_with_script", Raw: `<svg href=https://example.com/><script>alert(1)</script></svg><p>ok</p>`},
		{Name: "comment_bang_close_script", Raw: `<!-- foo --!><script>alert(1)</script><p>ok</p>`},
		{Name: "unquoted_attr_with_embedded_quote_gt", Raw: `<p title=a"b>c"><img src=x onerror=alert(1)></p>`},
	}
	corpus = append(corpus, extra...)

	defPol := DefaultPolicy()
	hostilePol := Policy{
		AllowedTags: map[string]bool{
			"p": true, "div": true, "span": true, "a": true, "img": true, "table": true, "tr": true, "td": true,
			"script": true, "style": true, "iframe": true, "object": true, "embed": true,
			"svg": true, "math": true, "template": true, "textarea": true, "title": true,
			"noscript": true, "xmp": true, "noembed": true, "noframes": true, "plaintext": true,
			"base": true, "meta": true, "frame": true, "frameset": true, "applet": true,
		},
		AllowedAttrs: map[string]bool{
			"href": true, "src": true, "srcset": true, "title": true, "alt": true,
			"action": true, "formaction": true, "xlink:href": true,
			"onclick": true, "onerror": true, "onload": true, "onmouseover": true, "srcdoc": true, "style": true,
		},
	}

	for _, tc := range corpus {
		t.Run(tc.Name, func(t *testing.T) {
			out1 := HTML(tc.Raw, defPol).String()
			out2 := HTML(out1, defPol).String()
			if out2 != out1 {
				t.Fatalf("DefaultPolicy not idempotent:\n  got:  %q\n  want: %q\n  raw:  %q", out2, out1, tc.Raw)
			}
			assertSpecTokenizerSafe(t, "DefaultPolicy/"+tc.Name, tc.Raw, out1, defPol)

			hout1 := HTML(tc.Raw, hostilePol).String()
			hout2 := HTML(hout1, hostilePol).String()
			if hout2 != hout1 {
				t.Fatalf("HostilePolicy not idempotent:\n  got:  %q\n  want: %q\n  raw:  %q", hout2, hout1, tc.Raw)
			}
			assertSpecTokenizerSafe(t, "HostilePolicy/"+tc.Name, tc.Raw, hout1, hostilePol)
		})
	}
}
