//go:build js && wasm

package router

import (
	"syscall/js"
	"testing"
)

// TestBugfixIssue158SameRouteHashScroll covers #158: a same-route navigation
// that changes only the fragment scrolls to the target as commit does, honours
// WithScroll(false), and does not scroll on history (popstate) navigation.
func TestBugfixIssue158SameRouteHashScroll(t *testing.T) {
	cases := []struct {
		name          string
		withElement   bool
		loc           Location
		cfg           navConfig
		wantScrollTo  int
		wantScrollInt int
	}{
		{
			name:          "hash-only navigation scrolls to the fragment",
			withElement:   true,
			loc:           Location{Path: "/", Hash: "sec-2"},
			cfg:           navConfig{scroll: true},
			wantScrollInt: 1,
		},
		{
			name:        "WithScroll(false) leaves the position alone",
			withElement: true,
			loc:         Location{Path: "/", Hash: "sec-2"},
			cfg:         navConfig{hasScroll: true, scroll: false},
		},
		{
			name:        "popstate does not scroll, the browser restores it",
			withElement: true,
			loc:         Location{Path: "/", Hash: "sec-2"},
			cfg:         navConfig{fromHistory: true, historyIdx: 0, scroll: true},
		},
		{
			name:        "no fragment does not scroll",
			withElement: true,
			loc:         Location{Path: "/"},
			cfg:         navConfig{scroll: true},
		},
		{
			name:        "missing target does not scroll to top",
			withElement: false,
			loc:         Location{Path: "/", Hash: "sec-2"},
			cfg:         navConfig{scroll: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &bugfixIssue29Host{}
			hc := &historyController{
				scrolls:    map[int]scrollPos{},
				window:     bugfixIssue29Window(t, h, tc.withElement),
				historyObj: js.Undefined(),
			}
			hc.recordQueryOnly(tc.loc, tc.cfg)
			h.mu.Lock()
			defer h.mu.Unlock()
			if got := len(h.scrollTo); got != tc.wantScrollTo {
				t.Fatalf("scrollTo calls=%d, want %d", got, tc.wantScrollTo)
			}
			if got := len(h.scrollIntos); got != tc.wantScrollInt {
				t.Fatalf("scrollIntoView calls=%d, want %d", got, tc.wantScrollInt)
			}
		})
	}
}

// TestBugfixIssue158RepeatHashScrollsAgain covers re-clicking a link to the
// hash that is already current: each click scrolls again.
func TestBugfixIssue158RepeatHashScrollsAgain(t *testing.T) {
	h := &bugfixIssue29Host{}
	hc := &historyController{
		scrolls:    map[int]scrollPos{},
		window:     bugfixIssue29Window(t, h, true),
		historyObj: js.Undefined(),
	}
	loc := Location{Path: "/", Hash: "sec-2"}
	for range 2 {
		hc.recordQueryOnly(loc, navConfig{scroll: true})
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if got := len(h.scrollIntos); got != 2 {
		t.Fatalf("scrollIntoView calls=%d, want 2", got)
	}
}
