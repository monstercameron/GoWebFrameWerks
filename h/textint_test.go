//go:build !js || !wasm

package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type textIntRow struct {
	Author string
	Fav    bool
	Count  uint64
	Delta  int16
}

// TestProjectionBindingsUpdate mounts bindings built from rx.View, rx.Eq,
// rx.Choose and h.TextInt and checks they follow their source, and only then.
func TestProjectionBindingsUpdate(t *testing.T) {
	row := rx.NewEqual(textIntRow{Author: "Ada", Count: 1, Delta: -1}, func(a, b textIntRow) bool { return a == b })
	other := rx.New(0)
	var authorRuns int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		author := rx.View(row.Get, func(r textIntRow) string { authorRuns++; return r.Author })
		fav := rx.Choose(rx.View(row.Get, func(r textIntRow) bool { return r.Fav }), "★", "☆")
		return h.Div(
			h.Span(h.ID("author"), h.Text(author)),
			h.Span(h.ID("fav"), h.Text(fav)),
			h.Span(h.ID("count"), h.TextInt(rx.View(row.Get, func(r textIntRow) uint64 { return r.Count }))),
			h.Span(h.ID("delta"), h.TextInt(rx.View(row.Get, func(r textIntRow) int16 { return r.Delta }))),
			h.Button(h.ID("btn"), h.BindBoolAttr("disabled", rx.Eq(rx.View(row.Get, func(r textIntRow) string { return r.Author }), "Grace"))),
			h.Span(h.ID("other"), h.TextInt(other.Get)),
		)
	})

	text := func(id string) string {
		t.Helper()
		el := dom.QueryAll("#" + id)
		if len(el) != 1 {
			t.Fatalf("#%s matched %d elements, want 1", id, len(el))
		}
		return el[0].Text()
	}
	if got := text("author") + text("fav") + text("count") + text("delta"); got != "Ada☆1-1" {
		t.Fatalf("initial got %q, want %q", got, "Ada☆1-1")
	}
	runs := authorRuns

	other.Set(5)
	dom.Flush()
	if got := text("other"); got != "5" {
		t.Errorf("other got %q, want %q", got, "5")
	}
	if authorRuns != runs {
		t.Errorf("author projection re-ran on unrelated change: got %d runs, want %d", authorRuns, runs)
	}

	row.Set(textIntRow{Author: "Grace", Fav: true, Count: 18446744073709551615, Delta: 32767})
	dom.Flush()
	if got := text("author") + text("fav") + text("count") + text("delta"); got != "Grace★1844674407370955161532767" {
		t.Errorf("after update got %q, want %q", got, "Grace★1844674407370955161532767")
	}
	if authorRuns == runs {
		t.Errorf("author projection did not re-run after the row changed")
	}
}
