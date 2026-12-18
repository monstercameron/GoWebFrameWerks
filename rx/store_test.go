package rx_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type noteRecord struct {
	ID    int
	Title string
	Body  string
	Done  bool
	Tags  []string
}

type addressRecord struct {
	City string
	Zip  string
}

type profileRecord struct {
	Bio     string
	Address addressRecord
}

type userRecord struct {
	Name    string
	Profile profileRecord
}

var (
	noteTitleLens = rx.NewLens(
		func(n noteRecord) string { return n.Title },
		func(n *noteRecord, v string) { n.Title = v },
	)
	noteBodyLens = rx.NewLens(
		func(n noteRecord) string { return n.Body },
		func(n *noteRecord, v string) { n.Body = v },
	)
	noteDoneLens = rx.NewLens(
		func(n noteRecord) bool { return n.Done },
		func(n *noteRecord, v bool) { n.Done = v },
	)
	noteTagsLens = rx.NewLens(
		func(n noteRecord) []string { return n.Tags },
		func(n *noteRecord, v []string) { n.Tags = v },
	)
)

func TestStoreFieldIsolation(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	store := rx.NewStore(noteRecord{
		ID:    1,
		Title: "Draft",
		Body:  "Initial body",
	})
	title := rx.Field(store, noteTitleLens)
	body := rx.Field(store, noteBodyLens)
	tags := rx.FieldEqual(store, noteTagsLens, nil)
	eqTags := rx.FieldEqual(store, noteTagsLens, slices.Equal[[]string])

	titleRuns, bodyRuns, tagsRuns, eqTagsRuns, wholeRuns := 0, 0, 0, 0, 0
	var gotTitle, gotBody string
	var gotWhole noteRecord

	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotTitle = title.Get(tr)
		titleRuns++
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotBody = body.Get(tr)
		bodyRuns++
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = tags.Get(tr)
		tagsRuns++
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = eqTags.Get(tr)
		eqTagsRuns++
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotWhole = store.Get(tr)
		wholeRuns++
	})

	if titleRuns != 1 || bodyRuns != 1 || tagsRuns != 1 || eqTagsRuns != 1 || wholeRuns != 1 {
		t.Fatalf("initial runs = (%d,%d,%d,%d,%d), want (1,1,1,1,1)", titleRuns, bodyRuns, tagsRuns, eqTagsRuns, wholeRuns)
	}

	// Mutating title fires title (+1), whole (+1), and nil-eq tags (+1, consistent with whole-record Set),
	// and does NOT fire body (0) or slices.Equal eqTags (0).
	title.Set("Published")
	if gotTitle != "Published" || gotWhole.Title != "Published" || store.Peek().Title != "Published" {
		t.Fatalf("after title.Set: gotTitle=%q gotWhole.Title=%q peek=%q", gotTitle, gotWhole.Title, store.Peek().Title)
	}
	if titleRuns != 2 || bodyRuns != 1 || tagsRuns != 2 || eqTagsRuns != 1 || wholeRuns != 2 {
		t.Fatalf("after title.Set runs = (%d,%d,%d,%d,%d), want (2,1,2,1,2)", titleRuns, bodyRuns, tagsRuns, eqTagsRuns, wholeRuns)
	}

	// Equal title.Set is a complete no-op.
	title.Set("Published")
	if titleRuns != 2 || bodyRuns != 1 || tagsRuns != 2 || eqTagsRuns != 1 || wholeRuns != 2 {
		t.Fatalf("after equal title.Set runs = (%d,%d,%d,%d,%d), want (2,1,2,1,2)", titleRuns, bodyRuns, tagsRuns, eqTagsRuns, wholeRuns)
	}

	// title.Update fires title, nil-eq tags, and whole, and does NOT fire body or eqTags.
	title.Update(func(cur string) string { return cur + " v2" })
	if gotTitle != "Published v2" || title.Peek() != "Published v2" {
		t.Fatalf("after title.Update: gotTitle=%q peek=%q", gotTitle, title.Peek())
	}
	if titleRuns != 3 || bodyRuns != 1 || tagsRuns != 3 || eqTagsRuns != 1 || wholeRuns != 3 {
		t.Fatalf("after title.Update runs = (%d,%d,%d,%d,%d), want (3,1,3,1,3)", titleRuns, bodyRuns, tagsRuns, eqTagsRuns, wholeRuns)
	}

	// Whole-record store.Set where ONLY body changed fires body (+1) and does NOT fire title (0).
	store.Set(noteRecord{
		ID:    1,
		Title: "Published v2",
		Body:  "Updated body",
	})
	if gotBody != "Updated body" || body.Peek() != "Updated body" {
		t.Fatalf("after store.Set: gotBody=%q peek=%q", gotBody, body.Peek())
	}
	if titleRuns != 3 || bodyRuns != 2 || wholeRuns != 4 {
		t.Fatalf("after store.Set(body only) runs = (title:%d, body:%d, whole:%d), want (3,2,4)", titleRuns, bodyRuns, wholeRuns)
	}

	// store.Update changing only title fires title (+1) and NOT body (0).
	store.Update(func(n *noteRecord) {
		n.Title = "Final"
	})
	if gotTitle != "Final" || titleRuns != 4 || bodyRuns != 2 || wholeRuns != 5 {
		t.Fatalf("after store.Update(title only): gotTitle=%q runs=(title:%d, body:%d, whole:%d), want (4,2,5)", gotTitle, titleRuns, bodyRuns, wholeRuns)
	}
}

