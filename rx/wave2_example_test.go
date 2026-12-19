package rx_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleUntracked() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	count := rx.New(1)
	label := rx.New("v1")
	runs := 0

	rx.WatchSync(ctx, func(t *rx.Track) {
		runs++
		// Track count, but read label without subscribing to it.
		fmt.Printf("run %d: %s=%d\n", runs, label.Get(rx.Untracked()), count.Get(t))
	})

	label.Set("v2") // Does not re-run WatchSync.
	count.Set(2)    // Re-runs and sees the latest untracked label.
	// Output:
	// run 1: v1=1
	// run 2: v2=2
}

func ExampleWatchSync() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	price := rx.New(10)
	qty := rx.New(2)

	rx.WatchSync(ctx, func(t *rx.Track) {
		fmt.Println("total:", price.Get(t)*qty.Get(t))
	})

	price.Set(15)
	qty.Set(3)
	// Output:
	// total: 20
	// total: 30
	// total: 45
}

func ExampleEffect() {
	ctx, owner := rx.NewRootContext(context.Background())

	user := rx.New("ada")
	rx.Effect(ctx, func(effCtx context.Context, t *rx.Track) {
		name := user.Get(t)
		fmt.Println("subscribe:", name)
		rx.OnCleanup(effCtx, func() {
			fmt.Println("cleanup:", name)
		})
	})

	// Effect is deferred until mount/flush completes.
	rx.Flush(ctx)
	user.Set("grace")
	owner.Dispose()
	// Output:
	// subscribe: ada
	// cleanup: ada
	// subscribe: grace
	// cleanup: grace
}

func ExampleOnCleanup() {
	ctx, owner := rx.NewRootContext(context.Background())

	rx.OnCleanup(ctx, func() { fmt.Println("first registered") })
	rx.OnCleanup(ctx, func() { fmt.Println("second registered") })

	// Cleanups execute synchronously in LIFO order on dispose.
	owner.Dispose()
	fmt.Println("disposed:", owner.Disposed())
	// Output:
	// second registered
	// first registered
	// disposed: true
}

func ExampleNewRootContext() {
	_, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	root.SetErrorHandler(func(err error) bool {
		fmt.Println("handled:", err)
		return true
	})

	child := root.NewChild()
	fmt.Println("depths:", root.Depth(), child.Depth())
	fmt.Println("escalated:", child.ReportError(errors.New("boom")))
	// Output:
	// depths: 0 1
	// handled: boom
	// escalated: true
}

func ExampleNewEqual() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	name := rx.NewEqual("Go", strings.EqualFold)
	runs := 0
	rx.WatchSync(ctx, func(t *rx.Track) {
		runs++
		fmt.Printf("run %d: %s\n", runs, name.Get(t))
	})

	name.Set("go") // Equal under strings.EqualFold; suppressed.
	name.Set("Rust")
	// Output:
	// run 1: Go
	// run 2: Rust
}

func ExampleNewMemoEqual() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	items := rx.NewEqual([]string{"a", "b"}, slices.Equal)
	upper := rx.NewMemoEqual(ctx, slices.Equal, func(t *rx.Track) []string {
		src := items.Get(t)
		out := make([]string, len(src))
		for i, s := range src {
			out[i] = strings.ToUpper(s)
		}
		return out
	})

	fmt.Println(upper.Peek())
	items.Set([]string{"a", "b", "c"})
	fmt.Println(upper.Peek())
	// Output:
	// [A B]
	// [A B C]
}

func ExampleConst() {
	version := rx.Const("1.3.0")
	fmt.Println(version(rx.Untracked()), version(rx.Untracked()))
	// Output:
	// 1.3.0 1.3.0
}

func ExampleMap() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	name := rx.New("alice")
	greeting := rx.Map(ctx, name.Get, func(s string) string {
		return "Hello, " + s
	})

	fmt.Println(greeting(rx.Untracked()))
	name.Set("bob")
	fmt.Println(greeting(rx.Untracked()))
	// Output:
	// Hello, alice
	// Hello, bob
}

func ExampleAnd() {
	signedIn := rx.New(true)
	isAdmin := rx.New(false)
	canDelete := rx.And(signedIn.Get, isAdmin.Get)
	canView := rx.Or(signedIn.Get, isAdmin.Get)
	isGuest := rx.Not(signedIn.Get)

	t := rx.Untracked()
	fmt.Println(canDelete(t), canView(t), isGuest(t))

	isAdmin.Set(true)
	fmt.Println(canDelete(t), canView(t), isGuest(t))
	// Output:
	// false true false
	// true true false
}

