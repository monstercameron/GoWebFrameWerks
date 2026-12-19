package app

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestBugfixJitteredReloadDelayOverflow(t *testing.T) {
	maxSafe := int(math.MaxInt64 / int64(time.Second))
	cases := []struct {
		name       string
		maxSeconds int
		wantZero   bool
	}{
		{name: "negative", maxSeconds: -10, wantZero: true},
		{name: "zero", maxSeconds: 0, wantZero: true},
		{name: "overflow_negative_wrap", maxSeconds: maxSafe + 1, wantZero: true},
		{name: "overflow_positive_wrap", maxSeconds: 18446744074, wantZero: true},
		{name: "max_int", maxSeconds: math.MaxInt, wantZero: true},
		{name: "min_int", maxSeconds: math.MinInt, wantZero: true},
		{name: "max_safe_in_bounds", maxSeconds: maxSafe, wantZero: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := jitteredReloadDelay(tc.maxSeconds)
			if tc.wantZero && got != 0 {
				t.Fatalf("jitteredReloadDelay(%d) = %v, want 0", tc.maxSeconds, got)
			}
			if !tc.wantZero && (got < 0 || got > time.Duration(tc.maxSeconds)*time.Second) {
				t.Fatalf("jitteredReloadDelay(%d) = %v, want in [0, %ds]", tc.maxSeconds, got, tc.maxSeconds)
			}
		})
	}
}

func TestBugfixScrubTelemetryTextIdempotentAndQuoted(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		want   string
		secret string
	}{
		{
			name:   "query_param_idempotent",
			in:     "token=abc",
			want:   "token=[REDACTED]",
			secret: "abc",
		},
		{
			name:   "bearer_idempotent",
			in:     "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9",
			want:   "Authorization: Bearer [REDACTED]",
			secret: "eyJhbGciOiJIUzI1NiJ9",
		},
		{
			name:   "api_key_idempotent",
			in:     "key sk-live-123456",
			want:   "key sk-[REDACTED]",
			secret: "123456",
		},
		{
			name:   "single_quoted_query_param",
			in:     "secret='s2'",
			want:   "secret='[REDACTED]'",
			secret: "s2",
		},
		{
			name:   "double_quoted_query_param",
			in:     `password="pw1"`,
			want:   `password="[REDACTED]"`,
			secret: "pw1",
		},
		{
			name:   "quoted_value_with_spaces_and_bracket",
			in:     `password="a b]c" token='x y'`,
			want:   `password="[REDACTED]" token='[REDACTED]'`,
			secret: "b]c",
		},
		{
			name:   "quoted_value_with_escaped_quote",
			in:     `password="foo\"bar" ok=1`,
			want:   `password="[REDACTED]" ok=1`,
			secret: "bar",
		},
		{
			name:   "quoted_value_trailing_escaped_backslash",
			in:     `password="foo\\" ok=1`,
			want:   `password="[REDACTED]" ok=1`,
			secret: "foo",
		},
		{
			name:   "unclosed_quoted_value",
			in:     `password="tailsecret`,
			want:   `password="[REDACTED]`,
			secret: "tailsecret",
		},
		{
			name:   "bearer_quoted_value",
			in:     `Authorization: Bearer "my secret jwt"`,
			want:   `Authorization: Bearer "[REDACTED]"`,
			secret: "secret",
		},
		{
			name:   "api_key_quoted_value",
			in:     `key sk-"live 999"`,
			want:   `key sk-"[REDACTED]"`,
			secret: "999",
		},
		{
			name:   "redacted_placeholder_with_trailing_secret",
			in:     "token=[REDACTED]realsecret",
			want:   "token=[REDACTED]",
			secret: "realsecret",
		},
		{
			name:   "bearer_redacted_placeholder_with_trailing_secret",
			in:     "Bearer [REDACTED]realsecret",
			want:   "Bearer [REDACTED]",
			secret: "realsecret",
		},
		{
			name: "empty_quoted_value",
			in:   `password="" Bearer ""`,
			want: `password="" Bearer ""`,
		},
		{
			name: "mixed_clean_and_already_redacted",
			in:   "prefix token=abc then sk-[REDACTED] and Bearer [REDACTED] and code=[REDACTED]&ok=1",
			want: "prefix token=[REDACTED] then sk-[REDACTED] and Bearer [REDACTED] and code=[REDACTED]&ok=1",
		},
		{
			name: "bracketed_query_param",
			in:   "[token=xyz]",
			want: "[token=[REDACTED]]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			once := scrubTelemetryText(tc.in)
			if once != tc.want {
				t.Fatalf("scrubTelemetryText(%q) = %q, want %q", tc.in, once, tc.want)
			}
			if tc.secret != "" && strings.Contains(once, tc.secret) {
				t.Errorf("scrubTelemetryText(%q) leaked secret %q in %q", tc.in, tc.secret, once)
			}
			twice := scrubTelemetryText(once)
			if twice != once {
				t.Errorf("scrubTelemetryText not idempotent for %q: once=%q, twice=%q", tc.in, once, twice)
			}
			thrice := scrubTelemetryText(twice)
			if thrice != once {
				t.Errorf("scrubTelemetryText drifted on third pass for %q: once=%q, thrice=%q", tc.in, once, thrice)
			}
		})
	}
}
