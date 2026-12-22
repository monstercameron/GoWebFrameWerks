package devserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// State RPC bounds. crashCausalTimeout is short because the page may have
// stopped running its Go program.
const (
	stateRPCTimeout    = 10 * time.Second
	crashCausalTimeout = 2 * time.Second
)

var (
	_ mcpserver.RuntimeHub             = (*AgentHub)(nil)
	_ mcpserver.AgentObserveHub        = (*AgentHub)(nil)
	_ mcpserver.AgentDebugHub          = (*AgentHub)(nil)
	_ mcpserver.AgentTelemetryHub      = (*AgentHub)(nil)
	_ mcpserver.BrowserHub             = (*AgentHub)(nil)
	_ mcpserver.ComponentScreenshotHub = (*AgentHub)(nil)
)

// liveSession resolves sessionID (empty means the only session) and reports
// whether its page holds a connection that answers state RPCs. A session without
// one has only what was recorded for it.
func (h *AgentHub) liveSession(sessionID string) (sid string, live bool, err error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return "", false, err
	}
	return st.info.ID, st.conn != nil && st.answersState, nil
}

// pageSignals reads the dev-keyed signals from a connected page.
func (h *AgentHub) pageSignals(sid string) ([]mcpserver.SignalSnapshot, error) {
	var rep struct {
		Signals []mcpserver.SignalSnapshot `json:"signals"`
	}
	if _, err := h.callSessionRPC(context.Background(), sid, "signals", map[string]any{}, stateRPCTimeout, &rep); err != nil {
		return nil, err
	}
	if rep.Signals == nil {
		rep.Signals = []mcpserver.SignalSnapshot{}
	}
	return rep.Signals, nil
}

// pageSetSignal sets a dev-keyed signal in a connected page and returns the
// value the signal holds afterwards.
func (h *AgentHub) pageSetSignal(ctx context.Context, sid, key string, value any) (mcpserver.SignalSnapshot, error) {
	var rep struct {
		Signal mcpserver.SignalSnapshot `json:"signal"`
	}
	params := map[string]any{"key": key, "value": value}
	if _, err := h.callSessionRPC(ctx, sid, "signalSet", params, stateRPCTimeout, &rep); err != nil {
		return mcpserver.SignalSnapshot{}, err
	}
	rep.Signal.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return rep.Signal, nil
}

// pageOwnerTree reads the reactive owner hierarchy from a connected page.
func (h *AgentHub) pageOwnerTree(sid string) (mcpserver.OwnerNode, error) {
	var tree mcpserver.OwnerNode
	_, err := h.callSessionRPC(context.Background(), sid, "ownerTree", map[string]any{}, stateRPCTimeout, &tree)
	return tree, err
}

// pageCausal reads the causal ring from a connected page.
func (h *AgentHub) pageCausal(ctx context.Context, sid string) ([]mcpserver.CausalEvent, error) {
	var rep struct {
		Events []mcpserver.CausalEvent `json:"events"`
	}
	if _, err := h.callSessionRPC(ctx, sid, "causal", map[string]any{}, stateRPCTimeout, &rep); err != nil {
		return nil, err
	}
	if rep.Events == nil {
		rep.Events = []mcpserver.CausalEvent{}
	}
	return rep.Events, nil
}

// isCrashEntry reports whether a console entry is a panic or an uncaught error.
func isCrashEntry(e telemetry.ConsoleEntry) bool {
	if e.Kind == telemetry.KindException || e.Kind == telemetry.KindRejection {
		return true
	}
	return (e.Source == telemetry.SourceGo || e.Source == telemetry.SourceFramework) && telemetry.IsFailureText(e.Text)
}

// consoleCrash builds the crash report of a live session from the newest panic
// or uncaught error in its console, or returns nil when there is none.
func (h *AgentHub) consoleCrash(sid string) (*mcpserver.CrashReport, error) {
	res, err := h.Console(context.Background(), sid, telemetry.ConsoleQuery{Level: "error"})
	if err != nil {
		return nil, err
	}
	for i := len(res.Entries) - 1; i >= 0; i-- {
		e := res.Entries[i]
		if !isCrashEntry(e) {
			continue
		}
		message, _, _ := strings.Cut(e.Text, "\n")
		rep := &mcpserver.CrashReport{
			SessionID: sid,
			Code:      e.Code,
			Message:   message,
			Stack:     diag.ClassifyStack(e.Text),
			Timestamp: e.Time,
		}
		if len(rep.Stack.App) > 0 {
			// The Go trace a fwdev build prints names the call that failed.
			f := rep.Stack.App[0]
			rep.Where = fmt.Sprintf("%s (%s:%d)", f.Function, f.File, f.Line)
		} else if len(e.Stack) > 0 {
			f := e.Stack[0]
			rep.Where = f.Function
			if len(rep.Stack.App)+len(rep.Stack.Framework)+len(rep.Stack.Platform) == 0 {
				for _, fr := range e.Stack[:min(len(e.Stack), 4)] {
					rep.Stack.Framework = append(rep.Stack.Framework, diag.StackFrame{Function: fr.Function, File: fr.URL, Line: fr.Line, Bucket: "framework"})
				}
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), crashCausalTimeout)
		defer cancel()
		// A page whose Go program died cannot answer; the report stands without it.
		if causal, err := h.pageCausal(ctx, sid); err == nil {
			rep.Causal = causal
		}
		return rep, nil
	}
	return nil, nil
}

// ComponentScreenshot implements mcpserver.ComponentScreenshotHub for managed
// browsers: a PNG of the component's box.
func (h *AgentHub) ComponentScreenshot(ctx context.Context, sessionID string, box mcpserver.ComponentBox) (string, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, err := h.managedFor(sessionID)
	if err != nil {
		var coded *browserError
		if errors.As(err, &coded) && coded.code == codeBrowserNotManaged {
			return "", errors.New("requires managed session")
		}
		return "", err
	}
	if box.Width <= 0 || box.Height <= 0 {
		return "", errors.New("component has no layout box")
	}
	return mb.page.CaptureScreenshot(ctx, cdp.ScreenshotOptions{Clip: &cdp.Rect{X: box.PageX, Y: box.PageY, Width: box.Width, Height: box.Height}})
}
