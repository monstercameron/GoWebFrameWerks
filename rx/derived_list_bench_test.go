package rx_test

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const derivedBenchTotal = 100_000

func makeDerivedBenchTasks(n int) []benchTaskRow {
	statuses := [...]string{"open", "in-progress", "review", "blocked", "done"}
	categories := [...]string{"backend", "frontend", "infra", "perf", "security", "docs"}
	assignees := [...]string{"alice", "bob", "charlie", "dana", "evan", "fiona"}
	prefixes := [...]string{"Audit", "Build", "Cache", "Debug", "Emit", "Fix", "Guard", "Harden", "Index", "Join", "Keep", "Link", "Merge", "Normalize", "Optimize", "Patch"}
	rows := make([]benchTaskRow, n)
	for i := range n {
		p := prefixes[(i*7+3)%len(prefixes)]
		num := (i * 7919) % n
		rows[i] = benchTaskRow{
			ID:       i + 1,
			Title:    p + " task #" + pad6(num),
			Status:   statuses[i%len(statuses)],
			Category: categories[i%len(categories)],
			Assignee: assignees[i%len(assignees)],
			Priority: i % 5,
			Score:    (i * 31) % 1000,
			Done:     i%4 == 0,
		}
	}
	return rows
}

func pad6(n int) string {
	s := strconv.Itoa(n)
	if len(s) >= 6 {
		return s
	}
	return strings.Repeat("0", 6-len(s)) + s
}

func benchCompareByKey(sortKey string) func(a, b benchTaskRow) int {
	switch sortKey {
	case "title":
		return func(a, b benchTaskRow) int {
			if c := cmp.Compare(a.Title, b.Title); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		}
	default:
		return func(a, b benchTaskRow) int {
			return cmp.Compare(a.ID, b.ID)
		}
	}
}

func newDerivedBenchFixture(b *testing.B, initialSort string, throttle time.Duration) (
	context.Context,
	*rx.KeyedList[int, benchTaskRow],
	*rx.KeyedList[int, benchTaskRow],
	*rx.Signal[string],
	*rx.Signal[string],
) {
	b.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	b.Cleanup(owner.Dispose)

	src := rx.NewKeyedList(makeDerivedBenchTasks(derivedBenchTotal), func(r benchTaskRow) int { return r.ID })
	query := rx.New("")
	sortKey := rx.New(initialSort)

	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[benchTaskRow]{
		Throttle: throttle,
		Deps: func(tr *rx.Track) {
			_ = query.Get(tr)
			_ = sortKey.Get(tr)
		},
		Filter: func(r benchTaskRow) bool {
			q := query.Peek()
			return q == "" || strings.Contains(r.Title, q)
		},
		Compare: func(a, b benchTaskRow) int {
			return benchCompareByKey(sortKey.Peek())(a, b)
		},
	})
	if derived.PeekLen() != derivedBenchTotal {
		b.Fatalf("got derived len %d, want %d", derived.PeekLen(), derivedBenchTotal)
	}
	return ctx, src, derived, query, sortKey
}

// BenchmarkDerivedList100kSortKeyChange measures switching sort key between "id" and "title"
// with Filter, Compare, Deps, and Throttle=150ms when source content is unchanged.
func BenchmarkDerivedList100kSortKeyChange(b *testing.B) {
	_, _, _, _, sortKey := newDerivedBenchFixture(b, "id", 150*time.Millisecond)
	sortKey.Set("title")
	sortKey.Set("id")

	b.ReportAllocs()
	var i int
	for b.Loop() {
		if i&1 == 0 {
			sortKey.Set("title")
		} else {
			sortKey.Set("id")
		}
		i++
	}
}

// BenchmarkDerivedList100kSortKeyChangeToTitle measures specifically changing sort key to "title"
// (resetting to "id" outside timing).
func BenchmarkDerivedList100kSortKeyChangeToTitle(b *testing.B) {
	_, _, _, _, sortKey := newDerivedBenchFixture(b, "id", 150*time.Millisecond)
	sortKey.Set("title")
	sortKey.Set("id")

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		sortKey.Set("title")
		b.StopTimer()
		sortKey.Set("id")
		b.StartTimer()
	}
}