func TestStoreAtomicGlitchFreeAndEqual(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type pair struct {
		A string
		B string
	}
	store := rx.NewStoreEqual(pair{A: "a1", B: "b1"}, func(x, y pair) bool { return x == y })
	aField := rx.Field(store, rx.NewLens(
		func(p pair) string { return p.A },
		func(p *pair, v string) { p.A = v },
	))
	bField := rx.Field(store, rx.NewLens(
		func(p pair) string { return p.B },
		func(p *pair, v string) { p.B = v },
	))

	combinedRuns := 0
	var seen []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		a := aField.Get(tr)
		b := bField.Get(tr)
		w := store.Get(tr)
		if w.A != a || w.B != b {
			t.Errorf("glitch observed: fields=(%q,%q) whole=(%q,%q)", a, b, w.A, w.B)
		}
		seen = append(seen, a+":"+b)
		combinedRuns++
	})

	if combinedRuns != 1 {
		t.Fatalf("initial combinedRuns=%d, want 1", combinedRuns)
	}

	// Equal Set on NewStoreEqual must not fire.
	store.Set(pair{A: "a1", B: "b1"})
	if combinedRuns != 1 {
		t.Fatalf("equal store.Set fired combined watcher: runs=%d, want 1", combinedRuns)
	}

	// Changing both fields in store.Set must flush atomically once (no glitch).
	store.Set(pair{A: "a2", B: "b2"})
	if combinedRuns != 2 {
		t.Fatalf("store.Set changing both fields ran combined watcher %d times, want 2 (seen=%v)", combinedRuns, seen)
	}
	if seen[1] != "a2:b2" {
		t.Fatalf("got %q, want %q", seen[1], "a2:b2")
	}
}

