package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

var _ mcpserver.AgentTelemetryHub = (*AgentHub)(nil)

const (
	// defaultWaitMs is how long fw_wait_for waits when the caller names no timeout.
	defaultWaitMs = 10_000
	// bodyWait bounds how long a network read waits for response bodies still being fetched.
	bodyWait = time.Second
)

// broadcastAlert tells every dev tab about a new error, uncaught exception or
// CSP violation in a managed browser. The payload is compact; the full entry
// is in fw_console.
func (m *BrowserManager) broadcastAlert(a telemetry.Alert, browserID string, sessionID *string) {
	if m.hub == nil {
		return
	}
	a.Payload["browserId"] = browserID
	if sessionID != nil {
		a.Payload["sessionId"] = *sessionID
	}
	m.hub.BroadcastSSE(a.Name, a.Payload)
}

// pageAlert forwards an alert the dev client raised for a tab a person opened.
// Only the three known event names are accepted, and the text is scrubbed and
// cut, because the page is not trusted.
func (h *AgentHub) pageAlert(sessionID string, name string, payload map[string]any) {
	switch name {
	case "console-error", "uncaught-exception", "csp-violation":
	default:
		return
	}
	if h.browsers != nil {
		if _, managed := h.browsers.BySession(sessionID); managed {
			return // the protocol capture already announced it
		}
	}
	out := map[string]any{"sessionId": sessionID, "capture": telemetry.CapturePage}
	if text, ok := payload["text"].(string); ok {
		out["text"] = telemetry.Truncate(telemetry.RedactText(text), 300)
	}
	for _, key := range []string{"level", "source", "kind", "code"} {
		if v, ok := payload[key].(string); ok && len(v) <= 64 {
			out[key] = v
		}
	}
	if seq, ok := payload["seq"].(float64); ok {
		out["seq"] = uint64(seq)
	}
	h.BroadcastSSE(name, out)
}

// telemetryTarget resolves a session to its managed browser, if the dev server
// owns one, and its session ID. A managed browser is found by its own ID first,
// so its rings stay readable after the page's agent socket has dropped.
func (h *AgentHub) telemetryTarget(sessionID string) (*ManagedBrowser, string, error) {
	if sessionID != "" && h.browsers != nil {
		if mb, ok := h.browsers.BySession(sessionID); ok {
			return mb, sessionID, nil
		}
	}
	h.mu.RLock()
	st, err := h.resolveSessionLocked(sessionID)
	var sid string
	if err == nil {
		sid = st.info.ID
	}
	h.mu.RUnlock()
	if err != nil {
		return nil, "", err
	}
	if h.browsers != nil {
		if mb, ok := h.browsers.BySession(sid); ok {
			return mb, sid, nil
		}
	}
	return nil, sid, nil
}

// Console implements mcpserver.AgentTelemetryHub.
func (h *AgentHub) Console(ctx context.Context, sessionID string, q telemetry.ConsoleQuery) (telemetry.ConsoleResult, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, sid, err := h.telemetryTarget(sessionID)
	if err != nil {
		return telemetry.ConsoleResult{}, err
	}
	if mb != nil {
		res := mb.store.Console(q)
		h.symbolizeEntries(res.Entries)
		res.SessionID = sid
		return res, nil
	}
	var res telemetry.ConsoleResult
	sid, err = h.callSessionRPC(ctx, sessionID, "console", q, 10*time.Second, &res)
	if err != nil {
		return telemetry.ConsoleResult{}, err
	}
	res.SessionID, res.Source = sid, telemetry.CapturePage
	if res.Entries == nil {
		res.Entries = []telemetry.ConsoleEntry{}
	}
	telemetry.SanitizeConsole(&res)
	for i := range res.Entries {
		h.symbolizeWasm(res.Entries[i].Build, &res.Entries[i])
	}
	return res, nil
}

// Network implements mcpserver.AgentTelemetryHub.
func (h *AgentHub) Network(ctx context.Context, sessionID string, q telemetry.NetworkQuery) (telemetry.NetworkResult, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, sid, err := h.telemetryTarget(sessionID)
	if err != nil {
		return telemetry.NetworkResult{}, err
	}
	if mb != nil {
		waitForBodies(ctx, mb.store)
		res := mb.store.Network(q)
		res.SessionID = sid
		return res, nil
	}
	var res telemetry.NetworkResult
	sid, err = h.callSessionRPC(ctx, sessionID, "network", q, 10*time.Second, &res)
	if err != nil {
		return telemetry.NetworkResult{}, err
	}
	res.SessionID, res.Source = sid, telemetry.CapturePage
	if res.Entries == nil {
		res.Entries = []telemetry.NetworkEntry{}
	}
	telemetry.SanitizeNetwork(&res)
	return res, nil
}

