package h

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

type scrollTestHandle struct {
	view.ElementHandle
	top, client, height float64
}

func (h *scrollTestHandle) ScrollTop() float64       { return h.top }
func (h *scrollTestHandle) ClientHeight() float64    { return h.client }
func (h *scrollTestHandle) ScrollHeight() float64    { return h.height }
func (h *scrollTestHandle) SetScrollTop(top float64) { h.top = top }

func TestElRefScrollMetrics(t *testing.T) {
	tests := []struct {
		name string
		ref  *ElRef
		want [3]float64
	}{
		{name: "nil ref"},
		{name: "unbound ref", ref: &ElRef{}},
		{name: "bound ref", ref: newElRef(&scrollTestHandle{top: 12, client: 80, height: 240}), want: [3]float64{12, 80, 240}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := [3]float64{tc.ref.ScrollTop(), tc.ref.ClientHeight(), tc.ref.ScrollHeight()}
			if got != tc.want {
				t.Errorf("metrics = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestElRefSetScrollTop(t *testing.T) {
	h := &scrollTestHandle{}
	ref := newElRef(h)
	ref.SetScrollTop(99)
	if got := h.top; got != 99 {
		t.Errorf("scrollTop = %v, want 99", got)
	}
	var detached *ElRef
	detached.SetScrollTop(10)
}
