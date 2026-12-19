package sanitize

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
)

func TestWave2AllocURL(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	cases := []struct {
		name      string
		input     string
		wantSafe  string
		wantOK    bool
		maxAllocs float64
	}{
		{
			name:      "empty",
			input:     "",
			wantSafe:  "",
			wantOK:    true,
			maxAllocs: 0,
		},
		{
			name:      "relative_path_fast_path",
			input:     "/dashboard/settings",
			wantSafe:  "/dashboard/settings",
			wantOK:    true,
			maxAllocs: 0,
		},
		{
			name:      "https_clean_fast_path",
			input:     "https://example.com/path?a=1&b=2",
			wantSafe:  "https://example.com/path?a=1&b=2",
			wantOK:    true,
			maxAllocs: 0,
		},
		{
			name:      "http_clean_fast_path",
			input:     "http://example.com",
			wantSafe:  "http://example.com",
			wantOK:    true,
			maxAllocs: 0,
		},
		{
			name:      "mailto_clean_fast_path",
			input:     "mailto:user@example.com",
			wantSafe:  "mailto:user@example.com",
			wantOK:    true,
			maxAllocs: 0,
		},
		{
			name:      "tel_clean_fast_path",
			input:     "tel:+15551234567",
			wantSafe:  "tel:+15551234567",
			wantOK:    true,
			maxAllocs: 0,
		},
		{
			name:      "https_with_port_slow_path",
			input:     "https://example.com:8443/api",
			wantSafe:  "https://example.com:8443/api",
			wantOK:    true,
			maxAllocs: 0,
		},
		{
			name:      "javascript_rejected",
			input:     "javascript:alert(1)",
			wantSafe:  "about:blank",
			wantOK:    false,
			maxAllocs: 0,
		},
		{
			name:      "javascript_tab_obfuscated",
			input:     "java\tscript:alert(1)",
			wantSafe:  "about:blank",
			wantOK:    false,
			maxAllocs: 1,
		},
		{
			name:      "trimmed_https",
			input:     "  https://example.com  ",
			wantSafe:  "https://example.com",
			wantOK:    true,
			maxAllocs: 0,
		},
		{
			name:      "data_uri_rejected",
			input:     "data:text/html,<script>alert(1)</script>",
			wantSafe:  "about:blank",
			wantOK:    false,
			maxAllocs: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotSafe string
			var gotOK bool
			allocs := testing.AllocsPerRun(100, func() {
				gotSafe, gotOK = URL(tc.input)
			})
			if gotSafe != tc.wantSafe || gotOK != tc.wantOK {
				t.Fatalf("URL(%q) = (%q, %v), want (%q, %v)", tc.input, gotSafe, gotOK, tc.wantSafe, tc.wantOK)
			}
			t.Logf("URL(%s): %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("URL(%q) allocs = %.2f, want <= %.2f", tc.input, allocs, tc.maxAllocs)
			}
		})
	}
}

func TestWave2AllocAttrChecks(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	urlCases := []struct {
		name      string
		attr      string
		want      bool
		maxAllocs float64
	}{
		{name: "href_lower", attr: "href", want: true, maxAllocs: 0},
		{name: "src_lower", attr: "src", want: true, maxAllocs: 0},
		{name: "xlink_href", attr: "xlink:href", want: true, maxAllocs: 0},
		{name: "class_non_url", attr: "class", want: false, maxAllocs: 0},
		{name: "href_upper", attr: "HREF", want: true, maxAllocs: 1},
		{name: "href_ctrl_padded", attr: "  h\tref ", want: true, maxAllocs: 2},
	}
	for _, tc := range urlCases {
		t.Run("IsURLAttr/"+tc.name, func(t *testing.T) {
			var got bool
			allocs := testing.AllocsPerRun(100, func() {
				got = IsURLAttr(tc.attr)
			})
			if got != tc.want {
				t.Fatalf("IsURLAttr(%q) = %v, want %v", tc.attr, got, tc.want)
			}
			t.Logf("IsURLAttr(%s): %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("IsURLAttr(%q) allocs = %.2f, want <= %.2f", tc.attr, allocs, tc.maxAllocs)
			}
		})
	}

	blockedCases := []struct {
		name      string
		attr      string
		want      bool
		maxAllocs float64
	}{
		{name: "onclick_lower", attr: "onclick", want: true, maxAllocs: 0},
		{name: "srcdoc_lower", attr: "srcdoc", want: true, maxAllocs: 0},
		{name: "data_id_allowed", attr: "data-id", want: false, maxAllocs: 0},
		{name: "onmouseover_upper", attr: "ONMOUSEOVER", want: true, maxAllocs: 1},
		{name: "empty_blocked", attr: "", want: true, maxAllocs: 0},
		{name: "ctrl_obfuscated_onclick", attr: "o\tnclick", want: true, maxAllocs: 2},
	}
	for _, tc := range blockedCases {
		t.Run("IsBlockedAttr/"+tc.name, func(t *testing.T) {
			var got bool
			allocs := testing.AllocsPerRun(100, func() {
				got = IsBlockedAttr(tc.attr)
			})
			if got != tc.want {
				t.Fatalf("IsBlockedAttr(%q) = %v, want %v", tc.attr, got, tc.want)
			}
			t.Logf("IsBlockedAttr(%s): %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("IsBlockedAttr(%q) allocs = %.2f, want <= %.2f", tc.attr, allocs, tc.maxAllocs)
			}
		})
	}
}

