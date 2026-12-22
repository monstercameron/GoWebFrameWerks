package devserver

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// TestMatrixTextAndComponentsInABrowser runs fw_matrix on a Wasm app whose Arabic
// text lacks "bye". The untranslated key must appear in the ar-EG cell only, the
// component crop must exist in every cell, and a component the page lacks must
// be a components finding in every cell.
func TestMatrixTextAndComponentsInABrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Wasm app and drives a browser")
	}
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss, _ := startFwdevFixture(t, "matrix_app")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	run := func(components []any) mcpserver.MatrixResult {
		t.Helper()
		req, err := mcpserver.ParseMatrixRequest(map[string]any{
			"axes":       map[string]any{"locale": []any{"en-US", "ar-EG"}},
			"checks":     []any{"text"},
			"components": components,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := ss.srv.Hub().Matrix(ctx, req)
		if err != nil {
			t.Fatalf("Matrix: %v", err)
		}
		if res.Total != 2 || res.Errors != 0 || res.Skipped != 0 {
			t.Fatalf("got %+v, want two cells that all ran", res)
		}
		return res
	}

	res := run([]any{"Notice"})
	for _, cell := range res.Cells {
		arabic := string(cell.Env["locale"]) == `"ar-EG"`
		var got []string
		for _, f := range cell.Findings {
			if f.Check != "text" {
				t.Errorf("cell %s: finding %+v, want only text findings", cell.ID, f)
			}
			got = append(got, f.Message)
		}
		var want []string
		if arabic {
			want = []string{"untranslated i18n key bye in locale ar-EG"}
		}
		if len(got) != len(want) || (len(want) == 1 && got[0] != want[0]) {
			t.Errorf("cell %s (%s): got findings %q, want %q", cell.ID, cell.Env["locale"], got, want)
		}
		file, ok := cell.Components["Notice"]
		if !ok {
			t.Fatalf("cell %s: no crop of Notice in %+v", cell.ID, cell)
		}
		if info, err := os.Stat(filepath.Join(res.Dir, file)); err != nil || info.Size() == 0 {
			t.Errorf("cell %s crop %q: %v", cell.ID, file, err)
		}
	}

	missing := run([]any{"Nope"})
	for _, cell := range missing.Cells {
		found := false
		for _, f := range cell.Findings {
			found = found || (f.Check == "components" && f.Message == "component Nope has no layout box on this page")
		}
		if !found {
			t.Errorf("cell %s: got findings %+v, want a components finding for Nope", cell.ID, cell.Findings)
		}
		if len(cell.Components) != 0 {
			t.Errorf("cell %s: got crops %v, want none", cell.ID, cell.Components)
		}
	}
}

// TestMatrixLayoutShiftFindsTheShiftInItsCellOnly runs the layoutShift check on
// the app that moves its content 500ms after load in the Arabic locale. The
// finding must appear in the ar-EG cell and in no other.
func TestMatrixLayoutShiftFindsTheShiftInItsCellOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Wasm app and drives a browser")
	}
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss, _ := startFwdevFixture(t, "matrix_app")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	req, err := mcpserver.ParseMatrixRequest(map[string]any{
		"axes":   map[string]any{"locale": []any{"en-US", "ar-EG"}},
		"checks": []any{"layoutShift"},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ss.srv.Hub().Matrix(ctx, req)
	if err != nil {
		t.Fatalf("Matrix: %v", err)
	}
	if res.Total != 2 || res.Errors != 0 || res.Skipped != 0 {
		t.Fatalf("got %+v, want two cells that all ran", res)
	}
	for _, cell := range res.Cells {
		var shifts []string
		for _, f := range cell.Findings {
			if f.Check == "layoutShift" {
				shifts = append(shifts, f.Message)
			}
		}
		arabic := string(cell.Env["locale"]) == `"ar-EG"`
		if arabic != (len(shifts) == 1) || len(cell.Findings) != len(shifts) {
			t.Errorf("cell %s (%s): layout shift findings %q, all findings %+v; want one in ar-EG only", cell.ID, cell.Env["locale"], shifts, cell.Findings)
		}
	}
}
