package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type customWritable[T any] struct {
	sig *rx.Signal[T]
}

func (c *customWritable[T]) Get(t *rx.Track) T { return c.sig.Get(t) }
func (c *customWritable[T]) Peek() T           { return c.sig.Peek() }
func (c *customWritable[T]) Set(v T)           { c.sig.Set(v) }

type customNilCheckWritable[T any] struct {
	sig *rx.Signal[T]
}

func (c *customNilCheckWritable[T]) IsNil() bool { return c == nil || c.sig == nil }
func (c *customNilCheckWritable[T]) Get(t *rx.Track) T {
	var zero T
	if c == nil || c.sig == nil {
		return zero
	}
	return c.sig.Get(t)
}
func (c *customNilCheckWritable[T]) Peek() T {
	var zero T
	if c == nil || c.sig == nil {
		return zero
	}
	return c.sig.Peek()
}
func (c *customNilCheckWritable[T]) Set(v T) {
	if c != nil && c.sig != nil {
		c.sig.Set(v)
	}
}

func TestBindWritableNilSafety(t *testing.T) {
	t.Parallel()

	if h.BindValueTo(nil) != nil || h.BindCheckedTo(nil) != nil || h.BindSelectTo(nil) != nil {
		t.Fatalf("untyped nil writable bindings must return nil")
	}

	var (
		nilSigStr     *rx.Signal[string]
		nilSigBool    *rx.Signal[bool]
		nilFldStr     *rx.FieldSignal[string]
		nilFldBool    *rx.FieldSignal[bool]
		nilKFStr      *rx.KeyedFieldSignal[string]
		nilKFBool     *rx.KeyedFieldSignal[bool]
		nilStore      *rx.Store[string]
		nilCustomStr  *customWritable[string]
		nilCustomBool *customWritable[bool]
		nilCheckStr   *customNilCheckWritable[string]
		nilCheckBool  *customNilCheckWritable[bool]
	)
	if h.BindValueTo(nilSigStr) != nil || h.BindValueTo(nilFldStr) != nil || h.BindValueTo(nilKFStr) != nil || h.BindValueTo(nilStore) != nil {
		t.Fatalf("typed nil string writables must return nil from BindValueTo")
	}
	if h.BindValueTo(nilCustomStr) != nil || h.BindValueTo(nilCheckStr) != nil {
		t.Fatalf("typed nil custom string writables must return nil from BindValueTo")
	}
	if h.BindCheckedTo(nilSigBool) != nil || h.BindCheckedTo(nilFldBool) != nil || h.BindCheckedTo(nilKFBool) != nil {
		t.Fatalf("typed nil bool writables must return nil from BindCheckedTo")
	}
	if h.BindCheckedTo(nilCustomBool) != nil || h.BindCheckedTo(nilCheckBool) != nil {
		t.Fatalf("typed nil custom bool writables must return nil from BindCheckedTo")
	}
	if h.BindSelectTo(nilSigStr) != nil || h.BindSelectTo(nilFldStr) != nil || h.BindSelectTo(nilKFStr) != nil || h.BindSelectTo(nilStore) != nil {
		t.Fatalf("typed nil string writables must return nil from BindSelectTo")
	}
	if h.BindSelectTo(nilCustomStr) != nil || h.BindSelectTo(nilCheckStr) != nil {
		t.Fatalf("typed nil custom string writables must return nil from BindSelectTo")
	}
}

