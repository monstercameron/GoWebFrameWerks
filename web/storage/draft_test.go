//go:build !js || !wasm

package storage

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type draftNote struct {
	ID        string
	Title     string
	Body      string
	UpdatedAt int64
}

func encodeDraftNote(n draftNote) (string, error) {
	if n.ID == "" {
		return "", errors.New("missing note id")
	}
	return n.ID + "|" + strconv.FormatInt(n.UpdatedAt, 10) + "|" + n.Title + "|" + n.Body, nil
}

func decodeDraftNote(raw string) (draftNote, error) {
	parts := strings.Split(raw, "|")
	if len(parts) != 4 || parts[0] == "" {
		return draftNote{}, errors.New("corrupt draft")
	}
	ts, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return draftNote{}, err
	}
	return draftNote{
		ID:        parts[0],
		UpdatedAt: ts,
		Title:     parts[2],
		Body:      parts[3],
	}, nil
}

func TestDraftSaveLoadClearAndReactivity(t *testing.T) {
	ctx, st := testContext(t)

	d := NewDraft(ctx, "note:draft", encodeDraftNote, decodeDraftNote)

	if d.HasDraft(rx.Untracked()) {
		t.Fatal("expected HasDraft=false initially")
	}
	if _, ok := d.Load(); ok {
		t.Fatal("expected Load ok=false initially")
	}

	var observed []bool
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		observed = append(observed, d.HasDraft(tr))
	})
	if len(observed) != 1 || observed[0] {
		t.Fatalf("initial effect observed %v, want [false]", observed)
	}

	want := draftNote{ID: "n1", Title: "Hello", Body: "Unsaved edit", UpdatedAt: 100}
	d.Save(want)

	if !d.HasDraft(rx.Untracked()) {
		t.Fatal("expected HasDraft=true after Save")
	}
	if len(observed) != 2 || !observed[1] {
		t.Fatalf("after Save observed %v, want [false true]", observed)
	}
	if raw, ok := st.RawGet(AreaLocal, "note:draft"); !ok || raw == "" {
		t.Fatalf("expected synchronous write to localStorage, got (%q, %v)", raw, ok)
	}

	got, ok := d.Load()
	if !ok || got != want {
		t.Fatalf("Load() = (%+v, %v), want (%+v, true)", got, ok, want)
	}

	// Simulate crash + fresh page mount sharing the same localStorage.
	ctx2, owner2 := rx.NewRootContext(WithStorage(context.Background(), st))
	defer owner2.Dispose()
	d2 := NewDraft(ctx2, "note:draft", encodeDraftNote, decodeDraftNote)
	if !d2.HasDraft(rx.Untracked()) {
		t.Fatal("expected recovered HasDraft=true in fresh runtime")
	}
	got2, ok2 := d2.Load()
	if !ok2 || got2 != want {
		t.Fatalf("fresh runtime Load() = (%+v, %v), want (%+v, true)", got2, ok2, want)
	}

	d.Clear()
	if d.HasDraft(rx.Untracked()) {
		t.Fatal("expected HasDraft=false after Clear")
	}
	if _, ok := d.Load(); ok {
		t.Fatal("expected Load ok=false after Clear")
	}
	if _, exists := st.RawGet(AreaLocal, "note:draft"); exists {
		t.Fatal("expected key removed from localStorage on Clear")
	}
	if len(observed) != 3 || observed[2] {
		t.Fatalf("after Clear observed %v, want [false true false]", observed)
	}
}

