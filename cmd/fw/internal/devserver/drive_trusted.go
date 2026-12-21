package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// driveObjectGroup owns the page object handles one drive step creates.
const driveObjectGroup = "fw-drive"

// driveTimeout bounds one fw_drive call that uses trusted input.
const driveTimeout = 60 * time.Second

// trustedOnlyActions have no in-page equivalent: they need real input events.
var trustedOnlyActions = map[string]bool{
	"hover": true, "doubleClick": true, "drag": true, "tap": true, "swipe": true,
	"wheel": true, "focus": true, "pressChord": true, "paste": true,
}

// protocolActions are the actions a managed browser performs through the
// DevTools protocol. Everything else (navigate, scroll, the asserts) is not
// input and runs in the page.
func protocolAction(typ string) bool {
	switch typ {
	case "click", "type", "clear", "key":
		return true
	}
	return trustedOnlyActions[typ]
}

// Drive implements mcpserver.AgentDriveHub. In a managed browser, input goes
// through the DevTools protocol so the page sees trusted events; a tab a
// person opened keeps the in-page driver and the result says trusted:false.
func (h *AgentHub) Drive(ctx context.Context, sessionID string, actions []mcpserver.DriveAction) (mcpserver.DriveResult, error) {
	sid, mb, err := h.sessionBrowser(sessionID)
	if err != nil {
		return mcpserver.DriveResult{}, err
	}
	if mb == nil {
		for _, act := range actions {
			if trustedOnlyActions[act.Type] {
				return mcpserver.DriveResult{}, newBrowserError(codeBrowserNotManaged,
					"action "+act.Type+" needs trusted input, which only a managed browser has; session "+sid+" is a tab a person opened, so open a managed browser with fw_browser_open and use its sessionId", nil)
			}
		}
		return h.driveInPage(ctx, sid, actions, 0)
	}
	return h.driveTrusted(ctx, sid, mb, actions)
}

// driveInPage runs actions in the page's own driver. firstIndex is the index
// of the first action in the caller's list, so step indexes stay stable.
func (h *AgentHub) driveInPage(ctx context.Context, sessionID string, actions []mcpserver.DriveAction, firstIndex int) (mcpserver.DriveResult, error) {
	var res mcpserver.DriveResult
	sid, err := h.callSessionRPC(ctx, sessionID, "drive", map[string]any{
		"actions": actions,
	}, 15*time.Second, &res)
	if err != nil {
		return mcpserver.DriveResult{}, err
	}
	res.SessionID = sid
	if res.Steps == nil {
		res.Steps = []mcpserver.DriveStepResult{}
	}
	for i := range res.Steps {
		res.Steps[i].Index += firstIndex
	}
	return res, nil
}

// driveTrusted runs actions on a managed browser, one at a time.
func (h *AgentHub) driveTrusted(ctx context.Context, sid string, mb *ManagedBrowser, actions []mcpserver.DriveAction) (mcpserver.DriveResult, error) {
	ctx, cancel := context.WithTimeout(ctx, driveTimeout)
	defer cancel()
	mb.inputMu.Lock()
	defer mb.inputMu.Unlock()

	d := &driver{page: mb.page, client: mb.page.Client()}
	started := time.Now()
	res := mcpserver.DriveResult{SessionID: sid, Trusted: true, Passed: true, Steps: make([]mcpserver.DriveStepResult, 0, len(actions))}
	if err := d.ensureEvents(ctx, mb); err != nil {
		return mcpserver.DriveResult{}, err
	}
	for i, act := range actions {
		var step mcpserver.DriveStepResult
		if protocolAction(act.Type) {
			step = d.step(ctx, i, act)
		} else {
			inPage, err := h.driveInPage(ctx, sid, []mcpserver.DriveAction{act}, i)
			if err != nil {
				step = mcpserver.DriveStepResult{Index: i, Type: act.Type, Target: targetLabel(act), Error: err.Error()}
			} else if len(inPage.Steps) == 1 {
				step = inPage.Steps[0]
			} else {
				step = mcpserver.DriveStepResult{Index: i, Type: act.Type, Target: targetLabel(act), Error: "the page returned no result for the step"}
			}
		}
		res.Steps = append(res.Steps, step)
		if !step.Passed {
			res.Passed = false
			break
		}
	}
	if probe, err := d.probe(ctx); err == nil {
		res.Route = probe.Route
	}
	res.DurationMs = time.Since(started).Milliseconds()
	return res, nil
}

