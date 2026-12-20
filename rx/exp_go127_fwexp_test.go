//go:build fwexp && go1.27

package rx_test

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSignalGenericMethods(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	count := rx.New(2)

	// Nil safety on Signal.Map and Signal.Derive.
	var nilSig *rx.Signal[int]
	if got := nilSig.View(func(v int) string { return strconv.Itoa(v) })(rx.Untracked()); got != "" {
		t.Fatalf("nil Signal.Map = %q, want empty", got)
	}
	if got := count.View[string](nil)(rx.Untracked()); got != "" {
		t.Fatalf("Signal.View(nil) = %q, want empty", got)
	}
	if got := nilSig.Derive(ctx, func(v int) int { return v * 2 }).Peek(); got != 0 {
		t.Fatalf("nil Signal.Derive = %d, want 0", got)
	}
	if got := count.Derive[int](ctx, nil).Peek(); got != 0 {
		t.Fatalf("Signal.Derive(nil) = %d, want 0", got)
	}

	// Signal.Map is lazy and tracks reactively.
	var mapCalls int
	label := count.View(func(v int) string {
		mapCalls++
		return "n=" + strconv.Itoa(v)
	})
	if mapCalls != 0 {
		t.Fatalf("Signal.Map evaluated eagerly: calls=%d, want 0", mapCalls)
	}
	var seenLabels []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		seenLabels = append(seenLabels, label(tr))
	})
	count.Set(2) // equal -> no notification
	count.Set(5)
	if !slices.Equal(seenLabels, []string{"n=2", "n=5"}) {
		t.Fatalf("Signal.Map observed %v, want [n=2 n=5]", seenLabels)
	}

	// Signal.Derive is lazy, memoized, and reactive.
	var deriveCalls int
	doubled := count.Derive(ctx, func(v int) string {
		deriveCalls++
		return "d=" + strconv.Itoa(v*2)
	})
	if deriveCalls != 0 {
		t.Fatalf("Signal.Derive evaluated eagerly: calls=%d, want 0", deriveCalls)
	}
	if got := doubled.Peek(); got != "d=10" {
		t.Fatalf("doubled.Peek() = %q, want d=10", got)
	}
	if got := doubled.Peek(); got != "d=10" {
		t.Fatalf("second doubled.Peek() = %q, want d=10", got)
	}
	if deriveCalls != 1 {
		t.Fatalf("doubled recomputed without change: calls=%d, want 1", deriveCalls)
	}

	var seenDerived []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		seenDerived = append(seenDerived, doubled.Get(tr))
	})
	count.Set(7)
	if !slices.Equal(seenDerived, []string{"d=10", "d=14"}) {
		t.Fatalf("Signal.Derive observed %v, want [d=10 d=14]", seenDerived)
	}
	if deriveCalls != 2 {
		t.Fatalf("deriveCalls = %d, want 2", deriveCalls)
	}

	// Owner cleanup stops further recomputations.
	owner.Dispose()
	count.Set(99)
	if got := doubled.Peek(); got != "d=14" {
		t.Fatalf("disposed doubled.Peek() = %q, want frozen d=14", got)
	}
	if deriveCalls != 2 {
		t.Fatalf("disposed doubled recomputed: calls=%d, want 2", deriveCalls)
	}
}

func TestRowViewInsideList(t *testing.T) {
	type item struct{ label string }
	list := rx.NewKeyedList([]item{{label: "first"}}, func(v item) string { return v.label })
	got := ""
	rows := list.RowsSnapshot(rx.Untracked())
	got = rx.RowOf(rows[0].Item.Get).View(func(v item) string { return v.label })(rx.Untracked())
	if got != "first" {
		t.Fatalf("got %q, want %q", got, "first")
	}
}

func TestMemoGenericMethodsAndGlitchFreeDiamond(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// Nil safety on Memo.Map and Memo.Derive.
	var nilMemo *rx.Memo[int]
	if got := nilMemo.View(func(v int) string { return strconv.Itoa(v) })(rx.Untracked()); got != "" {
		t.Fatalf("nil Memo.Map = %q, want empty", got)
	}
	if got := nilMemo.Derive(ctx, func(v int) string { return strconv.Itoa(v) }).Peek(); got != "" {
		t.Fatalf("nil Memo.Derive = %q, want empty", got)
	}

	base := rx.New(1)
	left := base.Derive(ctx, func(v int) int { return v * 10 })
	right := base.Derive(ctx, func(v int) int { return v * 100 })

	if got := left.View(func(v int) string { return "L=" + strconv.Itoa(v) })(rx.Untracked()); got != "L=10" {
		t.Fatalf("Memo.Map = %q, want L=10", got)
	}
	if got := left.View[string](nil)(rx.Untracked()); got != "" {
		t.Fatalf("Memo.View(nil) = %q, want empty", got)
	}
	if got := left.Derive[string](ctx, nil).Peek(); got != "" {
		t.Fatalf("Memo.Derive(nil) = %q, want empty", got)
	}

	leftText := left.Derive(ctx, func(v int) string { return strconv.Itoa(v) })
	rightText := right.Derive(ctx, func(v int) string { return strconv.Itoa(v) })

	// Diamond: combined reads both derived branches derived from base.
	var observed []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, leftText.Get(tr)+":"+rightText.Get(tr))
	})

	base.Set(2)
	base.Set(3)
	rx.Batch(ctx, func() {
		base.Set(4)
		base.Set(5)
	})

	want := []string{"10:100", "20:200", "30:300", "50:500"}
	if !slices.Equal(observed, want) {
		t.Fatalf("glitch-free diamond observed %v, want %v", observed, want)
	}

	// Owner cleanup stops further recomputations.
	var rightCalls int
	derivedAfter := right.Derive(ctx, func(v int) int {
		rightCalls++
		return v + 1
	})
	if got := derivedAfter.Peek(); got != 501 {
		t.Fatalf("derivedAfter.Peek() = %d, want 501", got)
	}
	owner.Dispose()
	base.Set(9)
	if got := derivedAfter.Peek(); got != 501 || rightCalls != 1 {
		t.Fatalf("after dispose derivedAfter = %d (calls=%d), want 501 (calls=1)", got, rightCalls)
	}
}

