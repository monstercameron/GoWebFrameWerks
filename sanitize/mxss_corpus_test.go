//go:build !js || !wasm

package sanitize

import (
	"encoding/json"
	"fmt"
	stdhtml "html"
	"os"
	"strings"
	"testing"
)

type mxssCase struct {
	Name string
	Raw  string
}

type mxssDumpEntry struct {
	Name            string `json:"name"`
	Raw             string `json:"raw"`
	Sanitized       string `json:"sanitized"`
	DoubleSanitized string `json:"doubleSanitized"`
}

func buildMXSSCorpus() []mxssCase {
	deepDivs := strings.Repeat("<div>", 120) + `<img src=x onerror=window.__MXSS_FIRED=1><script>window.__MXSS_FIRED=1</script>` + strings.Repeat("</div>", 120)
	deepTables := strings.Repeat("<table><tbody><tr><td>", 40) + `<a href="javascript:window.__MXSS_FIRED=1">deep</a>` + strings.Repeat("</td></tr></tbody></table>", 40)
	deepInline := strings.Repeat("<b><i><span>", 60) + `<svg onload=window.__MXSS_FIRED=1>` + strings.Repeat("</span></i></b>", 60)

	return []mxssCase{
		// 1. MathML / SVG foreign-content namespace confusion mXSS
		{
			Name: "math_mtext_table_mglyph_style_comment_alert",
			Raw:  `<math><mtext><table><mglyph><style><!--</style><img title="--&gt;&lt;img src=1 onerror=alert(1)&gt;">`,
		},
		{
			Name: "math_mtext_table_mglyph_style_comment_canary",
			Raw:  `<math><mtext><table><mglyph><style><!--</style><img title="--&gt;&lt;img src=1 onerror=window.__MXSS_FIRED=1&gt;">`,
		},
		{
			Name: "math_mtext_table_mglyph_style_closed",
			Raw:  `<math><mtext><table><mglyph><style><!--</style><img title="--&gt;&lt;img src=1 onerror=window.__MXSS_FIRED=1&gt;"></mglyph></table></mtext></math>`,
		},
		{
			Name: "svg_desc_cdata_script",
			Raw:  `<svg><desc><![CDATA[</desc><script>alert(1)</script>]]></svg>`,
		},
		{
			Name: "svg_desc_cdata_canary",
			Raw:  `<svg><desc><![CDATA[</desc><script>window.__MXSS_FIRED=1</script>]]></svg>`,
		},
		{
			Name: "svg_style_img_onerror",
			Raw:  `<svg><style><img src=x onerror=window.__MXSS_FIRED=1></style></svg>`,
		},
		{
			Name: "svg_foreignobject_iframe_srcdoc",
			Raw:  `<svg><foreignObject><iframe srcdoc="<script>window.__MXSS_FIRED=1</script>"></iframe></foreignObject></svg>`,
		},
		{
			Name: "svg_xlink_href_javascript",
			Raw:  `<svg><a xlink:href="javascript:window.__MXSS_FIRED=1"><text>click</text></a></svg>`,
		},
		{
			Name: "svg_animate_href_javascript",
			Raw:  `<svg><animate attributeName="href" values="javascript:window.__MXSS_FIRED=1" /></svg>`,
		},
		{
			Name: "svg_set_onmouseover",
			Raw:  `<svg><set attributeName="onmouseover" to="window.__MXSS_FIRED=1"/></svg>`,
		},
		{
			Name: "svg_nested_with_comment_close",
			Raw:  `<svg><!--</svg>--><script>window.__MXSS_FIRED=1</script></svg><p>safe</p>`,
		},
		{
			Name: "math_mi_xlink_data_script",
			Raw:  `<math><mi//xlink:href="data:x,<script>window.__MXSS_FIRED=1</script>">x</mi></math>`,
		},
		{
			Name: "math_annotation_xml_text_html",
			Raw:  `<math><annotation-xml encoding="text/html"><style><img src=x onerror=window.__MXSS_FIRED=1></style></annotation-xml></math>`,
		},
		{
			Name: "math_mtext_option_style_mxss",
			Raw:  `<math><mtext><option><FAKEFAKE><option></option><mglyph><svg><mtext><style><a title="</style><img src=# onerror=window.__MXSS_FIRED=1>">`,
		},

		// 2. Raw-text & scripting-mode differential tags (noscript, noembed, noframes, xmp, textarea, title, template, plaintext)
		{
			Name: "noscript_attr_breakout_alert",
			Raw:  `<noscript><p title="</noscript><img src=x onerror=alert(1)>">`,
		},
		{
			Name: "noscript_attr_breakout_canary",
			Raw:  `<noscript><p title="</noscript><img src=x onerror=window.__MXSS_FIRED=1>"></noscript>`,
		},
		{
			Name: "noscript_style_interleave",
			Raw:  `<noscript><style></noscript><img src=x onerror=window.__MXSS_FIRED=1></style>`,
		},
		{
			Name: "noembed_attr_breakout",
			Raw:  `<noembed><img title="</noembed><img src=x onerror=window.__MXSS_FIRED=1>"></noembed>`,
		},
		{
			Name: "noframes_script_breakout",
			Raw:  `<noframes><p title="</noframes><script>window.__MXSS_FIRED=1</script>"></noframes>`,
		},
		{
			Name: "xmp_attr_breakout",
			Raw:  `<xmp><p title="</xmp><img src=x onerror=window.__MXSS_FIRED=1>"></xmp>`,
		},
		{
			Name: "textarea_img_onerror",
			Raw:  `<textarea><img src=x onerror=alert(1)></textarea>`,
		},
		{
			Name: "textarea_attr_breakout",
			Raw:  `<textarea><p title="</textarea><script>window.__MXSS_FIRED=1</script>"></textarea>`,
		},
		{
			Name: "title_img_onerror",
			Raw:  `<title><img src=x onerror=window.__MXSS_FIRED=1></title>`,
		},
		{
			Name: "title_close_then_script",
			Raw:  `<title>ok</title><script>window.__MXSS_FIRED=1</script><p>after</p>`,
		},
		{
			Name: "template_script_and_img",
			Raw:  `<template><script>window.__MXSS_FIRED=1</script><img src=x onerror=window.__MXSS_FIRED=1></template>`,
		},
		{
			Name: "plaintext_img_onerror",
			Raw:  `<plaintext><img src=x onerror=window.__MXSS_FIRED=1>`,
		},

		// 3. Form / table foster parenting & adoption agency mXSS
		{
			Name: "form_math_mtext_double_form_mxss",
			Raw:  `<form><math><mtext></form><form><mglyph><style></math><img src onerror=alert(1)>`,
		},
		{
			Name: "form_math_mtext_double_form_canary",
			Raw:  `<form><math><mtext></form><form><mglyph><style></math><img src=x onerror=window.__MXSS_FIRED=1>`,
		},
		{
			Name: "table_foster_parent_img",
			Raw:  `<table><img src=x onerror=window.__MXSS_FIRED=1><tr><td>ok</td></tr></table>`,
		},
		{
			Name: "table_foster_parent_anchor_js",
			Raw:  `<table><a href="javascript:window.__MXSS_FIRED=1">foster</a><tr><td>cell</td></tr></table>`,
		},
		{
			Name: "table_tbody_style_img",
			Raw:  `<table><tbody><style></style><img src=x onerror=window.__MXSS_FIRED=1></tbody></table>`,
		},
		{
			Name: "form_action_and_button_formaction",
			Raw:  `<form action="javascript:window.__MXSS_FIRED=1"><button formaction="javascript:window.__MXSS_FIRED=1">submit</button></form>`,
		},
		{
			Name: "adoption_agency_misnested_inline",
			Raw:  `<b><i><p></b></i><img src=x onerror=window.__MXSS_FIRED=1></p>`,
		},
		{
			Name: "nested_anchors_adoption",
			Raw:  `<a href="https://safe.example"><b><a href="javascript:window.__MXSS_FIRED=1"><img src=x onerror=window.__MXSS_FIRED=1></a></b></a>`,
		},

		// 4. Dangerous container & void tags (iframe, srcdoc, object, embed, applet, base, meta, frame, frameset)
		{
			Name: "iframe_srcdoc_script",
			Raw:  `<iframe srcdoc="<script>alert(1)</script>">`,
		},
		{
			Name: "iframe_srcdoc_entities_img",
			Raw:  `<iframe srcdoc="&lt;img src=x onerror=window.__MXSS_FIRED=1&gt;"></iframe>`,
		},
		{
			Name: "iframe_src_javascript",
			Raw:  `<iframe src="javascript:window.__MXSS_FIRED=1">fallback</iframe>`,
		},
		{
			Name: "iframe_nested_quote_breakout",
			Raw:  `<iframe src="x"><p title="</iframe><img src=x onerror=window.__MXSS_FIRED=1>"></iframe>`,
		},
		{
			Name: "object_data_javascript",
			Raw:  `<object data="javascript:window.__MXSS_FIRED=1"><param name="allowScriptAccess" value="always"></object>`,
		},
		{
			Name: "embed_data_html",
			Raw:  `<embed src="data:text/html,<script>window.__MXSS_FIRED=1</script>">`,
		},
		{
			Name: "applet_code",
			Raw:  `<applet code="Evil.class">bad</applet><p>ok</p>`,
		},
		{
			Name: "base_and_meta_refresh",
			Raw:  `<base href="javascript:window.__MXSS_FIRED=1//"><meta http-equiv="refresh" content="0;url=javascript:window.__MXSS_FIRED=1">`,
		},
		{
			Name: "frameset_onload_frame_js",
			Raw:  `<frameset onload="window.__MXSS_FIRED=1"><frame src="javascript:window.__MXSS_FIRED=1"></frameset>`,
		},

		// 5. URL scheme obfuscation (entities, control chars, tabs, LF/CR, NUL, case, backticks, data:, vbscript:)
		{
			Name: "href_tab_entity_javascript",
			Raw:  `<a href="java&#x09;script:alert(1)">tab</a>`,
		},
		{
			Name: "href_lf_entity_javascript",
			Raw:  `<a href="java&#x0a;script:window.__MXSS_FIRED=1">lf</a>`,
		},
		{
			Name: "href_cr_entity_javascript",
			Raw:  `<a href="java&#x0d;script:window.__MXSS_FIRED=1">cr</a>`,
		},
		{
			Name: "href_decimal_entities_javascript",
			Raw:  `<a href="&#106;&#97;&#118;&#97;&#115;&#99;&#114;&#105;&#112;&#116;:alert(1)">dec</a>`,
		},
		{
			Name: "href_hex_entities_javascript",
			Raw:  `<a href="&#x6a;&#x61;&#x76;&#x61;&#x73;&#x63;&#x72;&#x69;&#x70;&#x74;&#x3a;window.__MXSS_FIRED=1">hex</a>`,
		},
		{
			Name: "href_zero_padded_hex_javascript",
			Raw:  `<a href="&#x000006a;avascript:window.__MXSS_FIRED=1">zpad</a>`,
		},
		{
			Name: "href_semicolonless_decimal_entities",
			Raw:  `<a href="&#106&#97&#118&#97&#115&#99&#114&#105&#112&#116&#58window.__MXSS_FIRED=1">nosemi</a>`,
		},
		{
			Name: "href_named_colon_entity",
			Raw:  `<a href="javascript&colon;window.__MXSS_FIRED=1">colon</a>`,
		},
		{
			Name: "href_leading_ctrl_chars",
			Raw:  `<a href="&#x01;&#x02;&#x0b;&#x0c;javascript:window.__MXSS_FIRED=1">ctrl</a>`,
		},
		{
			Name: "href_null_byte_in_scheme",
			Raw:  "<a href=\"java\x00script:window.__MXSS_FIRED=1\">nul</a>",
		},
		{
			Name: "href_null_entity_in_scheme",
			Raw:  `<a href="java&#x00;script:window.__MXSS_FIRED=1">nul-ent</a>`,
		},
		{
			Name: "href_mixed_case_whitespace_javascript",
			Raw:  "<a href=\" \t\nJaVa\r\nScRiPt\t:window.__MXSS_FIRED=1\">mixed</a>",
		},
		{
			Name: "href_vbscript",
			Raw:  `<a href="vbscript:msgbox(1)">vbs</a>`,
		},
		{
			Name: "href_data_text_html",
			Raw:  `<a href="data:text/html,<script>window.__MXSS_FIRED=1</script>">data-html</a>`,
		},
		{
			Name: "href_data_text_html_base64",
			Raw:  `<a href="data:text/html;base64,PHNjcmlwdD53aW5kb3cuX19NWFNTX0ZJUkVEPTE8L3NjcmlwdD4=">data-b64</a>`,
		},
		{
			Name: "href_backtick_quoted_javascript",
			Raw:  "<a href=`javascript:window.__MXSS_FIRED=1`>bt</a>",
		},
		{
			Name: "href_duplicate_attr_js_then_safe",
			Raw:  `<a href="javascript:window.__MXSS_FIRED=1" href="https://ok.example/page">dup</a>`,
		},
		{
			Name: "img_src_data_svg_xss",
			Raw:  `<img src="data:image/svg+xml,<svg onload=window.__MXSS_FIRED=1>">`,
		},

		// 6. srcset multi-candidate attacks
		{
			Name: "srcset_javascript_and_safe",
			Raw:  `<img srcset="javascript:alert(1) 1x, https://ok.example/a.png 2x">`,
		},
		{
			Name: "srcset_data_text_html_comma",
			Raw:  `<img srcset="https://ok.example/a.png 1x, data:text/html,<script>window.__MXSS_FIRED=1</script> 2x">`,
		},
		{
			Name: "srcset_entity_tab_javascript",
			Raw:  `<img srcset="java&#x09;script:window.__MXSS_FIRED=1 1x, /safe.png 2x">`,
		},
		{
			Name: "srcset_comma_no_space_vbscript",
			Raw:  `<img srcset="https://ok.example/a.png,vbscript:msgbox(1) 2x">`,
		},
		{
			Name: "srcset_hex_encoded_data_uri",
			Raw:  `<img srcset="&#x64;&#x61;&#x74;&#x61;:text/html;base64,PHNjcmlwdD4= 1x">`,
		},
		{
			Name: "srcset_all_unsafe_with_onerror",
			Raw:  `<img src="/ok.png" srcset="javascript:window.__MXSS_FIRED=1 1x, data:text/html,hi 2x" onerror="window.__MXSS_FIRED=1">`,
		},

		// 7. CSS / style tag & inline style attribute attacks
		{
			Name: "div_style_tag_bg_javascript",
			Raw:  `<div><style>*{background:url(javascript:alert(1))}</style></div>`,
		},
		{
			Name: "div_inline_style_bg_javascript",
			Raw:  `<div style="background:url(javascript:window.__MXSS_FIRED=1)">styled</div>`,
		},
		{
			Name: "p_inline_style_expression",
			Raw:  `<p style="width:expression(window.__MXSS_FIRED=1)">expr</p>`,
		},
		{
			Name: "style_comment_breakout_img",
			Raw:  `<style><!--</style><img src=x onerror=window.__MXSS_FIRED=1>`,
		},

		// 8. Malformed comments (--!>, abrupt close, bogus comments, CDATA, PI, DOCTYPE)
		{
			Name: "comment_abrupt_close_img",
			Raw:  `<!--><img src=x onerror=window.__MXSS_FIRED=1>`,
		},
		{
			Name: "comment_abrupt_triple_dash_script",
			Raw:  `<!---><script>window.__MXSS_FIRED=1</script>`,
		},
		{
			Name: "comment_bang_close_script",
			Raw:  `<!-- comment --!><script>window.__MXSS_FIRED=1</script>`,
		},
		{
			Name: "comment_bang_close_then_normal_close",
			Raw:  `<!-- comment --!><img src=x onerror=window.__MXSS_FIRED=1>--><p>after</p>`,
		},
		{
			Name: "doctype_followed_by_script",
			Raw:  `<!DOCTYPE html><script>window.__MXSS_FIRED=1</script><p>ok</p>`,
		},
		{
			Name: "xml_processing_instruction_script",
			Raw:  `<?xml version="1.0"?><script>window.__MXSS_FIRED=1</script><p>ok</p>`,
		},
		{
			Name: "raw_cdata_script",
			Raw:  `<![CDATA[<script>window.__MXSS_FIRED=1</script>]]>`,
		},
		{
			Name: "attr_with_comment_start_and_script",
			Raw:  `<p title="<!--"><script>window.__MXSS_FIRED=1</script></p>`,
		},

		// 9. Event handler evasion, stray slashes, null bytes, quote/angle tricks, self-closing non-void
		{
			Name: "img_slash_separated_onerror",
			Raw:  `<img/src="x"/onerror="window.__MXSS_FIRED=1">`,
		},
		{
			Name: "img_null_byte_in_onerror",
			Raw:  "<img src=x on\x00error=window.__MXSS_FIRED=1>",
		},
		{
			Name: "p_mixed_case_event_handlers",
			Raw:  `<p ONMOUSEOVER="window.__MXSS_FIRED=1" onFocus=window.__MXSS_FIRED=1 onPointerEnter="window.__MXSS_FIRED=1">hi</p>`,
		},
		{
			Name: "a_quoted_gt_and_onclick",
			Raw:  `<a title="a>b" onclick="window.__MXSS_FIRED=1" href="/ok">quoted-gt</a>`,
		},
		{
			Name: "unquoted_attr_with_dquote_and_script",
			Raw:  `<p a=b"c><script>window.__MXSS_FIRED=1</script>">text</p>`,
		},
		{
			Name: "null_byte_in_script_tag_name",
			Raw:  "<scr\x00ipt>window.__MXSS_FIRED=1</script>",
		},
		{
			Name: "entity_quotes_in_alt_attr",
			Raw:  `<img src="/ok.png" alt="&quot; onerror=&quot;window.__MXSS_FIRED=1">`,
		},
		{
			Name: "numeric_quote_entity_in_title",
			Raw:  `<p title="&#34; onmouseover=&#34;window.__MXSS_FIRED=1">safe-title</p>`,
		},
		{
			Name: "self_closing_non_void_span_with_img",
			Raw:  `<span title="x"/>after<img src=x onerror=window.__MXSS_FIRED=1>`,
		},
		{
			Name: "self_closing_div_and_p_chain",
			Raw:  `<div/><p title="ok"/>text`,
		},
		{
			Name: "nested_script_tag_smuggling",
			Raw:  `<sc<script>ript>window.__MXSS_FIRED=1</sc</script>ript>`,
		},
		{
			Name: "double_angle_bracket_img",
			Raw:  `<<img src=x onerror=window.__MXSS_FIRED=1>>`,
		},
		{
			Name: "double_encoded_script_entities",
			Raw:  `&amp;lt;script&amp;gt;window.__MXSS_FIRED=1&amp;lt;/script&amp;gt;`,
		},

		// 10. DOM clobbering (id="location", name="submit", document properties)
		{
			Name: "dom_clobber_id_location_name_submit",
			Raw:  `<a id="location" name="submit" href="https://evil.example">clobber</a>`,
		},
		{
			Name: "dom_clobber_form_document_cookie",
			Raw:  `<form id="x" name="document"><input name="cookie" value="1"><img name="createElement" src="/a.png"></form>`,
		},
		{
			Name: "dom_clobber_dual_anchor_collection",
			Raw:  `<a id="x" href="cid:foo"></a><a id="x" name="y" href="https://evil.example"></a>`,
		},
		{
			Name: "dom_clobber_img_id_and_name",
			Raw:  `<img id="location" name="body" src="/ok.png" alt="clob">`,
		},

		// 11. Deeply nested & pathological parser inputs
		{
			Name: "deep_nested_divs_120",
			Raw:  deepDivs,
		},
		{
			Name: "deep_nested_tables_40",
			Raw:  deepTables,
		},
		{
			Name: "deep_nested_inline_60",
			Raw:  deepInline,
		},
		{
			Name: "unclosed_quote_tag_eof",
			Raw:  `<p title="unclosed<script>window.__MXSS_FIRED=1</script>`,
		},
		{
			Name: "stray_closing_tags_before_script",
			Raw:  `</p></div></table></svg></math><script>window.__MXSS_FIRED=1</script><p>clean</p>`,
		},
	}
}