// BenchmarkDerivedList100kSortKeyChangeDirty measures switching sort key between "id" and "title"
// after a source row mutation (valuesUnchanged == false in setAllFromIndexed).
func BenchmarkDerivedList100kSortKeyChangeDirty(b *testing.B) {
	_, src, _, _, sortKey := newDerivedBenchFixture(b, "id", 150*time.Millisecond)
	sortKey.Set("title")
	sortKey.Set("id")

	b.ReportAllocs()
	var i int
	for b.Loop() {
		b.StopTimer()
		// First call triggers the leading-edge flush if idle; second stays pending
		// so contentVer != lastBuiltVer when the sort key changes.
		src.UpdateKey(1+(i%derivedBenchTotal), func(r *benchTaskRow) {
			r.Score++
		})
		src.UpdateKey(1+((i+1)%derivedBenchTotal), func(r *benchTaskRow) {
			r.Score++
		})
		b.StartTimer()
		if i&1 == 0 {
			sortKey.Set("title")
		} else {
			sortKey.Set("id")
		}
		i++
	}
}

// BenchmarkDerivedList100kFilterChange measures narrowing a 100k sorted list via a Deps search query.
func BenchmarkDerivedList100kFilterChange(b *testing.B) {
	_, _, derived, query, _ := newDerivedBenchFixture(b, "title", 150*time.Millisecond)
	// Warm up both shapes.
	query.Set("Audit")
	narrowLen := derived.PeekLen()
	query.Set("")
	if narrowLen == 0 || narrowLen >= derivedBenchTotal {
		b.Fatalf("got narrow len %d, want 0 < len < %d", narrowLen, derivedBenchTotal)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		query.Set("Audit")
		b.StopTimer()
		query.Set("")
		b.StartTimer()
	}
}

// BenchmarkDerivedList100kClearFilter measures clearing an active filter back to all 100k rows.
func BenchmarkDerivedList100kClearFilter(b *testing.B) {
	_, _, derived, query, _ := newDerivedBenchFixture(b, "title", 150*time.Millisecond)
	query.Set("Audit")

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		query.Set("")
		if derived.PeekLen() != derivedBenchTotal {
			b.Fatalf("got len %d, want %d", derived.PeekLen(), derivedBenchTotal)
		}
		b.StopTimer()
		query.Set("Audit")
		b.StartTimer()
	}
}

// BenchmarkDerivedList100kSingleUpdateKeyInPlace measures a single UpdateKey under an active
// "title" sort when only a non-sort field changes (in-place O(1) path).
func BenchmarkDerivedList100kSingleUpdateKeyInPlace(b *testing.B) {
	_, src, _, _, _ := newDerivedBenchFixture(b, "title", 0)

	b.ReportAllocs()
	var i int
	for b.Loop() {
		id := 1 + (i % derivedBenchTotal)
		src.UpdateKey(id, func(r *benchTaskRow) { r.Score++ })
		i++
	}
}

// BenchmarkDerivedList100kSingleUpdateKeyMoving measures a single UpdateKey under an active
// "title" sort when the sort key (Title) changes so the row moves in the derived list.
func BenchmarkDerivedList100kSingleUpdateKeyMoving(b *testing.B) {
	_, src, _, _, _ := newDerivedBenchFixture(b, "title", 0)
	const titlePoolSize = 1024
	zzzTitles := make([]string, titlePoolSize)
	aaaTitles := make([]string, titlePoolSize)
	for j := range titlePoolSize {
		zzzTitles[j] = "ZZZ moved #" + pad6(j)
		aaaTitles[j] = "AAA moved #" + pad6(j)
	}
	var nextTitle string
	setTitle := func(r *benchTaskRow) { r.Title = nextTitle }

	b.ReportAllocs()
	var i int
	for b.Loop() {
		id := 1 + ((i * 7919) % derivedBenchTotal)
		if i&1 == 0 {
			nextTitle = zzzTitles[i%titlePoolSize]
		} else {
			nextTitle = aaaTitles[i%titlePoolSize]
		}
		src.UpdateKey(id, setTitle)
		i++
	}
}