// sessionBrowser resolves a session ID (empty means the only session) and the
// managed browser behind it. The browser is nil for a tab a person opened.
func (h *AgentHub) sessionBrowser(sessionID string) (string, *ManagedBrowser, error) {
	h.mu.RLock()
	st, err := h.resolveSessionLocked(sessionID)
	var sid string
	if err == nil {
		sid = st.info.ID
	}
	h.mu.RUnlock()
	if err != nil {
		return "", nil, err
	}
	if h.browsers != nil {
		if mb, ok := h.browsers.BySession(sid); ok {
			return sid, mb, nil
		}
	}
	return sid, nil, nil
}

func targetLabel(act mcpserver.DriveAction) string {
	if act.Ref != "" {
		return "ref:" + act.Ref
	}
	return act.Selector
}

// driver performs the steps of one fw_drive call on a managed page.
type driver struct {
	page   *cdp.Session
	client *cdp.Client
}

// ensureEvents turns on the protocol events the steps report from, once per
// browser. Runtime and Log replay what they already saw when enabled, so this
// must happen before a step subscribes.
func (d *driver) ensureEvents(ctx context.Context, mb *ManagedBrowser) error {
	if mb.eventsOn {
		return nil
	}
	for _, domain := range []string{"Runtime", "Log"} {
		if err := d.page.Enable(ctx, domain); err != nil {
			return err
		}
	}
	mb.eventsOn = true
	return nil
}

func (d *driver) probe(ctx context.Context) (pageProbe, error) {
	var p pageProbe
	ev, err := d.page.Evaluate(ctx, probeExpr, false)
	if err != nil {
		return p, err
	}
	if ev.Exception != "" {
		return p, errors.New(ev.Exception)
	}
	return p, json.Unmarshal(ev.Value, &p)
}

// step runs one protocol action and reports it with the focus change, console
// errors and causal events it produced.
func (d *driver) step(ctx context.Context, index int, act mcpserver.DriveAction) mcpserver.DriveStepResult {
	started := time.Now()
	step := mcpserver.DriveStepResult{Index: index, Type: act.Type, Target: targetLabel(act), Trusted: true}
	before, probeErr := d.probe(ctx)
	if probeErr != nil {
		step.Error = "read the page before the step: " + probeErr.Error()
		return step
	}
	console := d.watchConsole()
	detail, hit, err := d.perform(ctx, act)
	// Let the effects land before reading them back, even when the step failed.
	if _, settleErr := d.page.Evaluate(ctx, settleExpr, true); settleErr != nil && err == nil {
		err = settleErr
	}
	step.ConsoleErrors = console()
	step.Detail, step.Hit = detail, hit
	if after, perr := d.probe(ctx); perr == nil {
		step.Focus = &mcpserver.DriveFocus{Before: before.Focus, After: after.Focus, Changed: before.Focus != after.Focus}
		step.Causal = newCausalEvents(before.Causal, after.Causal)
	}
	_ = d.page.ReleaseObjectGroup(ctx, driveObjectGroup) // handles also go when the page navigates
	if err != nil {
		step.Error = err.Error()
	} else {
		step.Passed = true
	}
	step.DurationMs = time.Since(started).Milliseconds()
	return step
}

// perform dispatches one protocol action. It returns the step's detail text and,
// for a pointer action, what the pointer reached.
func (d *driver) perform(ctx context.Context, act mcpserver.DriveAction) (string, *mcpserver.DriveHit, error) {
	switch act.Type {
	case "click", "doubleClick", "hover", "tap":
		return d.pointerAction(ctx, act)
	case "drag":
		return d.drag(ctx, act)
	case "swipe":
		return d.swipe(ctx, act)
	case "wheel":
		return d.wheel(ctx, act)
	case "focus":
		obj, err := d.element(ctx, act)
		if err != nil {
			return "", nil, err
		}
		return "", nil, d.focus(ctx, obj, act)
	case "type":
		return d.typeText(ctx, act)
	case "clear":
		return d.clear(ctx, act)
	case "key", "pressChord":
		return d.pressKey(ctx, act)
	case "paste":
		return d.paste(ctx, act)
	}
	return "", nil, fmt.Errorf("unsupported drive action: %s", act.Type)
}

