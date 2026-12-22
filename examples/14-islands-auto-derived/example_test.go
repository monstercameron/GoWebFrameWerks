//go:build !js || !wasm

package catalog

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func waitForPendingSettled(t *testing.T, ctx context.Context, pending rx.Getter[bool], trigger func()) {
	t.Helper()
	var sawPending atomic.Bool
	settled := make(chan struct{}, 1)

	childOwner, ok := rx.OwnerFromContext(ctx)
	if !ok || childOwner == nil {
		t.Fatal("waitForPendingSettled requires an rx.Owner in ctx")
	}
	watchOwner := childOwner.NewChild()
	defer watchOwner.Dispose()
	watchCtx := rx.WithOwner(ctx, watchOwner)

	rx.WatchSync(watchCtx, func(tr *rx.Track) {
		if pending(tr) {
			sawPending.Store(true)
			return
		}
		if sawPending.Load() {
			select {
			case settled <- struct{}{}:
			default:
			}
		}
	})

	trigger()
	// Check sawPending as well as pending.Peek() because time.AfterFunc(0) can
	// complete on another goroutine before this line executes.
	if !sawPending.Load() && !pending(rx.Untracked()) {
		t.Fatal("rx.IsPending(ctx) never transitioned to true after rx.Transition")
	}

	select {
	case <-settled:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for rx.Transition to settle")
	}
}

// assertDerivedMatchesRef waits until gotList holds want, in order. On native
// builds a transition finishes on its own goroutine, so an update started just
// before the call can still be running.
func assertDerivedMatchesRef(t *testing.T, gotList *rx.KeyedList[int, Product], want []Product) {
	t.Helper()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for {
		problem := derivedMismatch(gotList.PeekAll(), want)
		if problem == "" {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal(problem)
		}
	}
}