func TestDraftReconcileScenarios(t *testing.T) {
	idOf := func(n draftNote) string { return n.ID }
	updatedAt := func(n draftNote) int64 { return n.UpdatedAt }

	t.Run("no draft returns copy of persisted", func(t *testing.T) {
		ctx, _ := testContext(t)
		d := NewDraft(ctx, "draft", encodeDraftNote, decodeDraftNote)
		persisted := []draftNote{
			{ID: "a", Title: "A", UpdatedAt: 10},
			{ID: "b", Title: "B", UpdatedAt: 20},
		}

		merged, rec, ok := d.Reconcile(persisted, idOf, updatedAt)
		if ok {
			t.Fatalf("didRecover=true, want false (rec=%+v)", rec)
		}
		if len(merged) != 2 || merged[0] != persisted[0] || merged[1] != persisted[1] {
			t.Fatalf("merged=%+v, want %+v", merged, persisted)
		}
		// Mutating merged must not mutate persisted.
		merged[0].Title = "mutated"
		if persisted[0].Title != "A" {
			t.Fatal("Reconcile aliased persisted slice")
		}
	})

	t.Run("new draft not in persisted is prepended", func(t *testing.T) {
		ctx, _ := testContext(t)
		d := NewDraft(ctx, "draft", encodeDraftNote, decodeDraftNote)
		unsaved := draftNote{ID: "new-1", Title: "New", Body: "Draft", UpdatedAt: 5}
		d.Save(unsaved)

		persisted := []draftNote{
			{ID: "a", Title: "A", UpdatedAt: 100},
		}

		merged, rec, ok := d.Reconcile(persisted, idOf, updatedAt)
		if !ok || rec != unsaved {
			t.Fatalf("got (rec=%+v, ok=%v), want (%+v, true)", rec, ok, unsaved)
		}
		if len(merged) != 2 || merged[0] != unsaved || merged[1] != persisted[0] {
			t.Fatalf("merged=%+v, want [%+v %+v]", merged, unsaved, persisted[0])
		}
		if !d.HasDraft(rx.Untracked()) {
			t.Fatal("expected draft retained until caller persists recovered item")
		}
	})

	t.Run("newer draft replaces existing record in place", func(t *testing.T) {
		ctx, _ := testContext(t)
		d := NewDraft(ctx, "draft", encodeDraftNote, decodeDraftNote)
		newer := draftNote{ID: "b", Title: "B v2", Body: "newer", UpdatedAt: 250}
		d.Save(newer)

		persisted := []draftNote{
			{ID: "a", Title: "A", UpdatedAt: 100},
			{ID: "b", Title: "B v1", Body: "old", UpdatedAt: 200},
			{ID: "c", Title: "C", UpdatedAt: 300},
		}

		merged, rec, ok := d.Reconcile(persisted, idOf, updatedAt)
		if !ok || rec != newer {
			t.Fatalf("got (rec=%+v, ok=%v), want (%+v, true)", rec, ok, newer)
		}
		if len(merged) != 3 || merged[0] != persisted[0] || merged[1] != newer || merged[2] != persisted[2] {
			t.Fatalf("merged=%+v, want replaced index 1", merged)
		}
		if persisted[1].Title != "B v1" {
			t.Fatal("Reconcile mutated caller persisted slice")
		}
		if !d.HasDraft(rx.Untracked()) {
			t.Fatal("expected newer draft retained after recovery")
		}
	})

	t.Run("stale older draft is cleared and ignored", func(t *testing.T) {
		ctx, st := testContext(t)
		d := NewDraft(ctx, "draft", encodeDraftNote, decodeDraftNote)
		d.Save(draftNote{ID: "b", Title: "Stale", UpdatedAt: 150})

		persisted := []draftNote{
			{ID: "b", Title: "Persisted", UpdatedAt: 200},
		}

		merged, _, ok := d.Reconcile(persisted, idOf, updatedAt)
		if ok {
			t.Fatal("expected didRecover=false for stale draft")
		}
		if len(merged) != 1 || merged[0] != persisted[0] {
			t.Fatalf("merged=%+v, want %+v", merged, persisted)
		}
		if d.HasDraft(rx.Untracked()) {
			t.Fatal("expected stale draft to be cleared")
		}
		if _, exists := st.RawGet(AreaLocal, "draft"); exists {
			t.Fatal("expected stale draft key removed from localStorage")
		}
	})

	t.Run("equal timestamp draft is treated as already persisted and cleared", func(t *testing.T) {
		ctx, st := testContext(t)
		d := NewDraft(ctx, "draft", encodeDraftNote, decodeDraftNote)
		d.Save(draftNote{ID: "b", Title: "Same", UpdatedAt: 200})

		persisted := []draftNote{
			{ID: "b", Title: "Same", UpdatedAt: 200},
		}

		merged, _, ok := d.Reconcile(persisted, idOf, updatedAt)
		if ok {
			t.Fatal("expected didRecover=false for equal timestamp draft")
		}
		if len(merged) != 1 || merged[0] != persisted[0] {
			t.Fatalf("merged=%+v, want %+v", merged, persisted)
		}
		if _, exists := st.RawGet(AreaLocal, "draft"); exists {
			t.Fatal("expected equal-timestamp draft removed from localStorage")
		}
	})

	t.Run("corrupt draft is cleared on Reconcile", func(t *testing.T) {
		ctx, st := testContext(t)
		st.RawSet(AreaLocal, "draft", "not-a-valid-draft")
		d := NewDraft(ctx, "draft", encodeDraftNote, decodeDraftNote)

		if d.HasDraft(rx.Untracked()) {
			t.Fatal("expected HasDraft=false for corrupt draft")
		}
		if _, ok := d.Load(); ok {
			t.Fatal("expected Load ok=false for corrupt draft")
		}

		persisted := []draftNote{{ID: "a", Title: "A", UpdatedAt: 10}}
		merged, _, ok := d.Reconcile(persisted, idOf, updatedAt)
		if ok {
			t.Fatal("expected didRecover=false for corrupt draft")
		}
		if len(merged) != 1 || merged[0] != persisted[0] {
			t.Fatalf("merged=%+v, want %+v", merged, persisted)
		}
		if _, exists := st.RawGet(AreaLocal, "draft"); exists {
			t.Fatal("expected corrupt draft key removed from localStorage")
		}
	})

	t.Run("nil updatedAt recovers draft for existing record", func(t *testing.T) {
		ctx, _ := testContext(t)
		d := NewDraft(ctx, "draft", encodeDraftNote, decodeDraftNote)
		unsaved := draftNote{ID: "b", Title: "Unsaved Edit", Body: "local", UpdatedAt: 0}
		d.Save(unsaved)

		persisted := []draftNote{
			{ID: "a", Title: "A", UpdatedAt: 100},
			{ID: "b", Title: "Persisted B", Body: "old", UpdatedAt: 200},
		}

		merged, rec, ok := d.Reconcile(persisted, idOf, nil)
		if !ok || rec != unsaved {
			t.Fatalf("got (rec=%+v, ok=%v), want (%+v, true)", rec, ok, unsaved)
		}
		if len(merged) != 2 || merged[1] != unsaved {
			t.Fatalf("merged=%+v, want index 1 replaced with %+v", merged, unsaved)
		}
		if !d.HasDraft(rx.Untracked()) {
			t.Fatal("expected draft retained when updatedAt is nil")
		}
	})

	t.Run("empty persisted with valid draft prepends", func(t *testing.T) {
		ctx, _ := testContext(t)
		d := NewDraft(ctx, "draft", encodeDraftNote, decodeDraftNote)
		unsaved := draftNote{ID: "first", Title: "First", UpdatedAt: 1}
		d.Save(unsaved)

		merged, rec, ok := d.Reconcile(nil, idOf, updatedAt)
		if !ok || rec != unsaved || len(merged) != 1 || merged[0] != unsaved {
			t.Fatalf("got (merged=%+v, rec=%+v, ok=%v), want ([%+v], %+v, true)", merged, rec, ok, unsaved, unsaved)
		}
	})
}

