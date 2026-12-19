//go:build !js || !wasm

package enterprisegrid

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestSSR1kGrid(t *testing.T) {
	a := NewApp()
	req := httptest.NewRequest(http.MethodGet, "/", nil)

	res, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString failed: %v", err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("Status got %d, want %d", res.Status, http.StatusOK)
	}
	if count := strings.Count(res.HTML, `data-row-id="`); count != DefaultRowCount {
		t.Fatalf("rendered row count got %d, want %d", count, DefaultRowCount)
	}
	if !strings.Contains(res.HTML, `data-row-id="1"`) {
		t.Errorf("expected first row data-row-id=\"1\" in SSR HTML")
	}
	if !strings.Contains(res.HTML, `data-row-id="1000"`) {
		t.Errorf("expected last row data-row-id=\"1000\" in SSR HTML")
	}
	if !strings.Contains(res.HTML, `id="modal-root" data-fw-portal-slot="modal-root"`) {
		t.Errorf("expected modal-root PortalSlot in SSR HTML")
	}
	if !strings.Contains(res.HTML, "NOMINAL") {
		t.Errorf("expected healthy telemetry widget in SSR HTML")
	}
}

func TestErrorBoundaryContainmentAndReset(t *testing.T) {
	var model *GridModel
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		model = NewGridModel(ctx)
		return View(ctx, model)
	})

	if !dom.ByTestID("widget-healthy").Exists() {
		t.Fatalf("expected healthy widget on initial mount")
	}
	if got := dom.ByTestID("visible-count").Text(); got != "1000" {
		t.Fatalf("visible-count got %q, want %q", got, "1000")
	}

	// Inject panic into isolated telemetry widget.
	dom.ByTestID("btn-panic").Click()

	if !dom.ByTestID("widget-error").Exists() {
		t.Fatalf("expected ErrorBoundary fallback widget-error after panic")
	}
	if errText := dom.ByTestID("widget-error").Text(); !strings.Contains(errText, "telemetry feed corrupted") {
		t.Fatalf("widget-error text %q missing panic reason", errText)
	}

	// Sibling 1,000-row grid must remain completely functional.
	if !dom.ByTestID("grid-container").Exists() {
		t.Fatalf("sibling grid-container disappeared after widget panic")
	}
	if got := dom.ByTestID("visible-count").Text(); got != "1000" {
		t.Fatalf("sibling visible-count got %q, want %q", got, "1000")
	}
	dom.ByTestID("btn-tick").Click()
	if got := dom.ByTestID("tick-count").Text(); got != "1" {
		t.Fatalf("sibling tick-count got %q, want %q", got, "1")
	}

	// Reset the ErrorBoundary and verify widget recovery.
	dom.ByTestID("btn-reset-widget").Click()
	if dom.ByTestID("widget-error").Exists() {
		t.Fatalf("expected widget-error to clear after reset()")
	}
	if !dom.ByTestID("widget-healthy").Exists() {
		t.Fatalf("expected widget-healthy to restore after reset()")
	}
	_ = model
}