var mxssForbiddenTagPrefixes = []string{
	"<script", "<iframe", "<object", "<embed", "<svg", "<math", "<style",
	"<applet", "<base", "<meta", "<frame", "<frameset", "<template",
	"<textarea", "<title", "<noscript",
}

// assertSanitizedHTMLInvariants validates core security invariants directly on
// sanitized HTML output (strict tag check, parsed attribute-name check so
// quoted text inside title="..." does not false-positive, and URL/srcset
// scheme verification).
func assertSanitizedHTMLInvariants(t *testing.T, label, raw, out string, checkNoIDOrName bool) {
	t.Helper()

	low := strings.ToLower(out)
	for _, badTag := range mxssForbiddenTagPrefixes {
		if strings.Contains(low, badTag) {
			t.Fatalf("%s: leaked forbidden tag %q in output %q (raw=%q)", label, badTag, out, raw)
		}
	}

	// Walk every emitted start tag and inspect its actual attribute names and values.
	i := 0
	n := len(out)
	for i < n {
		if out[i] != '<' {
			i++
			continue
		}
		if i+1 < n && out[i+1] == '/' {
			end := strings.IndexByte(out[i+2:], '>')
			if end < 0 {
				break
			}
			i += 2 + end + 1
			continue
		}
		end := findTagEnd(out, i+1)
		if end < 0 {
			break
		}
		inside := strings.TrimSpace(out[i+1 : end])
		i = end + 1

		tagEnd := 0
		for tagEnd < len(inside) && isASCIIAlphaNum(inside[tagEnd]) {
			tagEnd++
		}
		attrPart := inside[tagEnd:]

		j := 0
		m := len(attrPart)
		for j < m {
			for j < m && (isSpace(attrPart[j]) || attrPart[j] == '/') {
				j++
			}
			if j >= m {
				break
			}
			nameStart := j
			for j < m && !isSpace(attrPart[j]) && attrPart[j] != '=' && attrPart[j] != '/' {
				j++
			}
			name := strings.ToLower(stripASCIIControls(attrPart[nameStart:j]))
			for j < m && isSpace(attrPart[j]) {
				j++
			}
			var val string
			hasVal := false
			if j < m && attrPart[j] == '=' {
				hasVal = true
				j++
				for j < m && isSpace(attrPart[j]) {
					j++
				}
				if j < m && (attrPart[j] == '"' || attrPart[j] == '\'') {
					q := attrPart[j]
					j++
					valStart := j
					for j < m && attrPart[j] != q {
						j++
					}
					val = attrPart[valStart:j]
					if j < m {
						j++
					}
				} else {
					valStart := j
					for j < m && !isSpace(attrPart[j]) {
						j++
					}
					val = attrPart[valStart:j]
				}
			}

			if strings.HasPrefix(name, "on") || name == "srcdoc" || name == "style" {
				t.Fatalf("%s: leaked blocked attribute %q in output %q (raw=%q)", label, name, out, raw)
			}
			if checkNoIDOrName && (name == "id" || name == "name") {
				t.Fatalf("%s: leaked DOM-clobbering attribute %q under DefaultPolicy in output %q (raw=%q)", label, name, out, raw)
			}
			if hasVal {
				decoded := stdhtml.UnescapeString(val)
				if name == "srcset" {
					for _, cand := range strings.Split(decoded, ",") {
						cand = strings.TrimSpace(cand)
						if cand == "" {
							continue
						}
						urlTok := cand
						if sp := strings.IndexAny(cand, " \t\n\r\f"); sp >= 0 {
							urlTok = cand[:sp]
						}
						if hasDangerousScheme(urlTok) {
							t.Fatalf("%s: leaked dangerous srcset URL %q in output %q (raw=%q)", label, cand, out, raw)
						}
					}
				} else if IsURLAttr(name) {
					if hasDangerousScheme(decoded) {
						t.Fatalf("%s: leaked dangerous URL %q in attr %q of output %q (raw=%q)", label, decoded, name, out, raw)
					}
				}
			}
		}
	}
}