func TestComposeLensNestedStructs(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	nameLens := rx.NewLens(
		func(u userRecord) string { return u.Name },
		func(u *userRecord, v string) { u.Name = v },
	)
	profileLens := rx.NewLens(
		func(u userRecord) profileRecord { return u.Profile },
		func(u *userRecord, v profileRecord) { u.Profile = v },
	)
	addrLens := rx.NewLens(
		func(p profileRecord) addressRecord { return p.Address },
		func(p *profileRecord, v addressRecord) { p.Address = v },
	)
	cityLens := rx.NewLens(
		func(a addressRecord) string { return a.City },
		func(a *addressRecord, v string) { a.City = v },
	)
	zipLens := rx.NewLens(
		func(a addressRecord) string { return a.Zip },
		func(a *addressRecord, v string) { a.Zip = v },
	)

	userAddrLens := rx.ComposeLens(profileLens, addrLens)
	userCityLens := rx.ComposeLens(userAddrLens, cityLens)
	userZipLens := rx.ComposeLens(userAddrLens, zipLens)

	store := rx.NewStore(userRecord{
		Name: "Ada",
		Profile: profileRecord{
			Bio: "Engineer",
			Address: addressRecord{
				City: "London",
				Zip:  "SW1A",
			},
		},
	})

	name := rx.Field(store, nameLens)
	addr := rx.Field(store, userAddrLens)
	city := rx.Field(store, userCityLens)
	zip := rx.Field(store, userZipLens)

	nameRuns, addrRuns, cityRuns, zipRuns := 0, 0, 0, 0
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = name.Get(tr); nameRuns++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = addr.Get(tr); addrRuns++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = city.Get(tr); cityRuns++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = zip.Get(tr); zipRuns++ })

	// Mutating nested city updates city (+1) and overlapping addr (+1), but NOT name or zip.
	city.Set("Tokyo")
	if store.Peek().Profile.Address.City != "Tokyo" || city.Peek() != "Tokyo" || addr.Peek().City != "Tokyo" {
		t.Fatalf("nested city update failed: store=%+v", store.Peek())
	}
	if nameRuns != 1 || addrRuns != 2 || cityRuns != 2 || zipRuns != 1 {
		t.Fatalf("after city.Set runs = (name:%d, addr:%d, city:%d, zip:%d), want (1,2,2,1)", nameRuns, addrRuns, cityRuns, zipRuns)
	}

	// Mutating addr where only Zip changed updates addr (+1) and zip (+1), but NOT city or name.
	addr.Set(addressRecord{City: "Tokyo", Zip: "100-0001"})
	if store.Peek().Profile.Address.Zip != "100-0001" || zip.Peek() != "100-0001" {
		t.Fatalf("addr.Set zip update failed: store=%+v", store.Peek())
	}
	if nameRuns != 1 || addrRuns != 3 || cityRuns != 2 || zipRuns != 2 {
		t.Fatalf("after addr.Set(zip only) runs = (name:%d, addr:%d, city:%d, zip:%d), want (1,3,2,2)", nameRuns, addrRuns, cityRuns, zipRuns)
	}
}

func TestKeyedFieldFocusAndIsolation(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type item struct {
		ID    int
		Title string
		Body  string
		Done  bool
	}
	titleLens := rx.NewLens(
		func(n item) string { return n.Title },
		func(n *item, v string) { n.Title = v },
	)
	bodyLens := rx.NewLens(
		func(n item) string { return n.Body },
		func(n *item, v string) { n.Body = v },
	)

	list := rx.NewKeyedList([]item{
		{ID: 1, Title: "First", Body: "Body 1"},
		{ID: 2, Title: "Second", Body: "Body 2"},
	}, func(n item) int { return n.ID })

	selected := rx.New(1)
	selectedTitle := rx.KeyedField(ctx, list, selected.Get, titleLens)
	selectedBody := rx.KeyedField(ctx, list, selected.Get, bodyLens)

	titleRuns, bodyRuns := 0, 0
	var gotTitle, gotBody string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotTitle = selectedTitle.Get(tr)
		titleRuns++
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotBody = selectedBody.Get(tr)
		bodyRuns++
	})

	if gotTitle != "First" || gotBody != "Body 1" || titleRuns != 1 || bodyRuns != 1 {
		t.Fatalf("initial keyed fields = (%q,%q) runs=(%d,%d)", gotTitle, gotBody, titleRuns, bodyRuns)
	}

	// Editing selectedTitle updates the row in KeyedList and does NOT re-trigger selectedBody!
	selectedTitle.Set("First Edited")
	row1, ok := list.PeekKey(1)
	if !ok || row1.Title != "First Edited" || row1.Body != "Body 1" {
		t.Fatalf("list row 1 = %+v (ok=%v), want Title='First Edited' Body='Body 1'", row1, ok)
	}
	if gotTitle != "First Edited" || selectedTitle.Peek() != "First Edited" {
		t.Fatalf("gotTitle=%q peek=%q, want 'First Edited'", gotTitle, selectedTitle.Peek())
	}
	if titleRuns != 2 || bodyRuns != 1 {
		t.Fatalf("after selectedTitle.Set runs = (title:%d, body:%d), want (2,1)", titleRuns, bodyRuns)
	}

	// Update on selectedTitle works and still does NOT trigger selectedBody.
	selectedTitle.Update(func(cur string) string { return cur + "!" })
	if gotTitle != "First Edited!" || titleRuns != 3 || bodyRuns != 1 {
		t.Fatalf("after selectedTitle.Update got=%q runs=(%d,%d), want (3,1)", gotTitle, titleRuns, bodyRuns)
	}

	// Editing an unselected row does NOT trigger either watcher.
	list.UpdateKey(2, func(n *item) { n.Title = "Second Pre-Edited" })
	if titleRuns != 3 || bodyRuns != 1 {
		t.Fatalf("unselected row update triggered watchers: runs=(%d,%d), want (3,1)", titleRuns, bodyRuns)
	}

	// Switching selected key updates both title and body watchers.
	selected.Set(2)
	if gotTitle != "Second Pre-Edited" || gotBody != "Body 2" {
		t.Fatalf("after switch got=(%q,%q), want ('Second Pre-Edited','Body 2')", gotTitle, gotBody)
	}
	if titleRuns != 4 || bodyRuns != 2 {
		t.Fatalf("after switch runs=(%d,%d), want (4,2)", titleRuns, bodyRuns)
	}

	// Missing key returns zero value and Set/Update are safe no-ops.
	selected.Set(999)
	if gotTitle != "" || gotBody != "" || selectedTitle.Peek() != "" || selectedBody.Peek() != "" {
		t.Fatalf("missing key got=(%q,%q) peek=(%q,%q), want empty", gotTitle, gotBody, selectedTitle.Peek(), selectedBody.Peek())
	}
	if titleRuns != 5 || bodyRuns != 3 {
		t.Fatalf("after missing key runs=(%d,%d), want (5,3)", titleRuns, bodyRuns)
	}
	selectedTitle.Set("ignored")
	selectedTitle.Update(func(s string) string { return "ignored" })
	if titleRuns != 5 || bodyRuns != 3 {
		t.Fatalf("missing key Set/Update triggered watchers: runs=(%d,%d), want (5,3)", titleRuns, bodyRuns)
	}

	// Appending the missing key reactively populates both fields.
	list.Append(item{ID: 999, Title: "Added", Body: "New Body"})
	if gotTitle != "Added" || gotBody != "New Body" {
		t.Fatalf("after append missing key got=(%q,%q), want ('Added','New Body')", gotTitle, gotBody)
	}
	if titleRuns != 6 || bodyRuns != 4 {
		t.Fatalf("after append runs=(%d,%d), want (6,4)", titleRuns, bodyRuns)
	}

	// Removing the currently selected row resets fields to zero value.
	list.RemoveKey(999)
	if gotTitle != "" || gotBody != "" {
		t.Fatalf("after RemoveKey(999) got=(%q,%q), want empty", gotTitle, gotBody)
	}
	if titleRuns != 7 || bodyRuns != 5 {
		t.Fatalf("after RemoveKey runs=(%d,%d), want (7,5)", titleRuns, bodyRuns)
	}
}

