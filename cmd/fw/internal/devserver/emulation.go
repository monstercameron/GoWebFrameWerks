package devserver

import (
	"context"
	"encoding/json"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

var _ mcpserver.AgentEmulateHub = (*AgentHub)(nil)

// revertTimeout bounds putting a page's environment back after a failure or a
// matrix run, on a context the caller can no longer cancel.
const revertTimeout = 10 * time.Second

// pageEnvironmentExpr reads back what the page itself sees.
const pageEnvironmentExpr = `(function(){
  function m(q){ return matchMedia(q).matches; }
  return {
    width: innerWidth, height: innerHeight,
    dark: m("(prefers-color-scheme: dark)"),
    reducedMotion: m("(prefers-reduced-motion: reduce)"),
    moreContrast: m("(prefers-contrast: more)"),
    forcedColors: m("(forced-colors: active)"),
    coarsePointer: m("(pointer: coarse)"),
    language: navigator.language,
    timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    documentLang: document.documentElement ? document.documentElement.lang : "",
    direction: document.documentElement ? getComputedStyle(document.documentElement).direction : "",
    online: navigator.onLine
  };
})()`

func cdpEnvironment(s mcpserver.EmulationState) cdp.Environment {
	return cdp.Environment{
		Width: s.Width, Height: s.Height, DeviceScaleFactor: s.DeviceScaleFactor, Mobile: s.Mobile, Touch: s.Touch,
		ColorScheme: s.ColorScheme, Contrast: s.Contrast, ReducedMotion: s.ReducedMotion, ForcedColors: s.ForcedColors,
		Locale: s.Locale, Timezone: s.Timezone, CPUThrottle: s.CPUThrottle, Network: s.Network,
		VisionDeficiency: s.VisionDeficiency,
	}
}

// openEnvironment is the environment fw_browser_open asked for, which
// fw_emulate {reset: true} returns to.
func openEnvironment(req mcpserver.BrowserOpenRequest) mcpserver.EmulationState {
	s := mcpserver.EmulationState{Locale: req.Locale, ColorScheme: req.ColorScheme, ReducedMotion: req.ReducedMotion}
	if req.Viewport != nil {
		s.Width, s.Height, s.DeviceScaleFactor = req.Viewport.Width, req.Viewport.Height, 1
	}
	return s
}

// setEnvironment moves the page to next. On failure it tries to put the fields
// that differ back, so the recorded environment stays true. The caller holds
// m.inputMu.
func (m *ManagedBrowser) setEnvironment(ctx context.Context, next mcpserver.EmulationState) error {
	if err := m.page.ApplyEnvironment(ctx, cdpEnvironment(m.env), cdpEnvironment(next)); err != nil {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revertTimeout)
		defer cancel()
		// The first error is the one to report; a failed revert means the browser is gone.
		_ = m.page.ApplyEnvironment(rctx, cdpEnvironment(next), cdpEnvironment(m.env))
		return err
	}
	m.env = next
	return nil
}

func readPageEnvironment(ctx context.Context, page *cdp.Session) (mcpserver.PageEnvironment, error) {
	var out mcpserver.PageEnvironment
	err := evaluateInto(ctx, page, pageEnvironmentExpr, false, &out)
	return out, err
}

// evaluateInto runs expression in the page and decodes its value into out.
func evaluateInto(ctx context.Context, page *cdp.Session, expression string, await bool, out any) error {
	ev, err := page.Evaluate(ctx, expression, await)
	if err != nil {
		return err
	}
	if ev.Exception != "" {
		return newBrowserError(codeEmulate, "page script failed: "+ev.Exception, nil)
	}
	if err := json.Unmarshal(ev.Value, out); err != nil {
		return newBrowserError(codeEmulate, "page script returned an unexpected value", err)
	}
	return nil
}

// emulationTarget resolves a session to the managed browser behind it.
func (h *AgentHub) emulationTarget(sessionID, tool string) (*ManagedBrowser, error) {
	mb, sid, err := h.telemetryTarget(sessionID)
	if err != nil {
		return nil, err
	}
	if mb == nil {
		return nil, newBrowserError(codeBrowserNotManaged,
			"session "+sid+" is a tab a person opened, so "+tool+" needs a managed browser; open one with fw_browser_open and use its sessionId", nil)
	}
	return mb, nil
}

// Emulate implements mcpserver.AgentEmulateHub. The overrides live in the
// browser process, so closing the session discards them.
func (h *AgentHub) Emulate(ctx context.Context, sessionID string, req mcpserver.EmulateRequest) (mcpserver.EmulateResult, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, err := h.emulationTarget(sessionID, "fw_emulate")
	if err != nil {
		return mcpserver.EmulateResult{}, err
	}
	mb.inputMu.Lock()
	defer mb.inputMu.Unlock()
	start := mb.env
	if req.Reset {
		start = mb.baseEnv
	}
	next, err := req.Apply(start)
	if err != nil {
		return mcpserver.EmulateResult{}, err
	}
	if err := mb.setEnvironment(ctx, next); err != nil {
		return mcpserver.EmulateResult{}, err
	}
	page, err := readPageEnvironment(ctx, mb.page)
	if err != nil {
		return mcpserver.EmulateResult{}, err
	}
	return mcpserver.EmulateResult{SessionID: mb.sessionID, State: next, Page: page}, nil
}
