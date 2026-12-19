//go:build !js || !wasm

package sanitize

import (
	"strings"
	"testing"
)

// bugfixIssue20HasEventAttr reports whether s contains an " on<name>=" attribute
// shape. Output in these tests is tag-only markup for the rows that carry
// attributes, so a plain scan is sufficient and avoids regexp in the package.
func bugfixIssue20HasEventAttr(s string) bool {
	low := strings.ToLower(s)
	for i := 0; i+3 < len(low); i++ {
		if low[i] != ' ' && low[i] != '\t' && low[i] != '\n' && low[i] != '/' {
			continue
		}
		if low[i+1] != 'o' || low[i+2] != 'n' {
			continue
		}
		j := i + 3
		for j < len(low) && low[j] >= 'a' && low[j] <= 'z' {
			j++
		}
		if j > i+3 && j < len(low) && low[j] == '=' {
			return true
		}
	}
	return false
}

// TestBugfixIssue20LiteralLessThan covers UI-02: a '<' that does not start a
// tag (per the HTML tokenizer: not followed by an ASCII letter, '/'+letter,
// '!' or '?') must be emitted as text, and the surrounding text must survive.
func TestBugfixIssue20LiteralLessThan(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "tag_like_b_keeps_element_and_text", raw: "if a<b then c>d", want: "if a<b>d</b>"},
		{name: "space_after_lt", raw: "1 < 2", want: "1 &lt; 2"},
		{name: "space_lt_b_space_gt", raw: "1 < b > 2", want: "1 &lt; b &gt; 2"},
		{name: "digit_after_lt_with_gt", raw: "x <3 and 4> y", want: "x &lt;3 and 4&gt; y"},
		{name: "lt_space_inside_paragraph_keeps_close_p", raw: "<p>1 < 2</p><p>next</p>", want: "<p>1 &lt; 2</p><p>next</p>"},
		{name: "lt_space_in_paragraph_then_paragraph", raw: "<p>5 < 6</p><p>ok</p>", want: "<p>5 &lt; 6</p><p>ok</p>"},
		{name: "equals_after_lt", raw: "a<=b", want: "a&lt;=b"},
		{name: "lt_gt_pair", raw: "a<>b", want: "a&lt;&gt;b"},
		{name: "double_lt_script_is_text_then_skipped", raw: "<<script>alert(1)</script>", want: "&lt;"},
		{name: "lt_space_script_is_text", raw: "< script>alert(1)</script>", want: "&lt; script&gt;alert(1)"},
		{name: "lt_nul_script_is_text", raw: "<\x00script>alert(1)</script>", want: "&lt;\x00script&gt;alert(1)"},
		{name: "digit_lt_then_script_skipped", raw: "1<2<script>x</script>", want: "1&lt;2"},
		{name: "lt_digit_then_img_onerror_drops_handler", raw: "<3<img src=x onerror=y>", want: "&lt;3<img src=\"x\">"},
		{name: "unterminated_lt_at_end", raw: "a <", want: "a &lt;"},
		{name: "lone_lt", raw: "<", want: "&lt;"},
		{name: "end_tag_with_space_is_text", raw: "a </ p> b", want: "a &lt;/ p&gt; b"},
		{name: "end_tag_empty_is_text", raw: "a </> b", want: "a &lt;/&gt; b"},
		{name: "bang_unterminated_is_text", raw: "a <! b", want: "a &lt;! b"},
		{name: "question_unterminated_is_text", raw: "a <? b", want: "a &lt;? b"},
		{name: "question_processing_instruction_dropped", raw: "a <?x y> b", want: "a  b"},
		{name: "unterminated_lt_digit", raw: "x <3 y", want: "x &lt;3 y"},
		{name: "lt_before_closing_p", raw: "<p>a<</p>", want: "<p>a&lt;</p>"},
		{name: "lt_with_tab_and_newline_around", raw: "a\t<\nb", want: "a\t&lt;\nb"},
		{name: "le_and_ge_with_ampersand", raw: "1 <= 2 && 3 >= 2", want: "1 &lt;= 2 &amp;&amp; 3 &gt;= 2"},
		{name: "triple_lt_script_is_text_then_skipped", raw: "<<<script>x</script>", want: "&lt;&lt;"},
		{name: "lt_entity_script_stays_text", raw: "<&lt;script&gt;", want: "&lt;&lt;script&gt;"},
		{name: "lt_nbsp_script_is_text", raw: "< script>x", want: "&lt; script&gt;x"},
		{name: "lt_non_ascii_letter_is_text", raw: "<é>", want: "&lt;é&gt;"},
		{name: "comment_still_stripped", raw: "<!--<script>--> x", want: " x"},
		{name: "lt_space_then_unclosed_script_breaks_out", raw: "< !--<script>-->x", want: "&lt; !--"},
		{name: "real_tags_around_lt_text", raw: "a <b>c</b> < d", want: "a <b>c</b> &lt; d"},
		{name: "lt_digits_and_real_bold", raw: "5 <6 and <b>bold</b>", want: "5 &lt;6 and <b>bold</b>"},
		{name: "lt_then_real_bold_with_handler", raw: "<3<b onclick=x>y</b>", want: "&lt;3<b>y</b>"},
		{name: "attr_gt_inside_quotes_unaffected", raw: "a <3 b", want: "a &lt;3 b"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := HTML(tc.raw, Policy{}).String()
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			again := HTML(got, Policy{}).String()
			if again != got {
				t.Fatalf("not idempotent: got %q, want %q", again, got)
			}
			lower := strings.ToLower(got)
			if strings.Contains(lower, "<script") {
				t.Fatalf("got %q, want no <script", got)
			}
			if bugfixIssue20HasEventAttr(got) {
				t.Fatalf("got %q, want no on* attribute", got)
			}
			if strings.Contains(lower, "javascript:") {
				t.Fatalf("got %q, want no javascript: URL", got)
			}
		})
	}
}