func TestStoreSelectGenericMethod(t *testing.T) {
	type profile struct {
		Name string
		Age  int
		Tags []string
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var nilStore *rx.Store[profile]
	if got := nilStore.Select(ctx, func(p profile) string { return p.Name }).Peek(); got != "" {
		t.Fatalf("nil Store.Select = %q, want empty", got)
	}

	st := rx.NewStore(profile{Name: "Ada", Age: 36, Tags: []string{"go", "wasm"}})
	if got := st.Select[string](ctx, nil).Peek(); got != "" {
		t.Fatalf("Store.Select(nil) = %q, want empty", got)
	}

	var calls int
	summary := st.Select(ctx, func(p profile) string {
		calls++
		return p.Name + ":" + strconv.Itoa(p.Age)
	})
	tagCount := st.Select(ctx, func(p profile) int {
		return len(p.Tags)
	})

	if calls != 0 {
		t.Fatalf("Store.Select evaluated eagerly: calls=%d, want 0", calls)
	}

	var observed []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, summary.Get(tr)+"#"+strconv.Itoa(tagCount.Get(tr)))
	})

	st.Update(func(p *profile) {
		p.Age = 37
		p.Tags = append(slices.Clone(p.Tags), "rx")
	})

	want := []string{"Ada:36#2", "Ada:37#3"}
	if !slices.Equal(observed, want) {
		t.Fatalf("Store.Select observed %v, want %v", observed, want)
	}

	owner.Dispose()
	st.Set(profile{Name: "Grace", Age: 85})
	if got := summary.Peek(); got != "Ada:37" {
		t.Fatalf("after dispose summary.Peek() = %q, want Ada:37", got)
	}
}

func TestKeyedListMapSliceGenericMethod(t *testing.T) {
	type row struct {
		ID    int
		Label string
		Score int
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var nilList *rx.KeyedList[int, row]
	if got := nilList.MapSlice(ctx, func(r row) string { return r.Label }).Peek(); got != nil {
		t.Fatalf("nil KeyedList.MapSlice = %v, want nil", got)
	}

	list := rx.NewKeyedList(
		[]row{
			{ID: 1, Label: "a", Score: 10},
			{ID: 2, Label: "b", Score: 20},
		},
		func(r row) int { return r.ID },
	)
	if got := list.MapSlice[string](ctx, nil).Peek(); got != nil {
		t.Fatalf("KeyedList.MapSlice(nil) = %v, want nil", got)
	}

	var calls int
	labels := list.MapSlice(ctx, func(r row) string {
		calls++
		return r.Label + "=" + strconv.Itoa(r.Score)
	})

	if calls != 0 {
		t.Fatalf("KeyedList.MapSlice evaluated eagerly: calls=%d, want 0", calls)
	}

	var snapshots [][]string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		snapshots = append(snapshots, slices.Clone(labels.Get(tr)))
	})

	list.UpdateKey(2, func(r *row) { r.Score = 25 })
	list.Append(row{ID: 3, Label: "c", Score: 30})
	list.SetAll(nil)

	want := [][]string{
		{"a=10", "b=20"},
		{"a=10", "b=25"},
		{"a=10", "b=25", "c=30"},
		nil,
	}
	if len(snapshots) != len(want) {
		t.Fatalf("snapshots len = %d, want %d (%v)", len(snapshots), len(want), snapshots)
	}
	for i := range want {
		if !slices.Equal(snapshots[i], want[i]) {
			t.Fatalf("snapshot[%d] = %v, want %v", i, snapshots[i], want[i])
		}
	}

	// Owner cleanup stops further recomputations.
	callsBeforeDispose := calls
	owner.Dispose()
	list.Append(row{ID: 4, Label: "d", Score: 40})
	if got := labels.Peek(); got != nil {
		t.Fatalf("disposed labels.Peek() = %v, want nil", got)
	}
	if calls != callsBeforeDispose {
		t.Fatalf("disposed MapSlice recomputed: calls=%d, want %d", calls, callsBeforeDispose)
	}
}
