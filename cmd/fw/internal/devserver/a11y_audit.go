package devserver

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

const (
	a11yAuditTimeout = 90 * time.Second
	// focusWalkMax bounds the Tab presses of one audit.
	focusWalkMax = 200
	// innerTabStops bounds the presses one element may keep focus for: a date
	// input has a tab stop per field, but an element that never lets go traps.
	innerTabStops = 8
	// auditIssueBuffer holds the issues replayed and reported during one audit.
	auditIssueBuffer = 1024
)

// Finding kinds of fw_a11y_audit that Go adds; the page scan names the others.
const (
	findingMissingName = "missing-name"
	findingBrokenRef   = "broken-aria-reference"
	findingFormLabel   = "form-label"
	findingElement     = "element-accessibility"
	findingFocusTrap   = "focus-trap"
	findingLowContrast = "low-contrast"
)

// Where a finding came from (A11yFinding.Via).
const (
	viaPageJS       = "page-js"       // the dev client's scan in the page
	viaChromeAX     = "chrome-ax"     // Chrome's accessibility tree
	viaChromeAudits = "chrome-audits" // Chrome's Audits.issueAdded
	viaFocusWalk    = "focus-walk"    // keys sent to the page while walking Tab
)

// closeControlName matches the name of a control that gets a user out of a dialog.
var closeControlName = regexp.MustCompile(`(?i)\b(close|cancel|dismiss|done)\b|^[x×✕✖]$`)

var _ mcpserver.AgentA11yHub = (*AgentHub)(nil)