func TestWave2AllocSrcsetAndHTML(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	t.Run("Srcset/two_safe_candidates", func(t *testing.T) {
		in := "https://example.com/a.png 1x, https://example.com/b.png 2x"
		want := in
		var got string
		allocs := testing.AllocsPerRun(100, func() {
			got = Srcset(in)
		})
		if got != want {
			t.Fatalf("Srcset got %q, want %q", got, want)
		}
		t.Logf("Srcset(2 safe): %.2f allocs/op", allocs)
		if allocs > 4 {
			t.Errorf("Srcset allocs = %.2f, want <= 4", allocs)
		}
	})

	t.Run("Srcset/empty", func(t *testing.T) {
		var got string
		allocs := testing.AllocsPerRun(100, func() {
			got = Srcset("")
		})
		if got != "" {
			t.Fatalf("Srcset(\"\") got %q, want \"\"", got)
		}
		t.Logf("Srcset(empty): %.2f allocs/op", allocs)
		if allocs > 0 {
			t.Errorf("Srcset(\"\") allocs = %.2f, want 0", allocs)
		}
	})

	policy := DefaultPolicy()
	htmlCases := []struct {
		name      string
		in        string
		want      string
		maxAllocs float64
	}{
		{
			name:      "plain_text",
			in:        "hello world",
			want:      "hello world",
			maxAllocs: 1,
		},
		{
			name:      "simple_prose",
			in:        "<p>Hello <b>world</b></p>",
			want:      "<p>Hello <b>world</b></p>",
			maxAllocs: 2,
		},
		{
			name:      "strip_script_and_onclick",
			in:        `<script>alert(1)</script><p onclick="bad()">ok</p>`,
			want:      "<p>ok</p>",
			maxAllocs: 2,
		},
		{
			name:      "safe_link",
			in:        `<a href="https://example.com" title="ex">go</a>`,
			want:      `<a href="https://example.com" title="ex">go</a>`,
			maxAllocs: 2,
		},
	}
	for _, tc := range htmlCases {
		t.Run("HTML/"+tc.name, func(t *testing.T) {
			var got SafeHTML
			allocs := testing.AllocsPerRun(100, func() {
				got = HTML(tc.in, policy)
			})
			if got.String() != tc.want {
				t.Fatalf("HTML(%q) got %q, want %q", tc.in, got.String(), tc.want)
			}
			t.Logf("HTML(%s): %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("HTML(%s) allocs = %.2f, want <= %.2f", tc.name, allocs, tc.maxAllocs)
			}
		})
	}
}

func TestWave2AllocHTMLScaling(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	policy := DefaultPolicy()
	sizes := []int{10, 100, 1000}
	allocsBySize := make(map[int]float64, len(sizes))

	for _, n := range sizes {
		in := strings.Repeat(`<p>item <b>text</b></p>`, n)
		var out SafeHTML
		allocs := testing.AllocsPerRun(20, func() {
			out = HTML(in, policy)
		})
		if out.String() != in {
			t.Fatalf("HTML(n=%d) mismatch length: got %d, want %d", n, len(out.String()), len(in))
		}
		allocsBySize[n] = allocs
		t.Logf("HTML scaling n=%d: %.2f allocs/op (%.2f allocs/elem)", n, allocs, allocs/float64(n))
	}

	// Verify alloc growth from 10 to 1000 (100x input) is at most linear (generous 150x ceiling).
	ratio := allocsBySize[1000] / max(allocsBySize[10], 1)
	t.Logf("HTML scaling alloc ratio 1000/10 = %.2fx", ratio)
	if ratio > 150 {
		t.Errorf("HTML alloc ratio 1000/10 = %.2fx, want <= 150x (superlinear growth)", ratio)
	}
}

func BenchmarkWave2SanitizeURL(b *testing.B) {
	cases := []struct {
		name  string
		input string
	}{
		{"empty", ""},
		{"relative", "/dashboard/settings"},
		{"https_clean", "https://example.com/path?a=1&b=2"},
		{"https_port", "https://example.com:8443/api"},
		{"javascript", "javascript:alert(1)"},
		{"obfuscated_js", "java\tscript:alert(1)"},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = URL(tc.input)
			}
		})
	}
}

func BenchmarkWave2SanitizeAttrChecks(b *testing.B) {
	b.Run("IsURLAttr/href", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = IsURLAttr("href")
		}
	})
	b.Run("IsURLAttr/class", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = IsURLAttr("class")
		}
	})
	b.Run("IsBlockedAttr/onclick", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = IsBlockedAttr("onclick")
		}
	})
	b.Run("IsBlockedAttr/data-id", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = IsBlockedAttr("data-id")
		}
	})
}

func BenchmarkWave2SanitizeSrcset(b *testing.B) {
	in := "https://example.com/a.png 1x, https://example.com/b.png 2x, https://example.com/c.png 3x"
	b.ReportAllocs()
	for b.Loop() {
		_ = Srcset(in)
	}
}

func BenchmarkWave2SanitizeHTML(b *testing.B) {
	policy := DefaultPolicy()
	cases := []struct {
		name string
		in   string
	}{
		{"prose_10", strings.Repeat("<p>Hello <b>world</b></p>", 10)},
		{"prose_100", strings.Repeat("<p>Hello <b>world</b></p>", 100)},
		{"xss_mixed", `<script>alert(1)</script><p onclick="bad()">ok <a href="javascript:alert(1)">no</a></p>`},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = HTML(tc.in, policy)
			}
		})
	}
}