// waitForBodies gives response-body fetches a moment to land, so a read right
// after a request finishes still carries the error code in the body.
func waitForBodies(ctx context.Context, s *telemetry.Store) {
	timer := time.NewTimer(bodyWait)
	defer timer.Stop()
	for s.BodiesPending() {
		ch := s.Changed()
		if !s.BodiesPending() {
			return
		}
		select {
		case <-ch:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

// WaitFor implements mcpserver.AgentTelemetryHub. Conditions the dev server can
// answer from its own rings (network idle, console match) are decided in Go as
// the rings change; the rest run in the page, which watches for DOM changes.
func (h *AgentHub) WaitFor(ctx context.Context, sessionID string, req telemetry.WaitRequest) (telemetry.WaitResult, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, sid, err := h.telemetryTarget(sessionID)
	if err != nil {
		return telemetry.WaitResult{}, err
	}
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if req.TimeoutMs <= 0 {
		timeout = defaultWaitMs * time.Millisecond
	}
	start := time.Now()
	res := telemetry.WaitResult{SessionID: sid, Condition: req.Condition}

	if mb != nil && (req.Condition == telemetry.WaitNetworkIdle || req.Condition == telemetry.WaitNoPendingResources || req.Condition == telemetry.WaitConsoleMatch) {
		res.Capture = telemetry.CaptureCDP
		wctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if err := waitOnStore(wctx, mb.store, req, &res); err != nil {
			if ctx.Err() != nil {
				return telemetry.WaitResult{}, ctx.Err()
			}
			detail := err.Error()
			var coded *telemetry.Error
			if errors.As(err, &coded) {
				detail = coded.Message
			}
			return telemetry.WaitResult{}, waitTimeout(req, timeout, detail)
		}
		res.Matched, res.ElapsedMs = true, time.Since(start).Milliseconds()
		return res, nil
	}

	req.TimeoutMs = int(timeout / time.Millisecond)
	var page struct {
		Matched   bool   `json:"matched"`
		Detail    string `json:"detail"`
		ElapsedMs int64  `json:"elapsedMs"`
		Entry     *telemetry.ConsoleEntry
	}
	// The page does the waiting; the RPC gets a little longer than the wait so a
	// timeout is reported by the page, with its detail, not by the transport.
	_, err = h.callSessionRPC(ctx, sessionID, "waitFor", req, timeout+3*time.Second, &page)
	if err != nil {
		return telemetry.WaitResult{}, err
	}
	if !page.Matched {
		return telemetry.WaitResult{}, waitTimeout(req, timeout, page.Detail)
	}
	res.Capture = telemetry.CapturePage
	res.Matched, res.Detail, res.Entry = true, page.Detail, page.Entry
	res.ElapsedMs = time.Since(start).Milliseconds()
	return res, nil
}

// waitTimeout builds the coded error for a condition that never held.
func waitTimeout(req telemetry.WaitRequest, timeout time.Duration, detail string) error {
	msg := "condition " + req.Condition + describeWait(req) + " did not hold within " + strconv.FormatInt(timeout.Milliseconds(), 10) + "ms"
	if detail != "" {
		msg += " (" + detail + ")"
	}
	return &telemetry.Error{Code: telemetry.CodeWaitTimeout, Message: msg}
}

func describeWait(req telemetry.WaitRequest) string {
	switch req.Condition {
	case telemetry.WaitSelectorVisible:
		return " " + strconv.Quote(req.Selector)
	case telemetry.WaitTextPresent:
		return " " + strconv.Quote(req.Text)
	case telemetry.WaitSignalEquals:
		raw, _ := json.Marshal(req.Value)
		return " " + req.Key + "=" + string(raw)
	case telemetry.WaitConsoleMatch:
		return " " + strconv.Quote(req.Contains)
	}
	return ""
}

// waitOnStore waits until the store satisfies req or ctx ends. It takes the
// store's change channel before each check, so a change between the check and
// the wait is never missed.
func waitOnStore(ctx context.Context, s *telemetry.Store, req telemetry.WaitRequest, res *telemetry.WaitResult) error {
	quiet := time.Duration(req.QuietMs) * time.Millisecond
	if req.QuietMs <= 0 {
		quiet = telemetry.DefaultQuietMs * time.Millisecond
	}
	begin := time.Now()
	for {
		ch := s.Changed()
		var remaining time.Duration
		switch req.Condition {
		case telemetry.WaitConsoleMatch:
			if e, ok := s.FindConsole(req.Since, req.Level, req.Source, req.Contains); ok {
				res.Entry = &e
				res.Detail = "console entry " + strconv.FormatUint(e.Seq, 10) + " (" + e.Source + ", " + e.Level + ")"
				return nil
			}
			remaining = -1
		case telemetry.WaitNoPendingResources:
			if s.InFlight() == 0 {
				res.Detail = "no request in flight"
				return nil
			}
			remaining = -1
		default:
			remaining = s.IdleFor(quiet)
			// The browser can have a request in flight whose DevTools event has not
			// reached the store yet, so the store alone cannot prove the network is
			// quiet. Only a window that began with this call counts.
			if waited := time.Since(begin); remaining == 0 && waited < quiet {
				remaining = quiet - waited
			}
			if remaining == 0 {
				res.Detail = "no request in flight for " + quiet.String()
				return nil
			}
			if s.InFlight() > 0 {
				remaining = -1
			}
		}
		if remaining < 0 {
			remaining = time.Hour // only a change can satisfy it; ctx bounds the wait
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ch:
			timer.Stop()
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			if req.Condition == telemetry.WaitNetworkIdle || req.Condition == telemetry.WaitNoPendingResources {
				return &telemetry.Error{Code: telemetry.CodeWaitTimeout, Message: strconv.Itoa(s.InFlight()) + " request(s) still in flight"}
			}
			return &telemetry.Error{Code: telemetry.CodeWaitTimeout, Message: "no matching console entry"}
		}
	}
}

// Screenshot implements mcpserver.AgentTelemetryHub. Only browsers the dev
// server owns can be captured, because the pixels come from the DevTools
// protocol; page JavaScript cannot take them.
func (h *AgentHub) Screenshot(ctx context.Context, sessionID string, req telemetry.ScreenshotRequest) (telemetry.ScreenshotResult, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return telemetry.ScreenshotResult{}, err
	}
	opts := cdp.ScreenshotOptions{FullPage: req.FullPage}
	res := telemetry.ScreenshotResult{SessionID: mb.sessionID, Source: telemetry.CaptureCDP, Format: "png", Selector: req.Selector, FullPage: req.FullPage}
	if req.Selector != "" {
		rect, err := elementRect(ctx, mb.page, req.Selector)
		if err != nil {
			return telemetry.ScreenshotResult{}, err
		}
		opts.Clip = rect
		res.Width, res.Height = int(rect.Width+0.5), int(rect.Height+0.5)
	}
	data, err := mb.page.CaptureScreenshot(ctx, opts)
	if err != nil {
		return telemetry.ScreenshotResult{}, err
	}
	res.Data = data
	return res, nil
}

// elementRect returns the first element matching selector as a rectangle in
// document coordinates. A selector that is invalid, matches nothing or matches
// an element with no area is a coded error.
func elementRect(ctx context.Context, page *cdp.Session, selector string) (*cdp.Rect, error) {
	quoted, _ := json.Marshal(selector)
	ev, err := page.Evaluate(ctx, `(() => {
  const el = document.querySelector(`+string(quoted)+`);
  if (!el) return null;
  const r = el.getBoundingClientRect();
  return { x: r.left + window.scrollX, y: r.top + window.scrollY, width: r.width, height: r.height };
})()`, false)
	if err != nil {
		return nil, err
	}
	notFound := func(why string) error {
		return &telemetry.Error{Code: telemetry.CodeSelectorNotFound, Message: "selector " + strconv.Quote(selector) + " " + why}
	}
	if ev.Exception != "" {
		return nil, notFound("is not a valid selector: " + strings.SplitN(ev.Exception, "\n", 2)[0])
	}
	var rect cdp.Rect
	if len(ev.Value) == 0 || string(ev.Value) == "null" || json.Unmarshal(ev.Value, &rect) != nil {
		return nil, notFound("matched no element")
	}
	if rect.Width < 1 || rect.Height < 1 {
		return nil, notFound("matched an element with no visible area")
	}
	return &rect, nil
}
