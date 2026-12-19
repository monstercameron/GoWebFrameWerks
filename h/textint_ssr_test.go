//go:build !js || !wasm

package h_test

import (
	"math"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type textIntCount int32

func TestTextIntSSR(t *testing.T) {
	tests := []struct {
		name string
		node h.Node
		want string
	}{
		{"int negative", h.Span(h.TextInt(rx.New(-42).Get)), "<span><!--$0-->-42<!--/0--></span>"},
		{"int zero", h.Span(h.TextInt(rx.New(0).Get)), "<span><!--$0-->0<!--/0--></span>"},
		{"int8 min", h.Span(h.TextInt(rx.New(int8(math.MinInt8)).Get)), "<span><!--$0-->-128<!--/0--></span>"},
		{"int64 min", h.Span(h.TextInt(rx.New(int64(math.MinInt64)).Get)), "<span><!--$0-->-9223372036854775808<!--/0--></span>"},
		{"int64 max", h.Span(h.TextInt(rx.New(int64(math.MaxInt64)).Get)), "<span><!--$0-->9223372036854775807<!--/0--></span>"},
		{"uint64 max", h.Span(h.TextInt(rx.New(uint64(math.MaxUint64)).Get)), "<span><!--$0-->18446744073709551615<!--/0--></span>"},
		{"uint8 max", h.Span(h.TextInt(rx.New(uint8(255)).Get)), "<span><!--$0-->255<!--/0--></span>"},
		{"uintptr", h.Span(h.TextInt(rx.New(uintptr(7)).Get)), "<span><!--$0-->7<!--/0--></span>"},
		{"named type", h.Span(h.TextInt(rx.New(textIntCount(-3)).Get)), "<span><!--$0-->-3<!--/0--></span>"},
		{"nil getter", h.Span(h.TextInt[int](nil)), "<span>0</span>"},
		{"nil getter uint64", h.Span(h.TextInt[uint64](nil)), "<span>0</span>"},
		{"sentence", h.Span(h.TextInt(rx.New(3).Get), h.T(" of "), h.TextInt(rx.New(uint16(9)).Get), h.T(" books")), "<span><!--$0-->3<!--/0--> of <!--$1-->9<!--/1--> books</span>"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := renderSSR(t, tc.node); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
