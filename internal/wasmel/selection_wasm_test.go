//go:build js && wasm

package wasmel

import (
	"syscall/js"
	"testing"
)

// fakeControl builds a plain JS object shaped like a text control. The
// setSelectionRange and setRangeText methods record their arguments into calls.
type fakeControl struct {
	obj   js.Value
	calls []string
	fns   []js.Func
}

func newFakeControl(t *testing.T, start, end js.Value, connected bool) *fakeControl {
	t.Helper()
	fc := &fakeControl{obj: js.Global().Get("Object").New()}
	fc.obj.Set("isConnected", connected)
	fc.obj.Set("selectionStart", start)
	fc.obj.Set("selectionEnd", end)
	fc.record("setSelectionRange")
	fc.record("setRangeText")
	fc.record("dispatchEvent")
	t.Cleanup(func() {
		for _, f := range fc.fns {
			f.Release()
		}
	})
	return fc
}

func (fc *fakeControl) record(name string) {
	fn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		fc.calls = append(fc.calls, name)
		return nil
	})
	fc.fns = append(fc.fns, fn)
	fc.obj.Set(name, fn)
}

func TestSelectionReadsUTF16Offsets(t *testing.T) {
	tests := []struct {
		name       string
		start, end js.Value
		connected  bool
		wantOK     bool
		wantStart  int
		wantEnd    int
	}{
		{name: "collapsed caret", start: js.ValueOf(4), end: js.ValueOf(4), connected: true, wantOK: true, wantStart: 4, wantEnd: 4},
		{name: "range over non-BMP text", start: js.ValueOf(1), end: js.ValueOf(3), connected: true, wantOK: true, wantStart: 1, wantEnd: 3},
		{name: "null selection on unsupported type", start: js.Null(), end: js.Null(), connected: true, wantOK: false},
		{name: "detached element", start: js.ValueOf(1), end: js.ValueOf(2), connected: false, wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := New(newFakeControl(t, tc.start, tc.end, tc.connected).obj)
			start, end, ok := h.TextSelection()
			if ok != tc.wantOK || start != tc.wantStart || end != tc.wantEnd {
				t.Errorf("TextSelection() = %d, %d, %v; got %d, %d, %v, want %d, %d, %v",
					start, end, ok, start, end, ok, tc.wantStart, tc.wantEnd, tc.wantOK)
			}
		})
	}
}

func TestSelectionWriteRoutesThroughSetSelectionRange(t *testing.T) {
	fc := newFakeControl(t, js.ValueOf(0), js.ValueOf(0), true)
	h := New(fc.obj)
	if !h.SetTextSelection(1, 3) {
		t.Fatalf("SetTextSelection(1, 3) = false, want true")
	}
	if len(fc.calls) != 1 || fc.calls[0] != "setSelectionRange" {
		t.Errorf("calls = %v, want [setSelectionRange]", fc.calls)
	}
}

func TestSelectionWriteUnsupportedAndDetachedFailSafely(t *testing.T) {
	tests := []struct {
		name      string
		start     js.Value
		connected bool
	}{
		{name: "unsupported control", start: js.Null(), connected: true},
		{name: "detached control", start: js.ValueOf(0), connected: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fc := newFakeControl(t, tc.start, tc.start, tc.connected)
			h := New(fc.obj)
			if h.SetTextSelection(0, 1) {
				t.Errorf("SetTextSelection() = true, want false")
			}
			if h.ReplaceTextSelection("x") {
				t.Errorf("ReplaceTextSelection() = true, want false")
			}
			if len(fc.calls) != 0 {
				t.Errorf("calls = %v, want none", fc.calls)
			}
		})
	}
}

func TestSelectionSetFailureReturnsFalse(t *testing.T) {
	fc := newFakeControl(t, js.ValueOf(0), js.ValueOf(0), true)
	// A non-function setSelectionRange makes the JS call throw on the Go side.
	fc.obj.Set("setSelectionRange", js.ValueOf(42))
	h := New(fc.obj)
	if h.SetTextSelection(0, 1) {
		t.Errorf("SetTextSelection() with throwing control = true, want false")
	}
}

func TestSelectionReplaceCallsSetRangeTextAndDispatchesInput(t *testing.T) {
	fc := newFakeControl(t, js.ValueOf(1), js.ValueOf(3), true)
	h := New(fc.obj)
	if !h.ReplaceTextSelection("[v]") {
		t.Fatalf("ReplaceTextSelection() = false, want true")
	}
	want := []string{"setRangeText", "dispatchEvent"}
	if len(fc.calls) != len(want) {
		t.Fatalf("calls = %v, want %v", fc.calls, want)
	}
	for i := range want {
		if fc.calls[i] != want[i] {
			t.Errorf("calls[%d] = %q, want %q", i, fc.calls[i], want[i])
		}
	}
}
