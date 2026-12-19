package column

import (
	"context"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestStringPool(t *testing.T) {
	p := NewStringPool()
	if got := p.Len(); got != 1 {
		t.Fatalf("empty pool Len = %d, want 1", got)
	}
	if id := p.Intern(""); id != 0 {
		t.Fatalf("Intern(\"\") = %d, want 0", id)
	}
	if id, ok := p.Lookup(""); !ok || id != 0 {
		t.Fatalf("Lookup(\"\") = (%d, %v), want (0, true)", id, ok)
	}
	if got := p.String(0); got != "" {
		t.Fatalf("String(0) = %q, want \"\"", got)
	}
	if _, ok := p.Lookup("open"); ok {
		t.Fatal("Lookup(\"open\") unexpectedly found")
	}

	id1 := p.Intern("open")
	id2 := p.Intern("closed")
	id3 := p.Intern("open")
	if id1 == 0 || id2 == 0 || id1 == id2 {
		t.Fatalf("unexpected IDs: open=%d closed=%d", id1, id2)
	}
	if id3 != id1 {
		t.Fatalf("dedup failed: open=%d then %d", id1, id3)
	}
	if got := p.Len(); got != 3 {
		t.Fatalf("Len = %d, want 3", got)
	}
	if got := p.String(id1); got != "open" {
		t.Fatalf("String(%d) = %q, want \"open\"", id1, got)
	}
	if got := p.String(id2); got != "closed" {
		t.Fatalf("String(%d) = %q, want \"closed\"", id2, got)
	}
	if got := p.String(999); got != "" {
		t.Fatalf("String(999) = %q, want \"\"", got)
	}
	if got, ok := p.Lookup("closed"); !ok || got != id2 {
		t.Fatalf("Lookup(\"closed\") = (%d, %v), want (%d, true)", got, ok, id2)
	}

	p.Clear()
	if got := p.Len(); got != 1 {
		t.Fatalf("Len after Clear = %d, want 1", got)
	}
	if _, ok := p.Lookup("open"); ok {
		t.Fatal("Lookup(\"open\") found after Clear")
	}

	// Zero-value StringPool lazy init.
	var zp StringPool
	if got := zp.Intern("alpha"); got != 1 {
		t.Fatalf("zero pool Intern = %d, want 1", got)
	}
	if got := zp.String(1); got != "alpha" {
		t.Fatalf("zero pool String(1) = %q, want \"alpha\"", got)
	}

	// Nil receiver safety.
	var np *StringPool
	if np.Intern("x") != 0 || np.String(1) != "" || np.Len() != 0 {
		t.Fatal("nil StringPool methods should return zero values")
	}
	if _, ok := np.Lookup("x"); ok {
		t.Fatal("nil StringPool Lookup should return false")
	}
	np.Clear()
}

func TestColumnsAndSwapRemove(t *testing.T) {
	tbl := NewTable(4)
	ids := tbl.AddIntCol("id")
	scores := tbl.AddFloatCol("score")
	done := tbl.AddBoolCol("done")
	status := tbl.AddDictCol("status")

	// Adding same column name with same type is idempotent.
	if tbl.AddIntCol("id") != ids {
		t.Fatal("AddIntCol duplicate with same type should return existing col")
	}
	// Adding same column name with different type returns nil.
	if tbl.AddFloatCol("id") != nil {
		t.Fatal("AddFloatCol duplicate with mismatched type should return nil")
	}

	// Populate across multiple uint64 bool-word boundaries.
	const n = 130
	tbl.Grow(n)
	if tbl.PeekLen() != n {
		t.Fatalf("PeekLen = %d, want %d", tbl.PeekLen(), n)
	}
	for i := range n {
		ids.Set(i, int64(i*10))
		scores.Set(i, float64(i)*0.5)
		done.Set(i, i == 0 || i == 63 || i == 64 || i == 65 || i == 127 || i == 128 || i == 129)
		if i%2 == 0 {
			status.SetString(i, "open")
		} else {
			status.SetString(i, "done")
		}
	}

	// Late column addition aligns to existing row count.
	extra := tbl.AddIntCol("extra")
	if extra.Len() != n {
		t.Fatalf("late column Len = %d, want %d", extra.Len(), n)
	}

	// Verify bit-packed bool boundaries.
	for _, wantTrue := range []int{0, 63, 64, 65, 127, 128, 129} {
		if !done.Get(wantTrue) {
			t.Fatalf("done.Get(%d) = false, want true", wantTrue)
		}
	}
	for _, wantFalse := range []int{1, 62, 66, 126} {
		if done.Get(wantFalse) {
			t.Fatalf("done.Get(%d) = true, want false", wantFalse)
		}
	}

	// SwapRemove middle row (row 1 replaced by last row 129).
	tbl.SwapRemove(1)
	if tbl.PeekLen() != n-1 {
		t.Fatalf("PeekLen after SwapRemove(1) = %d, want %d", tbl.PeekLen(), n-1)
	}
	if ids.Get(1) != 1290 || scores.Get(1) != 64.5 || !done.Get(1) || status.GetString(1) != "done" {
		t.Fatalf("row 1 after SwapRemove = (%d, %v, %v, %q)", ids.Get(1), scores.Get(1), done.Get(1), status.GetString(1))
	}

	// SwapRemove last row.
	tbl.SwapRemove(tbl.PeekLen() - 1)
	if tbl.PeekLen() != n-2 {
		t.Fatalf("PeekLen after removing last = %d, want %d", tbl.PeekLen(), n-2)
	}

	// Re-appending must start zero-initialized, not carrying stale swapped values.
	r := tbl.AppendRow()
	if ids.Get(r) != 0 || scores.Get(r) != 0 || done.Get(r) || status.GetID(r) != 0 || status.GetString(r) != "" {
		t.Fatalf("re-appended row %d not zeroed: (%d, %v, %v, %d)", r, ids.Get(r), scores.Get(r), done.Get(r), status.GetID(r))
	}

	// SetID accepts valid IDs and ignores invalid ones.
	openID, ok := tbl.Pool().Lookup("open")
	if !ok {
		t.Fatal("missing interned \"open\"")
	}
	status.SetID(r, openID)
	if status.GetString(r) != "open" {
		t.Fatalf("SetID failed: got %q, want \"open\"", status.GetString(r))
	}
	status.SetID(r, 99999)
	if status.GetString(r) != "open" {
		t.Fatalf("invalid SetID overwrote value: got %q", status.GetString(r))
	}

	// Reserve expands capacity without changing length.
	tbl.Reserve(512)
	if tbl.PeekLen() != n-1 {
		t.Fatalf("Reserve changed Len to %d, want %d", tbl.PeekLen(), n-1)
	}
	if cap(ids.data) < 512 || cap(scores.data) < 512 || cap(status.data) < 512 {
		t.Fatal("Reserve did not expand column capacities to >= 512")
	}

	// Clear resets rows and pool.
	tbl.Clear()
	if tbl.PeekLen() != 0 || ids.Len() != 0 || scores.Len() != 0 || done.Len() != 0 || status.Len() != 0 {
		t.Fatal("Clear did not reset table/column lengths")
	}
	if tbl.Pool().Len() != 1 {
		t.Fatalf("Clear did not reset StringPool: Len = %d", tbl.Pool().Len())
	}
}

func TestReactiveContentVersionAndBatchCoalescing(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	tbl := NewTable(100_000)
	ids := tbl.AddIntCol("id")
	scores := tbl.AddFloatCol("score")
	done := tbl.AddBoolCol("done")
	status := tbl.AddDictCol("status")

	verRuns := 0
	lenRuns := 0
	var lastVer uint64
	var lastLen int

	rx.WatchSync(ctx, func(tr *rx.Track) {
		lastVer = tbl.ContentVersion(tr)
		verRuns++
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		lastLen = tbl.Len(tr)
		lenRuns++
	})

	if verRuns != 1 || lenRuns != 1 || lastVer != 0 || lastLen != 0 {
		t.Fatalf("initial watch state = (verRuns=%d, lenRuns=%d, ver=%d, len=%d)", verRuns, lenRuns, lastVer, lastLen)
	}

	// Bulk load 100k rows inside Batch: ContentVersion and Len must bump exactly once.
	tbl.Batch(ctx, func() {
		openID := tbl.Pool().Intern("open")
		tbl.Grow(100_000)
		// Nested batch must not flush early.
		tbl.Batch(ctx, func() {
			for i := range 100_000 {
				ids.Set(i, int64(i))
				scores.Set(i, float64(i)*0.25)
				done.Set(i, i&1 == 0)
				status.SetID(i, openID)
			}
		})
		if verRuns != 1 || lenRuns != 1 {
			t.Fatalf("inner Batch flushed early: verRuns=%d lenRuns=%d", verRuns, lenRuns)
		}
	})

	if verRuns != 2 || lenRuns != 2 {
		t.Fatalf("bulk Batch runs = (ver=%d, len=%d), want (2, 2)", verRuns, lenRuns)
	}
	if lastVer != 1 || lastLen != 100_000 {
		t.Fatalf("after bulk Batch: ver=%d len=%d, want (1, 100000)", lastVer, lastLen)
	}

	// Single cell edit outside Batch bumps ContentVersion once, does NOT bump Len.
	scores.Set(0, 99.5)
	if verRuns != 3 || lastVer != 2 || lenRuns != 2 {
		t.Fatalf("single Set: verRuns=%d ver=%d lenRuns=%d, want (3, 2, 2)", verRuns, lastVer, lenRuns)
	}

	// Setting same value is a no-op.
	scores.Set(0, 99.5)
	if verRuns != 3 || lastVer != 2 {
		t.Fatalf("no-op Set bumped version: verRuns=%d ver=%d", verRuns, lastVer)
	}

	// Commit with no pending changes is a no-op.
	tbl.Commit()
	if verRuns != 3 || lastVer != 2 {
		t.Fatalf("empty Commit bumped version: verRuns=%d ver=%d", verRuns, lastVer)
	}

	// Panic inside Batch still decrements batchDepth and commits prior changes.
	func() {
		defer func() { _ = recover() }()
		tbl.Batch(ctx, func() {
			ids.Set(0, 42)
			panic("boom")
		})
	}()
	if verRuns != 4 || lastVer != 3 {
		t.Fatalf("post-panic Batch: verRuns=%d ver=%d, want (4, 3)", verRuns, lastVer)
	}
	// Verify batchDepth returned to 0 so subsequent edits commit immediately.
	ids.Set(0, 43)
	if verRuns != 5 || lastVer != 4 {
		t.Fatalf("post-panic Set: verRuns=%d ver=%d, want (5, 4)", verRuns, lastVer)
	}
}

func TestFilterSortAndSum(t *testing.T) {
	tbl := NewTable(8)
	ids := tbl.AddIntCol("id")
	scores := tbl.AddFloatCol("score")
	active := tbl.AddBoolCol("active")
	status := tbl.AddDictCol("status")

	rows := []struct {
		id     int64
		score  float64
		active bool
		status string
	}{
		{30, 2.5, true, "todo"},
		{10, 9.0, false, "done"},
		{40, math.NaN(), true, "blocked"},
		{20, 4.5, true, "alpha"},
		{50, 1.0, true, "todo"},
	}
	tbl.Grow(len(rows))
	for i, r := range rows {
		ids.Set(i, r.id)
		scores.Set(i, r.score)
		active.Set(i, r.active)
		status.SetString(i, r.status)
	}

	// Pre-sized dst guarantees zero heap allocations during FilterIndices.
	dst := make([]int, 0, len(rows))
	allocs := testing.AllocsPerRun(100, func() {
		dst = FilterIndices(tbl, dst, func(row int) bool {
			return active.Get(row)
		})
	})
	if !racedetect.Enabled && allocs != 0 {
		t.Fatalf("FilterIndices allocs = %v, want 0", allocs)
	}
	wantActive := []int{0, 2, 3, 4}
	if !slices.Equal(dst, wantActive) {
		t.Fatalf("FilterIndices = %v, want %v", dst, wantActive)
	}

	// SumInt / SumFloat.
	if got := SumInt(ids, dst); got != 140 {
		t.Fatalf("SumInt = %d, want 140", got)
	}
	if got := SumFloat(scores, []int{0, 3, 4}); got != 8.0 {
		t.Fatalf("SumFloat = %v, want 8.0", got)
	}

	// SortIndicesByInt asc & desc.
	SortIndicesByInt(ids, dst, true)
	if !slices.Equal(dst, []int{3, 0, 2, 4}) {
		t.Fatalf("SortIndicesByInt(asc) = %v, want [3 0 2 4]", dst)
	}
	SortIndicesByInt(ids, dst, false)
	if !slices.Equal(dst, []int{4, 2, 0, 3}) {
		t.Fatalf("SortIndicesByInt(desc) = %v, want [4 2 0 3]", dst)
	}

	// SortIndicesByFloat asc & desc (cmp.Compare orders NaN first in asc).
	SortIndicesByFloat(scores, dst, true)
	if !slices.Equal(dst, []int{2, 4, 0, 3}) {
		t.Fatalf("SortIndicesByFloat(asc) = %v, want [2 4 0 3]", dst)
	}
	SortIndicesByFloat(scores, dst, false)
	if !slices.Equal(dst, []int{3, 0, 4, 2}) {
		t.Fatalf("SortIndicesByFloat(desc) = %v, want [3 0 4 2]", dst)
	}

	// SortIndicesByDict asc & desc.
	SortIndicesByDict(status, dst, true)
	gotDictAsc := make([]string, len(dst))
	for i, idx := range dst {
		gotDictAsc[i] = status.GetString(idx)
	}
	wantDictAsc := []string{"alpha", "blocked", "todo", "todo"}
	if !slices.Equal(gotDictAsc, wantDictAsc) {
		t.Fatalf("SortIndicesByDict(asc) = %v, want %v", gotDictAsc, wantDictAsc)
	}
	SortIndicesByDict(status, dst, false)
	if status.GetString(dst[0]) != "todo" || status.GetString(dst[3]) != "alpha" {
		t.Fatalf("SortIndicesByDict(desc) unexpected order: %v", dst)
	}
}

func TestNilAndOutOfBoundsSafety(t *testing.T) {
	var tbl *Table
	if tbl.AddIntCol("a") != nil || tbl.AddFloatCol("b") != nil || tbl.AddBoolCol("c") != nil || tbl.AddDictCol("d") != nil {
		t.Fatal("nil Table Add*Col should return nil")
	}
	if tbl.AppendRow() != -1 || tbl.PeekLen() != 0 || tbl.Len(rx.Untracked()) != 0 || tbl.ContentVersion(rx.Untracked()) != 0 || tbl.Pool() != nil {
		t.Fatal("nil Table getters should return zero values")
	}
	tbl.Grow(5)
	tbl.Reserve(5)
	tbl.SwapRemove(0)
	tbl.Clear()
	tbl.Commit()
	tbl.Batch(nil, func() {})
	tbl.Batch(nil, nil)

	var ic *IntCol
	var fc *FloatCol
	var bc *BoolCol
	var dc *DictCol
	if ic.Name() != "" || ic.Len() != 0 || ic.Get(0) != 0 {
		t.Fatal("nil IntCol unsafe")
	}
	ic.Set(0, 1)
	if fc.Name() != "" || fc.Len() != 0 || fc.Get(0) != 0 {
		t.Fatal("nil FloatCol unsafe")
	}
	fc.Set(0, 1)
	if bc.Name() != "" || bc.Len() != 0 || bc.Get(0) {
		t.Fatal("nil BoolCol unsafe")
	}
	bc.Set(0, true)
	if dc.Name() != "" || dc.Len() != 0 || dc.GetID(0) != 0 || dc.GetString(0) != "" || dc.Pool() != nil {
		t.Fatal("nil DictCol unsafe")
	}
	dc.SetID(0, 1)
	dc.SetString(0, "x")

	if got := FilterIndices(nil, []int{1, 2}, func(int) bool { return true }); len(got) != 0 {
		t.Fatalf("FilterIndices(nil) = %v, want empty", got)
	}
	SortIndicesByInt(nil, []int{0, 1}, true)
	SortIndicesByFloat(nil, []int{0, 1}, true)
	SortIndicesByDict(nil, []int{0, 1}, true)
	if SumInt(nil, []int{0, 1}) != 0 || SumFloat(nil, []int{0, 1}) != 0 {
		t.Fatal("Sum*(nil) should return 0")
	}

	// Out-of-bounds checks on a populated table.
	realTbl := NewTable(2)
	ric := realTbl.AddIntCol("i")
	rfc := realTbl.AddFloatCol("f")
	rbc := realTbl.AddBoolCol("b")
	rdc := realTbl.AddDictCol("d")
	realTbl.AppendRow()
	if ric.Get(-1) != 0 || ric.Get(1) != 0 || rfc.Get(-1) != 0 || rfc.Get(1) != 0 {
		t.Fatal("out-of-bounds numeric Get should return 0")
	}
	if rbc.Get(-1) || rbc.Get(1) || rdc.GetID(-1) != 0 || rdc.GetID(1) != 0 || rdc.GetString(-1) != "" || rdc.GetString(1) != "" {
		t.Fatal("out-of-bounds bool/dict Get should return zero values")
	}
	ric.Set(-1, 9)
	ric.Set(1, 9)
	rfc.Set(-1, 9)
	rfc.Set(1, 9)
	rbc.Set(-1, true)
	rbc.Set(1, true)
	rdc.SetString(-1, "x")
	rdc.SetString(1, "x")
	realTbl.SwapRemove(-1)
	realTbl.SwapRemove(1)
	if realTbl.PeekLen() != 1 {
		t.Fatalf("out-of-bounds SwapRemove altered Len to %d", realTbl.PeekLen())
	}
	SortIndicesByInt(ric, []int{-1, 0, 5}, true)
	SortIndicesByFloat(rfc, []int{-1, 0, 5}, true)
	SortIndicesByDict(rdc, []int{-1, 0, 5}, true)
	if SumInt(ric, []int{-1, 0, 5}) != 0 || SumFloat(rfc, []int{-1, 0, 5}) != 0 {
		t.Fatal("Sum* with out-of-bounds indices failed")
	}
}

type aosTask struct {
	ID       int64
	Priority int64
	Score    float64
	Done     bool
	Status   string
	Category string
	Assignee string
}

var (
	taskStatuses   = []string{"backlog", "todo", "in_progress", "in_review", "done"}
	taskCategories = []string{"frontend", "backend", "infra", "security", "perf", "docs", "qa", "design"}
	taskAssignees  = []string{"alice", "bob", "carol", "dave", "erin", "frank", "grace", "heidi", "ivan", "judy"}
)

func heapAlloc() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.Alloc
}

