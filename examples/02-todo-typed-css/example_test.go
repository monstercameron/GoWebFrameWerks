//go:build !js || !wasm

package todo_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	todo "github.com/monstercameron/GoWebFrameWerks/examples/02-todo-typed-css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestTodoStoreAndDOMReactivity(t *testing.T) {
	env := testkit.New(t)
	var store *todo.TodoStore

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		store = todo.NewTodoStore(ctx)
		return todo.TodoView(ctx, store)
	})

	// Initial state: 2 seeded items (1 completed, 1 remaining -> 50% progress).
	if got, want := dom.ByTestID("remaining-count").Text(), "1 item left"; got != want {
		t.Fatalf("initial remaining got %q, want %q", got, want)
	}
	if got, want := dom.ByTestID("total-count").Text(), "2 total"; got != want {
		t.Fatalf("initial total got %q, want %q", got, want)
	}
	if got, ok := dom.ByTestID("progress-fill").Attr("aria-valuenow"); !ok || got != "50" {
		t.Fatalf("initial progress aria-valuenow got (%q, %v), want (\"50\", true)", got, ok)
	}
	if got := len(dom.QueryAll("li")); got != 2 {
		t.Fatalf("initial visible rows got %d, want 2", got)
	}

	// Add a new todo via BindValue + OnSubmit.
	input := dom.ByLabel("New todo")
	input.Input("Verify Wasm bundle")
	dom.ByTestID("todo-form").Submit()

	if got, want := dom.ByTestID("remaining-count").Text(), "2 items left"; got != want {
		t.Fatalf("after add remaining got %q, want %q", got, want)
	}
	if got, want := dom.ByTestID("total-count").Text(), "3 total"; got != want {
		t.Fatalf("after add total got %q, want %q", got, want)
	}
	if got, ok := dom.ByTestID("progress-fill").Attr("aria-valuenow"); !ok || got != "33" {
		t.Fatalf("after add progress aria-valuenow got (%q, %v), want (\"33\", true)", got, ok)
	}
	if got := len(dom.QueryAll("li")); got != 3 {
		t.Fatalf("after add visible rows got %d, want 3", got)
	}
	if got := input.Value(); got != "" {
		t.Fatalf("input value after submit got %q, want empty", got)
	}

	// Toggle item 2 via BindChecked checkbox.
	row2 := dom.ByTestID("todo-item-2")
	if !row2.Exists() {
		t.Fatal("expected todo-item-2 to exist")
	}
	dom.ByLabel("Build reactive Todo").Check(true)
	if got, want := dom.ByTestID("remaining-count").Text(), "1 item left"; got != want {
		t.Fatalf("after toggle remaining got %q, want %q", got, want)
	}
	if got, ok := dom.ByTestID("progress-fill").Attr("aria-valuenow"); !ok || got != "66" {
		t.Fatalf("after toggle progress aria-valuenow got (%q, %v), want (\"66\", true)", got, ok)
	}

	// Filter tabs via rx.Selector + css.When.
	allTab := dom.ByTestID("filter-all")
	activeTab := dom.ByTestID("filter-active")
	completedTab := dom.ByTestID("filter-completed")

	activeTab.Click()
	if got, _ := activeTab.Attr("aria-selected"); got != "true" {
		t.Fatalf("active tab aria-selected got %q, want \"true\"", got)
	}
	if got, _ := allTab.Attr("aria-selected"); got != "false" {
		t.Fatalf("all tab aria-selected got %q, want \"false\"", got)
	}
	if got := len(dom.QueryAll("li")); got != 1 {
		t.Fatalf("active filter visible rows got %d, want 1", got)
	}

	completedTab.Click()
	if got := len(dom.QueryAll("li")); got != 2 {
		t.Fatalf("completed filter visible rows got %d, want 2", got)
	}

	allTab.Click()
	if got := len(dom.QueryAll("li")); got != 3 {
		t.Fatalf("all filter visible rows got %d, want 3", got)
	}

	// Delete item 1.
	dom.ByTestID("delete-1").Click()
	if got := len(dom.QueryAll("li")); got != 2 {
		t.Fatalf("after delete visible rows got %d, want 2", got)
	}
	if got, want := dom.ByTestID("total-count").Text(), "2 total"; got != want {
		t.Fatalf("after delete total got %q, want %q", got, want)
	}
	if got, ok := dom.ByTestID("progress-fill").Attr("aria-valuenow"); !ok || got != "50" {
		t.Fatalf("after delete progress aria-valuenow got (%q, %v), want (\"50\", true)", got, ok)
	}

	_ = store
	env.AssertNoLeaks()
}

func TestSSRAndLayeredCSS(t *testing.T) {
	a := todo.NewApp()
	env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/"))

	ssr := env.RenderSSR("/")
	if ssr.Status != http.StatusOK {
		t.Fatalf("ssr.Status got %d, want %d", ssr.Status, http.StatusOK)
	}
	if !strings.Contains(ssr.HTML, "Learn typed css.Style") {
		t.Fatalf("ssr.HTML missing seeded todo item")
	}
	if !strings.Contains(ssr.HTML, "--todo-progress:50%") {
		t.Fatalf("ssr.HTML missing --todo-progress:50%% binding, got:\n%s", ssr.HTML)
	}
	if !strings.Contains(ssr.CSS, css.LayerPrelude) {
		t.Fatalf("ssr.CSS missing @layer prelude %q", css.LayerPrelude)
	}
	for _, wantLayer := range []string{
		"@layer fw-reset{",
		"@layer fw-base{",
		"@layer fw-base-state{",
		"@layer fw-when",
	} {
		if !strings.Contains(ssr.CSS, wantLayer) {
			t.Fatalf("ssr.CSS missing %q", wantLayer)
		}
	}

	// Verify full SSR -> client hydration round-trip with zero leaks.
	dom := env.HydrateSSR("/")
	if got, want := dom.ByTestID("remaining-count").Text(), "1 item left"; got != want {
		t.Fatalf("hydrated remaining got %q, want %q", got, want)
	}
	env.AssertNoLeaks()
}

func BenchmarkTodoToggle(b *testing.B) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	rt := owner.Runtime()

	store := todo.NewTodoStore(ctx)
	for i := 3; i <= 100; i++ {
		store.Add("Task item")
	}
	// Subscribe a reactive reader to RemainingCount and ProgressPct so toggle
	// exercises the full reactive propagation path.
	rx.WatchSync(ctx, func(t *rx.Track) {
		_ = store.RemainingCount.Get(t)
		_ = store.ProgressPct.Get(t)
	})
	rt.Flush()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		store.Toggle(2)
		rt.Flush()
	}
}