// element finds the action's target element and returns a handle on it.
func (d *driver) element(ctx context.Context, act mcpserver.DriveAction) (string, error) {
	return d.findElement(ctx, act.Ref, act.Selector)
}

func (d *driver) findElement(ctx context.Context, ref, selector string) (string, error) {
	label := selector
	if ref != "" {
		label = "ref:" + ref
	}
	if ref == "" && selector == "" {
		return "", errors.New("the action needs a ref or selector")
	}
	obj, err := d.page.EvaluateObject(ctx, targetExpr(ref, selector), driveObjectGroup)
	if err != nil {
		return "", err
	}
	if obj.Exception != "" {
		return "", errors.New(obj.Exception)
	}
	if obj.Subtype != "node" || obj.ObjectID == "" {
		return "", fmt.Errorf("target not found: %s", label)
	}
	return obj.ObjectID, nil
}

// reach is where a pointer action goes and what is there.
type reach struct {
	x, y float64
	hit  *mcpserver.DriveHit
	obj  string // the target element, "" for a bare point
}

// aim finds the point a pointer action goes to: the centre of the target's
// visible box after scrolling it into view, or the explicit x and y. For a
// target it also hit tests the point.
func (d *driver) aim(ctx context.Context, act mcpserver.DriveAction, needTarget bool) (reach, error) {
	if act.Ref == "" && act.Selector == "" {
		if act.X != nil && act.Y != nil {
			return reach{x: float64(*act.X), y: float64(*act.Y)}, nil
		}
		if needTarget {
			return reach{}, errors.New("the action needs a ref or selector, or x and y")
		}
		p, err := d.probe(ctx)
		if err != nil {
			return reach{}, err
		}
		return reach{x: p.W / 2, y: p.H / 2}, nil
	}
	obj, err := d.element(ctx, act)
	if err != nil {
		return reach{}, err
	}
	x, y, err := d.centerOf(ctx, obj)
	if err != nil {
		return reach{}, fmt.Errorf("%s: %w", targetLabel(act), err)
	}
	hit, err := d.hitTest(ctx, obj, x, y)
	if err != nil {
		return reach{}, err
	}
	return reach{x: x, y: y, hit: hit, obj: obj}, nil
}

