package router

import "testing"

// TestEnsureStateReplacesTypedNil pins that a stored typed nil pointer is treated
// as missing state and replaced, never returned to callers that dereference it.
func TestEnsureStateReplacesTypedNil(t *testing.T) {
	tests := []struct {
		name string
		got  func() bool
	}{
		{"nav timing", func() bool {
			c := &Context{navTiming: (*navTimingState)(nil)}
			return c.ensureNavTimingLocked() != nil
		}},
		{"prefetch", func() bool {
			r := &muxRoot{prefetch: (*prefetchState)(nil)}
			return r.ensurePrefetchStateLocked() != nil
		}},
		{"route ext config", func() bool {
			return ensureRouteExtCfg(&routeConfig{ext: (*routeExtraConfig)(nil)}) != nil
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.got() {
				t.Errorf("ensure with stored typed nil returned nil, want fresh state")
			}
		})
	}
}

// TestEnsureStateReusesExisting pins that existing state is returned as is.
func TestEnsureStateReusesExisting(t *testing.T) {
	c := &Context{}
	if a, b := c.ensureNavTimingLocked(), c.ensureNavTimingLocked(); a != b {
		t.Errorf("nav timing state changed between calls: got %p, want %p", b, a)
	}
	r := &muxRoot{}
	if a, b := r.ensurePrefetchStateLocked(), r.ensurePrefetchStateLocked(); a != b {
		t.Errorf("prefetch state changed between calls: got %p, want %p", b, a)
	}
	cfg := &routeConfig{}
	if a, b := ensureRouteExtCfg(cfg), ensureRouteExtCfg(cfg); a != b {
		t.Errorf("route ext config changed between calls: got %p, want %p", b, a)
	}
}