// derivedMismatch describes the first difference between got and want, or
// returns "" when they are equal.
func derivedMismatch(got, want []Product) string {
	if len(got) != len(want) {
		return fmt.Sprintf("derived list len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			return fmt.Sprintf("derived[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	return ""
}

func TestDerivedListFilterSortMatchesReference(t *testing.T) {
	items := GenerateProducts(ProductCount)
	if got := len(items); got != ProductCount {
		t.Fatalf("GenerateProducts len = %d, want %d", got, ProductCount)
	}

	cases := []struct {
		name   string
		query  string
		sortBy SortOption
	}{
		{name: "all_name_asc", query: "", sortBy: SortNameAsc},
		{name: "all_price_asc", query: "", sortBy: SortPriceAsc},
		{name: "all_price_desc", query: "", sortBy: SortPriceDesc},
		{name: "all_rating_desc", query: "", sortBy: SortRatingDesc},
		{name: "category_filter_price_asc", query: "  audio ", sortBy: SortPriceAsc},
		{name: "sku_prefix_rating_desc", query: "FW-01", sortBy: SortRatingDesc},
		{name: "name_token_price_desc", query: "mechanical", sortBy: SortPriceDesc},
		{name: "no_matches", query: "zzz-nonexistent-sku", sortBy: SortNameAsc},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := testkit.New(t)
			state := NewCatalogState(env.Ctx(), items)

			// Initial unfiltered NameAsc state must match reference.
			assertDerivedMatchesRef(t, state.Derived, ReferenceFilterSort(items, "", SortNameAsc))

			waitForPendingSettled(t, env.Ctx(), state.Pending, func() {
				state.SetSort(env.Ctx(), tc.sortBy)
				state.SetQuery(env.Ctx(), tc.query)
			})
			env.Flush()

			if got := state.InputQuery.Peek(); got != tc.query {
				t.Fatalf("InputQuery = %q, want %q", got, tc.query)
			}
			want := ReferenceFilterSort(items, tc.query, tc.sortBy)
			assertDerivedMatchesRef(t, state.Derived, want)
			env.AssertNoLeaks()
		})
	}
}

func TestDerivedListReactsToSourceMutation(t *testing.T) {
	env := testkit.New(t)
	items := GenerateProducts(ProductCount)
	state := NewCatalogState(env.Ctx(), items)

	waitForPendingSettled(t, env.Ctx(), state.Pending, func() {
		state.SetSort(env.Ctx(), SortPriceAsc)
		state.SetQuery(env.Ctx(), "keyboards")
	})
	env.Flush()

	added := Product{
		ID:         ProductCount + 1,
		SKU:        "FW-9999",
		Name:       "Ultra Keyboard Prototype",
		Category:   "Keyboards",
		PriceCents: 100, // Cheapest keyboard in catalogue.
		Rating:     50,
	}
	state.Source.Append(added)
	env.Flush()

	all := append(append([]Product(nil), items...), added)
	want := ReferenceFilterSort(all, "keyboards", SortPriceAsc)
	assertDerivedMatchesRef(t, state.Derived, want)
	if first := state.Derived.PeekAll()[0]; first.ID != added.ID {
		t.Fatalf("first sorted item ID = %d, want %d", first.ID, added.ID)
	}
	env.AssertNoLeaks()
}

func TestSSRStaticAndAutoMarkers(t *testing.T) {
	env := testkit.New(t, testkit.WithApp(NewApp()))
	res := env.RenderSSR("/")
	if res.Status != http.StatusOK {
		t.Fatalf("SSR status = %d, want %d", res.Status, http.StatusOK)
	}
	if res.Title != "Product Catalogue — Islands & Auto Mode" {
		t.Fatalf("SSR title = %q, want %q", res.Title, "Product Catalogue — Islands & Auto Mode")
	}

	for _, want := range []string{
		`data-fw-mode="auto"`,
		`data-fw-component="catalogue"`,
		`data-fw-static="1"`,
		`data-fw-island="cart-counter"`,
		`data-fw-island-trigger="load"`,
		`data-fw-island-props="initial=0"`,
		`2000 items`,
	} {
		if !strings.Contains(res.HTML, want) {
			t.Errorf("SSR HTML missing %q", want)
		}
	}

	headerIdx := strings.Index(res.HTML, "<header")
	headerEnd := strings.Index(res.HTML, "</header>")
	if headerIdx < 0 || headerEnd <= headerIdx {
		t.Fatalf("SSR HTML missing <header> element")
	}
	if !strings.Contains(res.HTML[headerIdx:headerEnd], `data-fw-static="1"`) {
		t.Errorf("static <header> missing data-fw-static=\"1\": %s", res.HTML[headerIdx:headerEnd])
	}

	footerIdx := strings.Index(res.HTML, "<footer")
	footerEnd := strings.Index(res.HTML, "</footer>")
	if footerIdx < 0 || footerEnd <= footerIdx {
		t.Fatalf("SSR HTML missing <footer> element")
	}
	if !strings.Contains(res.HTML[footerIdx:footerEnd], `data-fw-static="1"`) {
		t.Errorf("static <footer> missing data-fw-static=\"1\": %s", res.HTML[footerIdx:footerEnd])
	}

	// Verify Auto-mode container does not carry data-fw-static on itself.
	modeIdx := strings.Index(res.HTML, `data-fw-mode="auto"`)
	if modeIdx < 0 {
		t.Fatal("missing Auto-mode wrapper")
	}
	tagEnd := strings.IndexByte(res.HTML[modeIdx:], '>')
	if tagEnd < 0 {
		t.Fatal("malformed Auto-mode opening tag")
	}
	if strings.Contains(res.HTML[modeIdx:modeIdx+tagEnd], `data-fw-static`) {
		t.Errorf("Auto-mode wrapper unexpectedly carries data-fw-static: %s", res.HTML[modeIdx:modeIdx+tagEnd])
	}

	// Verify virtual.List actually windowed the 2,000 rows instead of rendering all 2,000 in SSR.
	renderedRows := strings.Count(res.HTML, `data-testid="product-row-`)
	if renderedRows == 0 || renderedRows >= 100 {
		t.Fatalf("virtual.List SSR rendered row count = %d, want windowed count in (0, 100)", renderedRows)
	}

	env.AssertNoLeaks()
}

func TestIslandDiscoveryRegistryAndMount(t *testing.T) {
	env := testkit.New(t, testkit.WithApp(NewApp()))
	res := env.RenderSSR("/")

	discovered := app.DiscoverIslands(res.HTML)
	if len(discovered) != 1 {
		t.Fatalf("DiscoverIslands len = %d, want 1: %+v", len(discovered), discovered)
	}
	if discovered[0].Name != CartIslandName || discovered[0].Trigger != app.IslandLoad || discovered[0].Props != "initial=0" {
		t.Fatalf("discovered island = %+v, want {Name:%s Trigger:%s Props:initial=0}", discovered[0], CartIslandName, app.IslandLoad)
	}

	reg := NewRegistry()
	if !reg.Has(discovered[0].Name) {
		t.Fatalf("island registry missing %q", discovered[0].Name)
	}
	mountFn, ok := reg.Lookup(discovered[0].Name)
	if !ok || mountFn == nil {
		t.Fatalf("Lookup(%q) failed", discovered[0].Name)
	}

	// Mount the registered island function with parsed props via testkit.
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return mountFn(ctx, "initial=2")
	})
	if got := dom.ByTestID("cart-count").Text(); got != "2" {
		t.Fatalf("initial cart-count = %q, want %q", got, "2")
	}

	dom.ByTestID("cart-add").Click()
	if got := dom.ByTestID("cart-count").Text(); got != "3" {
		t.Fatalf("cart-count after + = %q, want %q", got, "3")
	}

	dom.ByTestID("cart-dec").Click()
	dom.ByTestID("cart-dec").Click()
	if got := dom.ByTestID("cart-count").Text(); got != "1" {
		t.Fatalf("cart-count after two - = %q, want %q", got, "1")
	}

	dom.ByTestID("cart-reset").Click()
	if got := dom.ByTestID("cart-count").Text(); got != "0" {
		t.Fatalf("cart-count after Reset = %q, want %q", got, "0")
	}

	// Decrement floors at zero.
	dom.ByTestID("cart-dec").Click()
	if got := dom.ByTestID("cart-count").Text(); got != "0" {
		t.Fatalf("cart-count floor = %q, want %q", got, "0")
	}

	// Native MountIslands binds cleanly to a child owner and returns an idempotent dispose.
	dispose := app.MountIslands(env.Ctx(), reg)
	if dispose == nil {
		t.Fatal("app.MountIslands returned nil dispose")
	}
	dispose()
	dispose()

	env.AssertNoLeaks()
}

func TestHydrateSSREndToEndAndNoLeaks(t *testing.T) {
	env := testkit.New(t, testkit.WithApp(NewApp()))
	dom := env.HydrateSSR("/")

	if got := dom.ByTestID("catalog-count").Text(); got != "2000 items" {
		t.Fatalf("initial catalog-count = %q, want %q", got, "2000 items")
	}

	// Drive search input through the hydrated UI and wait for the transition to commit.
	waitForPendingSettled(t, env.Ctx(), rx.TransitionPending(env.Ctx()), func() {
		dom.ByTestID("catalog-search").Input("Lighting")
	})
	env.Flush()

	want := ReferenceFilterSort(GenerateProducts(ProductCount), "Lighting", SortNameAsc)
	wantCount := "250 items"
	if len(want) != 250 {
		t.Fatalf("expected 250 Lighting items from generator, got %d", len(want))
	}
	if got := dom.ByTestID("catalog-count").Text(); got != wantCount {
		t.Fatalf("catalog-count after search = %q, want %q", got, wantCount)
	}

	env.AssertNoLeaks()
}
