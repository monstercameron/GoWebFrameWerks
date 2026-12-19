package rx_test

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type taskState struct {
	Title string
	Count int
	Done  bool
}

var (
	taskTitleLens = rx.NewLens(
		func(t taskState) string { return t.Title },
		func(t *taskState, v string) { t.Title = v },
	)
	taskCountLens = rx.NewLens(
		func(t taskState) int { return t.Count },
		func(t *taskState, v int) { t.Count = v },
	)
)

func TestStoreDebugTimelineAndTimeTravel(t *testing.T) {
	t.Cleanup(devhook.ResetStoreTimelines)
	devhook.ResetStoreTimelines()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	s := rx.NewStore(taskState{Title: "init-task", Count: 0}).
		SetDebugNameWithSummary(ctx, "tasks", func(v taskState) string {
			return v.Title + ":" + strconv.Itoa(v.Count)
		})

	if !devhook.Enabled {
		if got := devhook.StoreTimelines(); got != nil {
			t.Fatalf("StoreTimelines() in !fwdev = %+v, want nil", got)
		}
		if devhook.TimeTravelStore("tasks", 0) {
			t.Fatal("TimeTravelStore() in !fwdev = true, want false")
		}
		// Ensure mutations work normally with zero overhead.
		s.Set(taskState{Title: "prod", Count: 1})
		if got := s.Peek(); got.Title != "prod" || got.Count != 1 {
			t.Fatalf("Peek() in !fwdev = %+v, want {prod 1 false}", got)
		}
		return
	}

	title := rx.FieldScoped(ctx, s, taskTitleLens)
	count := rx.FieldScoped(ctx, s, taskCountLens)

	var (
		wholeVal taskState
		titleVal string
		countVal int
		titleRun int
		countRun int
	)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		wholeVal = s.Get(tr)
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		titleVal = title.Get(tr)
		titleRun++
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		countVal = count.Get(tr)
		countRun++
	})

	// Perform Set, Update, Field.Set, Field.Update, plus a no-op equal field write.
	s.Set(taskState{Title: "alpha", Count: 1})
	s.Update(func(cur *taskState) {
		cur.Count = 2
	})
	title.Set("beta")
	title.Set("beta") // equal no-op: must NOT record a mutation
	count.Update(func(cur int) int {
		return cur + 10
	})

	timelines := devhook.StoreTimelines()
	if len(timelines) != 1 {
		t.Fatalf("len(StoreTimelines()) = %d, want 1", len(timelines))
	}
	tl := timelines[0]
	if tl.Name != "tasks" {
		t.Fatalf("timeline.Name = %q, want %q", tl.Name, "tasks")
	}
	if tl.Total != 5 || len(tl.Entries) != 5 {
		t.Fatalf("Total=%d len(Entries)=%d, want 5/5 (entries=%+v)", tl.Total, len(tl.Entries), tl.Entries)
	}
	if tl.Current != 4 {
		t.Fatalf("Current = %d, want 4", tl.Current)
	}

	wantActions := []string{"init", "set", "update", "field.set", "field.update"}
	wantSums := []string{"init-task:0", "alpha:1", "alpha:2", "beta:2", "beta:12"}
	for i, wantAct := range wantActions {
		e := tl.Entries[i]
		if e.Index != i {
			t.Fatalf("entry[%d].Index = %d, want %d", i, e.Index, i)
		}
		if e.Action != wantAct {
			t.Fatalf("entry[%d].Action = %q, want %q", i, e.Action, wantAct)
		}
		if e.Summary != wantSums[i] {
			t.Fatalf("entry[%d].Summary = %q, want %q", i, e.Summary, wantSums[i])
		}
		if e.TimestampNs <= 0 {
			t.Fatalf("entry[%d].TimestampNs = %d, want > 0", i, e.TimestampNs)
		}
		if e.Current != (i == 4) {
			t.Fatalf("entry[%d].Current = %v, want %v", i, e.Current, i == 4)
		}
	}

	// Time-travel to index 2 ("alpha:2"): count changes (12->2), title changes (beta->alpha).
	if !devhook.TimeTravelStore("tasks", 2) {
		t.Fatal("TimeTravelStore(tasks, 2) = false, want true")
	}
	if wholeVal.Title != "alpha" || wholeVal.Count != 2 {
		t.Fatalf("after time-travel to 2, whole = %+v, want {alpha 2 false}", wholeVal)
	}
	if titleVal != "alpha" || countVal != 2 {
		t.Fatalf("after time-travel to 2, fields = (%q, %d), want (\"alpha\", 2)", titleVal, countVal)
	}

	// Verify NO duplicate mutation entry was pushed during time-travel and Current moved to 2.
	tl = devhook.StoreTimelines()[0]
	if tl.Total != 5 || len(tl.Entries) != 5 {
		t.Fatalf("after time-travel, Total=%d len(Entries)=%d, want 5/5", tl.Total, len(tl.Entries))
	}
	if tl.Current != 2 || !tl.Entries[2].Current || tl.Entries[4].Current {
		t.Fatalf("after time-travel, Current=%d entries[2].Current=%v entries[4].Current=%v",
			tl.Current, tl.Entries[2].Current, tl.Entries[4].Current)
	}

	// Time-travel from index 2 ("alpha:2") to index 1 ("alpha:1"): only count changes!
	prevTitleRun := titleRun
	prevCountRun := countRun
	if !devhook.TimeTravelStore("tasks", 1) {
		t.Fatal("TimeTravelStore(tasks, 1) = false, want true")
	}
	if titleRun != prevTitleRun {
		t.Fatalf("title subscriber fired on count-only time-travel: %d -> %d", prevTitleRun, titleRun)
	}
	if countRun != prevCountRun+1 || countVal != 1 {
		t.Fatalf("count subscriber = (%d->%d, val=%d), want (+1, val=1)", prevCountRun, countRun, countVal)
	}

	// Time-travel back to index 0 ("init-task:0").
	if !devhook.TimeTravelStore("tasks", 0) {
		t.Fatal("TimeTravelStore(tasks, 0) = false, want true")
	}
	if s.Peek().Title != "init-task" || s.Peek().Count != 0 {
		t.Fatalf("after time-travel to 0, Peek() = %+v, want {init-task 0 false}", s.Peek())
	}

	// Time-travel forward again to index 4 ("beta:12").
	if !devhook.TimeTravelStore("tasks", 4) {
		t.Fatal("TimeTravelStore(tasks, 4) = false, want true")
	}
	if s.Peek().Title != "beta" || s.Peek().Count != 12 {
		t.Fatalf("after time-travel to 4, Peek() = %+v, want {beta 12 false}", s.Peek())
	}

	// Invalid lookups must fail cleanly without altering state or Current.
	if devhook.TimeTravelStore("missing", 0) {
		t.Fatal("TimeTravelStore(missing, 0) = true, want false")
	}
	if devhook.TimeTravelStore("tasks", -1) {
		t.Fatal("TimeTravelStore(tasks, -1) = true, want false")
	}
	if devhook.TimeTravelStore("tasks", 5) {
		t.Fatal("TimeTravelStore(tasks, 5) = true, want false")
	}
	if devhook.StoreTimelines()[0].Current != 4 {
		t.Fatalf("Current changed after invalid time-travel: %d, want 4", devhook.StoreTimelines()[0].Current)
	}

	// Unregister on owner cleanup.
	owner.Dispose()
	if got := devhook.StoreTimelines(); len(got) != 0 {
		t.Fatalf("after owner.Dispose(), StoreTimelines() = %+v, want empty", got)
	}
	// Mutations after cleanup must not re-register or record.
	s.Set(taskState{Title: "after-dispose", Count: 99})
	if got := devhook.StoreTimelines(); len(got) != 0 {
		t.Fatalf("after post-dispose Set, StoreTimelines() = %+v, want empty", got)
	}
}