func TestBindWritableWithSignalAndCustomWritable(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	valSig := rx.New("hello")
	chkSig := rx.New(true)
	selSig := rx.New("opt1")

	bv := h.BindValueTo(valSig).(view.BindValueItem)
	bc := h.BindCheckedTo(chkSig).(view.BindCheckedItem)
	bs := h.BindSelectTo(selSig).(view.BindSelectItem)

	var watchedVal, watchedSel string
	var watchedChk bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		watchedVal = bv.Read(tr)
		watchedChk = bc.Read(tr)
		watchedSel = bs.Read(tr)
	})

	if watchedVal != "hello" || !watchedChk || watchedSel != "opt1" {
		t.Fatalf("initial watched = (%q, %v, %q), want (hello, true, opt1)", watchedVal, watchedChk, watchedSel)
	}
	if bv.Peek() != "hello" || !bc.Peek() || bs.Peek() != "opt1" {
		t.Fatalf("initial Peek mismatch")
	}

	bv.Write("world")
	bc.Write(false)
	bs.Write("opt2")

	if valSig.Peek() != "world" || chkSig.Peek() || selSig.Peek() != "opt2" {
		t.Fatalf("writes did not propagate to signals")
	}
	if watchedVal != "world" || watchedChk || watchedSel != "opt2" {
		t.Fatalf("watched values did not react: (%q, %v, %q)", watchedVal, watchedChk, watchedSel)
	}

	// Custom rx.Writable implementation (e.g. *storage.StoredSignal).
	cw := &customWritable[string]{sig: rx.New("stored")}
	cbv := h.BindValueTo(cw).(view.BindValueItem)
	if cbv.Read(nil) != "stored" || cbv.Peek() != "stored" {
		t.Fatalf("custom writable initial mismatch")
	}
	cbv.Write("persisted")
	if cw.Peek() != "persisted" {
		t.Fatalf("custom writable write got %q, want persisted", cw.Peek())
	}
}