// BenchmarkDerivedList100kFlush300InPlace measures 300 in-place UpdateKey calls followed by
// one flush (same flush() path invoked by a 150ms throttled trailing edge).
func BenchmarkDerivedList100kFlush300InPlace(b *testing.B) {
	ctx, src, _, _, _ := newDerivedBenchFixture(b, "title", 0)

	b.ReportAllocs()
	var i int
	for b.Loop() {
		base := (i * 300) % derivedBenchTotal
		rx.Batch(ctx, func() {
			for j := range 300 {
				id := 1 + ((base + j*97) % derivedBenchTotal)
				src.UpdateKey(id, func(r *benchTaskRow) { r.Score++ })
			}
		})
		i++
	}
}

// BenchmarkDerivedList100kFlush300Moving measures 300 sort-key-mutating UpdateKey calls followed
// by one flush (same flush() path invoked by a 150ms throttled trailing edge).
func BenchmarkDerivedList100kFlush300Moving(b *testing.B) {
	ctx, src, _, _, _ := newDerivedBenchFixture(b, "title", 0)
	const titlePoolSize = 1024
	zzzTitles := make([]string, titlePoolSize)
	aaaTitles := make([]string, titlePoolSize)
	for j := range titlePoolSize {
		zzzTitles[j] = "ZZZ moved #" + pad6(j)
		aaaTitles[j] = "AAA moved #" + pad6(j)
	}
	var nextTitle string
	setTitle := func(r *benchTaskRow) { r.Title = nextTitle }

	// Warm up one batch so merge scratch slices are sized.
	rx.Batch(ctx, func() {
		for j := range 300 {
			id := 1 + ((j * 97) % derivedBenchTotal)
			if j&1 == 0 {
				nextTitle = zzzTitles[j%titlePoolSize]
			} else {
				nextTitle = aaaTitles[j%titlePoolSize]
			}
			src.UpdateKey(id, setTitle)
		}
	})

	b.ReportAllocs()
	var i int
	for b.Loop() {
		base := ((i + 1) * 300) % derivedBenchTotal
		rx.Batch(ctx, func() {
			for j := range 300 {
				id := 1 + ((base + j*97) % derivedBenchTotal)
				if (i+j)&1 == 0 {
					nextTitle = zzzTitles[(base+j)%titlePoolSize]
				} else {
					nextTitle = aaaTitles[(base+j)%titlePoolSize]
				}
				src.UpdateKey(id, setTitle)
			}
		})
		i++
	}
}

// BenchmarkDerivedList100kSortKeyChangeCompareNoClosure mirrors NewDerivedListWithState where
// Compare is resolved once per state change instead of calling sortKey.Peek() inside every cmp.
func BenchmarkDerivedList100kSortKeyChangeWithState(b *testing.B) {
	ctx, owner := rx.NewRootContext(context.Background())
	b.Cleanup(owner.Dispose)

	src := rx.NewKeyedList(makeDerivedBenchTasks(derivedBenchTotal), func(r benchTaskRow) int { return r.ID })
	sortKey := rx.New("id")
	query := rx.New("")
	type viewState struct {
		query   string
		sortKey string
	}
	cmpID := benchCompareByKey("id")
	cmpTitle := benchCompareByKey("title")

	derived := rx.NewDerivedListWithState(ctx, src, rx.DerivedListStateOptions[benchTaskRow, viewState]{
		Throttle: 150 * time.Millisecond,
		State: func(tr *rx.Track) viewState {
			return viewState{query: query.Get(tr), sortKey: sortKey.Get(tr)}
		},
		Filter: func(item benchTaskRow, st viewState) bool {
			return st.query == "" || strings.Contains(item.Title, st.query)
		},
		Compare: func(st viewState) func(a, b benchTaskRow) int {
			if st.sortKey == "title" {
				return cmpTitle
			}
			return cmpID
		},
	})
	if derived.PeekLen() != derivedBenchTotal {
		b.Fatalf("got len %d, want %d", derived.PeekLen(), derivedBenchTotal)
	}
	sortKey.Set("title")
	sortKey.Set("id")

	b.ReportAllocs()
	var i int
	for b.Loop() {
		if i&1 == 0 {
			sortKey.Set("title")
		} else {
			sortKey.Set("id")
		}
		i++
	}
}