func TestStoreDebugRingCapAndEviction(t *testing.T) {
	if !devhook.Enabled {
		t.Skip("fwdev only")
	}
	t.Cleanup(devhook.ResetStoreTimelines)
	devhook.ResetStoreTimelines()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	s := rx.NewStore(0).SetDebugName(ctx, "counter")
	for i := 1; i <= 250; i++ {
		s.Set(i)
	}

	timelines := devhook.StoreTimelines()
	if len(timelines) != 1 {
		t.Fatalf("len(StoreTimelines()) = %d, want 1", len(timelines))
	}
	tl := timelines[0]
	if tl.Total != 251 {
		t.Fatalf("Total = %d, want 251", tl.Total)
	}
	if len(tl.Entries) != 200 {
		t.Fatalf("len(Entries) = %d, want 200 (capped ring buffer)", len(tl.Entries))
	}
	if tl.Entries[0].Index != 51 || tl.Entries[199].Index != 250 {
		t.Fatalf("retained index range = [%d..%d], want [51..250]", tl.Entries[0].Index, tl.Entries[199].Index)
	}
	if devhook.TimeTravelStore("counter", 0) || devhook.TimeTravelStore("counter", 50) {
		t.Fatal("evicted indices should return false")
	}
	if !devhook.TimeTravelStore("counter", 51) || s.Peek() != 51 {
		t.Fatalf("expected jump to oldest retained index 51, got %d", s.Peek())
	}
	if !devhook.TimeTravelStore("counter", 250) || s.Peek() != 250 {
		t.Fatalf("expected jump to newest index 250, got %d", s.Peek())
	}
}

func TestStoreDebugRenameAndContextCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if !devhook.Enabled {
			t.Skip("fwdev only")
		}
		t.Cleanup(devhook.ResetStoreTimelines)
		devhook.ResetStoreTimelines()

		ctx, cancel := context.WithCancel(context.Background())
		s := rx.NewStore(1).SetDebugName(ctx, "oldName")
		s.SetDebugName(ctx, "newName")

		tls := devhook.StoreTimelines()
		if len(tls) != 1 || tls[0].Name != "newName" {
			t.Fatalf("after rename, StoreTimelines() = %+v, want single store \"newName\"", tls)
		}

		cancel()
		deadline := time.Now().Add(2 * time.Second)
		for len(devhook.StoreTimelines()) != 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if got := devhook.StoreTimelines(); len(got) != 0 {
			t.Fatalf("after context cancel, StoreTimelines() = %+v, want empty", got)
		}

		rootCtx, owner := rx.NewRootContext(context.Background())
		s2 := rx.NewStore("a").SetDebugName(rootCtx, "scoped")
		s2.Set("b")
		owner.Dispose()
		for _, tl := range devhook.StoreTimelines() {
			if tl.Name == "scoped" {
				t.Fatal("scoped store still registered after owner.Dispose()")
			}
		}
	})
}

func TestStoreDebugConcurrentAccess(t *testing.T) {
	if !devhook.Enabled {
		t.Skip("fwdev only")
	}
	t.Cleanup(devhook.ResetStoreTimelines)
	devhook.ResetStoreTimelines()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	s := rx.NewStore(taskState{Title: "start", Count: 0}).SetDebugName(ctx, "concurrent")
	count := rx.FieldScoped(ctx, s, taskCountLens)

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				s.Update(func(cur *taskState) {
					cur.Count++
				})
				count.Set(id*100 + i)
				_ = devhook.StoreTimelines()
				_ = devhook.TimeTravelStore("concurrent", i)
			}
		}(g)
	}
	wg.Wait()
}
