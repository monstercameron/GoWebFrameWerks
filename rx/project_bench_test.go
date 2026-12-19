//go:build !js || !wasm

package rx_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// The benchmarks below compare three ways to bind the six fields of every row
// of a 1000 row KeyedList. Each binding is modelled as a WatchSync that
// computes a string and stores it in a slot only when it changed, which is
// what a client text binding does minus the DOM write. DOM cost is therefore
// not measured; only the reactive layer is.
//
//	variant A: hand-written closures   func(t) string { return item.Get(t).F }
//	variant B: rx.View projections     rx.View(item.Get, accessor)
//	variant C: rx.KeyedField per field one memoised field signal per field

type projectBenchRow struct {
	ID     int
	Title  string
	Author string
	Genre  string
	Year   int
	Fav    bool
	Done   bool
}

const projectBenchRows = 1000

func projectBenchList() *rx.KeyedList[int, projectBenchRow] {
	rows := make([]projectBenchRow, projectBenchRows)
	for i := range rows {
		rows[i] = projectBenchRow{ID: i, Title: "title " + strconv.Itoa(i), Author: "author", Genre: "genre", Year: 1900 + i%100}
	}
	return rx.NewKeyedList(rows, func(r projectBenchRow) int { return r.ID })
}

func projectStar(on bool) string {
	if on {
		return "★"
	}
	return "☆"
}

// projectBinder attaches one string getter as a watcher and counts how many
// times a getter ran and how many slot writes (the DOM writes) resulted.
type projectBinder struct {
	ctx    context.Context
	slots  []string
	runs   int
	writes int
}

func (b *projectBinder) bind(g rx.Getter[string]) {
	slot := len(b.slots)
	b.slots = append(b.slots, "")
	rx.WatchSync(b.ctx, func(t *rx.Track) {
		b.runs++
		if s := g(t); s != b.slots[slot] {
			b.slots[slot] = s
			b.writes++
		}
	})
}

// projectBindVariant binds the six fields of every row in list using the named
// variant and returns the binder. fieldRuns, when non-nil, counts lens reads
// in variant C.
func projectBindVariant(b testing.TB, variant string, ctx context.Context, list *rx.KeyedList[int, projectBenchRow], fieldRuns *int) *projectBinder {
	pb := &projectBinder{ctx: ctx, slots: make([]string, 0, projectBenchRows*6)}
	for k := 0; k < projectBenchRows; k++ {
		item, _, ok := list.RowRead(k)
		if !ok {
			b.Fatalf("row %d missing", k)
		}
		switch variant {
		case "A":
			pb.bind(func(t *rx.Track) string { return item.Get(t).Title })
			pb.bind(func(t *rx.Track) string { return item.Get(t).Author })
			pb.bind(func(t *rx.Track) string { return item.Get(t).Genre })
			pb.bind(func(t *rx.Track) string { return strconv.Itoa(item.Get(t).Year) })
			pb.bind(func(t *rx.Track) string { return projectStar(item.Get(t).Fav) })
			pb.bind(func(t *rx.Track) string { return projectStar(item.Get(t).Done) })
		case "B":
			pb.bind(rx.View(item.Get, func(r projectBenchRow) string { return r.Title }))
			pb.bind(rx.View(item.Get, func(r projectBenchRow) string { return r.Author }))
			pb.bind(rx.View(item.Get, func(r projectBenchRow) string { return r.Genre }))
			pb.bind(rx.View(item.Get, func(r projectBenchRow) string { return strconv.Itoa(r.Year) }))
			pb.bind(rx.Choose(rx.View(item.Get, func(r projectBenchRow) bool { return r.Fav }), "★", "☆"))
			pb.bind(rx.Choose(rx.View(item.Get, func(r projectBenchRow) bool { return r.Done }), "★", "☆"))
		case "C":
			key := func(*rx.Track) int { return k }
			count := func(f func(projectBenchRow) string) func(projectBenchRow) string {
				return func(r projectBenchRow) string {
					if fieldRuns != nil {
						*fieldRuns++
					}
					return f(r)
				}
			}
			str := func(f func(projectBenchRow) string) *rx.KeyedFieldSignal[string] {
				return rx.KeyedField(ctx, list, key, rx.NewLens(count(f), func(*projectBenchRow, string) {}))
			}
			boolean := func(f func(projectBenchRow) bool) *rx.KeyedFieldSignal[bool] {
				return rx.KeyedField(ctx, list, key, rx.NewLens(func(r projectBenchRow) bool {
					if fieldRuns != nil {
						*fieldRuns++
					}
					return f(r)
				}, func(*projectBenchRow, bool) {}))
			}
			title := str(func(r projectBenchRow) string { return r.Title })
			author := str(func(r projectBenchRow) string { return r.Author })
			genre := str(func(r projectBenchRow) string { return r.Genre })
			year := str(func(r projectBenchRow) string { return strconv.Itoa(r.Year) })
			fav := boolean(func(r projectBenchRow) bool { return r.Fav })
			done := boolean(func(r projectBenchRow) bool { return r.Done })
			pb.bind(title.Get)
			pb.bind(author.Get)
			pb.bind(genre.Get)
			pb.bind(year.Get)
			pb.bind(rx.Choose(fav.Get, "★", "☆"))
			pb.bind(rx.Choose(done.Get, "★", "☆"))
		default:
			b.Fatalf("unknown variant %q", variant)
		}
	}
	return pb
}