func TestDraftErrorsCrossTabAndBuiltInDefault(t *testing.T) {
	ctx, st := testContext(t)
	d := NewDraft(ctx, "err-draft", encodeDraftNote, decodeDraftNote)

	valid := draftNote{ID: "n1", Title: "Good", Body: "ok", UpdatedAt: 10}
	d.Save(valid)

	// Encode error preserves existing draft and surfaces error via Err().
	d.Save(draftNote{ID: "", Title: "Invalid"})
	if err := d.Err(rx.Untracked()); err == nil {
		t.Fatal("expected encode error from Err()")
	}
	if got, ok := d.Load(); !ok || got != valid {
		t.Fatalf("existing draft should be preserved on encode error, got (%+v, %v)", got, ok)
	}

	// Storage error surfaces via Err().
	st.SetError(AreaLocal, ErrQuotaExceeded)
	d.Save(draftNote{ID: "n2", Title: "Quota", UpdatedAt: 20})
	if err := d.Err(rx.Untracked()); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("Err() = %v, want ErrQuotaExceeded", err)
	}
	st.SetError(AreaLocal, nil)

	// Cross-tab storage event updates HasDraft reactively.
	encoded, _ := encodeDraftNote(draftNote{ID: "remote", Title: "Remote", Body: "tab", UpdatedAt: 99})
	st.SimulateStorageEvent(AreaLocal, "err-draft", encoded, true)
	if got, ok := d.Load(); !ok || got.ID != "remote" {
		t.Fatalf("after SimulateStorageEvent Load() = (%+v, %v), want ID=remote", got, ok)
	}
	st.SimulateStorageEvent(AreaLocal, "err-draft", "", false)
	if d.HasDraft(rx.Untracked()) {
		t.Fatal("expected HasDraft=false after remote removal")
	}

	// Built-in default codec fallback when encode/decode are nil.
	strDraft := NewDraft[string](ctx, "str-draft", nil, nil)
	strDraft.Save("hello")
	if got, ok := strDraft.Load(); !ok || got != "hello" {
		t.Fatalf("string draft Load() = (%q, %v), want (%q, true)", got, ok, "hello")
	}

	// Nil receiver safety.
	var nilDraft *Draft[draftNote]
	nilDraft.Save(valid)
	nilDraft.Clear()
	if _, ok := nilDraft.Load(); ok {
		t.Fatal("nil Draft Load should return false")
	}
	if nilDraft.HasDraft(rx.Untracked()) {
		t.Fatal("nil Draft HasDraft should return false")
	}
	if nilDraft.Err(rx.Untracked()) != nil {
		t.Fatal("nil Draft Err should return nil")
	}
	if merged, _, ok := nilDraft.Reconcile([]draftNote{valid}, func(n draftNote) string { return n.ID }, nil); ok || len(merged) != 1 {
		t.Fatalf("nil Draft Reconcile got (%+v, %v)", merged, ok)
	}
}