func TestStoreAndLensNilSafetyAndFallback(t *testing.T) {
	t.Parallel()

	// Zero-value Lens safety.
	var zeroLens rx.Lens[noteRecord, string]
	rec := noteRecord{Title: "x"}
	if got := zeroLens.Get(rec); got != "" {
		t.Fatalf("zeroLens.Get got %q, want empty", got)
	}
	zeroLens.Set(&rec, "y")
	zeroLens.Set(nil, "y")
	if rec.Title != "x" {
		t.Fatalf("zeroLens.Set mutated rec: %+v", rec)
	}

	// Nil Store safety.
	var nilStore *rx.Store[noteRecord]
	if got := nilStore.Peek(); got.Title != "" {
		t.Fatalf("nilStore.Peek got %+v", got)
	}
	if got := nilStore.Get(rx.Untracked()); got.Title != "" {
		t.Fatalf("nilStore.Get got %+v", got)
	}
	nilStore.Set(rec)
	nilStore.Update(func(n *noteRecord) { n.Title = "z" })

	// Field on nil Store falls back to standalone signal without panicking.
	standalone := rx.Field(nilStore, noteTitleLens)
	standalone.Set("solo")
	if standalone.Peek() != "solo" {
		t.Fatalf("standalone Field peek got %q, want solo", standalone.Peek())
	}
	standalone.Dispose()

	// Nil FieldSignal safety.
	var nilField *rx.FieldSignal[string]
	if nilField.Peek() != "" || nilField.Get(rx.Untracked()) != "" {
		t.Fatalf("nilField read returned non-empty")
	}
	nilField.Set("x")
	nilField.Update(func(s string) string { return "y" })
	nilField.Dispose()

	// Nil KeyedFieldSignal and nil list/key safety.
	var nilKF *rx.KeyedFieldSignal[string]
	if nilKF.Peek() != "" || nilKF.Get(rx.Untracked()) != "" {
		t.Fatalf("nilKF read returned non-empty")
	}
	nilKF.Set("x")
	nilKF.Update(func(s string) string { return "y" })

	emptyKF := rx.KeyedField[int, noteRecord, string](context.Background(), nil, nil, noteTitleLens)
	if emptyKF.Peek() != "" || emptyKF.Get(rx.Untracked()) != "" {
		t.Fatalf("emptyKF read returned non-empty")
	}
	emptyKF.Set("x")

	// KeyedField without Owner in ctx falls back to direct untracked/tracked reads.
	list := rx.NewKeyedListEqual([]noteRecord{{ID: 1, Title: "Direct"}}, func(n noteRecord) int { return n.ID }, nil)
	sel := rx.New(1)
	kfNoOwner := rx.KeyedField(context.Background(), list, sel.Get, noteTitleLens)
	if kfNoOwner.Get(rx.Untracked()) != "Direct" || kfNoOwner.Peek() != "Direct" {
		t.Fatalf("kfNoOwner got (%q,%q), want Direct", kfNoOwner.Get(rx.Untracked()), kfNoOwner.Peek())
	}
	kfNoOwner.Set("Direct2")
	if kfNoOwner.Peek() != "Direct2" {
		t.Fatalf("kfNoOwner after Set got %q, want Direct2", kfNoOwner.Peek())
	}
}

