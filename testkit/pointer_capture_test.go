//go:build !js || !wasm

package testkit

import "testing"

func TestHeadlessPointerCapture(t *testing.T) {
	root := &domNode{kind: kindRoot}
	dom := &TestDOM{root: root}
	child := &domNode{kind: kindElement, parent: root}
	el := &headlessHandle{dom: dom, el: child}
	detached := &domNode{kind: kindElement}
	off := &headlessHandle{dom: dom, el: detached}
	other := &headlessHandle{dom: dom, el: &domNode{kind: kindElement, parent: root}}

	tests := []struct {
		name string
		got  bool
		want bool
	}{
		{"set on connected element", el.SetPointerCapture(1), true},
		{"set on detached element", off.SetPointerCapture(1), false},
		{"holder reports capture", el.HasPointerCapture(1), true},
		{"other element does not hold capture", other.HasPointerCapture(1), false},
		{"other element cannot release capture", func() bool { other.ReleasePointerCapture(1); return el.HasPointerCapture(1) }(), true},
		{"release by holder", func() bool { el.ReleasePointerCapture(1); return el.HasPointerCapture(1) }(), false},
		{"detached element reports no capture", off.HasPointerCapture(1), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("got %v, want %v", tc.got, tc.want)
			}
		})
	}
}