func TestBindWritableWithStoreFieldLenses(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type formState struct {
		Title    string
		Body     string
		Pinned   bool
		Category string
	}

	store := rx.NewStore(formState{
		Title:    "Note",
		Body:     "Hello",
		Pinned:   false,
		Category: "work",
	})

	title := rx.Field(store, rx.NewLens(
		func(f formState) string { return f.Title },
		func(f *formState, v string) { f.Title = v },
	))
	body := rx.Field(store, rx.NewLens(
		func(f formState) string { return f.Body },
		func(f *formState, v string) { f.Body = v },
	))
	pinned := rx.Field(store, rx.NewLens(
		func(f formState) bool { return f.Pinned },
		func(f *formState, v bool) { f.Pinned = v },
	))
	category := rx.Field(store, rx.NewLens(
		func(f formState) string { return f.Category },
		func(f *formState, v string) { f.Category = v },
	))

	titleInput := h.Input(h.BindValueTo(title)).(*view.ElementNode)
	pinInput := h.Input(h.BindCheckedTo(pinned)).(*view.ElementNode)
	catSelect := h.Select(h.BindSelectTo(category)).(*view.ElementNode)

	bv := titleInput.Items[0].(view.BindValueItem)
	bc := pinInput.Items[0].(view.BindCheckedItem)
	bs := catSelect.Items[0].(view.BindSelectItem)

	titleRuns, bodyRuns, pinRuns, catRuns := 0, 0, 0, 0
	var gotTitle, gotCat string
	var gotPin bool

	rx.WatchSync(ctx, func(tr *rx.Track) { gotTitle = bv.Read(tr); titleRuns++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = body.Get(tr); bodyRuns++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { gotPin = bc.Read(tr); pinRuns++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { gotCat = bs.Read(tr); catRuns++ })

	bv.Write("Updated Note")
	if gotTitle != "Updated Note" || store.Peek().Title != "Updated Note" {
		t.Fatalf("BindValueTo write failed: gotTitle=%q store=%+v", gotTitle, store.Peek())
	}
	if titleRuns != 2 || bodyRuns != 1 || pinRuns != 1 || catRuns != 1 {
		t.Fatalf("BindValueTo triggered unrelated fields: runs=(%d,%d,%d,%d), want (2,1,1,1)", titleRuns, bodyRuns, pinRuns, catRuns)
	}

	bc.Write(true)
	if !gotPin || !store.Peek().Pinned || pinRuns != 2 || bodyRuns != 1 || titleRuns != 2 || catRuns != 1 {
		t.Fatalf("BindCheckedTo mismatch: gotPin=%v runs=(%d,%d,%d,%d)", gotPin, titleRuns, bodyRuns, pinRuns, catRuns)
	}

	bs.Write("personal")
	if gotCat != "personal" || store.Peek().Category != "personal" || catRuns != 2 || bodyRuns != 1 || titleRuns != 2 || pinRuns != 2 {
		t.Fatalf("BindSelectTo mismatch: gotCat=%q runs=(%d,%d,%d,%d)", gotCat, titleRuns, bodyRuns, pinRuns, catRuns)
	}
}

func TestBindWritableWithKeyedField(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type todoItem struct {
		ID       int
		Title    string
		Done     bool
		Priority string
	}

	list := rx.NewKeyedList([]todoItem{
		{ID: 1, Title: "Ship v1", Done: false, Priority: "high"},
		{ID: 2, Title: "Write docs", Done: true, Priority: "low"},
	}, func(it todoItem) int { return it.ID })

	selected := rx.New(1)
	selTitle := rx.KeyedField(ctx, list, selected.Get, rx.NewLens(
		func(it todoItem) string { return it.Title },
		func(it *todoItem, v string) { it.Title = v },
	))
	selDone := rx.KeyedField(ctx, list, selected.Get, rx.NewLens(
		func(it todoItem) bool { return it.Done },
		func(it *todoItem, v bool) { it.Done = v },
	))
	selPriority := rx.KeyedField(ctx, list, selected.Get, rx.NewLens(
		func(it todoItem) string { return it.Priority },
		func(it *todoItem, v string) { it.Priority = v },
	))

	bv := h.BindValueTo(selTitle).(view.BindValueItem)
	bc := h.BindCheckedTo(selDone).(view.BindCheckedItem)
	bs := h.BindSelectTo(selPriority).(view.BindSelectItem)

	titleRuns, doneRuns, prioRuns := 0, 0, 0
	var gotTitle, gotPrio string
	var gotDone bool

	rx.WatchSync(ctx, func(tr *rx.Track) { gotTitle = bv.Read(tr); titleRuns++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { gotDone = bc.Read(tr); doneRuns++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { gotPrio = bs.Read(tr); prioRuns++ })

	if gotTitle != "Ship v1" || gotDone || gotPrio != "high" {
		t.Fatalf("initial keyed bindings = (%q, %v, %q)", gotTitle, gotDone, gotPrio)
	}

	// Edit title via BindValueTo -> only title watcher re-runs!
	bv.Write("Ship v1.1")
	if row, ok := list.PeekKey(1); !ok || row.Title != "Ship v1.1" {
		t.Fatalf("row 1 not updated: %+v", row)
	}
	if gotTitle != "Ship v1.1" || titleRuns != 2 || doneRuns != 1 || prioRuns != 1 {
		t.Fatalf("after title edit: gotTitle=%q runs=(%d,%d,%d), want (2,1,1)", gotTitle, titleRuns, doneRuns, prioRuns)
	}

	// Toggle done via BindCheckedTo -> only done watcher re-runs!
	bc.Write(true)
	if !gotDone || titleRuns != 2 || doneRuns != 2 || prioRuns != 1 {
		t.Fatalf("after done toggle: gotDone=%v runs=(%d,%d,%d), want (2,2,1)", gotDone, titleRuns, doneRuns, prioRuns)
	}

	// Change priority via BindSelectTo -> only priority watcher re-runs!
	bs.Write("medium")
	if gotPrio != "medium" || titleRuns != 2 || doneRuns != 2 || prioRuns != 2 {
		t.Fatalf("after priority select: gotPrio=%q runs=(%d,%d,%d), want (2,2,2)", gotPrio, titleRuns, doneRuns, prioRuns)
	}

	// Switch selected key to row 2 -> title & priority change (Done is already true on both rows!).
	selected.Set(2)
	if gotTitle != "Write docs" || !gotDone || gotPrio != "low" {
		t.Fatalf("after switching to row 2: (%q, %v, %q)", gotTitle, gotDone, gotPrio)
	}
	if titleRuns != 3 || doneRuns != 2 || prioRuns != 3 {
		t.Fatalf("after switching to row 2: runs=(%d,%d,%d), want (3,2,3)", titleRuns, doneRuns, prioRuns)
	}
}