func TestStoreConcurrencyRaceSafe(t *testing.T) {
	t.Parallel()

	type counters struct {
		A int
		B int
	}
	aLens := rx.NewLens(func(c counters) int { return c.A }, func(c *counters, v int) { c.A = v })
	bLens := rx.NewLens(func(c counters) int { return c.B }, func(c *counters, v int) { c.B = v })

	store := rx.NewStore(counters{})
	a := rx.Field(store, aLens)
	b := rx.Field(store, bLens)

	const workers = 4
	const iters = 100

	var wg sync.WaitGroup
	wg.Add(workers * 3)
	for range workers {
		go func() {
			defer wg.Done()
			for range iters {
				a.Update(func(n int) int { return n + 1 })
			}
		}()
		go func() {
			defer wg.Done()
			for range iters {
				b.Update(func(n int) int { return n + 1 })
			}
		}()
		go func() {
			defer wg.Done()
			for range iters {
				_ = store.Peek()
				_ = a.Peek()
				_ = b.Peek()
			}
		}()
	}
	wg.Wait()

	got := store.Peek()
	want := workers * iters
	if got.A != want || got.B != want || a.Peek() != want || b.Peek() != want {
		t.Fatalf("after concurrent updates: store=%+v a=%d b=%d, want %d", got, a.Peek(), b.Peek(), want)
	}
}

func TestStoreNilEqSiblingSyncNoDataLoss(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	store := rx.NewStore(noteRecord{ID: 1, Title: "Doc"})
	tagsA := rx.FieldEqual(store, noteTagsLens, nil)
	tagsB := rx.FieldEqual(store, noteTagsLens, nil)

	var seenA, seenB [][]string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		seenA = append(seenA, slices.Clone(tagsA.Get(tr)))
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		seenB = append(seenB, slices.Clone(tagsB.Get(tr)))
	})

	// Two nil-eq handles updating the same slice field must stay in sync and never lose data.
	tagsA.Update(func(cur []string) []string {
		return append(slices.Clone(cur), "alpha")
	})
	if !slices.Equal(tagsB.Peek(), []string{"alpha"}) {
		t.Fatalf("tagsB went stale after tagsA.Update: got %v, want [alpha]", tagsB.Peek())
	}

	tagsB.Update(func(cur []string) []string {
		return append(slices.Clone(cur), "beta")
	})
	want := []string{"alpha", "beta"}
	if !slices.Equal(tagsA.Peek(), want) || !slices.Equal(tagsB.Peek(), want) || !slices.Equal(store.Peek().Tags, want) {
		t.Fatalf("data lost across nil-eq handles: tagsA=%v tagsB=%v store=%v want=%v",
			tagsA.Peek(), tagsB.Peek(), store.Peek().Tags, want)
	}
	if len(seenA) != 3 || len(seenB) != 3 {
		t.Fatalf("watcher runs = (A:%d, B:%d), want (3,3)", len(seenA), len(seenB))
	}
}

