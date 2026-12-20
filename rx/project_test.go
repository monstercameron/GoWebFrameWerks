package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type projectState int

const (
	projectIdle projectState = iota
	projectBusy
)

type projectRow struct {
	Author string
	Fav    bool
	N      int
}

func TestView(t *testing.T) {
	tr := rx.Untracked()
	row := rx.New(projectRow{})
	row.Set(projectRow{Author: "Ada", Fav: true, N: 3})
	getAuthor := func(r projectRow) string { return r.Author }
	lens := rx.NewLens(getAuthor, func(r *projectRow, a string) { r.Author = a })

	tests := []struct {
		name string
		got  func() string
		want string
	}{
		{"field", func() string { return rx.View(row.Get, getAuthor)(tr) }, "Ada"},
		{"lens method value", func() string { return rx.View(row.Get, lens.Get)(tr) }, "Ada"},
		{"nil source", func() string { return rx.View[projectRow](nil, getAuthor)(tr) }, ""},
		{"nil fn", func() string { return rx.View[projectRow, string](row.Get, nil)(tr) }, ""},
		{"zero value row", func() string { return rx.View(rx.New(projectRow{}).Get, getAuthor)(tr) }, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got(); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestViewReadsKeyedListRowThroughReadInterface(t *testing.T) {
	type rowValue struct {
		ID    int
		Title string
	}
	list := rx.NewKeyedListEqual([]rowValue{{ID: 1, Title: "first"}}, func(r rowValue) int { return r.ID }, func(a, b rowValue) bool { return a == b })
	row, _, ok := list.RowRead(1)
	if !ok {
		t.Fatal("got no row for key 1, want a row")
	}
	title := rx.View(row.Get, func(r rowValue) string { return r.Title })
	if got := title(rx.Untracked()); got != "first" {
		t.Fatalf("View() got %q, want %q", got, "first")
	}
	if !list.UpdateKey(1, func(r *rowValue) { r.Title = "second" }) {
		t.Fatal("UpdateKey(1) reported no row, want an update")
	}
	if got := title(rx.Untracked()); got != "second" {
		t.Fatalf("View() after update got %q, want %q", got, "second")
	}
}

func TestEq(t *testing.T) {
	tr := rx.Untracked()
	state := rx.New(projectBusy)
	tests := []struct {
		name string
		g    rx.Getter[bool]
		want bool
	}{
		{"named type equal", rx.Eq(state.Get, projectBusy), true},
		{"named type different", rx.Eq(state.Get, projectIdle), false},
		{"zero value", rx.Eq(rx.New(0).Get, 0), true},
		{"nil source", rx.Eq[int](nil, 0), false},
		{"string", rx.Eq(rx.New("a").Get, "a"), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.g(tr); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestChoose(t *testing.T) {
	tr := rx.Untracked()
	on := rx.New(true)
	off := rx.New(false)
	tests := []struct {
		name string
		g    rx.Getter[string]
		want string
	}{
		{"true", rx.Choose(on.Get, "yes", "no"), "yes"},
		{"false", rx.Choose(off.Get, "yes", "no"), "no"},
		{"nil cond", rx.Choose(nil, "yes", "no"), "no"},
		{"zero values", rx.Choose(on.Get, "", "no"), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.g(tr); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMapWrappersMatchView(t *testing.T) {
	tr := rx.Untracked()
	sig := rx.New(4)
	double := func(v int) int { return v * 2 }
	tests := []struct {
		name string
		g    rx.Getter[int]
		want int
	}{
		{"MapGetter", rx.View(sig.Get, double), 8},
		{"MapGetter nil", rx.View[int, int](nil, double), 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.g(tr); got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

// TestProjectionTracking checks that a watcher built on a projection re-runs
// when its source changes and only then.
func TestProjectionTracking(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	row := rx.New(projectRow{Author: "Ada"})
	other := rx.New(0)
	state := rx.New(projectIdle)
	on := rx.New(false)

	author := rx.View(row.Get, func(r projectRow) string { return r.Author })
	busy := rx.Eq(state.Get, projectBusy)
	mark := rx.Choose(on.Get, "x", "o")

	var runs int
	var gotAuthor, gotMark string
	var gotBusy bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		runs++
		gotAuthor, gotBusy, gotMark = author(tr), busy(tr), mark(tr)
	})
	if runs != 1 {
		t.Fatalf("initial runs = %d, want 1", runs)
	}

	steps := []struct {
		name     string
		do       func()
		wantRuns int
		check    func() bool
	}{
		{"unrelated signal", func() { other.Set(1) }, 1, func() bool { return gotAuthor == "Ada" }},
		{"same value", func() { state.Set(projectIdle) }, 1, func() bool { return !gotBusy }},
		{"row changes", func() { row.Set(projectRow{Author: "Grace"}) }, 2, func() bool { return gotAuthor == "Grace" }},
		{"state changes", func() { state.Set(projectBusy) }, 3, func() bool { return gotBusy }},
		{"cond changes", func() { on.Set(true) }, 4, func() bool { return gotMark == "x" }},
	}
	for _, st := range steps {
		st.do()
		if runs != st.wantRuns {
			t.Fatalf("%s: runs = %d, want %d", st.name, runs, st.wantRuns)
		}
		if !st.check() {
			t.Fatalf("%s: stale value author=%q busy=%v mark=%q", st.name, gotAuthor, gotBusy, gotMark)
		}
	}
}

var (
	projectSinkString string
	projectSinkBool   bool
)

func TestProjectionReadsDoNotAllocate(t *testing.T) {
	tr := rx.Untracked()
	row := rx.New(projectRow{Author: "Ada", Fav: true})
	state := rx.New(projectBusy)
	author := rx.View(row.Get, func(r projectRow) string { return r.Author })
	busy := rx.Eq(state.Get, projectBusy)
	mark := rx.Choose(rx.View(row.Get, func(r projectRow) bool { return r.Fav }), "★", "☆")

	tests := []struct {
		name string
		read func()
	}{
		{"View", func() { projectSinkString = author(tr) }},
		{"Eq", func() { projectSinkBool = busy(tr) }},
		{"Choose", func() { projectSinkString = mark(tr) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if n := testing.AllocsPerRun(100, tc.read); n != 0 {
				t.Errorf("got %v allocs per read, want 0", n)
			}
		})
	}
}
