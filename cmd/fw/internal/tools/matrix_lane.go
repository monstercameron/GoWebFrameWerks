package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// defaultMatrixBaseline is the baseline file when dev.matrix.baseline is empty.
const defaultMatrixBaseline = "matrix-baseline.json"

// MatrixRunner runs fw_matrix for the matrix lane and returns its findings. It
// is a parameter rather than a call because the runner needs the dev server,
// which imports this package; cmd/fw passes mcpserver.RunMatrixLane.
type MatrixRunner func(ctx context.Context, projectDir string, cfg config.Config) (MatrixRun, error)

// MatrixRun is the outcome of one fw_matrix run as the matrix lane reads it.
type MatrixRun struct {
	// Dir is where the run wrote its screenshots and matrix.json.
	Dir     string `json:"dir,omitempty"`
	Total   int    `json:"total"`
	Passed  int    `json:"passed"`
	Failed  int    `json:"failed"`
	Errors  int    `json:"errors"`
	Skipped int    `json:"skipped"`
	// DurationMs is the run's wall time as fw_matrix measured it.
	DurationMs int64              `json:"durationMs"`
	Findings   []MatrixRunFinding `json:"findings,omitempty"`
}

// MatrixRunFinding is one finding of one cell. Cell names the environment, not
// the cell's ID, so a baseline survives a change to the axis order.
type MatrixRunFinding struct {
	Cell    string   `json:"cell"`
	Check   string   `json:"check"`
	Message string   `json:"message"`
	Details []string `json:"details,omitempty"`
}

// MatrixBaseline is the checked-in set of findings the matrix lane accepts.
type MatrixBaseline struct {
	Findings []MatrixRunFinding `json:"findings"`
}

// matrixLane runs the matrix lane: a run with no error and no finding outside
// the baseline passes. Findings the baseline accepts are reported but do not fail.
func matrixLane(ctx context.Context, projectDir string, cfg config.Config, runner MatrixRunner) LaneResult {
	const lane = "matrix"
	if runner == nil {
		return LaneResult{Lane: lane, OK: false, Diagnostics: []diag.Diagnostic{{
			Code: "FW-TEST-LANE", Severity: "error",
			Message: "the matrix lane needs the fw CLI's dev server wiring; run it as fw test --lane matrix",
		}}}
	}
	baselinePath, err := matrixBaselinePath(cfg)
	if err != nil {
		return laneError(lane, err.Error())
	}
	baseline, err := readMatrixBaseline(filepath.Join(projectDir, baselinePath))
	if err != nil {
		return laneError(lane, err.Error())
	}
	run, err := runner(ctx, projectDir, cfg)
	if err != nil {
		return laneError(lane, err.Error())
	}

	accepted := make(map[string]bool, len(baseline.Findings))
	for _, f := range baseline.Findings {
		accepted[matrixFindingKey(f)] = true
	}
	seen := make(map[string]bool, len(run.Findings))
	var diags []diag.Diagnostic
	var known int
	for _, f := range run.Findings {
		key := matrixFindingKey(f)
		seen[key] = true
		if accepted[key] {
			known++
			continue
		}
		diags = append(diags, diag.Diagnostic{
			Code: "FW-TEST-LANE", Severity: "error",
			Message: fmt.Sprintf("new %s finding in %s: %s", f.Check, f.Cell, f.Message),
			Hint:    matrixHint(run, baselinePath),
		})
	}
	if run.Errors > 0 {
		diags = append(diags, diag.Diagnostic{
			Code: "FW-TEST-LANE", Severity: "error",
			Message: fmt.Sprintf("%d matrix cell(s) could not run", run.Errors),
			Hint:    matrixHint(run, baselinePath),
		})
	}
	stale := 0
	for key := range accepted {
		if !seen[key] {
			stale++
		}
	}
	note := fmt.Sprintf("%d cells: %d passed, %d with findings the baseline accepts, %d with new findings; %d baseline entries no longer found. "+
		"Took %.1fs on %s/%s with %d CPUs (record this figure as the matrix time budget for that machine)",
		run.Total, run.Passed, known, len(diags), stale,
		float64(run.DurationMs)/1000, runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
	// The duration is an info diagnostic, so text output shows it on a pass too.
	// Only error diagnostics fail the lane.
	failed := len(diags) > 0
	diags = append(diags, diag.Diagnostic{Code: "FW-TEST-LANE", Severity: "info", Message: note})
	return LaneResult{Lane: lane, OK: !failed, Diagnostics: diags, Note: note}
}

func laneError(lane, msg string) LaneResult {
	return LaneResult{Lane: lane, OK: false, Diagnostics: []diag.Diagnostic{{
		Code: "FW-TEST-LANE", Severity: "error", Message: msg,
	}}}
}

// matrixHint says where this run's findings are, so a deliberate new finding
// can be accepted by copying them into the baseline.
func matrixHint(run MatrixRun, baselinePath string) string {
	if run.Dir == "" {
		return "fix the page, or accept the finding in " + baselinePath
	}
	return "fix the page, or accept the finding by copying it into " + baselinePath + "; the run's matrix.json is in " + run.Dir
}

func matrixFindingKey(f MatrixRunFinding) string {
	return f.Cell + "\x00" + f.Check + "\x00" + f.Message
}

// matrixBaselinePath returns the baseline path, which must stay inside the project.
func matrixBaselinePath(cfg config.Config) (string, error) {
	p := defaultMatrixBaseline
	if cfg.Dev.Matrix != nil && cfg.Dev.Matrix.Baseline != "" {
		p = cfg.Dev.Matrix.Baseline
	}
	if !filepath.IsLocal(filepath.FromSlash(p)) || !strings.HasSuffix(p, ".json") {
		return "", fmt.Errorf("dev.matrix.baseline must be a project-relative .json path, got %q", p)
	}
	return p, nil
}

// readMatrixBaseline reads the baseline; a missing file is an empty baseline, so
// the first run fails on every finding until one is accepted.
func readMatrixBaseline(path string) (MatrixBaseline, error) {
	var b MatrixBaseline
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		return b, fmt.Errorf("read the matrix baseline: %w", err)
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, fmt.Errorf("parse the matrix baseline %s: %w", path, err)
	}
	return b, nil
}
