//go:build js && wasm

package router

import (
	"sync"
	"syscall/js"
	"testing"
)

// bugfixIssue12Host builds a window-like object. Each field is set only when
// the matching argument is non-nil, so a test can model a partial host.
type bugfixIssue12Host struct {
	mu    sync.Mutex
	calls [][2]float64
}

func bugfixIssue12NewWindow(t *testing.T, scrollX, scrollY any, withScrollTo bool) (js.Value, *bugfixIssue12Host) {
	t.Helper()
	host := &bugfixIssue12Host{}
	win := js.Global().Get("Object").New()
	if scrollX != nil {
		win.Set("scrollX", scrollX)
	}
	if scrollY != nil {
		win.Set("scrollY", scrollY)
	}
	if withScrollTo {
		fn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			host.mu.Lock()
			host.calls = append(host.calls, [2]float64{args[0].Float(), args[1].Float()})
			host.mu.Unlock()
			return nil
		})
		t.Cleanup(fn.Release)
		win.Set("scrollTo", fn)
	}
	return win, host
}

// bugfixIssue12Commit runs commit on a memory-backed controller and returns the
// recovered panic value, or nil when commit returned normally.
func bugfixIssue12Commit(win js.Value, cfg navConfig) (panicked any) {
	defer func() { panicked = recover() }()
	hc := &historyController{
		scrolls:    map[int]scrollPos{0: {x: 10, y: 20}},
		window:     win,
		historyObj: js.Undefined(),
	}
	hc.commit(Location{Path: "/issue12"}, nil, nil, cfg)
	return nil
}

func TestBugfixIssue12CommitPartialHost(t *testing.T) {
	cases := []struct {
		name        string
		scrollX     any
		scrollY     any
		withScrollT bool
		cfg         navConfig
		wantCalls   int
		wantCall    [2]float64
	}{
		{
			name:      "no scroll fields and no scrollTo",
			cfg:       navConfig{hasScroll: true, scroll: true},
			wantCalls: 0,
		},
		{
			name:        "fields present but scrollTo missing, from history",
			scrollX:     3.0,
			scrollY:     4.0,
			withScrollT: false,
			cfg:         navConfig{fromHistory: true, historyIdx: 0},
			wantCalls:   0,
		},
		{
			name:        "scrollTo present but scroll fields missing, default scroll",
			withScrollT: true,
			cfg:         navConfig{},
			wantCalls:   1,
			wantCall:    [2]float64{0, 0},
		},
		{
			name:        "non-number scroll fields do not panic",
			scrollX:     "left",
			scrollY:     js.Null(),
			withScrollT: true,
			cfg:         navConfig{},
			wantCalls:   1,
			wantCall:    [2]float64{0, 0},
		},
		{
			name:        "numeric host restores saved position",
			scrollX:     1.0,
			scrollY:     2.0,
			withScrollT: true,
			cfg:         navConfig{fromHistory: true, historyIdx: 0},
			wantCalls:   1,
			wantCall:    [2]float64{10, 20},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			win, host := bugfixIssue12NewWindow(t, tc.scrollX, tc.scrollY, tc.withScrollT)
			if p := bugfixIssue12Commit(win, tc.cfg); p != nil {
				t.Fatalf("commit panicked: %v, want no panic", p)
			}
			host.mu.Lock()
			defer host.mu.Unlock()
			if got := len(host.calls); got != tc.wantCalls {
				t.Fatalf("scrollTo calls=%d, want %d", got, tc.wantCalls)
			}
			if tc.wantCalls == 1 && host.calls[0] != tc.wantCall {
				t.Fatalf("scrollTo args=%v, want %v", host.calls[0], tc.wantCall)
			}
		})
	}
}