func TestStoreCustomWholeEqAgreesWithFieldWrites(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// Whole-record equality only compares ID; field edits still mutate Title.
	store := rx.NewStoreEqual(
		noteRecord{ID: 1, Title: "v1", Body: "body1"},
		func(a, b noteRecord) bool { return a.ID == b.ID },
	)
	title := rx.Field(store, noteTitleLens)

	wholeRuns := 0
	var lastWhole noteRecord
	rx.WatchSync(ctx, func(tr *rx.Track) {
		lastWhole = store.Get(tr)
		wholeRuns++
	})

	title.Set("v2")
	if title.Peek() != "v2" {
		t.Fatalf("title.Peek() = %q, want v2", title.Peek())
	}
	if store.Peek().Title != "v2" {
		t.Fatalf("store.Peek().Title = %q, want v2 (disagrees with field!)", store.Peek().Title)
	}
	if lastWhole.Title != "v2" || wholeRuns != 2 {
		t.Fatalf("whole watcher = (%q, runs=%d), want (v2, 2)", lastWhole.Title, wholeRuns)
	}
}

func TestStoreFieldScopedAndDispose(t *testing.T) {
	t.Parallel()

	t.Run("FieldScoped detaches on owner dispose", func(t *testing.T) {
		store := rx.NewStore(noteRecord{ID: 1, Title: "init"})
		var lensGets atomic.Int32
		countedLens := rx.NewLens(
			func(n noteRecord) string {
				lensGets.Add(1)
				return n.Title
			},
			func(n *noteRecord, v string) { n.Title = v },
		)

		ctx, owner := rx.NewRootContext(context.Background())
		field := rx.FieldScoped(ctx, store, countedLens)
		if field.Peek() != "init" {
			t.Fatalf("initial Peek = %q, want init", field.Peek())
		}

		store.Set(noteRecord{ID: 1, Title: "alive"})
		if field.Peek() != "alive" {
			t.Fatalf("alive Peek = %q, want alive", field.Peek())
		}

		owner.Dispose()
		// Idempotent extra Dispose calls are safe.
		field.Dispose()
		field.Dispose()

		before := lensGets.Load()
		store.Set(noteRecord{ID: 1, Title: "after-dispose"})
		if got := lensGets.Load(); got != before {
			t.Fatalf("disposed FieldScoped hook still invoked: before=%d after=%d", before, got)
		}
		if field.Peek() != "alive" {
			t.Fatalf("disposed field changed to %q, want alive", field.Peek())
		}
		// Writes through disposed handle are safe no-ops and do not corrupt store.
		field.Set("stale")
		field.Update(func(s string) string { return s + "!" })
		if store.Peek().Title != "after-dispose" {
			t.Fatalf("disposed field mutated store: got %q, want after-dispose", store.Peek().Title)
		}
	})

	t.Run("FieldEqualScoped detaches on context cancel and handles already-dead ctx", func(t *testing.T) {
		store := rx.NewStore(noteRecord{ID: 1, Title: "init"})
		var lensGets atomic.Int32
		countedLens := rx.NewLens(
			func(n noteRecord) string {
				lensGets.Add(1)
				return n.Title
			},
			func(n *noteRecord, v string) { n.Title = v },
		)

		ctx, cancel := context.WithCancel(context.Background())
		_ = rx.FieldEqualScoped(ctx, store, countedLens, func(a, b string) bool { return a == b })
		cancel()

		// Poll briefly until context.AfterFunc runs and detaches the hook on its own.
		deadline := time.Now().Add(time.Second)
		detached := false
		for time.Now().Before(deadline) {
			before := lensGets.Load()
			store.Set(noteRecord{ID: 1, Title: "updated"})
			if lensGets.Load() == before {
				detached = true
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		if !detached {
			t.Fatal("cancelled FieldEqualScoped hook was not detached by context.AfterFunc")
		}

		// Already-cancelled ctx snapshots value without attaching any hook.
		beforeDead := lensGets.Load()
		deadField := rx.FieldScoped(ctx, store, countedLens)
		if deadField.Peek() != "updated" {
			t.Fatalf("deadField.Peek() = %q, want updated", deadField.Peek())
		}
		afterInit := lensGets.Load()
		if afterInit != beforeDead+1 {
			t.Fatalf("deadField init lensGets delta = %d, want 1", afterInit-beforeDead)
		}
		store.Set(noteRecord{ID: 1, Title: "later"})
		if lensGets.Load() != afterInit {
			t.Fatalf("deadField attached a hook to store")
		}
	})

	t.Run("explicit Field.Dispose detaches unscoped hook", func(t *testing.T) {
		store := rx.NewStore(noteRecord{ID: 1, Title: "init"})
		var lensGets atomic.Int32
		countedLens := rx.NewLens(
			func(n noteRecord) string {
				lensGets.Add(1)
				return n.Title
			},
			func(n *noteRecord, v string) { n.Title = v },
		)

		field := rx.Field(store, countedLens)
		field.Dispose()
		before := lensGets.Load()
		store.Set(noteRecord{ID: 1, Title: "changed"})
		if lensGets.Load() != before {
			t.Fatalf("disposed Field hook still invoked")
		}
	})
}

func TestStoreUpdateReentrantAndPanickingLens(t *testing.T) {
	t.Parallel()

	t.Run("panicking lens in FieldEqual leaves store unlocked", func(t *testing.T) {
		store := rx.NewStore(noteRecord{ID: 1, Title: "ok"})
		boomLens := rx.NewLens(
			func(noteRecord) string { panic("boom lens") },
			func(*noteRecord, string) {},
		)

		var panicked bool
		func() {
			defer func() {
				if r := recover(); r != nil {
					panicked = true
				}
			}()
			_ = rx.Field(store, boomLens)
		}()
		if !panicked {
			t.Fatal("expected Field with panicking lens to panic")
		}

		// Store must remain usable and unlocked.
		title := rx.Field(store, noteTitleLens)
		title.Set("still-works")
		if store.Peek().Title != "still-works" || title.Peek() != "still-works" {
			t.Fatalf("store unusable after lens panic: store=%q title=%q", store.Peek().Title, title.Peek())
		}
	})

	t.Run("re-entrant write inside Store.Update does not deadlock or revert", func(t *testing.T) {
		store := rx.NewStore(noteRecord{ID: 1, Title: "t0", Body: "b0"})
		title := rx.Field(store, noteTitleLens)
		body := rx.Field(store, noteBodyLens)

		var runs int
		store.Update(func(n *noteRecord) {
			runs++
			if runs == 1 {
				body.Set("b1-reentrant")
			}
			n.Title = "t1-main"
		})

		got := store.Peek()
		if got.Title != "t1-main" || got.Body != "b1-reentrant" {
			t.Fatalf("after re-entrant Store.Update: store=%+v, want Title=t1-main Body=b1-reentrant", got)
		}
		if title.Peek() != "t1-main" || body.Peek() != "b1-reentrant" {
			t.Fatalf("fields disagree: title=%q body=%q", title.Peek(), body.Peek())
		}
		if runs < 2 {
			t.Fatalf("expected CAS retry on re-entrant Store.Update: runs=%d", runs)
		}
	})

	t.Run("re-entrant write inside FieldSignal.Update does not deadlock or lose updates", func(t *testing.T) {
		store := rx.NewStore(noteRecord{ID: 1, Title: "t0", Body: "b0"})
		title := rx.Field(store, noteTitleLens)
		body := rx.Field(store, noteBodyLens)

		// Sibling write inside title.Update.
		title.Update(func(cur string) string {
			body.Set("b1-from-title")
			return cur + "-edited"
		})
		if store.Peek().Title != "t0-edited" || store.Peek().Body != "b1-from-title" {
			t.Fatalf("after sibling re-entrant Field.Update: store=%+v", store.Peek())
		}

		// Same-field write inside title.Update triggers CAS retry with fresh value.
		var attempts int
		title.Update(func(cur string) string {
			attempts++
			if attempts == 1 {
				title.Set("fresh")
			}
			return cur + "!"
		})
		if title.Peek() != "fresh!" || store.Peek().Title != "fresh!" {
			t.Fatalf("after same-field re-entrant Field.Update: title=%q store=%q, want fresh!",
				title.Peek(), store.Peek().Title)
		}
		if attempts != 2 {
			t.Fatalf("same-field re-entrant attempts = %d, want 2", attempts)
		}
	})
}