func hasDangerousScheme(u string) bool {
	norm := strings.ToLower(stripURLTabsAndNewlines(trimASCIIControlAndSpace(u)))
	if strings.HasPrefix(norm, "javascript:") || strings.HasPrefix(norm, "vbscript:") || strings.HasPrefix(norm, "data:") {
		return true
	}
	ctrlStripped := strings.ToLower(stripASCIIControls(trimASCIIControlAndSpace(u)))
	return strings.HasPrefix(ctrlStripped, "javascript:") ||
		strings.HasPrefix(ctrlStripped, "vbscript:") ||
		strings.HasPrefix(ctrlStripped, "data:")
}

func TestSanitizeMXSSCorpus(t *testing.T) {
	corpus := buildMXSSCorpus()
	if len(corpus) < 50 {
		t.Fatalf("expected at least 50 mXSS regression payloads, got %d", len(corpus))
	}

	hostilePolicy := Policy{
		AllowedTags: map[string]bool{
			"p": true, "div": true, "span": true, "a": true, "img": true, "table": true, "tr": true, "td": true,
			// Attempt to allow forbidden tags; sanitize.HTML must still reject them all.
			"script": true, "style": true, "iframe": true, "object": true, "embed": true,
			"svg": true, "math": true, "template": true, "textarea": true, "title": true, "noscript": true,
			"base": true, "meta": true, "frame": true, "frameset": true, "applet": true,
		},
		AllowedAttrs: map[string]bool{
			"href": true, "src": true, "srcset": true, "title": true, "alt": true,
			"action": true, "formaction": true, "xlink:href": true,
			// Attempt to allow blocked attrs; sanitize.HTML must still reject them all.
			"onclick": true, "onerror": true, "onload": true, "onmouseover": true, "srcdoc": true, "style": true,
		},
	}

	for _, tc := range corpus {
		t.Run(tc.Name, func(t *testing.T) {
			out := HTML(tc.Raw, DefaultPolicy()).String()
			out2 := HTML(out, DefaultPolicy()).String()
			if out2 != out {
				t.Fatalf("DefaultPolicy not idempotent for %s:\n  pass1: %q\n  pass2: %q\n  raw:   %q", tc.Name, out, out2, tc.Raw)
			}
			assertSanitizedHTMLInvariants(t, "DefaultPolicy/"+tc.Name, tc.Raw, out, true)

			// Also verify hostile custom policy cannot bypass forbiddenTags / blocked attrs.
			hout := HTML(tc.Raw, hostilePolicy).String()
			hout2 := HTML(hout, hostilePolicy).String()
			if hout2 != hout {
				t.Fatalf("HostilePolicy not idempotent for %s:\n  pass1: %q\n  pass2: %q\n  raw:   %q", tc.Name, hout, hout2, tc.Raw)
			}
			assertSanitizedHTMLInvariants(t, "HostilePolicy/"+tc.Name, tc.Raw, hout, false)
		})
	}
}