func ExamplePrevious() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	page := rx.New("home")
	prev := rx.Previous(ctx, page.Get)

	t := rx.Untracked()
	fmt.Printf("prev=%q cur=%q\n", prev(t), page.Peek())

	page.Set("docs")
	fmt.Printf("prev=%q cur=%q\n", prev(t), page.Peek())

	page.Set("pricing")
	fmt.Printf("prev=%q cur=%q\n", prev(t), page.Peek())
	// Output:
	// prev="" cur="home"
	// prev="home" cur="docs"
	// prev="docs" cur="pricing"
}

func ExampleNewStore() {
	type profile struct {
		Name  string
		Score int
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	store := rx.NewStore(profile{Name: "Ada", Score: 10})
	nameLens := rx.NewLens(
		func(p profile) string { return p.Name },
		func(p *profile, v string) { p.Name = v },
	)
	name := rx.FieldScoped(ctx, store, nameLens)

	nameRuns := 0
	rx.WatchSync(ctx, func(t *rx.Track) {
		nameRuns++
		fmt.Printf("name run %d: %s\n", nameRuns, name.Get(t))
	})

	// Updating Score does not notify name subscribers.
	store.Update(func(p *profile) { p.Score = 25 })
	name.Set("Grace")
	fmt.Println("score:", store.Peek().Score)
	// Output:
	// name run 1: Ada
	// name run 2: Grace
	// score: 25
}

func ExampleComposeLens() {
	type address struct{ City string }
	type user struct{ Addr address }

	addrLens := rx.NewLens(
		func(u user) address { return u.Addr },
		func(u *user, a address) { u.Addr = a },
	)
	cityLens := rx.NewLens(
		func(a address) string { return a.City },
		func(a *address, c string) { a.City = c },
	)
	userCity := rx.ComposeLens(addrLens, cityLens)

	u := user{Addr: address{City: "London"}}
	fmt.Println(userCity.Get(u))
	userCity.Set(&u, "Paris")
	fmt.Println(userCity.Get(u))
	// Output:
	// London
	// Paris
}

func ExampleKeyedField() {
	type task struct {
		ID    string
		Title string
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	tasks := rx.NewKeyedList([]task{
		{ID: "1", Title: "Draft"},
		{ID: "2", Title: "Ship"},
	}, func(t task) string { return t.ID })

	selectedID := rx.New("1")
	titleLens := rx.NewLens(
		func(t task) string { return t.Title },
		func(t *task, s string) { t.Title = s },
	)
	title := rx.KeyedField(ctx, tasks, selectedID.Get, titleLens)

	fmt.Println(title.Peek())
	title.Set("Review")
	selectedID.Set("2")
	fmt.Println(title.Peek())
	row, _ := tasks.Peek("1")
	fmt.Println(row.Title)
	// Output:
	// Draft
	// Ship
	// Review
}

func ExampleReconcile() {
	type item struct {
		ID   string
		Name string
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	list := rx.NewKeyedList([]item{
		{ID: "a", Name: "alpha"},
		{ID: "b", Name: "beta"},
		{ID: "c", Name: "gamma"},
	}, func(it item) string { return it.ID })

	stats := rx.Reconcile(ctx, list, []item{
		{ID: "c", Name: "gamma"},
		{ID: "b", Name: "BETA"},
		{ID: "d", Name: "delta"},
	})

	fmt.Printf("unchanged=%d updated=%d inserted=%d removed=%d reordered=%v\n",
		stats.Unchanged, stats.Updated, stats.Inserted, stats.Removed, stats.Reordered)
	fmt.Println(list.PeekAll())
	// Output:
	// unchanged=1 updated=1 inserted=1 removed=1 reordered=true
	// [{c gamma} {b BETA} {d delta}]
}

func ExampleNewDerivedList() {
	type task struct {
		ID   int
		Done bool
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	source := rx.NewKeyedList([]task{
		{ID: 3, Done: false},
		{ID: 1, Done: true},
		{ID: 2, Done: false},
	}, func(t task) int { return t.ID })

	open := rx.NewDerivedList(ctx, source, rx.DerivedListOptions[task]{
		Filter: func(t task) bool { return !t.Done },
		Less:   func(a, b task) bool { return a.ID < b.ID },
	})

	fmt.Println(open.PeekAll())
	source.Append(task{ID: 0, Done: false})
	fmt.Println(open.PeekAll())
	// Output:
	// [{2 false} {3 false}]
	// [{0 false} {2 false} {3 false}]
}

func ExampleNewDerivedListWithState() {
	type word struct{ Text string }

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	source := rx.NewKeyedList([]word{
		{Text: "go"},
		{Text: "rust"},
		{Text: "gleam"},
	}, func(w word) string { return w.Text })

	prefix := rx.New("g")
	filtered := rx.NewDerivedListWithState(ctx, source, rx.DerivedListStateOptions[word, string]{
		State: func(t *rx.Track) string { return prefix.Get(t) },
		Filter: func(w word, p string) bool {
			return strings.HasPrefix(w.Text, p)
		},
	})

	fmt.Println(filtered.PeekAll())
	prefix.Set("r")
	fmt.Println(filtered.PeekAll())
	// Output:
	// [{go} {gleam}]
	// [{rust}]
}

func ExampleNewHistory() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	hist := rx.NewHistory(ctx, "v1", rx.WithMaxHistory(10))
	hist.Push("v2")
	hist.Push("v3")
	fmt.Println(hist.Peek(), hist.UndoLen(), hist.RedoLen())

	hist.Undo()
	fmt.Println(hist.Peek(), hist.CanUndo(rx.Untracked()), hist.CanRedo(rx.Untracked()))

	hist.Redo()
	fmt.Println(hist.Peek())
	// Output:
	// v3 2 0
	// v2 true true
	// v3
}

func ExampleNewCommandHistory() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	total := 0
	hist := rx.NewCommandHistory(ctx, rx.WithMaxHistory(50))

	hist.Group("add 5", func() {
		hist.Execute(rx.Command{
			Label: "add 2",
			Do:    func() { total += 2 },
			Undo:  func() { total -= 2 },
		})
		hist.Execute(rx.Command{
			Label: "add 3",
			Do:    func() { total += 3 },
			Undo:  func() { total -= 3 },
		})
	})

	fmt.Println(total, hist.LastLabel(), hist.UndoLen())
	hist.Undo()
	fmt.Println(total, hist.RedoLen())
	hist.Redo()
	fmt.Println(total)
	// Output:
	// 5 add 5 1
	// 0 1
	// 5
}

func ExampleOptimistic() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	likes := rx.New(10)
	display := rx.Optimistic(ctx, likes.Get, func(cur int, delta int) int {
		return cur + delta
	})

	_, rollback := display.Add(1)
	fmt.Println(display.Peek(), display.IsPending(rx.Untracked()), display.PendingCount(rx.Untracked()))

	rollback()
	fmt.Println(display.Peek(), display.IsPending(rx.Untracked()), display.PendingCount(rx.Untracked()))
	// Output:
	// 11 true 1
	// 10 false 0
}

func ExampleNewPersistBag() {
	bag := rx.NewPersistBag()
	ssrCtx := rx.WithPersistBag(context.Background(), bag)

	n, fromBag, err := rx.Persist(ssrCtx, "count", rx.IntPersistCodec, func() (int, error) {
		return 42, nil
	})
	fmt.Println("ssr:", n, fromBag, err)

	// Transfer serialized wire payload to hydration context.
	clientBag := rx.NewPersistBag()
	if err := clientBag.DecodeWire(bag.EncodeWire()); err != nil {
		panic(err)
	}
	clientCtx := rx.WithPersistBag(context.Background(), clientBag)

	n, fromBag, err = rx.Persist(clientCtx, "count", rx.IntPersistCodec, func() (int, error) {
		panic("load must not run when hydrated from PersistBag")
	})
	fmt.Println("client:", n, fromBag, err)
	// Output:
	// ssr: 42 false <nil>
	// client: 42 true <nil>
}

func ExampleUse() {
	localeKey := rx.NewKey[string]()
	ctx := rx.Provide(context.Background(), localeKey, "en-US")

	if v, ok := rx.Use(ctx, localeKey); ok {
		fmt.Println("found:", v)
	}
	missingKey := rx.NewKey[int]()
	_, ok := rx.Use(ctx, missingKey)
	fmt.Println("missing:", ok)
	// Output:
	// found: en-US
	// missing: false
}

func ExampleScheduleMicrotask() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	a := rx.New(1)
	b := rx.New(2)
	sum := rx.NewMemo(ctx, func(t *rx.Track) int {
		return a.Get(t) + b.Get(t)
	})

	runs := 0
	rx.WatchSync(ctx, func(t *rx.Track) {
		runs++
		fmt.Printf("run %d: sum=%d\n", runs, sum.Get(t))
	})

	rx.ScheduleMicrotask(ctx, func() { a.Set(10) })
	rx.ScheduleMicrotask(ctx, func() { b.Set(20) })
	rx.FlushMicrotasks(ctx)
	// Output:
	// run 1: sum=3
	// run 2: sum=30
}

