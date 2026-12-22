package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func fakeMatrix(run MatrixRun, err error) MatrixRunner {
	return func(context.Context, string, config.Config) (MatrixRun, error) { return run, err }
}

// errorCount counts the diagnostics that fail a lane; the duration is an info one.
func errorCount(res LaneResult) int {
	n := 0
	for _, d := range res.Diagnostics {
		if d.Severity == "error" {
			n++
		}
	}
	return n
}

func writeBaseline(t *testing.T, dir string, findings ...MatrixRunFinding) {
	t.Helper()
	raw, err := json.Marshal(MatrixBaseline{Findings: findings})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, defaultMatrixBaseline), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMatrixLaneFailsOnNewFindingsAndPassesAcceptedOnes(t *testing.T) {
	overflow := MatrixRunFinding{Cell: `width=375`, Check: "overflow", Message: "the page scrolls 120px sideways"}
	console := MatrixRunFinding{Cell: `width=1280`, Check: "console", Message: "1 console warning(s) or error(s)"}
	run := MatrixRun{Dir: "/x/run", Total: 2, Passed: 0, Failed: 2, Findings: []MatrixRunFinding{overflow, console}}

	t.Run("no baseline fails every finding", func(t *testing.T) {
		res := matrixLane(context.Background(), t.TempDir(), config.Default(), fakeMatrix(run, nil))
		if res.OK || errorCount(res) != 2 {
			t.Fatalf("got %+v, want the lane to fail with two diagnostics", res)
		}
		if !strings.Contains(res.Diagnostics[0].Hint, "/x/run") {
			t.Errorf("hint %q, want the run's directory", res.Diagnostics[0].Hint)
		}
	})
	t.Run("baseline accepts the findings", func(t *testing.T) {
		dir := t.TempDir()
		writeBaseline(t, dir, overflow, console)
		res := matrixLane(context.Background(), dir, config.Default(), fakeMatrix(run, nil))
		if !res.OK || errorCount(res) != 0 {
			t.Fatalf("got %+v, want a pass", res)
		}
	})
	t.Run("a new finding fails even with a baseline", func(t *testing.T) {
		dir := t.TempDir()
		writeBaseline(t, dir, overflow)
		res := matrixLane(context.Background(), dir, config.Default(), fakeMatrix(run, nil))
		if res.OK || errorCount(res) != 1 || !strings.Contains(res.Diagnostics[0].Message, "console") {
			t.Fatalf("got %+v, want one new console finding", res)
		}
	})
	t.Run("a baseline entry that no longer happens is reported, not failed", func(t *testing.T) {
		dir := t.TempDir()
		gone := MatrixRunFinding{Cell: `width=768`, Check: "overflow", Message: "fixed"}
		writeBaseline(t, dir, overflow, console, gone)
		res := matrixLane(context.Background(), dir, config.Default(), fakeMatrix(run, nil))
		if !res.OK || !strings.Contains(res.Note, "1 baseline entries no longer found") {
			t.Fatalf("got %+v, want a pass that notes the stale entry", res)
		}
	})
	t.Run("a cell that could not run fails the lane", func(t *testing.T) {
		broken := run
		broken.Findings, broken.Errors = nil, 1
		res := matrixLane(context.Background(), t.TempDir(), config.Default(), fakeMatrix(broken, nil))
		if res.OK {
			t.Fatalf("got %+v, want a failure", res)
		}
	})
	t.Run("a runner error fails the lane with its message", func(t *testing.T) {
		res := matrixLane(context.Background(), t.TempDir(), config.Default(), fakeMatrix(MatrixRun{}, errors.New("no dev server")))
		if res.OK || len(res.Diagnostics) != 1 || res.Diagnostics[0].Message != "no dev server" {
			t.Fatalf("got %+v, want the runner error", res)
		}
	})
	t.Run("no runner fails with a diagnostic", func(t *testing.T) {
		if res := matrixLane(context.Background(), t.TempDir(), config.Default(), nil); res.OK {
			t.Fatalf("got %+v, want a failure", res)
		}
	})
	t.Run("the baseline must stay inside the project", func(t *testing.T) {
		cfg := config.Default()
		cfg.Dev.Matrix = &config.MatrixConfig{Baseline: "../outside.json"}
		if res := matrixLane(context.Background(), t.TempDir(), cfg, fakeMatrix(run, nil)); res.OK {
			t.Fatalf("got %+v, want a failure for a path outside the project", res)
		}
	})
}

func TestMatrixLanePrintsItsDurationOnAPass(t *testing.T) {
	dir := t.TempDir()
	writeBaseline(t, dir)
	res := matrixLane(context.Background(), dir, config.Default(), fakeMatrix(MatrixRun{Total: 4, Passed: 4, DurationMs: 12345}, nil))
	if !res.OK || errorCount(res) != 0 {
		t.Fatalf("got %+v, want a pass", res)
	}
	last := res.Diagnostics[len(res.Diagnostics)-1]
	if last.Severity != "info" || !strings.Contains(last.Message, "Took 12.3s") {
		t.Fatalf("got %+v, want an info diagnostic with the duration", last)
	}
}

func TestRunTestsWithOptionsRunsTheMatrixLane(t *testing.T) {
	res := RunTestsWithOptions(context.Background(), t.TempDir(), config.Default(), TestOptions{
		Lanes:  []string{"matrix"},
		Matrix: fakeMatrix(MatrixRun{Total: 1, Passed: 1}, nil),
	})
	if !res.OK || len(res.Lanes) != 1 || res.Lanes[0].Lane != "matrix" {
		t.Fatalf("got %+v, want the matrix lane to pass", res)
	}
}