func TestO1CellUpdateAndRowSelect(t *testing.T) {
	t.Run("keyed_list_o1_cell_update", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		m := NewGridModel(ctx)
		var row1Runs, row42Runs, row999Runs, orderRuns int
		var lastPrice float64
		var lastSize int

		rx.WatchSync(ctx, func(tr *rx.Track) {
			row1Runs++
			_, _ = m.Rows.Get(tr, 1)
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			row42Runs++
			if r, ok := m.Rows.Get(tr, 42); ok {
				lastPrice = r.Price
				lastSize = r.Size
			}
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			row999Runs++
			_, _ = m.Rows.Get(tr, 999)
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			orderRuns++
			_ = m.Rows.OrderVersion(tr)
		})

		if ok := m.UpdateCell(42, 777.50, 888); !ok {
			t.Fatalf("UpdateCell(42) returned false")
		}
		if lastPrice != 777.50 || lastSize != 888 {
			t.Fatalf("row 42 got (%.2f, %d), want (777.50, 888)", lastPrice, lastSize)
		}
		if row1Runs != 1 || row999Runs != 1 {
			t.Fatalf("unrelated rows notified: row1=%d row999=%d, want 1 each", row1Runs, row999Runs)
		}
		if row42Runs != 2 {
			t.Fatalf("target row42Runs got %d, want 2", row42Runs)
		}
		if orderRuns != 1 {
			t.Fatalf("orderRuns got %d, want 1 (O(1) cell update must not trigger structural order)", orderRuns)
		}
	})

	t.Run("selector_o1_row_select", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		m := NewGridModel(ctx)
		var sel1Runs, sel42Runs, sel999Runs int
		var sel42, sel999 bool

		rx.WatchSync(ctx, func(tr *rx.Track) {
			sel1Runs++
			_ = m.IsSelected.IsSelected(tr, 1)
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			sel42Runs++
			sel42 = m.IsSelected.IsSelected(tr, 42)
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			sel999Runs++
			sel999 = m.IsSelected.IsSelected(tr, 999)
		})

		m.SelectRow(42)
		if !sel42 || sel999 {
			t.Fatalf("after SelectRow(42): sel42=%v sel999=%v, want true/false", sel42, sel999)
		}
		m.SelectRow(999)
		if sel42 || !sel999 {
			t.Fatalf("after SelectRow(999): sel42=%v sel999=%v, want false/true", sel42, sel999)
		}
		if sel1Runs != 1 {
			t.Fatalf("unselected row 1 ran %d times, want 1 (O(1) fanout)", sel1Runs)
		}
		if sel42Runs != 3 {
			t.Fatalf("row 42 ran %d times, want 3 (init -> select -> deselect)", sel42Runs)
		}
		if sel999Runs != 2 {
			t.Fatalf("row 999 ran %d times, want 2 (init -> select)", sel999Runs)
		}
	})

	t.Run("for_lis_swap_and_filter", func(t *testing.T) {
		a := NewApp()
		env := testkit.New(t, testkit.WithApp(a))
		dom := env.HydrateSSR("/")

		dom.ByTestID("btn-swap").Click()
		if got := dom.ByTestID("visible-count").Text(); got != "1000" {
			t.Fatalf("after swap visible-count got %q, want %q", got, "1000")
		}
		rows := dom.QueryAll("tr")
		// rows[0] is thead tr, rows[1] is first tbody tr.
		if len(rows) < 2 {
			t.Fatalf("expected at least 2 tr elements, got %d", len(rows))
		}
		if id, ok := rows[1].Attr("data-row-id"); !ok || id != "1000" {
			t.Fatalf("first tbody row data-row-id got %q (%v), want %q", id, ok, "1000")
		}

		dom.ByTestID("btn-filter-bid").Click()
		if got := dom.ByTestID("visible-count").Text(); got != "500" {
			t.Fatalf("after BID filter visible-count got %q, want %q", got, "500")
		}
		if got := dom.ByTestID("active-filter").Text(); got != "BID" {
			t.Fatalf("active-filter got %q, want %q", got, "BID")
		}

		dom.ByTestID("btn-filter-all").Click()
		if got := dom.ByTestID("visible-count").Text(); got != "1000" {
			t.Fatalf("after ALL filter visible-count got %q, want %q", got, "1000")
		}
	})
}

func BenchmarkGrid1kTick(b *testing.B) {
	b.ReportAllocs()
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := NewGridModel(ctx)
	for i := 1; i <= DefaultRowCount; i++ {
		id := i
		rx.WatchSync(ctx, func(tr *rx.Track) {
			if r, ok := m.Rows.Get(tr, id); ok {
				_ = r.Price
				_ = r.Size
				_ = r.LatencyUs
			}
		})
	}

	b.ResetTimer()
	for b.Loop() {
		m.TickBatch(50)
	}
}

func BenchmarkGrid1kSSR(b *testing.B) {
	b.ReportAllocs()
	a := NewApp()
	ctx := context.Background()
	req := httptest.NewRequest(http.MethodGet, "/", nil)

	b.ResetTimer()
	for b.Loop() {
		res, err := a.RenderToString(ctx, req)
		if err != nil {
			b.Fatalf("RenderToString failed: %v", err)
		}
		if res.Status != http.StatusOK {
			b.Fatalf("Status got %d, want %d", res.Status, http.StatusOK)
		}
	}
}