func ExampleAfterCommit() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	count := rx.New(0)
	rx.Batch(ctx, func() {
		count.Set(1)
		rx.AfterCommit(ctx, func() {
			fmt.Println("committed:", count.Peek())
		})
		fmt.Println("inside batch")
	})
	// Output:
	// inside batch
	// committed: 1
}

func ExampleNewAction() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	act := rx.NewAction(ctx, func(_ context.Context, name string) (string, error) {
		return "saved:" + name, nil
	}, rx.WithConcurrency(rx.ActionLatest))

	done := make(chan struct{})
	var once sync.Once
	rx.WatchSync(ctx, func(t *rx.Track) {
		if v, ok := act.Data(t); ok {
			fmt.Println(v)
			once.Do(func() { close(done) })
		}
	})

	act.Submit("draft")
	<-done
	act.Reset()
	_, ok := act.Data(rx.Untracked())
	fmt.Println("after reset:", ok)
	// Output:
	// saved:draft
	// after reset: false
}

func ExampleNewResource() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
		return "loaded", nil
	}, rx.WithInitial("initial"))

	fmt.Println("initial:", rx.UseResource(ctx, res).Value)

	done := make(chan struct{})
	var once sync.Once
	rx.WatchSync(ctx, func(t *rx.Track) {
		snap := rx.UseResourceTracked(t, res)
		if snap.Value == "loaded" && !snap.Loading {
			fmt.Println("fetched:", snap.Value)
			once.Do(func() { close(done) })
		}
	})

	// WithInitial marks the Resource ready immediately; call Refetch to run fetch.
	res.Refetch()
	<-done
	res.Mutate("edited")
	fmt.Println("mutated:", res.Get(rx.Untracked()))
	// Output:
	// initial: initial
	// fetched: loaded
	// mutated: edited
}

