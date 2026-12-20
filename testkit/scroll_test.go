//go:build !js || !wasm

package testkit

import "testing"

func TestHeadlessHandleScroll(t *testing.T) {
	dom := &TestDOM{root: &domNode{kind: kindRoot}}
	node := &domNode{kind: kindElement, scrollTop: 17, clientHeight: 90, scrollHeight: 310}
	handle := &headlessHandle{dom: dom, el: node}
	tests := []struct {
		name string
		got  float64
		want float64
	}{
		{name: "top", got: handle.ScrollTop(), want: 17},
		{name: "client height", got: handle.ClientHeight(), want: 90},
		{name: "scroll height", got: handle.ScrollHeight(), want: 310},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("got %v, want %v", tc.got, tc.want)
			}
		})
	}
	handle.SetScrollTop(205)
	if got := handle.ScrollTop(); got != 205 {
		t.Errorf("got %v, want 205", got)
	}
	var detached *headlessHandle
	if got := detached.ScrollTop(); got != 0 {
		t.Errorf("got %v, want 0", got)
	}
}
