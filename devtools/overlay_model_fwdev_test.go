//go:build fwdev

package devtools

import (
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func TestOverlayTree(t *testing.T) {
	got := overlayTree([]devhook.ComponentInfo{
		{OwnerID: 1, Name: "App"},
		{OwnerID: 2, Name: "Cart", ParentID: 1},
		{OwnerID: 3, Name: "Footer", ParentID: 1},
		{OwnerID: 4, Name: "Row", ParentID: 2},
		{OwnerID: 5, Name: "Orphan", ParentID: 99},
		{OwnerID: 6, Name: "Self", ParentID: 6},
	})
	type row struct {
		name  string
		depth int
	}
	var rows []row
	for _, n := range got {
		rows = append(rows, row{n.Name, n.Depth})
	}
	want := []row{{"App", 0}, {"Cart", 1}, {"Row", 2}, {"Footer", 1}, {"Orphan", 0}, {"Self", 0}}
	if !slices.Equal(rows, want) {
		t.Errorf("overlayTree() = %v, want %v", rows, want)
	}
	if got := overlayTree(nil); len(got) != 0 {
		t.Errorf("overlayTree(nil) = %v, want no rows", got)
	}
}

func TestExplainUpdate(t *testing.T) {
	detail := devhook.ComponentDetail{
		Reads: []devhook.ComponentRead{
			{Key: "cart.count", Kind: "signal", Value: 3, HasValue: true},
			{Key: "cart.note", Kind: "signal"},
			{Ref: "derived@0x1", Kind: "derived"},
		},
		Effects: []devhook.ComponentEffect{
			{Name: "comp#1", Kind: "effect", Runs: 2, LastRunMs: 100, LastDurationMs: 0.5},
			{Name: "comp#2", Kind: "watch", Runs: 1, LastRunMs: 900, LastDurationMs: 0.25},
			{Name: "comp#3", Kind: "effect"},
		},
	}
	set := func(key string) CausalEvent { return CausalEvent{Kind: "signal.set", Target: key} }

	t.Run("the newest write to a signal it reads is the cause", func(t *testing.T) {
		got := explainUpdate(detail, []CausalEvent{
			set("cart.count"), set("cart.note"), set("other"), set("cart.count"),
			{Kind: "warning", Target: "cart.count"}, set("other"),
		}, 1000)
		if want := []string{"signal.set cart.count (now 3)", "signal.set cart.note", "signal.set cart.count"}; !slices.Equal(got.Writes, want) {
			t.Errorf("Writes = %q, want %q", got.Writes, want)
		}
		if want := []string{"watch comp#2 ran 100ms ago, 1 runs, last 0.25 ms", "effect comp#1 ran 900ms ago, 2 runs, last 0.50 ms"}; !slices.Equal(got.Runs, want) {
			t.Errorf("Runs = %q, want %q", got.Runs, want)
		}
		if want := []string{"signal.set other", "signal.set other"}; got.Derived != 1 || !slices.Equal(got.Others, want) {
			t.Errorf("Derived, Others = %d, %q, want 1 and %q for the derived value", got.Derived, got.Others, want)
		}
		plain := devhook.ComponentDetail{Reads: detail.Reads[:1]}
		if got := explainUpdate(plain, []CausalEvent{set("cart.count"), set("other")}, 0); got.Others != nil {
			t.Errorf("Others = %q, want none when every read has a name", got.Others)
		}
	})
	t.Run("events that do not concern it are kept apart", func(t *testing.T) {
		got := explainUpdate(detail, []CausalEvent{set("a"), {Kind: "warning", Target: "b", Detail: "slow"}}, 1000)
		if len(got.Writes) != 0 {
			t.Errorf("Writes = %q, want none", got.Writes)
		}
		if want := []string{"warning b: slow", "signal.set a"}; !slices.Equal(got.Others, want) {
			t.Errorf("Others = %q, want %q", got.Others, want)
		}
	})
	t.Run("writes are capped", func(t *testing.T) {
		if got := explainUpdate(detail, slices.Repeat([]CausalEvent{set("cart.count")}, 9), 0); len(got.Writes) != overlayMaxWrites {
			t.Errorf("len(Writes) = %d, want %d", len(got.Writes), overlayMaxWrites)
		}
	})
}