func ExampleWithSuspenseBoundary() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sCtx, boundary := rx.WithSuspenseBoundary(ctx)
	found, ok := rx.SuspenseBoundaryFromContext(sCtx)
	fmt.Println(ok && found == boundary, boundary.IsPending(rx.Untracked()), boundary.PeekPending())
	// Output:
	// true false 0
}

type exampleController struct{}

func (exampleController) Connect(context.Context) { fmt.Println("connected") }
func (exampleController) Disconnect()             { fmt.Println("disconnected") }

func ExampleUseController() {
	ctx, owner := rx.NewRootContext(context.Background())
	rx.UseController(ctx, exampleController{})
	owner.Dispose()
	// Output:
	// connected
	// disconnected
}

func ExampleTransition() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	tCtx := rx.WithTransitions(ctx)
	tab := rx.New("overview")
	done := make(chan struct{})
	var once sync.Once

	rx.WatchSync(tCtx, func(t *rx.Track) {
		cur := tab.Get(t)
		pending := rx.TransitionPending(tCtx)(t)
		if cur == "analytics" && !pending {
			fmt.Println("settled:", cur, pending)
			once.Do(func() { close(done) })
		}
	})

	// The transition runs later, on another goroutine on native builds. The
	// gate holds it back until the line below has printed, so the output order
	// does not depend on the scheduler.
	gate := make(chan struct{})
	rx.Transition(tCtx, func() {
		<-gate
		tab.Set("analytics")
	})

	fmt.Println("immediate:", tab.Peek(), rx.TransitionPending(tCtx)(rx.Untracked()))
	close(gate)
	<-done
	// Output:
	// immediate: overview true
	// settled: analytics false
}

func ExampleNewDebouncer() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	calls := 0
	deb := rx.NewDebouncer(ctx, time.Hour, func() {
		calls++
	})

	deb.Trigger()
	deb.Trigger()
	fmt.Println("pending:", deb.Pending(), "calls:", calls)
	fmt.Println("flushed:", deb.Flush(), "calls:", calls)
	// Output:
	// pending: true calls: 0
	// flushed: true calls: 1
}
