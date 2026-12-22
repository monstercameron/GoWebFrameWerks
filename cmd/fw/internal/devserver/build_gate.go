package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// firstBuildTimeout bounds how long an MCP call waits for the first build to
// succeed before a browser is opened (#180). A cold Wasm build on a loaded
// machine can take minutes, so the bound is generous.
const firstBuildTimeout = 5 * time.Minute

// The first build gates the browser. Until it succeeds there is no bundle to
// load, so a page opened earlier gets a missing or stale bundle (#180). A
// browser the dev server opens on its own waits for the success; an MCP call
// that asks for one waits too, and fails at once if the build fails.

// markBuildExpected records whether this dev server runs builds at all. A server
// that runs none has nothing to wait for, so its first build counts as done.
func (h *AgentHub) markBuildExpected(expected bool) {
	h.mu.Lock()
	h.buildExpected = expected
	h.mu.Unlock()
	if !expected {
		h.markBuilt()
	}
}

// markBuilt closes the built channel once: the first build has succeeded.
func (h *AgentHub) markBuilt() {
	h.builtOnce.Do(func() {
		if h.built != nil {
			close(h.built)
		}
	})
}

// builtSignal returns a channel closed when the first build has succeeded.
func (h *AgentHub) builtSignal() <-chan struct{} {
	return h.built
}

// setBuildError stores the payload of the last failed build, replayed to a page
// that connects while the build still fails, and clears it when a build succeeds.
func (h *AgentHub) setBuildError(payload map[string]any) []byte {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	h.mu.Lock()
	h.buildErrorJSON = b
	h.buildErrorMsg = buildErrorText(payload)
	h.mu.Unlock()
	return b
}

// buildErrorText is the failure as text: the diagnostics as the terminal shows
// them, or the message when there are none.
func buildErrorText(payload map[string]any) string {
	diags, _ := payload["diagnostics"].([]diag.Diagnostic)
	if len(diags) == 0 {
		msg, _ := payload["message"].(string)
		return msg
	}
	lines := make([]string, len(diags))
	for i, d := range diags {
		lines[i] = diag.FormatLine(d)
	}
	return strings.Join(lines, "\n")
}

// awaitFirstBuild waits until the first build has succeeded, for an MCP call
// that opens a browser. It returns at once when the dev server runs no build,
// and fails with the build's error when the build fails, so the caller can
// report it instead of waiting for a build that is not coming.
func (h *AgentHub) awaitFirstBuild(ctx context.Context) error {
	h.mu.RLock()
	expected := h.buildExpected
	h.mu.RUnlock()
	if !expected {
		return nil
	}
	deadline := time.NewTimer(firstBuildTimeout)
	defer deadline.Stop()
	poll := time.NewTicker(pageGapPoll)
	defer poll.Stop()
	for {
		select {
		case <-h.builtSignal():
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("FW-BROWSER-NOT-READY: the first build has not succeeded after " + firstBuildTimeout.String())
		case <-poll.C:
			h.mu.RLock()
			failed, msg := h.buildStatus == "error", h.buildErrorMsg
			h.mu.RUnlock()
			if failed {
				return errors.New("FW-BROWSER-NOT-READY: the first build failed, so no browser was opened: " + msg)
			}
		}
	}
}

// BroadcastBuildError records a failed build and sends its build-error event to
// the connected pages. A page that connects later gets the same event (see
// HandleSSE), so the error is shown in the page whenever it is opened (#180).
func (h *AgentHub) BroadcastBuildError(payload map[string]any) {
	if b := h.setBuildError(payload); b != nil {
		h.BroadcastSSE("build-error", payload)
	}
}
