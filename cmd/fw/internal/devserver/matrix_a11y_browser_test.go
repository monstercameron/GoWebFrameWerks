package devserver

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// a11yFixtureHTML has a text colour that passes in light mode and fails in dark
// mode, and nothing else an audit reports.
const a11yFixtureHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>a11y matrix fixture</title>
<link rel="stylesheet" href="/fixture.css">
</head><body>
<main><h1>Notice</h1><p class="notice">Your draft is saved on this device.</p></main>
<script src="/_fw/dev/client.js"></script></body></html>`

const a11yFixtureCSS = `.notice { color: #222; background: #fff; }
@media (prefers-color-scheme: dark) { .notice { color: #222; background: #1b1b1b; } }
`

// TestMatrixA11yCheckFindsDarkOnlyContrastInItsCell runs the a11y check across
// the colour schemes: the contrast fault must appear in the dark cell and only
// there, and each cell must still be restored to the page's own environment.
func TestMatrixA11yCheckFindsDarkOnlyContrastInItsCell(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, a11yFixtureHTML)
	})
	mux.HandleFunc("/fixture.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		_, _ = io.WriteString(w, a11yFixtureCSS)
	})
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	ss := startFixtureDevServer(t, upstream.URL)

	req, err := mcpserver.ParseMatrixRequest(map[string]any{
		"axes":   map[string]any{"colorScheme": []any{"light", "dark"}},
		"checks": []any{"a11y"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := ss.srv.Hub().Matrix(ctx, req)
	if err != nil {
		t.Fatalf("Matrix: %v", err)
	}
	if res.Total != 2 || res.Errors != 0 || res.Skipped != 0 {
		t.Fatalf("got %+v, want two cells that all ran", res)
	}
	for _, cell := range res.Cells {
		dark := string(cell.Env["colorScheme"]) == `"dark"`
		var contrast []string
		for _, f := range cell.Findings {
			if f.Check != "a11y" {
				t.Errorf("cell %s: got a finding of check %q, want a11y", cell.ID, f.Check)
			}
			if strings.HasPrefix(f.Message, "low-contrast") {
				contrast = append(contrast, f.Message)
			}
		}
		if dark != (len(contrast) > 0) {
			t.Errorf("cell %s (dark=%v): contrast findings %v, all findings %+v", cell.ID, dark, contrast, cell.Findings)
		}
		if dark && cell.Status != mcpserver.CellFail {
			t.Errorf("cell %s: got status %s, want fail", cell.ID, cell.Status)
		}
		if !dark && cell.Status != mcpserver.CellPass {
			t.Errorf("cell %s: got status %s, want pass; findings %+v", cell.ID, cell.Status, cell.Findings)
		}
	}
}
