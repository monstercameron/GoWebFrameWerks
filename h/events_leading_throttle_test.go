package h_test

import (
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestThrottleLeadingOnlyOption(t *testing.T) {
	tests := []struct {
		name         string
		opts         []h.EventOption
		wantThrottle time.Duration
		wantLeading  bool
	}{
		{"throttle default keeps trailing", []h.EventOption{h.Throttle(300 * time.Millisecond)}, 300 * time.Millisecond, false},
		{"leading only sets interval and flag", []h.EventOption{h.ThrottleLeadingOnly(300 * time.Millisecond)}, 300 * time.Millisecond, true},
		{"no option leaves both unset", nil, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eh, ok := h.On("click", func(h.Event) {}, tc.opts...).(view.EventHandler)
			if !ok {
				t.Fatalf("h.On returned %T, want view.EventHandler", eh)
			}
			if eh.Throttle != tc.wantThrottle {
				t.Fatalf("Throttle = %v, want %v", eh.Throttle, tc.wantThrottle)
			}
			if eh.LeadingOnly != tc.wantLeading {
				t.Fatalf("LeadingOnly = %v, want %v", eh.LeadingOnly, tc.wantLeading)
			}
		})
	}
}
