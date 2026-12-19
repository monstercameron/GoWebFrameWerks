//go:build !js || !wasm

package realtime

import (
	"errors"
	"math"
	"strconv"
	"testing"
	"time"
)

func TestBugfixBackoffDelayOverflowAndEdgeCases(t *testing.T) {
	cases := []struct {
		name         string
		attempt      int
		initial      time.Duration
		maxDelay     time.Duration
		jitterFactor float64
		randUnit     float64
		want         time.Duration
	}{
		{
			name:         "max_int64_neutral_jitter",
			attempt:      1,
			initial:      math.MaxInt64,
			maxDelay:     math.MaxInt64,
			jitterFactor: 0.2,
			randUnit:     0.5,
			want:         math.MaxInt64,
		},
		{
			name:         "max_int64_positive_jitter_clamps_to_max",
			attempt:      1,
			initial:      math.MaxInt64,
			maxDelay:     math.MaxInt64,
			jitterFactor: 0.2,
			randUnit:     1.0,
			want:         math.MaxInt64,
		},
		{
			name:         "max_int64_full_jitter_max",
			attempt:      100,
			initial:      time.Second,
			maxDelay:     math.MaxInt64,
			jitterFactor: 1.0,
			randUnit:     1.0,
			want:         math.MaxInt64,
		},
		{
			name:         "max_int64_full_jitter_zero",
			attempt:      1,
			initial:      math.MaxInt64,
			maxDelay:     math.MaxInt64,
			jitterFactor: 1.0,
			randUnit:     0.0,
			want:         0,
		},
		{
			name:         "nan_jitter_factor_falls_back_to_delay",
			attempt:      1,
			initial:      100 * time.Millisecond,
			maxDelay:     time.Second,
			jitterFactor: math.NaN(),
			randUnit:     0.5,
			want:         100 * time.Millisecond,
		},
		{
			name:         "nan_rand_unit_treated_as_neutral",
			attempt:      1,
			initial:      100 * time.Millisecond,
			maxDelay:     time.Second,
			jitterFactor: 0.2,
			randUnit:     math.NaN(),
			want:         100 * time.Millisecond,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := BackoffDelay(tc.attempt, tc.initial, tc.maxDelay, tc.jitterFactor, tc.randUnit)
			if got != tc.want {
				t.Errorf("BackoffDelay: got %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("max_int64_negative_jitter_stays_positive", func(t *testing.T) {
		got := BackoffDelay(1, math.MaxInt64, math.MaxInt64, 0.2, 0.0)
		if got <= 0 || got >= math.MaxInt64 {
			t.Errorf("BackoffDelay(MaxInt64, 0.2, 0.0): got %v, want in (0, MaxInt64)", got)
		}
	})
}

func TestBugfixValidateURLBrowserNormalization(t *testing.T) {
	cases := []struct {
		name    string
		url     string
		wantErr error
	}{
		{name: "valid_wss", url: "wss://example.com/ws", wantErr: nil},
		{name: "valid_ws", url: "ws://localhost:8080/ws", wantErr: nil},
		{name: "valid_https", url: "https://example.com/events", wantErr: nil},
		{name: "valid_relative", url: "/events", wantErr: nil},
		{name: "valid_relative_query_colon", url: "/events?next=javascript:1", wantErr: nil},
		{name: "valid_relative_space_path", url: "my path/events", wantErr: nil},
		{name: "valid_long_scheme_no_panic", url: "customlongscheme12345://example.com/ws", wantErr: nil},
		{name: "empty", url: "", wantErr: ErrInvalidURL},
		{name: "whitespace_only", url: "  \t\r\n ", wantErr: ErrInvalidURL},
		{name: "empty_scheme", url: ":foo", wantErr: ErrInvalidURL},
		{name: "leading_space_javascript", url: " javascript:alert(1)", wantErr: ErrInvalidURL},
		{name: "leading_tab_javascript", url: "\tjavascript:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_tab_javascript", url: "java\tscript:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_lf_javascript", url: "java\nscript:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_cr_vbscript", url: "vb\rscript:msgbox(1)", wantErr: ErrInvalidURL},
		{name: "leading_c0_data", url: "\x01data:text/html,hi", wantErr: ErrInvalidURL},
		{name: "mixed_whitespace_c0_case", url: " \x00\tJaVa\r\n\tScRiPt:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_nul_in_scheme", url: "java\x00script:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_space_in_scheme", url: "java script:alert(1)", wantErr: ErrInvalidURL},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateURL(tc.url)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("validateURL(%q): got %v, want %v", tc.url, err, tc.wantErr)
			}
		})
	}
}

func TestBugfixCutLengthPrefixedOverflow(t *testing.T) {
	maxStr := strconv.FormatInt(math.MaxInt64, 10)
	maxMinus1 := strconv.FormatInt(math.MaxInt64-1, 10)

	cases := []struct {
		name string
		raw  []byte
	}{
		{name: "leader_max_int64", raw: []byte("L1|H|" + maxStr + ":a")},
		{name: "leader_max_int64_minus_1", raw: []byte("L1|H|" + maxMinus1 + ":a")},
		{name: "leader_second_field_max_int64", raw: []byte("L1|C|1:a|" + maxStr + ":b")},
		{name: "presence_max_int64", raw: []byte("P1|J|" + maxStr + ":a")},
		{name: "presence_max_int64_minus_1", raw: []byte("P1|U|" + maxMinus1 + ":a")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, ok := decodeLeaderFrame(tc.raw); ok {
				t.Errorf("decodeLeaderFrame(%q): got ok=true, want false", tc.raw)
			}
			if _, _, _, ok := decodePresenceFrame(tc.raw); ok {
				t.Errorf("decodePresenceFrame(%q): got ok=true, want false", tc.raw)
			}
		})
	}
}