// centerOf scrolls the element into view and returns the centre of its first
// visible box, in viewport CSS pixels.
func (d *driver) centerOf(ctx context.Context, obj string) (float64, float64, error) {
	if err := d.page.ScrollIntoViewIfNeeded(ctx, obj); err != nil {
		return 0, 0, fmt.Errorf("cannot scroll into view: %w", err)
	}
	quads, err := d.page.ContentQuads(ctx, obj)
	if err != nil {
		return 0, 0, fmt.Errorf("no layout box: %w", err)
	}
	p, err := d.probe(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, q := range quads {
		if q.Area() < 1 {
			continue
		}
		if x, y := q.Center(); x >= 0 && y >= 0 && x < p.W && y < p.H {
			return x, y, nil
		}
		// The centre is off screen: use the middle of the part that shows.
		minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for i := 0; i < 8; i += 2 {
			minX, maxX = math.Min(minX, q[i]), math.Max(maxX, q[i])
			minY, maxY = math.Min(minY, q[i+1]), math.Max(maxY, q[i+1])
		}
		minX, minY = math.Max(minX, 0), math.Max(minY, 0)
		maxX, maxY = math.Min(maxX, p.W-1), math.Min(maxY, p.H-1)
		if minX < maxX && minY < maxY {
			return (minX + maxX) / 2, (minY + maxY) / 2, nil
		}
	}
	return 0, 0, errors.New("the element has no visible box (display none, zero size or outside the viewport)")
}

// hitTest asks the browser what is on top at the point and whether that is
// the target or inside it.
func (d *driver) hitTest(ctx context.Context, obj string, x, y float64) (*mcpserver.DriveHit, error) {
	hit := &mcpserver.DriveHit{X: x, Y: y}
	id, ok, err := d.page.NodeAtPoint(ctx, int(math.Round(x)), int(math.Round(y)))
	if err != nil {
		return nil, fmt.Errorf("hit test: %w", err)
	}
	if !ok {
		hit.Element, hit.Covered = "nothing", true
		return hit, nil
	}
	top, err := d.page.ResolveNode(ctx, id, driveObjectGroup)
	if err != nil {
		return nil, fmt.Errorf("hit test: %w", err)
	}
	res, err := d.page.CallFunctionOn(ctx, obj, hitFn, false, cdp.ObjectArg(top))
	if err != nil {
		return nil, fmt.Errorf("hit test: %w", err)
	}
	if res.Exception != "" {
		return nil, fmt.Errorf("hit test: %s", res.Exception)
	}
	var out struct {
		Inside bool   `json:"inside"`
		El     string `json:"el"`
	}
	if err := json.Unmarshal(res.Value, &out); err != nil {
		return nil, fmt.Errorf("hit test: %w", err)
	}
	hit.Element, hit.Covered = out.El, !out.Inside
	return hit, nil
}

// coveredError explains a pointer action that was not sent.
func coveredError(act mcpserver.DriveAction, hit *mcpserver.DriveHit) error {
	return fmt.Errorf("%s was not sent: %s is covered by %s at %s; close or move what covers it, or pass force:true to send it anyway",
		act.Type, targetLabel(act), hit.Element, describePoint(hit.X, hit.Y))
}

// focus focuses the element behind obj.
func (d *driver) focus(ctx context.Context, obj string, act mcpserver.DriveAction) error {
	if err := d.page.FocusNode(ctx, obj); err != nil {
		return fmt.Errorf("%s cannot take focus: %w", targetLabel(act), err)
	}
	return nil
}

// watchConsole starts collecting console errors, uncaught exceptions and
// browser error logs. The returned function stops collecting and returns them.
func (d *driver) watchConsole() func() []string {
	subs := []*cdp.Subscription{
		d.page.Subscribe("Runtime.consoleAPICalled", 64),
		d.page.Subscribe("Runtime.exceptionThrown", 64),
		d.page.Subscribe("Log.entryAdded", 64),
	}
	return func() []string {
		var out []string
		seen := make(map[string]bool)
		for _, sub := range subs {
			sub.Close()
			for ev := range sub.C {
				if msg := consoleErrorText(ev); msg != "" && !seen[msg] && len(out) < 10 {
					seen[msg] = true
					out = append(out, msg)
				}
			}
		}
		return out
	}
}

// consoleErrorText returns the message of an error event, or "" for any other.
func consoleErrorText(ev cdp.Event) string {
	switch ev.Method {
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
				Value       json.RawMessage `json:"value"`
				Description string          `json:"description"`
			} `json:"args"`
		}
		if json.Unmarshal(ev.Params, &p) != nil || (p.Type != "error" && p.Type != "assert") {
			return ""
		}
		parts := make([]string, 0, len(p.Args))
		for _, a := range p.Args {
			var s string
			if json.Unmarshal(a.Value, &s) == nil && s != "" {
				parts = append(parts, s)
			} else if a.Description != "" {
				parts = append(parts, a.Description)
			} else if len(a.Value) > 0 {
				parts = append(parts, string(a.Value))
			}
		}
		return clipText("console.error: " + strings.Join(parts, " "))
	case "Runtime.exceptionThrown":
		var p struct {
			ExceptionDetails struct {
				Text      string `json:"text"`
				Exception struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		if json.Unmarshal(ev.Params, &p) != nil {
			return ""
		}
		text := p.ExceptionDetails.Exception.Description
		if text == "" {
			text = p.ExceptionDetails.Text
		}
		return clipText("uncaught: " + text)
	case "Log.entryAdded":
		var p struct {
			Entry struct {
				Level string `json:"level"`
				Text  string `json:"text"`
				URL   string `json:"url"`
			} `json:"entry"`
		}
		if json.Unmarshal(ev.Params, &p) != nil || p.Entry.Level != "error" {
			return ""
		}
		if p.Entry.URL != "" {
			return clipText("log: " + p.Entry.Text + " (" + p.Entry.URL + ")")
		}
		return clipText("log: " + p.Entry.Text)
	}
	return ""
}

func clipText(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}