func TestColumnTable100kMemorySavings(t *testing.T) {
	const rows = 100_000

	// Measure AoS []aosTask with realistic heap-owned strings (as produced by
	// JSON/API decoding or database row scanning).
	beforeAoS := heapAlloc()
	aos := make([]aosTask, rows)
	for i := range rows {
		aos[i] = aosTask{
			ID:       int64(i),
			Priority: int64(i % 5),
			Score:    float64(i) * 0.125,
			Done:     i%3 == 0,
			Status:   strings.Clone(taskStatuses[i%len(taskStatuses)]),
			Category: strings.Clone(taskCategories[i%len(taskCategories)]),
			Assignee: strings.Clone(taskAssignees[i%len(taskAssignees)]),
		}
	}
	afterAoS := heapAlloc()
	var aosBytes uint64
	if afterAoS > beforeAoS {
		aosBytes = afterAoS - beforeAoS
	}
	runtime.KeepAlive(aos)
	aos = nil

	// Measure columnar Table with dictionary interning and bit-packed bools.
	beforeCol := heapAlloc()
	tbl := NewTable(rows)
	idCol := tbl.AddIntCol("id")
	prioCol := tbl.AddIntCol("priority")
	scoreCol := tbl.AddFloatCol("score")
	doneCol := tbl.AddBoolCol("done")
	statusCol := tbl.AddDictCol("status")
	catCol := tbl.AddDictCol("category")
	assigneeCol := tbl.AddDictCol("assignee")
	tbl.Batch(nil, func() {
		tbl.Grow(rows)
		for i := range rows {
			idCol.Set(i, int64(i))
			prioCol.Set(i, int64(i%5))
			scoreCol.Set(i, float64(i)*0.125)
			doneCol.Set(i, i%3 == 0)
			statusCol.SetString(i, strings.Clone(taskStatuses[i%len(taskStatuses)]))
			catCol.SetString(i, strings.Clone(taskCategories[i%len(taskCategories)]))
			assigneeCol.SetString(i, strings.Clone(taskAssignees[i%len(taskAssignees)]))
		}
	})
	afterCol := heapAlloc()
	var colBytes uint64
	if afterCol > beforeCol {
		colBytes = afterCol - beforeCol
	}
	runtime.KeepAlive(tbl)

	aosMB := float64(aosBytes) / (1024 * 1024)
	colMB := float64(colBytes) / (1024 * 1024)
	aosPerRow := float64(aosBytes) / rows
	colPerRow := float64(colBytes) / rows
	ratio := float64(aosBytes) / float64(colBytes)

	t.Logf("100k rows AoS ([]aosTask):   %.2f MiB (%.1f bytes/row)", aosMB, aosPerRow)
	t.Logf("100k rows column.Table:      %.2f MiB (%.1f bytes/row)", colMB, colPerRow)
	t.Logf("Memory reduction factor:     %.2fx", ratio)

	if ratio < 2.5 {
		t.Fatalf("column.Table memory savings %.2fx < required 2.50x (AoS=%.2f MiB, col=%.2f MiB)", ratio, aosMB, colMB)
	}
}

