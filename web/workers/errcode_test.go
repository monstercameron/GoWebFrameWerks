package workers

import (
	"errors"
	"fmt"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TestSentinelErrorsCarryFWCodes checks that each exported sentinel is a coded
// FW-* error, and that callers can still match it with errors.Is.
func TestSentinelErrorsCarryFWCodes(t *testing.T) {
	tests := []struct {
		name     string
		sentinel error
		want     errcode.Code
	}{
		{name: "closed", sentinel: ErrClosed, want: errcode.Code("FW-WORKERS-CLOSED")},
		{name: "unsupported", sentinel: ErrUnsupported, want: errcode.Code("FW-WORKERS-UNSUPPORTED")},
		{name: "invalid url", sentinel: ErrInvalidURL, want: errcode.Code("FW-WORKERS-INVALID-URL")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := errcode.CodeOf(tc.sentinel)
			if !ok {
				t.Fatalf("got uncoded error %q, want code %s", tc.sentinel, tc.want)
			}
			if got != tc.want {
				t.Errorf("got code %s, want %s", got, tc.want)
			}
			wrapped := fmt.Errorf("open: %w", tc.sentinel)
			if !errors.Is(wrapped, tc.sentinel) {
				t.Errorf("errors.Is through wrap = false, want true")
			}
		})
	}
}
