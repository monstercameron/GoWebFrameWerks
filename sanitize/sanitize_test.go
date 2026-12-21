package sanitize

import "testing"

func TestTrustedHTML(t *testing.T) {
	raw := `<div class="hero">hello</div>`
	safe := TrustedHTML(raw)
	if got, want := safe.String(), raw; got != want {
		t.Fatalf("TrustedHTML(%q).String() = %q, want %q", raw, got, want)
	}
}

func TestURL(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantSafe string
		wantOK   bool
	}{
		{name: "empty", raw: "", wantSafe: "", wantOK: true},
		{name: "whitespace_only", raw: " \t\n\r ", wantSafe: "", wantOK: true},
		{name: "control_only", raw: "\x00\x01\x1f", wantSafe: "", wantOK: true},
		{name: "http", raw: "http://example.com/path?a=1", wantSafe: "http://example.com/path?a=1", wantOK: true},
		{name: "https", raw: "https://example.com/a#b", wantSafe: "https://example.com/a#b", wantOK: true},
		{name: "https_upper", raw: "HTTPS://example.com", wantSafe: "HTTPS://example.com", wantOK: true},
		{name: "mailto", raw: "mailto:user@example.com", wantSafe: "mailto:user@example.com", wantOK: true},
		{name: "tel", raw: "tel:+15551234567", wantSafe: "tel:+15551234567", wantOK: true},
		{name: "relative_root", raw: "/foo/bar", wantSafe: "/foo/bar", wantOK: true},
		{name: "relative_dot", raw: "./a/b", wantSafe: "./a/b", wantOK: true},
		{name: "relative_parent", raw: "../a/b", wantSafe: "../a/b", wantOK: true},
		{name: "relative_fragment", raw: "#frag", wantSafe: "#frag", wantOK: true},
		{name: "relative_query", raw: "?q=1&b=2", wantSafe: "?q=1&b=2", wantOK: true},
		{name: "relative_bare_file", raw: "page.html", wantSafe: "page.html", wantOK: true},
		{name: "relative_subdir_colon", raw: "docs/a:b.html", wantSafe: "docs/a:b.html", wantOK: true},
		// Protocol-relative URLs start with '/' and are permitted by the '/' relative prefix rule.
		{name: "protocol_relative", raw: "//evil.com/path", wantSafe: "//evil.com/path", wantOK: true},
		{name: "javascript_plain", raw: "javascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "javascript_mixed_case_spaces", raw: "  JaVaScRiPt:alert(1)  ", wantSafe: "about:blank", wantOK: false},
		{name: "javascript_control_chars", raw: "\tjava\nscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "javascript_internal_tab", raw: "java\tscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "javascript_internal_lf", raw: "java\nscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "javascript_internal_cr", raw: "java\rscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "javascript_nul_del", raw: "java\x00\x7fscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "http_control_in_scheme", raw: "ht\x00tp://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "https_del_in_scheme", raw: "http\x7fs://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "https_internal_tab_in_scheme", raw: "ht\ttp://example.com", wantSafe: "http://example.com", wantOK: true},
		{name: "https_internal_tab_in_path", raw: "https://example.com/a\tb", wantSafe: "https://example.com/ab", wantOK: true},
		{name: "https_internal_lf_in_path", raw: "https://example.com/a\nb", wantSafe: "https://example.com/ab", wantOK: true},
		{name: "https_space_after_colon", raw: "https: foo", wantSafe: "https: foo", wantOK: true},
		{name: "http_leading_colon_relative", raw: ":foo", wantSafe: "about:blank", wantOK: false},
		{name: "https_trailing_space", raw: "https://example.com/a ", wantSafe: "https://example.com/a", wantOK: true},
		{name: "http_tab_without_colon", raw: "http\tfoo", wantSafe: "httpfoo", wantOK: true},
		{name: "https_colon_then_tab", raw: "https:\tfoo", wantSafe: "https:foo", wantOK: true},
		{name: "vbscript", raw: "vbscript:msgbox(1)", wantSafe: "about:blank", wantOK: false},
		{name: "data_html", raw: "data:text/html,<script>alert(1)</script>", wantSafe: "about:blank", wantOK: false},
		{name: "data_svg", raw: "data:image/svg+xml,<svg onload=alert(1)>", wantSafe: "about:blank", wantOK: false},
		{name: "data_png", raw: "data:image/png;base64,iVBORw0KGgo=", wantSafe: "about:blank", wantOK: false},
		{name: "file_scheme", raw: "file:///etc/passwd", wantSafe: "about:blank", wantOK: false},
		// Entity-encoded colon has no literal ':' so URL() treats it as a relative path;
		// HTML() unescapes entities before calling URL().
		{name: "entity_colon_raw_url", raw: "javascript&colon;alert(1)", wantSafe: "javascript&colon;alert(1)", wantOK: true},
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

func TestIsURLAttr(t *testing.T) {
	tests := []struct {
		attr string
		want bool
	}{
		{attr: "href", want: true},
		{attr: " href ", want: true},
		{attr: "HREF", want: true},
		{attr: "xlink:href", want: true},
		{attr: "src", want: true},
		{attr: "srcset", want: false},
		{attr: "action", want: true},
		{attr: "formaction", want: true},
		{attr: "poster", want: true},
		{attr: "cite", want: true},
		{attr: "class", want: false},
		{attr: "id", want: false},
		{attr: "title", want: false},
		{attr: "data-href", want: false},
		{attr: "", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.attr, func(t *testing.T) {
			if got := IsURLAttr(tc.attr); got != tc.want {
				t.Errorf("IsURLAttr(%q) = %v, want %v", tc.attr, got, tc.want)
			}
		})
	}
}

func TestIsBlockedAttr(t *testing.T) {
	tests := []struct {
		name string
		attr string
		want bool
	}{
		{name: "onclick", attr: "onclick", want: true},
		{name: "onload_upper", attr: "ONLOAD", want: true},
		{name: "onpointerenter", attr: "onpointerenter", want: true},
		{name: "padded_onclick", attr: " \tOnClick\n", want: true},
		{name: "control_char_onclick", attr: "\x00onclick", want: true},
		{name: "srcdoc", attr: "srcdoc", want: true},
		{name: "srcdoc_upper", attr: "SRCDOC", want: true},
		{name: "srcdoc_padded", attr: "  srcdoc  ", want: true},
		{name: "empty", attr: "", want: true},
		{name: "whitespace_only", attr: "   ", want: true},
		// All on* attributes are blocked uniformly by prefix.
		{name: "online_prefix", attr: "online", want: true},
		{name: "once_prefix", attr: "once", want: true},
		{name: "href", attr: "href", want: false},
		{name: "class", attr: "class", want: false},
		{name: "data_on", attr: "data-on", want: false},
		{name: "o_single", attr: "o", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsBlockedAttr(tc.attr); got != tc.want {
				t.Errorf("IsBlockedAttr(%q) = %v, want %v", tc.attr, got, tc.want)
			}
		})
	}
}

func TestSrcset(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "whitespace_only", raw: " \t\n ", want: ""},
		{name: "safe_single", raw: "/a.png 1x", want: "/a.png 1x"},
		{name: "safe_multi", raw: "https://cdn.example/a.png 1x, https://cdn.example/b.png 2x", want: "https://cdn.example/a.png 1x, https://cdn.example/b.png 2x"},
		{name: "drop_javascript_candidate", raw: "ok.png 1x, javascript:alert(1) 2x", want: "ok.png 1x"},
		{name: "drop_internal_tab_js", raw: "java\tscript:alert(1) 1x, ok.png 2x", want: "ok.png 2x"},
		{name: "drop_first_vbscript", raw: "vbscript:msgbox(1) 1x, ok.png 2x", want: "ok.png 2x"},
		{name: "drop_data_with_comma", raw: "data:text/html,<script>alert(1)</script> 1x, ok.png 2x", want: "ok.png 2x"},
		{name: "drop_data_base64_comma", raw: "data:image/png;base64,iVBORw0KGgo=, ok.png 2x", want: "ok.png 2x"},
		{name: "preserve_encoded_query_comma", raw: "https://cdn.example/img?w=400%2Ch=300 400w, https://cdn.example/img?w=800%2Ch=600 800w", want: "https://cdn.example/img?w=400%2Ch=300 400w, https://cdn.example/img?w=800%2Ch=600 800w"},
		{name: "no_descriptors", raw: "a.png, b.png", want: "a.png, b.png"},
		{name: "no_space_after_descriptor_comma", raw: "a.png 1x,javascript:alert(1) 2x,b.png 3x", want: "a.png 1x, b.png 3x"},
		{name: "comma_without_space_data_svg", raw: "https://ok.com/a.png,data:image/svg+xml,<svg> 2x", want: "https://ok.com/a.png"},
		{name: "comma_without_space_javascript", raw: "https://ok.com/a.png,javascript:alert(1) 2x", want: "https://ok.com/a.png"},
		{name: "comma_without_space_js_then_safe", raw: "https://ok.com/a.png,javascript:alert(1),https://ok.com/b.png 2x", want: "https://ok.com/a.png, https://ok.com/b.png 2x"},
		{name: "comma_without_space_vbscript", raw: "https://ok.com/a.png,vbscript:msgbox(1) 2x", want: "https://ok.com/a.png"},
		{name: "comma_without_space_data_upper_then_safe", raw: "https://ok.com/a.png,DATA:text/html,<script> 2x,https://ok.com/b.png 3x", want: "https://ok.com/a.png, https://ok.com/b.png 3x"},
		{name: "all_unsafe", raw: "javascript:alert(1) 1x, data:text/html,hi 2x", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Srcset(tc.raw); got != tc.want {
				t.Errorf("Srcset(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestHTML(t *testing.T) {
	customPolicy := Policy{
		AllowedTags:  map[string]bool{"b": true, "span": true, "input": true, "script": true, "svg": true, "base": true, "meta": true, "textarea": true, "title": true, "iframe": true},
		AllowedAttrs: map[string]bool{"class": true, "disabled": true, "onclick": true, "srcdoc": true, "style": true, "href": true, "http-equiv": true, "content": true},
	}

	tests := []struct {
		name   string
		raw    string
		policy Policy
		want   string
	}{
		{
			name:   "default_policy_nil_tags",
			raw:    `<p>Hello <b>world</b></p>`,
			policy: Policy{},
			want:   `<p>Hello <b>world</b></p>`,
		},
		{
			name:   "strip_script_body",
			raw:    `<p>Before</p><script>alert(1)</script><p>After</p>`,
			policy: DefaultPolicy(),
			want:   `<p>Before</p><p>After</p>`,
		},
		{
			name:   "strip_iframe_and_style",
			raw:    `<iframe src="https://evil.com">fallback</iframe><style>body{display:none}</style><b>ok</b>`,
			policy: DefaultPolicy(),
			want:   `<b>ok</b>`,
		},
		{
			name:   "strip_svg_onload",
			raw:    `<svg onload="alert(1)"><circle cx="5"/></svg><p>safe</p>`,
			policy: DefaultPolicy(),
			want:   `<p>safe</p>`,
		},
		{
			name:   "self_closing_drop_content_tag",
			raw:    `<svg/><p>after</p>`,
			policy: DefaultPolicy(),
			want:   `<p>after</p>`,
		},
		{
			name:   "javascript_href_sanitized",
			raw:    `<a href="javascript:alert(1)" title="go">click</a>`,
			policy: DefaultPolicy(),
			want:   `<a href="about:blank" title="go">click</a>`,
		},
		{
			name:   "entity_javascript_href_sanitized",
			raw:    `<a href="javascript&colon;alert(1)">click</a>`,
			policy: DefaultPolicy(),
			want:   `<a href="about:blank">click</a>`,
		},
		{
			name:   "safe_link_and_img",
			raw:    `<a href="https://example.com" rel="noopener">link</a><img src="/logo.png" alt="logo">`,
			policy: DefaultPolicy(),
			want:   `<a href="https://example.com" rel="noopener">link</a><img src="/logo.png" alt="logo">`,
		},
		{
			name:   "unquoted_and_single_quoted_attrs",
			raw:    `<td colspan=2 title='hi'>cell</td>`,
			policy: DefaultPolicy(),
			want:   `<td colspan="2" title="hi">cell</td>`,
		},
		{
			name:   "stray_slash_in_attrs_no_hang",
			raw:    `<p/onclick=alert(1) title="ok">hi</p><p / id="no">x</p>`,
			policy: DefaultPolicy(),
			want:   `<p title="ok">hi</p><p>x</p>`,
		},
		{
			name:   "quoted_gt_in_attr",
			raw:    `<a title="a>b" href="/x">ok</a>`,
			policy: DefaultPolicy(),
			want:   `<a title="a&gt;b" href="/x">ok</a>`,
		},
		{
			name:   "comments_stripped",
			raw:    `<!-- hidden --><p>visible</p><!-- unclosed`,
			policy: DefaultPolicy(),
			want:   `<p>visible</p>`,
		},
		{
			name:   "empty_and_malformed_tags",
			raw:    `<></><!><p>hi<b`,
			policy: DefaultPolicy(),
			want:   `&lt;&gt;&lt;/&gt;<p>hi&lt;b</p>`,
		},
		{
			name:   "nested_and_mismatched_closing_tags",
			raw:    `<p><b><i>text</p>`,
			policy: DefaultPolicy(),
			want:   `<p><b><i>text</i></b></p>`,
		},
		{
			name:   "self_closing_allowed_tag",
			raw:    `<span title="x"/>after`,
			policy: DefaultPolicy(),
			want:   `<span title="x">after</span>`,
		},
		{
			name:   "disallowed_tag_unwrapped",
			raw:    `<custom>keep text</custom>`,
			policy: DefaultPolicy(),
			want:   `keep text`,
		},
		{
			name:   "entities_in_text_remain_escaped",
			raw:    `<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>`,
			policy: DefaultPolicy(),
			want:   `<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>`,
		},
		{
			name:   "custom_policy_still_blocks_on_and_srcdoc",
			raw:    `<span class="ok" onclick="evil()" srcdoc="<p>x</p>">hi</span><input disabled>`,
			policy: customPolicy,
			want:   `<span class="ok">hi</span><input disabled>`,
		},
		{
			name:   "attr_empty_name_before_equals",
			raw:    `<p =ignored title="ok">hi</p>`,
			policy: DefaultPolicy(),
			want:   `<p title="ok">hi</p>`,
		},
		{
			name:   "strip_inline_style_attr_default_and_custom",
			raw:    `<span class="ok" style="background:url(javascript:alert(1))">hi</span>`,
			policy: customPolicy,
			want:   `<span class="ok">hi</span>`,
		},
		{
			name:   "srcset_sanitized_in_img",
			raw:    `<img src="/ok.png" srcset="ok.png 1x, javascript:alert(1) 2x" alt="img">`,
			policy: DefaultPolicy(),
			want:   `<img src="/ok.png" srcset="ok.png 1x" alt="img">`,
		},
		{
			name:   "srcset_all_unsafe_omitted",
			raw:    `<img src="/ok.png" srcset="javascript:alert(1) 1x">`,
			policy: DefaultPolicy(),
			want:   `<img src="/ok.png">`,
		},
		{
			name:   "strip_svg_animate_href_bypass",
			raw:    `<svg><animate attributeName=href values=javascript:alert(1)></svg><p>ok</p>`,
			policy: DefaultPolicy(),
			want:   `<p>ok</p>`,
		},
		{
			name:   "strip_nested_svg",
			raw:    `<svg><svg></svg><animate attributeName=href values=javascript:alert(1)></svg><p>ok</p>`,
			policy: DefaultPolicy(),
			want:   `<p>ok</p>`,
		},
		{
			name:   "strip_base_and_meta_preserve_following",
			raw:    `<base href="https://evil.example/"><meta http-equiv="refresh" content="0;url=javascript:alert(1)"><p>safe</p>`,
			policy: DefaultPolicy(),
			want:   `<p>safe</p>`,
		},
		{
			name:   "strip_raw_text_script_with_angle_brackets",
			raw:    `<script>var x = "<a attr='1";</script><p>after</p>`,
			policy: DefaultPolicy(),
			want:   `<p>after</p>`,
		},
		{
			name:   "custom_policy_cannot_enable_dangerous_tags",
			raw:    `<script>alert(1)</script><svg><circle/></svg><base href="/x"><meta http-equiv="refresh"><iframe src="/x">no</iframe><textarea>x</textarea><title>t</title><b>ok</b>`,
			policy: customPolicy,
			want:   `<b>ok</b>`,
		},
		{
			name:   "strip_applet_frame_frameset_math_template_noscript",
			raw:    `<applet>a</applet><frame src="/x"><frameset><frame src="/y"></frameset><math><mi>x</mi></math><template><script>1</script></template><noscript>no</noscript><p>done</p>`,
			policy: DefaultPolicy(),
			want:   `<p>done</p>`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := HTML(tc.raw, tc.policy).String()
			if got != tc.want {
				t.Errorf("HTML(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestSanitizeMutationHardening(t *testing.T) {
	// 1. Srcset invalid non-digit width descriptor (kills isValidSrcsetDescToken false->true).
	if got := Srcset("/img/a.png 12aw, /img/b.png 200w"); got != "/img/b.png 200w" {
		t.Fatalf("Srcset invalid width descriptor: got %q, want %q", got, "/img/b.png 200w")
	}
	// 2. Data scheme with space inside should NOT match startsWithDataScheme if space isn't skipped,
	// while control chars like \t ARE skipped.
	if got := Srcset("data:text/html;base64,abc 1x, /ok.png 2x"); got != "/ok.png 2x" {
		t.Fatalf("Srcset data scheme: got %q", got)
	}
	// 3. 6-letter non-mailto schemes must be rejected (kills isSafeURLSchemeASCII &&->||).
	for _, bad := range []string{"mailtx:a", "maixto:a", "xailto:a", "script:a"} {
		if safe, ok := URL(bad); ok || safe != "about:blank" {
			t.Fatalf("URL(%q) = (%q, %v), want (about:blank, false)", bad, safe, ok)
		}
	}
	// 4. Raw-text closing tag with trailing spaces before '>' (kills findClosingTagEnd + -> -).
	if got := HTML("<script>bad</script   ><p>ok</p>", DefaultPolicy()).String(); got != "<p>ok</p>" {
		t.Fatalf("HTML closing script with spaces: got %q, want <p>ok</p>", got)
	}
	// 5. DefaultPolicy allowlist tags (including em, u, s, table/thead/tbody/tfoot/tr/th/td).
	pol := DefaultPolicy()
	for _, tag := range []string{"p", "br", "hr", "b", "i", "strong", "em", "u", "s", "code", "pre", "table", "thead", "tbody", "tfoot", "tr", "th", "td", "img"} {
		if !pol.AllowedTags[tag] {
			t.Fatalf("DefaultPolicy missing expected allowed tag %q", tag)
		}
	}
}

func TestURLRejectsBlobAndDataStrings(t *testing.T) {
	for _, raw := range []string{
		"blob:http://localhost/0f9b6c1e",
		"BLOB:http://localhost/0f9b6c1e",
		" blob:http://localhost/0f9b6c1e",
		"data:image/png;base64,iVBORw0KGgo=",
		"data:text/html,<script>1</script>",
	} {
		t.Run(raw, func(t *testing.T) {
			if got, ok := URL(raw); ok || got != "about:blank" {
				t.Errorf("URL(%q) = (%q, %v), want (\"about:blank\", false)", raw, got, ok)
			}
		})
	}
}