func TestSanitizeMXSSDump(t *testing.T) {
	if os.Getenv("FW_MXSS_DUMP") != "1" {
		t.Skip("set FW_MXSS_DUMP=1 to emit JSON mXSS corpus pairs for browser differential testing")
	}

	corpus := buildMXSSCorpus()
	entries := make([]mxssDumpEntry, 0, len(corpus))
	for _, tc := range corpus {
		san := HTML(tc.Raw, DefaultPolicy()).String()
		san2 := HTML(san, DefaultPolicy()).String()
		if san2 != san {
			t.Fatalf("non-idempotent output for %s: %q != %q", tc.Name, san, san2)
		}
		entries = append(entries, mxssDumpEntry{
			Name:            tc.Name,
			Raw:             tc.Raw,
			Sanitized:       san,
			DoubleSanitized: san2,
		})
	}

	encoded, err := json.Marshal(entries)
	if err != nil {
		t.Fatalf("marshal mXSS dump: %v", err)
	}
	fmt.Printf("MXSS_DUMP_JSON:%s\n", encoded)
}

func FuzzSanitizeHTMLIdempotent(f *testing.F) {
	for _, tc := range buildMXSSCorpus() {
		f.Add(tc.Raw)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		first := HTML(raw, DefaultPolicy()).String()
		second := HTML(first, DefaultPolicy()).String()
		if second != first {
			t.Fatalf("HTML not idempotent:\n  raw:    %q\n  first:  %q\n  second: %q", raw, first, second)
		}
		assertSanitizedHTMLInvariants(t, "FuzzSanitizeHTMLIdempotent", raw, first, true)
	})
}
