package h

import "testing"

func TestBugfixNormalizeImageFormatIdempotent(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"single_dot", ".", ""},
		{"double_dot", "..", ""},
		{"triple_dot", "...", ""},
		{"double_dot_prefix", "..avif", ""},
		{"leading_plus", "+xml", ""},
		{"leading_hyphen", "-webp", ""},
		{"single_leading_dot_valid", ".AVIF", "avif"},
		{"valid_plus_hyphen", "svg+xml-2", "svg+xml-2"},
		{"valid_vendor_dot", "vnd.microsoft.icon", "vnd.microsoft.icon"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			first := normalizeImageFormat(tc.raw)
			if first != tc.want {
				t.Fatalf("normalizeImageFormat(%q) got %q, want %q", tc.raw, first, tc.want)
			}
			second := normalizeImageFormat(first)
			if second != first {
				t.Fatalf("normalizeImageFormat not idempotent for %q: first=%q, second=%q", tc.raw, first, second)
			}
		})
	}
}

func TestBugfixSanitizeImageDataURLSubtypeFirstChar(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		wantOK bool
	}{
		{"valid_png", "data:image/png;base64,AAAA", true},
		{"valid_svg_plus", "data:image/svg+xml;utf8,<svg/>", true},
		{"valid_vendor_dot", "data:image/vnd.microsoft.icon;base64,AA", true},
		{"leading_dot", "data:image/.,AAAA", false},
		{"double_dot", "data:image/..,AAAA", false},
		{"dot_prefix", "data:image/.png,AAAA", false},
		{"leading_plus", "data:image/+xml,AAAA", false},
		{"leading_hyphen", "data:image/-png,AAAA", false},
		{"leading_underscore", "data:image/_png,AAAA", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := sanitizeImageDataURL(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("sanitizeImageDataURL(%q) ok got %v, want %v", tc.raw, ok, tc.wantOK)
			}
		})
	}
}
