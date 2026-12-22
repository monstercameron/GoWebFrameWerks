package devserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

// TestMatrixLaneAgainstTheFixtureInABrowser runs `fw test --lane matrix` with
// the real runner against the fixture: the overflow at 375 px and the Arabic
// console error are new findings until a baseline accepts them.
func TestMatrixLaneAgainstTheFixtureInABrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startMatrixFixture(t)
	cfg := config.Default()
	cfg.Dev.Matrix = &config.MatrixConfig{
		Axes:   map[string][]json.RawMessage{"width": {json.RawMessage("375"), json.RawMessage("1280")}, "locale": {json.RawMessage(`"en-US"`), json.RawMessage(`"ar-EG"`)}},
		Checks: []string{"overflow", "console"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	lane := func() tools.LaneResult {
		t.Helper()
		res := tools.RunTestsWithOptions(ctx, ss.dir, cfg, tools.TestOptions{Lanes: []string{"matrix"}, Matrix: mcpserver.RunMatrixLane})
		if len(res.Lanes) != 1 {
			t.Fatalf("got %d lanes, want 1", len(res.Lanes))
		}
		return res.Lanes[0]
	}

	first := lane()
	var failures int
	for _, d := range first.Diagnostics {
		if d.Severity == "error" {
			failures++
		}
	}
	if first.OK || failures != 4 {
		t.Fatalf("no baseline: got %+v, want 4 new findings (overflow and console in two cells each)", first)
	}
	run, err := mcpserver.RunMatrixLane(ctx, ss.dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if run.Total != 4 || run.Errors != 0 || len(run.Findings) != 4 {
		t.Fatalf("got %+v, want four cells with four findings", run)
	}
	// The overflow comes from the narrow width, the console error from Arabic.
	for _, f := range run.Findings {
		wantCell := map[string]string{"overflow": `width=375`, "console": `locale="ar-EG"`}[f.Check]
		if wantCell == "" || !strings.Contains(f.Cell, wantCell) {
			t.Errorf("finding %+v, want %s in a cell with %s", f, f.Check, wantCell)
		}
	}
	raw, err := json.Marshal(tools.MatrixBaseline{Findings: run.Findings})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ss.dir, "matrix-baseline.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if again := lane(); !again.OK {
		t.Fatalf("with the baseline: got %+v, want a pass", again)
	}
}
