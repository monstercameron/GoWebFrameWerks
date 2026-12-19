package rpc

import (
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestBugfixSanitizeFilenameIdempotentAndUnicode(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "dot wrapping U+2028 line separator",
			in:   ".\u20280",
			want: "0",
		},
		{
			name: "trailing U+2028 wrapped by dot",
			in:   "0\u2028.",
			want: "0",
		},
		{
			name: "dot wrapping U+2029 paragraph separator",
			in:   ".\u2029report.pdf\u2029.",
			want: "report.pdf",
		},
		{
			name: "embedded U+2028 and U+2029 stripped",
			in:   "foo\u2028bar\u2029baz.txt",
			want: "foobarbaz.txt",
		},
		{
			name: "dots wrapping Unicode NBSP and ideographic spaces",
			in:   ".\u00a0.\u3000.\u2000name\u202f.\u00a0.",
			want: "name",
		},
		{
			name: "only dots and Unicode whitespace falls back to upload",
			in:   ".\u2028.\u00a0.\u3000.",
			want: "upload",
		},
		{
			name: "truncation exposing trailing NBSP before extension",
			in:   strings.Repeat("a", 249) + "\u00a0bbb.png",
			want: strings.Repeat("a", 249) + ".png",
		},
		{
			name: "truncation exposing trailing NBSP without extension",
			in:   strings.Repeat("a", 253) + "\u00a0c",
			want: strings.Repeat("a", 253),
		},
		{
			name: "invalid UTF-8 with dot and U+2028",
			in:   ".\u2028\xffa",
			want: "\ufffda",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			once := SanitizeFilename(tc.in)
			if once != tc.want {
				t.Fatalf("SanitizeFilename(%q): got %q, want %q", tc.in, once, tc.want)
			}
			twice := SanitizeFilename(once)
			if twice != once {
				t.Fatalf("SanitizeFilename not idempotent for %q: got once=%q, twice=%q", tc.in, once, twice)
			}
			if len(once) > maxUploadFilenameBytes {
				t.Fatalf("SanitizeFilename(%q) len: got %d, want <= %d", tc.in, len(once), maxUploadFilenameBytes)
			}
			if !utf8.ValidString(once) {
				t.Fatalf("SanitizeFilename(%q) produced invalid UTF-8: %q", tc.in, once)
			}
			if strings.ContainsAny(once, "\u2028\u2029\r\n\x00") {
				t.Fatalf("SanitizeFilename(%q) retained unsafe separator/control: %q", tc.in, once)
			}
		})
	}
}

func TestBugfixParseRetryAfterOverflowClamp(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	maxDur := time.Duration(math.MaxInt64)

	cases := []struct {
		name   string
		header string
		want   time.Duration
		wantOK bool
	}{
		{
			name:   "zero seconds",
			header: "0",
			want:   0,
			wantOK: true,
		},
		{
			name:   "normal delta seconds",
			header: "120",
			want:   120 * time.Second,
			wantOK: true,
		},
		{
			name:   "max non-overflowing seconds",
			header: "9223372036",
			want:   9223372036 * time.Second,
			wantOK: true,
		},
		{
			name:   "one second above duration max clamps",
			header: "9223372037",
			want:   maxDur,
			wantOK: true,
		},
		{
			name:   "bug marker overflow value clamps",
			header: "9223372036855",
			want:   maxDur,
			wantOK: true,
		},
		{
			name:   "math MaxInt64 seconds clamps",
			header: "9223372036854775807",
			want:   maxDur,
			wantOK: true,
		},
		{
			name:   "exceeds int64 range clamps",
			header: "99999999999999999999999",
			want:   maxDur,
			wantOK: true,
		},
		{
			name:   "negative seconds rejected",
			header: "-5",
			want:   0,
			wantOK: false,
		},
		{
			name:   "negative overflow rejected",
			header: "-99999999999999999999999",
			want:   0,
			wantOK: false,
		},
		{
			name:   "HTTP date in future",
			header: "Fri, 18 Dec 2026 12:01:00 GMT",
			want:   time.Minute,
			wantOK: true,
		},
		{
			name:   "HTTP date in past clamps to zero",
			header: "Fri, 18 Dec 2026 11:59:00 GMT",
			want:   0,
			wantOK: true,
		},
		{
			name:   "malformed header rejected",
			header: "not-a-duration",
			want:   0,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseRetryAfter(tc.header, now)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("ParseRetryAfter(%q): got (%v, %v), want (%v, %v)", tc.header, got, ok, tc.want, tc.wantOK)
			}
			if ok && got < 0 {
				t.Fatalf("ParseRetryAfter(%q): got negative duration %v", tc.header, got)
			}
		})
	}
}
