package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// waitForAction is the fw_drive step that blocks until a fw_wait_for condition holds.
const waitForAction = "waitFor"

const (
	// defaultStepWaitMs is how long a waitFor step waits when it names no
	// timeout. The in-page driver uses the same value.
	defaultStepWaitMs = 5_000
	// maxDriveTimeout bounds a whole fw_drive call, so it ends before the MCP
	// bridge gives up on the request after two minutes.
	maxDriveTimeout = 110 * time.Second
	// inPageDriveTimeout bounds one drive request to the page, without its waits.
	inPageDriveTimeout = 15 * time.Second
)

// driveBudget returns base plus the time the waitFor steps of actions may
// take, at most maxDriveTimeout.
func driveBudget(base time.Duration, actions []mcpserver.DriveAction) time.Duration {
	total := base
	for _, act := range actions {
		if act.Type != waitForAction {
			continue
		}
		total += time.Duration(min(stepWaitRequest(act).TimeoutMs, int(maxDriveTimeout/time.Millisecond))) * time.Millisecond
		if total >= maxDriveTimeout {
			return maxDriveTimeout
		}
	}
	return total
}

// stepWaitRequest is the fw_wait_for request a waitFor step stands for. Value
// is JSON text, so "3" and "true" compare as a number and a boolean; text that
// is not JSON is compared as a string.
func stepWaitRequest(act mcpserver.DriveAction) telemetry.WaitRequest {
	req := telemetry.WaitRequest{
		Condition: act.Condition,
		Selector:  act.Selector,
		Text:      act.Text,
		Key:       act.SignalKey,
		QuietMs:   act.QuietMs,
		Level:     act.Level,
		Contains:  act.Contains,
		TimeoutMs: act.TimeoutMs,
	}
	if req.TimeoutMs == 0 {
		req.TimeoutMs = defaultStepWaitMs
	}
	if act.Value != "" {
		if err := json.Unmarshal([]byte(act.Value), &req.Value); err != nil {
			req.Value = act.Value
		}
	}
	return req
}

// validateWaitSteps refuses a call with a malformed waitFor step before any
// action has touched the page.
func validateWaitSteps(actions []mcpserver.DriveAction) error {
	for i, act := range actions {
		if act.Type != waitForAction {
			continue
		}
		if err := mcpserver.ValidateWait(stepWaitRequest(act)); err != nil {
			return fmt.Errorf("action[%d] waitFor: %w", i, err)
		}
	}
	return nil
}

// waitStep runs a waitFor step of a managed browser through the same code as
// fw_wait_for: network idle and console matches are decided from the protocol
// rings, the other conditions by watching the page.
func (h *AgentHub) waitStep(ctx context.Context, sid string, index int, act mcpserver.DriveAction) mcpserver.DriveStepResult {
	started := time.Now()
	step := mcpserver.DriveStepResult{Index: index, Type: act.Type, Target: targetLabel(act)}
	res, err := h.WaitFor(ctx, sid, stepWaitRequest(act))
	step.DurationMs = time.Since(started).Milliseconds()
	if err != nil {
		step.Error = waitStepError(act, err)
		return step
	}
	step.Passed, step.Detail = true, res.Detail
	return step
}

// waitStepError renders a failed wait with its canonical code in front, as the
// in-page driver does.
func waitStepError(act mcpserver.DriveAction, err error) string {
	var coded *telemetry.Error
	switch {
	case errors.As(err, &coded):
		return "[" + coded.Code + "] " + coded.Message
	case errors.Is(err, context.DeadlineExceeded):
		return "[" + telemetry.CodeWaitTimeout + "] condition " + act.Condition + " was still waiting when fw_drive reached its overall time limit"
	}
	return err.Error()
}

// consoleMark remembers where the page's console ring ends, so that the next
// step reports only what was logged after this point.
func (d *driver) consoleMark(ctx context.Context) {
	d.flushConsole(ctx)
	d.consoleSeq = d.store.Console(telemetry.ConsoleQuery{Limit: 1}).LastSeq
}

// flushConsole waits until what the page has logged so far is in the ring. A
// protocol round trip brings the page's pending events in ahead of its reply,
// and Sync waits for the collector to store them. Both are best effort: a page
// that is navigating or a call that ran out of time leaves the ring as it is.
func (d *driver) flushConsole(ctx context.Context) {
	_, _ = d.page.Evaluate(ctx, "0", false)
	_ = d.collector.Sync(ctx)
}

// newConsoleErrors returns the console errors and uncaught exceptions logged
// since the last mark or call, at most ten distinct ones. They come from the
// telemetry ring, so they are redacted like fw_console output.
func (d *driver) newConsoleErrors(ctx context.Context) []string {
	d.flushConsole(ctx)
	res := d.store.Console(telemetry.ConsoleQuery{Since: d.consoleSeq, Level: "error"})
	d.consoleSeq = res.LastSeq
	var out []string
	seen := make(map[string]bool)
	for _, e := range res.Entries {
		if msg := consoleErrorText(e); msg != "" && !seen[msg] && len(out) < 10 {
			seen[msg] = true
			out = append(out, msg)
		}
	}
	return out
}

// consoleErrorText returns a step's line for an error entry, or "" for any
// other entry. Audit issues are left out: the browser logs the same problem.
func consoleErrorText(e telemetry.ConsoleEntry) string {
	if e.Level != "error" {
		return ""
	}
	switch e.Kind {
	case telemetry.KindConsole:
		return clipText("console.error: " + e.Text)
	case telemetry.KindException, telemetry.KindRejection:
		return clipText("uncaught: " + strings.TrimPrefix(e.Text, "Uncaught "))
	case telemetry.KindLog:
		if e.URL != "" {
			return clipText("log: " + e.Text + " (" + e.URL + ")")
		}
		return clipText("log: " + e.Text)
	}
	return ""
}

func clipText(s string) string { return telemetry.Truncate(s, 300) }
