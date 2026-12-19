package replay

import "testing"

// TestBugfixIssue14SkippedNumbersFollowRFC8259 covers #14 item 3: numbers that
// the skipper passes over must be valid RFC 8259 numbers.
func TestBugfixIssue14SkippedNumbersFollowRFC8259(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{name: "triple minus", raw: `{"x":---}`, wantErr: true},
		{name: "double dot", raw: `{"x":1..2}`, wantErr: true},
		{name: "double plus", raw: `{"x":++1}`, wantErr: true},
		{name: "lone minus", raw: `{"x":-}`, wantErr: true},
		{name: "leading zero", raw: `{"x":01}`, wantErr: true},
		{name: "bare exponent", raw: `{"x":1e}`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeJSON([]byte(tc.raw))
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("DecodeJSON(%q) error = %v, want error %v", tc.raw, err, tc.wantErr)
			}
		})
	}
}