func BenchmarkProjectMountRows(b *testing.B) {
	for _, v := range []string{"A", "B", "C"} {
		b.Run("variant"+v, func(b *testing.B) {
			list := projectBenchList()
			b.ReportAllocs()
			for b.Loop() {
				ctx, owner := rx.NewRootContext(context.Background())
				projectBindVariant(b, v, ctx, list, nil)
				owner.Dispose()
			}
		})
	}
}

func BenchmarkProjectToggleOneField(b *testing.B) {
	for _, v := range []string{"A", "B", "C"} {
		b.Run("variant"+v, func(b *testing.B) {
			list := projectBenchList()
			ctx, owner := rx.NewRootContext(context.Background())
			b.Cleanup(owner.Dispose)
			projectBindVariant(b, v, ctx, list, nil)
			toggle := func(r *projectBenchRow) { r.Fav = !r.Fav }
			b.ReportAllocs()
			for b.Loop() {
				list.UpdateKey(500, toggle)
				rx.Flush(ctx)
			}
		})
	}
}

// TestProjectToggleRerunCounts records how many binding functions (and, for
// variant C, field accessors) run when one bool field of one row changes.
// The counts are logged, and only checked for being consistent: a changed
// field must be written exactly once in every variant.
func TestProjectToggleRerunCounts(t *testing.T) {
	for _, v := range []string{"A", "B", "C"} {
		t.Run("variant"+v, func(t *testing.T) {
			list := projectBenchList()
			ctx, owner := rx.NewRootContext(context.Background())
			t.Cleanup(owner.Dispose)
			var fieldRuns int
			pb := projectBindVariant(t, v, ctx, list, &fieldRuns)
			runs0, writes0, fields0 := pb.runs, pb.writes, fieldRuns

			list.UpdateKey(500, func(r *projectBenchRow) { r.Fav = !r.Fav })
			rx.Flush(ctx)

			gotRuns, gotWrites, gotFields := pb.runs-runs0, pb.writes-writes0, fieldRuns-fields0
			t.Logf("variant %s: binding functions re-run=%d, slot writes=%d, field accessor runs=%d", v, gotRuns, gotWrites, gotFields)
			if gotWrites != 1 {
				t.Errorf("got %d slot writes, want 1", gotWrites)
			}
			if pb.slots[500*6+4] != "★" {
				t.Errorf("got %q, want %q", pb.slots[500*6+4], "★")
			}
		})
	}
}