func TestCookieValidationRejectsAttributeInjection(t *testing.T) {
	badNames := []string{"", "a;b", "a=b", "a\rb", "a\nb"}
	for _, name := range badNames {
		if _, err := buildCookieString(name, "ok", CookieOptions{}); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("buildCookieString(%q, \"ok\") err = %v, want ErrInvalidKey", name, err)
		}
	}

	badValues := []string{"v; Path=/admin", "v\r\nSet-Cookie: evil=1", "v\nfoo", "v\rfoo"}
	for _, val := range badValues {
		if _, err := buildCookieString("session", val, CookieOptions{}); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("buildCookieString(\"session\", %q) err = %v, want ErrInvalidValue", val, err)
		}
	}

	if _, err := buildCookieString("session", "ok", CookieOptions{Path: "/; Secure"}); !errors.Is(err, ErrInvalidValue) {
		t.Fatalf("injected Path err = %v, want ErrInvalidValue", err)
	}
	if _, err := buildCookieString("session", "ok", CookieOptions{Domain: "a.com\r\nb"}); !errors.Is(err, ErrInvalidValue) {
		t.Fatalf("injected Domain err = %v, want ErrInvalidValue", err)
	}

	got, err := buildCookieString("session", "abc123", CookieOptions{Path: "/", Secure: true})
	if err != nil || !strings.Contains(got, "session=abc123; Path=/; Secure") {
		t.Fatalf("valid buildCookieString = (%q, %v)", got, err)
	}
}

func TestKeyRegistryNotifyRemoteClear(t *testing.T) {
	ctx, _ := testContext(t)
	loc1 := LocalSignal(ctx, "k1", "def1")
	loc2 := LocalSignal(ctx, "k2", "def2")
	sess := SessionSignal(ctx, "k1", "sdef")

	loc1.Set("v1")
	loc2.Set("v2")
	sess.Set("sv1")

	reg := registryForContext(ctx, nil)
	if reg == nil {
		t.Fatal("expected non-nil runtime registry")
	}
	reg.notifyRemoteClear(AreaLocal)

	if got := loc1.Peek(); got != "def1" {
		t.Fatalf("loc1 after AreaLocal clear = %q, want def1", got)
	}
	if got := loc2.Peek(); got != "def2" {
		t.Fatalf("loc2 after AreaLocal clear = %q, want def2", got)
	}
	if got := sess.Peek(); got != "sv1" {
		t.Fatalf("sess after AreaLocal clear = %q, want sv1 (untouched)", got)
	}
}
