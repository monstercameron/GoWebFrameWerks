package replay

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TestBugfixIssue14DecodeErrorsAreCodedAndUTF8 covers #14 items 1 and 2: a
// JSON string with invalid UTF-8 is rejected, and every decode error carries
// the replay decode FW-* code.
func TestBugfixIssue14DecodeErrorsAreCodedAndUTF8(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantUTF bool
	}{
		{name: "invalid utf-8 in string", raw: "{\"a\":\"\x82\"}", wantUTF: true},
		{name: "empty input", raw: ""},
		{name: "truncated object", raw: `{"a":`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeJSON([]byte(tc.raw))
			if err == nil {
				t.Fatalf("DecodeJSON(%q) error = nil, want error", tc.raw)
			}
			code, ok := errcode.CodeOf(err)
			if !ok || code != errcode.ReplayDecode {
				t.Fatalf("error code got (%q, %v), want %q", code, ok, errcode.ReplayDecode)
			}
			if tc.wantUTF && !strings.Contains(err.Error(), "UTF-8") {
				t.Fatalf("error %q, want the UTF-8 reason", err.Error())
			}
		})
	}
}