func BenchmarkColumnTable100kFilterSort(b *testing.B) {
	const rows = 100_000
	tbl := NewTable(rows)
	idCol := tbl.AddIntCol("id")
	prioCol := tbl.AddIntCol("priority")
	scoreCol := tbl.AddFloatCol("score")
	doneCol := tbl.AddBoolCol("done")
	statusCol := tbl.AddDictCol("status")
	catCol := tbl.AddDictCol("category")
	assigneeCol := tbl.AddDictCol("assignee")

	tbl.Batch(nil, func() {
		tbl.Grow(rows)
		for i := range rows {
			idCol.Set(i, int64(i))
			prioCol.Set(i, int64((i*37)%5))
			scoreCol.Set(i, float64((i*17)%1000)*0.25)
			doneCol.Set(i, i%3 == 0)
			statusCol.SetString(i, taskStatuses[i%len(taskStatuses)])
			catCol.SetString(i, taskCategories[i%len(taskCategories)])
			assigneeCol.SetString(i, taskAssignees[i%len(taskAssignees)])
		}
	})

	activeID, _ := tbl.Pool().Lookup("in_progress")
	dst := make([]int, 0, rows/4)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		dst = FilterIndices(tbl, dst, func(row int) bool {
			return !doneCol.Get(row) && statusCol.GetID(row) == activeID
		})
		SortIndicesByFloat(scoreCol, dst, false)
	}
	runtime.KeepAlive(dst)
}
