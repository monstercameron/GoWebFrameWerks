package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

// RunMatrixLane runs fw_matrix on the dev server that runs for projectDir, with
// the axes, checks, URL and time budget of dev.matrix, and returns its findings
// for `fw test --lane matrix`. It fails when no dev server is running.
func RunMatrixLane(ctx context.Context, projectDir string, cfg config.Config) (tools.MatrixRun, error) {
	args := map[string]any{}
	if m := cfg.Dev.Matrix; m != nil {
		if m.URL != "" {
			args["url"] = m.URL
		}
		if m.TimeoutMs > 0 {
			args["timeoutMs"] = float64(m.TimeoutMs)
		}
		if len(m.Checks) > 0 {
			checks := make([]any, 0, len(m.Checks))
			for _, c := range m.Checks {
				checks = append(checks, c)
			}
			args["checks"] = checks
		}
		if len(m.Axes) > 0 {
			raw, err := json.Marshal(m.Axes)
			if err != nil {
				return tools.MatrixRun{}, err
			}
			var axes map[string]any
			if err := json.Unmarshal(raw, &axes); err != nil {
				return tools.MatrixRun{}, err
			}
			args["axes"] = axes
		}
	}
	req, err := ParseMatrixRequest(args)
	if err != nil {
		return tools.MatrixRun{}, err
	}
	res, err := NewRemoteHub(projectDir).Matrix(ctx, req)
	if err != nil {
		return tools.MatrixRun{}, err
	}
	run := tools.MatrixRun{Dir: res.Dir, Total: res.Total, Passed: res.Passed, Failed: res.Failed, Errors: res.Errors, Skipped: res.Skipped, DurationMs: res.DurationMs}
	for _, c := range res.Cells {
		cell := matrixCellName(c.Env)
		for _, f := range c.Findings {
			run.Findings = append(run.Findings, tools.MatrixRunFinding{Cell: cell, Check: f.Check, Message: f.Message, Details: f.Details})
		}
	}
	return run, nil
}

// matrixCellName names a cell by its environment, keys sorted, so the name is
// the same in every run.
func matrixCellName(env map[string]json.RawMessage) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+string(env[k]))
	}
	return strings.Join(parts, " ")
}
