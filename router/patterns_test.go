package router_test

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func TestPatterns(t *testing.T) {
	page := func(context.Context, *router.Context) h.Node { return h.None() }
	m := router.New()
	m.HandleIndex(page)
	m.Prefix("/docs", func(r *router.Mux) {
		r.HandleIndex(page)
		r.Handle("/{slug}", page)
	})
	want := []string{"/{$}", "/docs", "/docs/{slug}"}
	if got := m.Patterns(); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := (*router.Mux)(nil).Patterns(); got != nil {
		t.Errorf("got %q, want nil", got)
	}
}