// auditPage is what auditScanFn returns.
type auditPage struct {
	UnknownRef bool `json:"unknownRef"`
	Findings   []struct {
		Kind    string         `json:"kind"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
		Info    elementInfo    `json:"info"`
	} `json:"findings"`
	TabStops      []string `json:"tabStops"`
	Route         string   `json:"route"`
	ColorScheme   string   `json:"colorScheme"`
	ForcedColors  bool     `json:"forcedColors"`
	ReducedMotion bool     `json:"reducedMotion"`
}

// findingList collects findings once each, inside the audited element.
type findingList struct {
	list []mcpserver.A11yFinding
	via  string // the source stamped on each finding added
}

func (l *findingList) has(kind, ref string) bool {
	return slices.ContainsFunc(l.list, func(f mcpserver.A11yFinding) bool { return f.Kind == kind && f.Ref == ref })
}

func (l *findingList) add(kind, message string, info elementInfo, details map[string]any) {
	if info.Overlay || info.Skip || !info.InScope || l.has(kind, info.Ref) {
		return
	}
	l.list = append(l.list, mcpserver.A11yFinding{
		Kind: kind, Ref: info.Ref, Element: info.Element, Message: message,
		Component: info.Component, OwnerID: info.OwnerID, Source: info.Source, Details: details,
		Via: l.via,
	})
}

// nodeFault is a fault Chrome reports against a DOM node.
type nodeFault struct {
	node    int
	kind    string
	message string
	details map[string]any
	via     string
}

// A11yAudit implements mcpserver.AgentA11yHub. It needs a managed browser.
func (h *AgentHub) A11yAudit(ctx context.Context, sessionID string, req mcpserver.A11yAuditRequest) (mcpserver.A11yAudit, error) {
	h.awaitSessionGap(ctx, sessionID)
	sid, mb, err := h.sessionBrowser(sessionID)
	if err != nil {
		return mcpserver.A11yAudit{}, err
	}
	if mb == nil {
		return mcpserver.A11yAudit{}, newBrowserError(codeBrowserNotManaged,
			"session "+sid+" is a tab a person opened, and the audit needs Chrome's accessibility tree, which only a managed browser gives; open one with fw_browser_open and use its sessionId", nil)
	}
	ctx, cancel := context.WithTimeout(ctx, a11yAuditTimeout)
	defer cancel()
	// The focus walk sends keys, so it must not interleave with fw_drive.
	mb.inputMu.Lock()
	defer mb.inputMu.Unlock()
	return auditLocked(ctx, sid, mb, req)
}

// auditLocked runs the audit on mb. The caller holds mb.inputMu: fw_matrix holds
// it for the whole run and audits each cell this way.
func auditLocked(ctx context.Context, sid string, mb *ManagedBrowser, req mcpserver.A11yAuditRequest) (mcpserver.A11yAudit, error) {
	page := mb.page
	defer func() { _ = page.ReleaseObjectGroup(ctx, a11yObjectGroup) }() // handles also go when the page navigates

	var scan auditPage
	if err := callOnDocument(ctx, page, &scan, auditScanFn, req.Ref); err != nil {
		return mcpserver.A11yAudit{}, err
	}
	if scan.UnknownRef {
		return mcpserver.A11yAudit{}, newBrowserError("FW-MCP-INVALID-PARAMS", "no element has ref "+strconv.Quote(req.Ref)+"; take a new fw_snapshot", nil)
	}
	out := mcpserver.A11yAudit{
		SessionID: sid, Source: sourceChrome, Route: scan.Route,
		Environment: mcpserver.A11yEnvironment{ColorScheme: scan.ColorScheme, ForcedColors: scan.ForcedColors, ReducedMotion: scan.ReducedMotion},
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
	}
	found := &findingList{list: []mcpserver.A11yFinding{}, via: viaPageJS}
	for i := range scan.Findings {
		f := &scan.Findings[i]
		found.add(f.Kind, f.Message, f.Info, f.Details)
	}

	faults, err := unnamedNodes(ctx, page)
	if err != nil {
		return mcpserver.A11yAudit{}, err
	}
	issues, note, err := auditIssues(ctx, page)
	if err != nil {
		return mcpserver.A11yAudit{}, err
	}
	if note != "" {
		out.Notes = append(out.Notes, note)
	}
	if err := addNodeFaults(ctx, page, req.Ref, append(faults, issues...), found); err != nil {
		return mcpserver.A11yAudit{}, err
	}

	found.via = viaFocusWalk
	stops, notes, err := focusAudit(ctx, mb, req.Ref, scan.TabStops, found)
	if err != nil {
		return mcpserver.A11yAudit{}, err
	}
	out.FocusOrder, out.Findings = stops, found.list
	out.Notes = append(out.Notes, notes...)
	return out, nil
}

// unnamedNodes returns the interactive accessibility nodes with no name.
func unnamedNodes(ctx context.Context, page *cdp.Session) ([]nodeFault, error) {
	list, err := page.AXTree(ctx)
	if err != nil {
		return nil, err
	}
	var out []nodeFault
	for i := range list {
		n := &list[i]
		role := n.Role.String()
		if n.Ignored || n.BackendDOMNodeID == 0 || !axInteractiveRoles[role] || strings.TrimSpace(n.Name.String()) != "" {
			continue
		}
		out = append(out, nodeFault{node: n.BackendDOMNodeID, kind: findingMissingName,
			message: "this " + role + " has no accessible name", details: map[string]any{"role": role}, via: viaChromeAX})
	}
	return out, nil
}

// auditIssues collects Chrome's accessibility issues for the page. It uses a
// protocol session of its own: enabling Audits replays the stored issues there,
// and the telemetry collector's session stays as it is. Chrome reports form
// issues mostly for what the page held when it loaded, so the page scan checks
// label targets itself.
func auditIssues(ctx context.Context, page *cdp.Session) (faults []nodeFault, note string, err error) {
	target, err := page.CurrentTarget(ctx)
	if err != nil {
		return nil, "", err
	}
	audit, err := page.Client().Attach(ctx, target.TargetID)
	if err != nil {
		return nil, "", err
	}
	defer func() {
		// The session also ends with the browser, so a failed detach leaks nothing.
		_ = page.Client().DetachFromTarget(context.WithoutCancel(ctx), audit.ID())
	}()
	// Chrome's Audits domain sends form-label issues here. On the Chrome build
	// probed for #139 it sent no colour-contrast or duplicate-id issue: Enable
	// replayed only two form-label issues, and Audits.checkContrast answered
	// FW-CDP-UNSUPPORTED. Contrast and duplicate IDs therefore stay with the
	// page scan (fwContrast and the duplicate-id check in a11y_scripts.go), which
	// is also why a contrast issue from Audits is only accepted, never required.
	sub := audit.Subscribe(cdp.EventAuditIssueAdded, auditIssueBuffer)
	defer sub.Close()
	if err := audit.Enable(ctx, "Audits"); err != nil {
		if cdp.CodeOf(err) == cdp.CodeUnsupported {
			return nil, "this browser has no Audits domain, so its own issues were not read", nil
		}
		return nil, "", err
	}
	faults = drainIssues(sub)
	if sub.Dropped() > 0 {
		note = "the browser reported more issues than one audit reads; fix these and audit again"
	}
	return faults, note, nil
}

// drainIssues reads the issues delivered so far. Events sent before a command's
// reply are delivered before the call returns, so none are still on the way.
func drainIssues(sub *cdp.Subscription) []nodeFault {
	var out []nodeFault
	for {
		select {
		case ev, ok := <-sub.C:
			if !ok {
				return out
			}
			if f, ok := contrastFault(ev.Params); ok {
				out = append(out, f)
				continue
			}
			issue, err := cdp.DecodeAuditIssue(ev.Params)
			if err != nil {
				continue
			}
			if f, ok := issueFault(issue); ok {
				out = append(out, f)
			}
		default:
			return out
		}
	}
}

// issueFault turns an accessibility-related issue into a fault and drops the rest.
func issueFault(issue cdp.AuditIssue) (nodeFault, bool) {
	d := issue.Details
	switch {
	case d.Generic != nil:
		typ := d.Generic.ErrorType
		if !strings.HasPrefix(typ, "Form") || !strings.Contains(typ, "Label") {
			return nodeFault{}, false
		}
		return nodeFault{node: d.Generic.ViolatingNodeID, kind: findingFormLabel,
			message: "Chrome reports " + typ, details: map[string]any{"errorType": typ}, via: viaChromeAudits}, true
	case d.ElementAccessibility != nil:
		e := d.ElementAccessibility
		return nodeFault{node: e.NodeID, kind: findingElement,
			message: "Chrome reports " + e.Reason, details: map[string]any{"reason": e.Reason}, via: viaChromeAudits}, true
	}
	return nodeFault{}, false
}

// addNodeFaults finds the elements of Chrome's faults and adds them, folding the
// ones that restate a fault the element already has.
func addNodeFaults(ctx context.Context, page *cdp.Session, scopeRef string, faults []nodeFault, found *findingList) error {
	ids := make([]int, 0, len(faults))
	want := make([]bool, 0, len(faults))
	for _, f := range faults {
		if f.node != 0 {
			ids = append(ids, f.node)
			want = append(want, true)
		}
	}
	infos, err := describeNodes(ctx, page, ids, want, scopeRef)
	if err != nil {
		return err
	}
	for _, f := range faults {
		info, ok := infos[f.node]
		if !ok {
			continue
		}
		broken := found.has(findingBrokenRef, info.Ref)
		switch {
		case f.kind == findingMissingName && broken:
			for i := range found.list {
				if found.list[i].Kind == findingBrokenRef && found.list[i].Ref == info.Ref {
					found.list[i].Message += "; the element has no accessible name"
				}
			}
		case f.kind == findingFormLabel && (broken || found.has(findingMissingName, info.Ref)):
		default:
			found.via = f.via
			found.add(f.kind, f.message, info, f.details)
		}
	}
	return nil
}

// focusWalker presses Tab on a managed page and reads where focus lands.
type focusWalker struct {
	d *driver
}

func (w focusWalker) press(ctx context.Context, key string) (elementInfo, error) {
	var stop elementInfo
	c, err := parseChord(key)
	if err != nil {
		return stop, err
	}
	if err := w.d.sendChord(ctx, c); err != nil {
		return stop, err
	}
	if _, err := w.d.page.Evaluate(ctx, settleExpr, true); err != nil {
		return stop, err
	}
	err = evalInto(ctx, w.d.page, focusStopExpr, &stop)
	return stop, err
}

// focusAudit walks the tab order from the top of the page. A walk that starts to
// repeat without passing both ends of the page is a focus trap unless Escape, a
// close control or Shift+Tab leads out of it.
func focusAudit(ctx context.Context, mb *ManagedBrowser, scopeRef string, tabStops []string, found *findingList) (order []mcpserver.A11yFocusStop, notes []string, err error) {
	order = []mcpserver.A11yFocusStop{}
	if len(tabStops) == 0 {
		return order, nil, nil
	}
	page := mb.page
	if err := evalInto(ctx, page, walkStartExpr, nil); err != nil {
		return nil, nil, err
	}
	defer func() {
		if endErr := evalInto(context.WithoutCancel(ctx), page, walkEndExpr, nil); endErr != nil && err == nil {
			err = endErr
		}
	}()
	w := focusWalker{d: &driver{page: page, client: page.Client()}}

	limit := min(4*len(tabStops)+20, focusWalkMax)
	seen := make(map[string]int, len(tabStops))
	var stops []elementInfo
	loopStart, inner, presses := -1, 0, 0
	for presses = range limit {
		stop, err := w.press(ctx, "Tab")
		if err != nil {
			return nil, nil, err
		}
		if stop.Body {
			if len(stops) > 0 {
				break
			}
			continue
		}
		if stop.Overlay {
			continue
		}
		if n := len(stops); n > 0 && stops[n-1].Ref == stop.Ref && inner < innerTabStops {
			inner++
			continue
		}
		inner = 0
		if at, ok := seen[stop.Ref]; ok {
			loopStart = at
			break
		}
		seen[stop.Ref] = len(stops)
		stops = append(stops, stop)
		if stop.InScope {
			order = append(order, mcpserver.A11yFocusStop{Ref: stop.Ref, Element: stop.Element, Role: stop.Role, Name: stop.Name})
		}
	}
	if loopStart < 0 && presses == focusWalkMax-1 {
		notes = append(notes, "the focus walk stopped after "+strconv.Itoa(focusWalkMax)+" tab stops")
	}
	if loopStart < 0 {
		return order, notes, nil
	}

	loop := make([]string, 0, len(stops)-loopStart)
	closable := false
	for _, s := range stops[loopStart:] {
		loop = append(loop, s.Ref)
		// A close button may show only an aria-hidden "×". It lacks a name, which is
		// a finding of its own, but it still leads out.
		closable = closable || closeControlName.MatchString(s.Name) || closeControlName.MatchString(s.Text)
	}
	// A natural wrap passes the first and the last tab stop of the page.
	if slices.Contains(loop, tabStops[0]) && slices.Contains(loop, tabStops[len(tabStops)-1]) {
		return order, notes, nil
	}
	if closable {
		return order, notes, nil
	}
	var box elementInfo
	if err := callOnDocument(ctx, page, &box, trapContainerFn, scopeRef, loop); err != nil {
		return nil, nil, err
	}
	leaves := func(key string, presses int) (bool, error) {
		for range presses + innerTabStops {
			stop, err := w.press(ctx, key)
			if err != nil {
				return false, err
			}
			if stop.Body || !slices.Contains(loop, stop.Ref) {
				return true, nil
			}
		}
		return false, nil
	}
	out, err := leaves("Shift+Tab", len(loop)+1)
	if err != nil || out {
		return order, notes, err
	}
	notes = append(notes, "pressed Escape to test a focus loop for an exit")
	if _, err := w.press(ctx, "Escape"); err != nil {
		return nil, nil, err
	}
	if out, err = leaves("Tab", len(loop)+1); err != nil || out {
		return order, notes, err
	}
	found.add(findingFocusTrap, "Tab and Shift+Tab stay inside this element, Escape does not release focus and it has no close control", box, map[string]any{"loop": loop})
	return order, notes, nil
}

// contrastFault reads a colour-contrast issue from an Audits.issueAdded event.
// cdp.DecodeAuditIssue decodes only the generic and element-accessibility details,
// so this reads colorContrastIssueDetails itself, with the protocol's field names
// (nodeId, contrastRatio, thresholdAA). The page scan stays the contrast source
// on the probed Chrome; a contrast issue from Chrome is used only when it arrives,
// and the page scan's finding for the same element wins (findingList.has).
func contrastFault(params json.RawMessage) (nodeFault, bool) {
	var ev struct {
		Issue struct {
			Details struct {
				Contrast *struct {
					NodeID        int     `json:"nodeId"`
					ContrastRatio float64 `json:"contrastRatio"`
					ThresholdAA   float64 `json:"thresholdAA"`
				} `json:"colorContrastIssueDetails"`
			} `json:"details"`
		} `json:"issue"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.Issue.Details.Contrast == nil {
		return nodeFault{}, false
	}
	c := ev.Issue.Details.Contrast
	if c.NodeID == 0 {
		return nodeFault{}, false
	}
	return nodeFault{node: c.NodeID, kind: findingLowContrast, via: viaChromeAudits,
		message: fmt.Sprintf("Chrome reports text contrast %.2f:1, below %.1f:1", c.ContrastRatio, c.ThresholdAA),
		details: map[string]any{"contrastRatio": c.ContrastRatio, "thresholdAA": c.ThresholdAA}}, true
}
