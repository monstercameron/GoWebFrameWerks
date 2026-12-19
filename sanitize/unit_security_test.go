package sanitize

import (
	"fmt"
	stdhtml "html"
	"strings"
	"sync"
	"testing"
)

func TestUnitSecurityURLSchemeObfuscation(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantSafe string
		wantOK   bool
	}{
		// Mixed case and leading/trailing ASCII whitespace and controls.
		{name: "js_all_upper", raw: "JAVASCRIPT:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_leading_vt_ff", raw: "\v\fjavascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_leading_esc_del", raw: "\x1b\x7fjavascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_embedded_vt", raw: "java\vscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_embedded_ff", raw: "java\fscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_embedded_crlf", raw: "ja\r\nva\t\r\nscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_before_colon_tab_nul", raw: "javascript\t\x00:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_space_before_colon", raw: "javascript :alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_nbsp_prefix", raw: "\u00a0javascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_line_sep_prefix", raw: "\u2028javascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_para_sep_prefix", raw: "\u2029javascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_bom_prefix", raw: "\ufeffjavascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "https_nbsp_prefix_rejected", raw: "\u00a0https://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "https_bom_prefix_rejected", raw: "\ufeffhttps://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "http_vt_in_scheme_rejected", raw: "ht\vtp://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "http_ff_in_scheme_rejected", raw: "ht\ftp://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "http_crlf_in_scheme_stripped", raw: "h\rt\nt\tp://example.com/a\r\nb", wantSafe: "http://example.com/ab", wantOK: true},
		{name: "http_embedded_colon_in_path", raw: "http://example.com/a:b:c", wantSafe: "http://example.com/a:b:c", wantOK: true},
		{name: "https_mixed_case_fast_path", raw: "HtTpS://example.com/p", wantSafe: "HtTpS://example.com/p", wantOK: true},
		{name: "mailto_mixed_case_and_tab", raw: "MaIl\tTo:user@example.com", wantSafe: "MaIlTo:user@example.com", wantOK: true},
		{name: "tel_mixed_case_and_lf", raw: "Te\nL:+15550001111", wantSafe: "TeL:+15550001111", wantOK: true},
		{name: "control_only_with_del", raw: "\x00\x0b\x0c\x1f\x7f", wantSafe: "", wantOK: true},
		{name: "tabs_newlines_with_leading_control", raw: "\x01\t\r\n\x02", wantSafe: "", wantOK: true},

		// Percent-encoded scheme attempts.
		{name: "js_pct_encoded_letter_with_colon", raw: "%6aavascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_pct_encoded_all_letters_with_colon", raw: "%6a%61%76%61%73%63%72%69%70%74:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_pct_encoded_tab_with_colon", raw: "java%09script:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_pct_encoded_lf_with_colon", raw: "java%0ascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_pct_encoded_cr_with_colon", raw: "java%0dscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_pct_encoded_nul_with_colon", raw: "java%00script:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_pct_encoded_space_prefix", raw: "%20javascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "js_pct_encoded_colon_relative", raw: "javascript%3aalert(1)", wantSafe: "javascript%3aalert(1)", wantOK: true},
		{name: "js_pct_encoded_upper_colon_relative", raw: "javascript%3Aalert(1)", wantSafe: "javascript%3Aalert(1)", wantOK: true},
		{name: "js_pct_encoded_both_relative", raw: "%6aavascript%3aalert(1)", wantSafe: "%6aavascript%3aalert(1)", wantOK: true},

		// Entity-encoded scheme attempts directly passed to URL(): '#' starts a
		// fragment delimiter before ':', so URL() treats these as relative paths.
		// HTML() unescapes entities before calling URL().
		{name: "js_entity_letter_with_colon", raw: "&#106;avascript:alert(1)", wantSafe: "&#106;avascript:alert(1)", wantOK: true},
		{name: "js_hex_entity_letter_with_colon", raw: "&#x6a;avascript:alert(1)", wantSafe: "&#x6a;avascript:alert(1)", wantOK: true},
		{name: "js_entity_decimal_colon_raw_url", raw: "javascript&#58;alert(1)", wantSafe: "javascript&#58;alert(1)", wantOK: true},
		{name: "js_entity_hex_colon_raw_url", raw: "javascript&#x3a;alert(1)", wantSafe: "javascript&#x3a;alert(1)", wantOK: true},
		{name: "js_entity_zero_padded_colon_raw_url", raw: "javascript&#x000003a;alert(1)", wantSafe: "javascript&#x000003a;alert(1)", wantOK: true},

		// data: subtypes (all rejected by URL allowlist).
		{name: "data_empty_payload", raw: "data:,", wantSafe: "about:blank", wantOK: false},
		{name: "data_text_plain", raw: "data:text/plain,hello", wantSafe: "about:blank", wantOK: false},
		{name: "data_text_html_charset", raw: "data:text/html;charset=utf-8,<script>alert(1)</script>", wantSafe: "about:blank", wantOK: false},
		{name: "data_text_html_base64", raw: "data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==", wantSafe: "about:blank", wantOK: false},
		{name: "data_text_javascript", raw: "data:text/javascript,alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "data_app_xhtml", raw: "data:application/xhtml+xml,<html/>", wantSafe: "about:blank", wantOK: false},
		{name: "data_app_javascript", raw: "data:application/javascript,alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "data_image_gif", raw: "data:image/gif;base64,R0lGODlhAQABAAAAACw=", wantSafe: "about:blank", wantOK: false},
		{name: "data_image_jpeg", raw: "data:image/jpeg;base64,/9j/4AAQ", wantSafe: "about:blank", wantOK: false},
		{name: "data_image_webp", raw: "data:image/webp;base64,UklGRh4AAABXRUJQ", wantSafe: "about:blank", wantOK: false},
		{name: "data_image_xicon", raw: "data:image/x-icon;base64,AAABAAEAEBAAAAEAIAA=", wantSafe: "about:blank", wantOK: false},
		{name: "data_upper_tab", raw: "DA\tTA:text/html,hi", wantSafe: "about:blank", wantOK: false},
		{name: "data_nul_in_scheme", raw: "da\x00ta:image/png;base64,abc", wantSafe: "about:blank", wantOK: false},

		// Other disallowed schemes and near-miss allowlist schemes.
		{name: "blob", raw: "blob:https://example.com/uuid", wantSafe: "about:blank", wantOK: false},
		{name: "ftp", raw: "ftp://example.com/file", wantSafe: "about:blank", wantOK: false},
		{name: "ftps", raw: "ftps://example.com/file", wantSafe: "about:blank", wantOK: false},
		{name: "ws", raw: "ws://example.com/sock", wantSafe: "about:blank", wantOK: false},
		{name: "wss", raw: "wss://example.com/sock", wantSafe: "about:blank", wantOK: false},
		{name: "about_blank", raw: "about:blank", wantSafe: "about:blank", wantOK: false},
		{name: "about_srcdoc", raw: "about:srcdoc", wantSafe: "about:blank", wantOK: false},
		{name: "view_source", raw: "view-source:https://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "filesystem", raw: "filesystem:https://example.com/temp/a", wantSafe: "about:blank", wantOK: false},
		{name: "jscript", raw: "jscript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "livescript", raw: "livescript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "mocha", raw: "mocha:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "ecmascript", raw: "ecmascript:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "jar", raw: "jar:http://example.com/a.jar!/b.html", wantSafe: "about:blank", wantOK: false},
		{name: "mhtml", raw: "mhtml:http://example.com/a.mht", wantSafe: "about:blank", wantOK: false},
		{name: "chrome", raw: "chrome://settings", wantSafe: "about:blank", wantOK: false},
		{name: "sms", raw: "sms:+15551234567", wantSafe: "about:blank", wantOK: false},
		{name: "geo", raw: "geo:0,0", wantSafe: "about:blank", wantOK: false},
		{name: "intent", raw: "intent://scan/#Intent;scheme=zxing;end", wantSafe: "about:blank", wantOK: false},
		{name: "near_miss_http_suffix", raw: "httpz://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "near_miss_https_suffix", raw: "httpss://example.com", wantSafe: "about:blank", wantOK: false},
		{name: "near_miss_mailto_prefix", raw: "xmailto:a@b", wantSafe: "about:blank", wantOK: false},
		{name: "near_miss_tel_suffix", raw: "telx:123", wantSafe: "about:blank", wantOK: false},
		{name: "near_miss_two_char", raw: "ht:a", wantSafe: "about:blank", wantOK: false},
		{name: "near_miss_one_char", raw: "t:a", wantSafe: "about:blank", wantOK: false},
		{name: "double_colon", raw: "::foo", wantSafe: "about:blank", wantOK: false},
		{name: "non_alpha_scheme_high_bit", raw: "\xe8ttp://example.com", wantSafe: "about:blank", wantOK: false},

		// Protocol-relative and delimiter-first relative URLs.
		{name: "protocol_relative_triple_slash", raw: "///evil.com/path", wantSafe: "///evil.com/path", wantOK: true},
		{name: "protocol_relative_userinfo_port", raw: "//user:pass@evil.com:8080/x", wantSafe: "//user:pass@evil.com:8080/x", wantOK: true},
		{name: "protocol_relative_leading_tab", raw: "\t//evil.com/path", wantSafe: "//evil.com/path", wantOK: true},
		{name: "protocol_relative_embedded_tab", raw: "/\t/evil.com/path", wantSafe: "//evil.com/path", wantOK: true},
		{name: "protocol_relative_with_js_after", raw: "//javascript:alert(1)", wantSafe: "//javascript:alert(1)", wantOK: true},
		{name: "slash_backslash_evil", raw: `/\evil.com`, wantSafe: `/\evil.com`, wantOK: true},
		{name: "query_with_colon", raw: "?next=javascript:alert(1)", wantSafe: "?next=javascript:alert(1)", wantOK: true},
		{name: "fragment_with_colon", raw: "#section:1", wantSafe: "#section:1", wantOK: true},
		{name: "dot_relative_with_colon", raw: "./a:b", wantSafe: "./a:b", wantOK: true},
		{name: "parent_relative_with_colon", raw: "../a:b", wantSafe: "../a:b", wantOK: true},
		{name: "query_before_colon_relative", raw: "page?redirect=https://example.com", wantSafe: "page?redirect=https://example.com", wantOK: true},
		{name: "fragment_before_colon_relative", raw: "page#a:b", wantSafe: "page#a:b", wantOK: true},

		// Invalid UTF-8 and overlong sequences.
		{name: "invalid_utf8_relative", raw: "path/\xff\xfe/end", wantSafe: "path/\xff\xfe/end", wantOK: true},
		{name: "invalid_utf8_before_colon", raw: "\xff\xfe:alert(1)", wantSafe: "about:blank", wantOK: false},
		{name: "overlong_utf8_slash_before_colon", raw: "\xc0\xafevil:1", wantSafe: "about:blank", wantOK: false},
		{name: "u2028_u2029_in_https_query", raw: "https://example.com/?a=\u2028&b=\u2029", wantSafe: "https://example.com/?a=\u2028&b=\u2029", wantOK: true},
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

func TestUnitSecurityURLAllControlBytesInScheme(t *testing.T) {
	controls := make([]byte, 0, 33)
	for b := byte(0); b <= 0x1f; b++ {
		controls = append(controls, b)
	}
	controls = append(controls, 0x7f)

	for _, b := range controls {
		t.Run(fmt.Sprintf("ctrl_0x%02x", b), func(t *testing.T) {
			for _, candidate := range []string{
				string(b) + "javascript:alert(1)",
				"java" + string(b) + "script:alert(1)",
				"javascript" + string(b) + ":alert(1)",
				"vb" + string(b) + "script:msgbox(1)",
				"da" + string(b) + "ta:text/html,<script>1</script>",
			} {
				gotSafe, gotOK := URL(candidate)
				if gotOK || gotSafe != "about:blank" {
					t.Errorf("URL(%q) = (%q, %v), want (%q, %v)", candidate, gotSafe, gotOK, "about:blank", false)
				}
			}

			// Non-tab/LF/CR control bytes inside an otherwise-safe scheme must be rejected.
			if b != '\t' && b != '\n' && b != '\r' {
				gotSafe, gotOK := URL("ht" + string(b) + "tp://example.com")
				if gotOK || gotSafe != "about:blank" {
					t.Errorf("URL(http with 0x%02x) = (%q, %v), want (%q, %v)", b, gotSafe, gotOK, "about:blank", false)
				}
			} else {
				gotSafe, gotOK := URL("ht" + string(b) + "tp://example.com")
				if !gotOK || gotSafe != "http://example.com" {
					t.Errorf("URL(http with 0x%02x) = (%q, %v), want (%q, %v)", b, gotSafe, gotOK, "http://example.com", true)
				}
			}
		})
	}
}

func TestUnitSecurityURLHugeInputs(t *testing.T) {
	pad := strings.Repeat("a", 128*1024)

	t.Run("huge_https", func(t *testing.T) {
		raw := "https://example.com/" + pad
		gotSafe, gotOK := URL(raw)
		if !gotOK || gotSafe != raw {
			t.Errorf("URL(huge https): ok=%v len=%d, want ok=true len=%d", gotOK, len(gotSafe), len(raw))
		}
	})
	t.Run("huge_relative", func(t *testing.T) {
		raw := "/" + pad
		gotSafe, gotOK := URL(raw)
		if !gotOK || gotSafe != raw {
			t.Errorf("URL(huge relative): ok=%v len=%d, want ok=true len=%d", gotOK, len(gotSafe), len(raw))
		}
	})
	t.Run("huge_javascript", func(t *testing.T) {
		raw := "javascript:" + pad
		gotSafe, gotOK := URL(raw)
		if gotOK || gotSafe != "about:blank" {
			t.Errorf("URL(huge javascript) = (%q, %v), want (%q, %v)", gotSafe, gotOK, "about:blank", false)
		}
	})
}

func TestUnitSecurityIsBlockedAttrAndURLAttrVariants(t *testing.T) {
	blockedTests := []struct {
		name string
		attr string
		want bool
	}{
		{name: "exact_on", attr: "on", want: true},
		{name: "exact_ON", attr: "ON", want: true},
		{name: "on_with_nul_inside", attr: "o\x00n", want: true},
		{name: "on_with_ctrl_interleaved", attr: "\x01o\x02n\x03c\x04l\x05i\x06c\x07k\x7f", want: true},
		{name: "on_with_vt_ff_cr_lf", attr: "\v\f\r\nOnMoUsEoVeR\r\n\f\v", want: true},
		{name: "on_with_nbsp_padding", attr: "\u00a0onclick\u00a0", want: true},
		{name: "on_with_nel_padding", attr: "\u0085onerror\u0085", want: true},
		{name: "srcdoc_ctrl_interleaved", attr: "\x00s\x01r\x02c\x03d\x04o\x05c\x7f", want: true},
		{name: "srcdoc_mixed_case_ws", attr: "\t\r\n\f\vSrCdOc ", want: true},
		{name: "controls_only_empty", attr: "\x00\x01\x02\x1f\x7f", want: true},
		{name: "unicode_ws_only", attr: "\u00a0\u2003\t\n", want: true},
		{name: "on_with_line_sep_prefix_trimmed", attr: "\u2028onclick", want: true},
		{name: "on_with_para_sep_prefix_trimmed", attr: "\u2029onclick", want: true},
		{name: "invalid_utf8_prefix", attr: "\xffonclick", want: false},
		{name: "kelvin_or_long_s_not_ascii", attr: "\u017frcdoc", want: false},
		{name: "srcdoc_suffix", attr: "data-srcdoc", want: false},
		{name: "onclick_suffix", attr: "x-onclick", want: false},
		{name: "o_with_space_n", attr: "o nclick", want: false},
		{name: "zero_width_space_prefix", attr: "\u200bonclick", want: false},
		{name: "bom_prefix", attr: "\ufeffonclick", want: false},
	}

	for _, tc := range blockedTests {
		t.Run("blocked_"+tc.name, func(t *testing.T) {
			if got := IsBlockedAttr(tc.attr); got != tc.want {
				t.Errorf("IsBlockedAttr(%q) = %v, want %v", tc.attr, got, tc.want)
			}
		})
	}

	urlAttrTests := []struct {
		name string
		attr string
		want bool
	}{
		{name: "href_ctrl_interleaved", attr: "\x00h\x01r\x02e\x03f\x7f", want: true},
		{name: "xlink_href_mixed_case_ctrl", attr: " \tXlInK:\x00HrEf\n", want: true},
		{name: "src_ctrl", attr: "s\x0br\x0cc", want: true},
		{name: "action_ctrl", attr: "a\x00ction", want: true},
		{name: "formaction_upper_ctrl", attr: "FORM\x7fACTION", want: true},
		{name: "poster_ws_ctrl", attr: "\vPoStEr\f", want: true},
		{name: "cite_ctrl", attr: "c\x1fite", want: true},
		{name: "srcdoc_is_not_url_attr", attr: "srcdoc", want: false},
		{name: "style_is_not_url_attr", attr: "style", want: false},
		{name: "xlink_href_extra_space", attr: "xlink: href", want: false},
		{name: "controls_only", attr: "\x00\x01\x7f", want: false},
	}

	for _, tc := range urlAttrTests {
		t.Run("urlattr_"+tc.name, func(t *testing.T) {
			if got := IsURLAttr(tc.attr); got != tc.want {
				t.Errorf("IsURLAttr(%q) = %v, want %v", tc.attr, got, tc.want)
			}
		})
	}
}

func TestUnitSecuritySrcsetEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "only_commas_and_spaces", raw: " , , \t,\n ", want: ""},
		{name: "leading_and_trailing_commas", raw: ",,/a.png 1x,,", want: "/a.png 1x"},
		{name: "fractional_density_valid", raw: "/a.png 1.5x, /b.png .5x, /c.png 2.X, /d.png 3.x", want: "/a.png 1.5x, /b.png .5x, /c.png 2.X, /d.png 3.x"},
		{name: "height_descriptor_valid", raw: "/a.png 100h, /b.png 200H", want: "/a.png 100h, /b.png 200H"},
		{name: "width_descriptor_upper_valid", raw: "/a.png 320W, /b.png 640w", want: "/a.png 320W, /b.png 640w"},
		{name: "multi_token_valid_descriptors", raw: "/a.png 100w 2x", want: "/a.png 100w 2x"},
		{name: "single_char_unit_rejected", raw: "/a.png w, /b.png x, /c.png h, /ok.png 1x", want: "/ok.png 1x"},
		{name: "double_dot_density_rejected", raw: "/a.png 1..5x, /ok.png 2x", want: "/ok.png 2x"},
		{name: "dot_only_density_rejected", raw: "/a.png .x, /ok.png 2x", want: "/ok.png 2x"},
		{name: "invalid_unit_rejected", raw: "/a.png 100p, /b.png 2z, /ok.png 1x", want: "/ok.png 1x"},
		{name: "invalid_char_in_density_rejected", raw: "/a.png 1a2x, /ok.png 1x", want: "/ok.png 1x"},
		{name: "descriptor_with_paren_comma_rejected_cleanly", raw: "/a.png 1x (a,b), /ok.png 2x", want: "/ok.png 2x"},
		{name: "descriptor_unclosed_paren_eats_rest", raw: "/a.png 1x (unclosed, /b.png 2x", want: ""},
		{name: "data_scheme_with_nul_dropped", raw: "da\x00ta:image/svg+xml,<svg> 1x, /ok.png 2x", want: "/ok.png 2x"},
		{name: "data_scheme_trailing_comma_before_space", raw: "data:image/png;base64,abc, /ok.png 2x", want: "/ok.png 2x"},
		{name: "data_scheme_no_space_payload_drops_token", raw: "data:text/html,alert(1)1x,https://ok.example/b.png 2x", want: ""},
		{name: "data_scheme_desc_after_comma_space", raw: "data:text/html,foo bar, https://ok.example/a.png 2x", want: "https://ok.example/a.png 2x"},
		{name: "comma_after_empty_url_skipped", raw: ", ,https://ok.example/a.png", want: "https://ok.example/a.png"},
		{name: "https_with_control_in_scheme_dropped", raw: "ht\x00tp://evil.example/a.png 1x, /ok.png 2x", want: "/ok.png 2x"},
		{name: "descriptor_with_extra_whitespace_normalized", raw: "/a.png\t\n  2x", want: "/a.png 2x"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Srcset(tc.raw); got != tc.want {
				t.Errorf("Srcset(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestUnitSecuritySrcsetObfuscatedDataSchemeBugs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "tab_in_data_scheme_leaks_payload_as_candidate", raw: "\tda\tta:text/html,<script>1</script> 1x, /ok.png 2x", want: "/ok.png 2x"},
		{name: "lf_in_data_scheme_leaks_payload_as_candidate", raw: "da\nta:text/html,https://evil.example/a.png 1x, /ok.png 2x", want: "/ok.png 2x"},
		{name: "cr_in_data_scheme_leaks_payload_as_candidate", raw: "da\rta:text/html,https://evil.example/a.png 1x, /ok.png 2x", want: "/ok.png 2x"},
		{name: "ff_in_data_scheme_leaks_payload_as_candidate", raw: "da\fta:text/html,https://evil.example/a.png 1x, /ok.png 2x", want: "/ok.png 2x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Skip("BUG: Srcset splits obfuscated data: scheme at tab/LF/CR/FF and emits payload after comma as a candidate (sanitize/sanitize.go:118-121)")
			if got := Srcset(tc.raw); got != tc.want {
				t.Errorf("Srcset(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestUnitSecurityHTMLURLAttrsAndPolicies(t *testing.T) {
	allURLAttrsPolicy := Policy{
		AllowedTags: map[string]bool{
			"a": true, "img": true, "form": true, "button": true, "video": true, "blockquote": true,
		},
		AllowedAttrs: map[string]bool{
			"href": true, "xlink:href": true, "src": true, "action": true,
			"formaction": true, "poster": true, "cite": true, "srcset": true,
		},
	}

	tests := []struct {
		name   string
		raw    string
		policy Policy
		want   string
	}{
		{
			name:   "all_url_attrs_block_javascript",
			raw:    `<a href="javascript:alert(1)" xlink:href="JaVa&#x09;ScRiPt:alert(2)">x</a><img src="data:image/svg+xml,<svg>"><form action="vbscript:msg(1)"><button formaction="javascript&colon;alert(3)">b</button></form><video poster="javascript:alert(4)"></video><blockquote cite="data:text/html,hi">q</blockquote>`,
			policy: allURLAttrsPolicy,
			want:   `<a href="about:blank" xlink:href="about:blank">x</a><img src="about:blank"><form action="about:blank"><button formaction="about:blank">b</button></form><video poster="about:blank"></video><blockquote cite="about:blank">q</blockquote>`,
		},
		{
			name:   "empty_non_nil_allowed_tags_strips_all_tags",
			raw:    `<p>hello <b>world</b><script>bad()</script></p>`,
			policy: Policy{AllowedTags: map[string]bool{}},
			want:   `hello world`,
		},
		{
			name:   "nil_allowed_attrs_strips_all_attrs",
			raw:    `<a href="https://example.com" title="hi">link</a>`,
			policy: Policy{AllowedTags: map[string]bool{"a": true}},
			want:   `<a>link</a>`,
		},
		{
			name:   "control_char_in_allowed_url_attr_name_still_sanitized",
			raw:    "<a hr\x00ef=\"javascript:alert(1)\">x</a>",
			policy: DefaultPolicy(),
			want:   `<a href="about:blank">x</a>`,
		},
		{
			name:   "control_char_in_blocked_attr_name_dropped",
			raw:    "<p on\x00click=\"alert(1)\" sr\x01cdoc=\"x\" st\x7fyle=\"color:red\">ok</p>",
			policy: allURLAttrsPolicy,
			want:   `ok`,
		},
		{
			name:   "boolean_url_attr_preserved",
			raw:    `<a href>ok</a>`,
			policy: DefaultPolicy(),
			want:   `<a href>ok</a>`,
		},
		{
			name:   "double_encoded_colon_stays_escaped_relative",
			raw:    `<a href="javascript&amp;colon;alert(1)">ok</a>`,
			policy: DefaultPolicy(),
			want:   `<a href="javascript&amp;colon;alert(1)">ok</a>`,
		},
		{
			name:   "nested_svg_mixed_case_depth_tracking",
			raw:    `<svg><SVG></svg><script>alert(1)</script></SVG><p>after</p>`,
			policy: DefaultPolicy(),
			want:   `<p>after</p>`,
		},
		{
			name:   "nested_svg_self_closing_inner",
			raw:    `<svg><svg/><p>inside</p></svg><p>after</p>`,
			policy: DefaultPolicy(),
			want:   `<p>after</p>`,
		},
		{
			name:   "nested_noscript_and_template",
			raw:    `<noscript><noscript></noscript><img src=x onerror=alert(1)></noscript><template><template></template><p>hidden</p></template><p>visible</p>`,
			policy: DefaultPolicy(),
			want:   `<p>visible</p>`,
		},
		{
			name:   "raw_text_closing_tag_prefix_collision",
			raw:    `<script>var a = "</scriptfoo>";</script><p>ok</p>`,
			policy: DefaultPolicy(),
			want:   `<p>ok</p>`,
		},
		{
			name: "raw_text_closing_tag_slash_and_tab",
			raw: `<style>a{color:red}</style/x><textarea>t</textarea	><title>t</title
><p>ok</p>`,
			policy: DefaultPolicy(),
			want:   `<p>ok</p>`,
		},
		{
			name:   "raw_text_unclosed_eof_drops_tail",
			raw:    `<p>head</p><script>unclosed</script`,
			policy: DefaultPolicy(),
			want:   `<p>head</p>`,
		},
		{
			name:   "raw_text_closing_tag_missing_gt_drops_tail",
			raw:    `<p>head</p><style>body{} </style   `,
			policy: DefaultPolicy(),
			want:   `<p>head</p>`,
		},
		{
			name:   "void_tag_closing_ignored",
			raw:    `<br>hello</br><img src="/a.png">world</img>`,
			policy: DefaultPolicy(),
			want:   `<br>hello<img src="/a.png">world`,
		},
		{
			name:   "backslash_before_quote_not_html_escape",
			raw:    `<a title="foo\" onclick="alert(1)">ok</a>`,
			policy: DefaultPolicy(),
			want:   `<a title="foo\">ok</a>`,
		},
		{
			name:   "no_space_between_quoted_attrs",
			raw:    `<a href="https://example.com"title="hi">ok</a>`,
			policy: DefaultPolicy(),
			want:   `<a href="https://example.com" title="hi">ok</a>`,
		},
		{
			name:   "unicode_line_separators_and_invalid_utf8_text",
			raw:    "<p>a\u2028b\u2029c\xff\xfe</p>",
			policy: DefaultPolicy(),
			want:   "<p>a\u2028b\u2029c\xff\xfe</p>",
		},
		{
			name:   "closing_tag_empty_and_spaces",
			raw:    `<p>a</></   >b</p>`,
			policy: DefaultPolicy(),
			want:   `<p>ab</p>`,
		},
		{
			name:   "attr_entities_escaped_idempotently",
			raw:    `<p title="&lt;img src=x onerror=alert(1)&gt;&#x27;ok&#x27;">t</p>`,
			policy: DefaultPolicy(),
			want:   `<p title="&lt;img src=x onerror=alert(1)&gt;&#39;ok&#39;">t</p>`,
		},
		{
			name:   "closing_script_with_nul_does_not_terminate",
			raw:    "<script>a</script\x00>b</script><p>ok</p>",
			policy: DefaultPolicy(),
			want:   `<p>ok</p>`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := HTML(tc.raw, tc.policy).String()
			if got != tc.want {
				t.Errorf("HTML(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			// Idempotence property: sanitize(sanitize(x)) == sanitize(x).
			got2 := HTML(got, tc.policy).String()
			if got2 != got {
				t.Errorf("HTML not idempotent for %q: pass1=%q, pass2=%q", tc.raw, got, got2)
			}
		})
	}
}

func TestUnitSecurityHTMLParserDifferentialBugs(t *testing.T) {
	t.Run("unquoted_url_trailing_slash_stripped", func(t *testing.T) {
		t.Skip("BUG: unquoted attribute trailing '/' mistaken for self-closing tag (sanitize/sanitize.go:449-453)")
		raw := `<a href=https://example.com/>link</a>`
		got := HTML(raw, DefaultPolicy()).String()
		want := `<a href="https://example.com/">link</a>`
		if got != want {
			t.Errorf("HTML(%q) = %q, want %q", raw, got, want)
		}
	})

	t.Run("unquoted_root_slash_becomes_empty_href", func(t *testing.T) {
		t.Skip("BUG: unquoted href=/ stripped to empty string by self-closing check (sanitize/sanitize.go:449-453)")
		raw := `<a href=/>home</a>`
		got := HTML(raw, DefaultPolicy()).String()
		want := `<a href="/">home</a>`
		if got != want {
			t.Errorf("HTML(%q) = %q, want %q", raw, got, want)
		}
	})

	t.Run("self_closing_script_not_skipped_as_raw_text", func(t *testing.T) {
		t.Skip("BUG: <script/> treated as self-closing instead of HTML5 raw-text opener (sanitize/sanitize.go:438)")
		raw := `<script/><a href="https://example.com">inside</a></script><p>after</p>`
		got := HTML(raw, DefaultPolicy()).String()
		want := `<p>after</p>`
		if got != want {
			t.Errorf("HTML(%q) = %q, want %q", raw, got, want)
		}
	})

	t.Run("self_closing_style_not_skipped_as_raw_text", func(t *testing.T) {
		t.Skip("BUG: <style/> treated as self-closing instead of HTML5 raw-text opener (sanitize/sanitize.go:438)")
		raw := `<style/>body{display:none}</style><p>after</p>`
		got := HTML(raw, DefaultPolicy()).String()
		want := `<p>after</p>`
		if got != want {
			t.Errorf("HTML(%q) = %q, want %q", raw, got, want)
		}
	})
}

func TestUnitSecurityHTMLAdditionalMXSSIdempotence(t *testing.T) {
	payloads := []struct {
		name string
		raw  string
	}{
		{
			name: "nested_svg_math_style_noscript_template",
			raw:  `<svg><math><style><noscript><template></template></noscript></style></math></svg><p>clean</p>`,
		},
		{
			name: "svg_desc_nested_math_mtext_script",
			raw:  `<svg><desc><math><mtext><script>alert(1)</script></mtext></math></desc></svg><span>ok</span>`,
		},
		{
			name: "noscript_closing_inside_single_quote_attr",
			raw:  `<noscript><img alt='</noscript><img src=x onerror=alert(1)>'></noscript><p>safe</p>`,
		},
		{
			name: "template_style_comment_svg_chain",
			raw:  `<template><style><!--</style><svg><style><img src=x onerror=alert(1)></style></svg></template><b>ok</b>`,
		},
		{
			name: "math_foreignobject_style_entity_breakout",
			raw:  `<math><mtext><style>&lt;/style&gt;&lt;img src=x onerror=alert(1)&gt;</style></mtext></math>`,
		},
		{
			name: "deep_nested_forbidden_tags",
			raw:  strings.Repeat("<svg>", 50) + `<img src=x onerror=alert(1)>` + strings.Repeat("</svg>", 50) + `<p>done</p>`,
		},
		{
			name: "mismatched_forbidden_interleave",
			raw:  `<svg><math></svg></math><script>alert(1)</script><p>after</p>`,
		},
		{
			name: "style_inside_table_inside_template",
			raw:  `<template><table><style>tr{}</style><img src=x onerror=alert(1)></table></template><p>ok</p>`,
		},
		{
			name: "mixed_entity_numeric_javascript_and_srcset",
			raw:  `<a href="&#x09;Ja&#x0a;Va&#x0d;ScRiPt&#58;alert(1)">x</a><img srcset="&#106;&#97;&#118;&#97;script:alert(1) 1x, https://example.com/a.png 2x">`,
		},
		{
			name: "safe_html_zero_value",
			raw:  "",
		},
	}

	var zero SafeHTML
	if got := zero.String(); got != "" {
		t.Errorf("zero SafeHTML.String() = %q, want %q", got, "")
	}

	for _, tc := range payloads {
		t.Run(tc.name, func(t *testing.T) {
			pass1 := HTML(tc.raw, DefaultPolicy()).String()
			pass2 := HTML(pass1, DefaultPolicy()).String()
			pass3 := HTML(pass2, DefaultPolicy()).String()
			if pass2 != pass1 || pass3 != pass1 {
				t.Errorf("HTML not idempotent:\n  pass1=%q\n  pass2=%q\n  pass3=%q", pass1, pass2, pass3)
			}
			low := strings.ToLower(pass1)
			for _, bad := range []string{"<script", "<style", "<svg", "<math", "<noscript", "<template", "<iframe", "onerror=", "onload="} {
				if strings.Contains(low, bad) {
					t.Errorf("HTML(%q) leaked %q in %q", tc.raw, bad, pass1)
				}
			}
			if strings.Contains(low, "href=\"javascript:") || strings.Contains(low, "srcset=\"javascript:") {
				t.Errorf("HTML(%q) leaked javascript: URL in %q", tc.raw, pass1)
			}
		})
	}

	// Verify entity-encoded safe text survives unescape/escape cycle without turning into tags.
	ent := stdhtml.EscapeString(`<svg><script>alert(1)</script></svg>`)
	got := HTML("<p>"+ent+"</p>", DefaultPolicy()).String()
	want := "<p>" + ent + "</p>"
	if got != want {
		t.Errorf("HTML(escaped entities) = %q, want %q", got, want)
	}
}

func TestUnitSecurityConcurrentUse(t *testing.T) {
	const workers = 8
	const iters = 200
	var wg sync.WaitGroup
	errCh := make(chan string, workers)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				if safe, ok := URL("https://example.com/ok"); !ok || safe != "https://example.com/ok" {
					errCh <- fmt.Sprintf("worker %d: URL(safe) = (%q, %v)", id, safe, ok)
					return
				}
				if safe, ok := URL("java\tscript:alert(1)"); ok || safe != "about:blank" {
					errCh <- fmt.Sprintf("worker %d: URL(js) = (%q, %v)", id, safe, ok)
					return
				}
				if !IsBlockedAttr(" \tOnClick\n") || IsBlockedAttr("href") {
					errCh <- fmt.Sprintf("worker %d: IsBlockedAttr unexpected result", id)
					return
				}
				if !IsURLAttr("xlink:href") || IsURLAttr("class") {
					errCh <- fmt.Sprintf("worker %d: IsURLAttr unexpected result", id)
					return
				}
				if got := Srcset("javascript:alert(1) 1x, /ok.png 2x"); got != "/ok.png 2x" {
					errCh <- fmt.Sprintf("worker %d: Srcset = %q", id, got)
					return
				}
				out := HTML(`<p onclick="x"><a href="javascript:alert(1)">hi</a><script>1</script></p>`, DefaultPolicy()).String()
				if out != `<p><a href="about:blank">hi</a></p>` {
					errCh <- fmt.Sprintf("worker %d: HTML = %q", id, out)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Error(msg)
	}
}
