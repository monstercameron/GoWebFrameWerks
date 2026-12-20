package errcode

import (
	"errors"
	"strings"
	"testing"
)

type panicCause struct{ message string }

func (p panicCause) Error() string { return p.message }

func TestFromPanic(t *testing.T) {
	cause := panicCause{message: "boom"}
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{name: "error", value: cause, want: "boom"},
		{name: "string", value: "boom", want: "boom"},
		{name: "other", value: 42, want: "non-error panic value"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := FromPanic("worker panicked", tc.value)
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Error() = %q, want it to contain %q", err.Error(), tc.want)
			}
			if code, ok := CodeOf(err); !ok || code != ConcPanic {
				t.Errorf("CodeOf(err) = (%q, %v), want (%q, true)", code, ok, ConcPanic)
			}
			if tc.name == "error" {
				if !errors.Is(err, cause) {
					t.Error("errors.Is(err, cause) = false, want true")
				}
				var got panicCause
				if !errors.As(err, &got) || got != cause {
					t.Errorf("errors.As(err, &got) = (%v, %v), want (%v, true)", got, got == cause, cause)
				}
			}
		})
	}
}
