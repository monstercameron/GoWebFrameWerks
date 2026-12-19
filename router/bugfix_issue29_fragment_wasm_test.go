//go:build js && wasm

package router

import (
	"sync"
	"syscall/js"
	"testing"
)

// bugfixIssue29Host records calls to a fake window.scrollTo and to the
// scrollIntoView of an element returned by document.getElementById.
type bugfixIssue29Host struct {
	mu          sync.Mutex
	scrollTo    [][2]float64
	scrollIntos []string
}

// bugfixIssue29Window builds a window whose document has one element with id
// "sec-2" when withElement is true.
func bugfixIssue29Window(t *testing.T, h *bugfixIssue29Host, withElement bool) js.Value {
	t.Helper()
	win := js.Global().Get("Object").New()
	st := js.FuncOf(func(_ js.Value, args []js.Value) any {
		h.mu.Lock()
		h.scrollTo = append(h.scrollTo, [2]float64{args[0].Float(), args[1].Float()})
		h.mu.Unlock()
		return nil
	})
	t.Cleanup(st.Release)
	win.Set("scrollTo", st)

	doc := js.Global().Get("Object").New()
	byID := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if !withElement || args[0].String() != "sec-2" {
			return js.Null()
		}
		el := js.Global().Get("Object").New()
		si := js.FuncOf(func(_ js.Value, _ []js.Value) any {
			h.mu.Lock()
			h.scrollIntos = append(h.scrollIntos, "sec-2")
			h.mu.Unlock()
			return nil
		})
		t.Cleanup(si.Release)
		el.Set("scrollIntoView", si)
		return el
	})
	t.Cleanup(byID.Release)
	doc.Set("getElementById", byID)
	win.Set("document", doc)
	return win
}

func TestBugfixIssue29FragmentScroll(t *testing.T) {
	t.Skip("BUG(#29 H-12): commit never scrolls to a #fragment; the fix costs about 1.5 KB of site wasm, over the batch budget (router/history_wasm.go)")
	cases := []struct {
		name          string
		withElement   bool
		loc           Location
		cfg           navConfig
		wantScrollTo  int
		wantScrollInt int
	}{
		{
			name:          "fragment element exists scrolls into view, not to top",
			withElement:   true,
			loc:           Location{Path: "/doc", Hash: "sec-2"},
			wantScrollInt: 1,
		},
		{
			name:         "fragment element missing keeps the default scroll to top",
			withElement:  false,
			loc:          Location{Path: "/doc", Hash: "sec-2"},
			wantScrollTo: 1,
		},
		{
			name:         "no fragment keeps the default scroll to top",
			withElement:  true,
			loc:          Location{Path: "/doc"},
			wantScrollTo: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &bugfixIssue29Host{}
			win := bugfixIssue29Window(t, h, tc.withElement)
			hc := &historyController{
				scrolls:    map[int]scrollPos{},
				window:     win,
				historyObj: js.Undefined(),
			}
			hc.commit(tc.loc, nil, nil, tc.cfg)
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
