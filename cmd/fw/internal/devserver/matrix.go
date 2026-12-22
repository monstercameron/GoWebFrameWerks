package devserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

const (
	// keepMatrixRuns is how many matrix runs stay on disk; older ones are removed.
	keepMatrixRuns = 5
	// cellTimeout bounds one cell, so a hung page cannot use the whole budget.
	cellTimeout = 30 * time.Second
	// loadQuietMs is the network silence that counts a reloaded page as loaded.
	loadQuietMs = 200
	// layoutShiftLimit is the cumulative layout shift Core Web Vitals calls good.
	layoutShiftLimit = 0.1
	// maxFindingDetails caps the elements or entries listed by one finding.
	maxFindingDetails = 5
)

// appReadyExpr is true once a page that loads Wasm has mounted its app.
const appReadyExpr = `window.__FW_WASM_READY__ === true || !performance.getEntriesByType("resource").some(function(e){ return e.name.indexOf(".wasm") >= 0; })`

// domQuietExpr resolves once the document has not changed for 100ms, or after
// two seconds for a page that never stops changing.
const domQuietExpr = `new Promise(function(done){
  var quiet, finished = false;
  var observer = new MutationObserver(function(){ clearTimeout(quiet); quiet = setTimeout(finish, 100); });
  function finish(){
    if (finished) return;
    finished = true; observer.disconnect(); clearTimeout(quiet); clearTimeout(cap);
    var frames = 0, fallback = setTimeout(function(){ done(true); }, 250);
    (function frame(){ if (++frames > 2) { clearTimeout(fallback); done(true); } else requestAnimationFrame(frame); })();
  }
  var cap = setTimeout(finish, 2000);
  observer.observe(document, {subtree: true, childList: true, attributes: true, characterData: true});
  quiet = setTimeout(finish, 100);
})`

// elementNameJS names an element compactly: tag, id, classes and box.
const elementNameJS = `function name(el){
  var s = el.tagName.toLowerCase();
  if (el.id) s += "#" + el.id;
  if (typeof el.className === "string" && el.className.trim()) s += "." + el.className.trim().split(/\s+/).slice(0, 2).join(".");
  var r = el.getBoundingClientRect();
  return s + " (x " + Math.round(r.left) + ", width " + Math.round(r.width) + ")";
}`

// overflowExpr reports horizontal page scroll and the innermost elements that
// reach outside the viewport without a clipping or scrolling ancestor.
const overflowExpr = `(function(){
  ` + elementNameJS + `
  var root = document.documentElement, scroller = document.scrollingElement || root, width = root.clientWidth;
  var amount = scroller.scrollWidth - width;
  if (amount <= 1 || !document.body) return {amount: 0, viewport: width, elements: []};
  function clipped(el){
    for (var p = el.parentElement; p && p !== document.body && p !== root; p = p.parentElement) {
      if (getComputedStyle(p).overflowX !== "visible") return true;
    }
    return false;
  }
  var out = Array.prototype.filter.call(document.body.getElementsByTagName("*"), function(el){
    var r = el.getBoundingClientRect();
    return r.width > 0 && (r.right > width + 1 || r.left < -1) && !clipped(el);
  }).slice(0, 500);
  var inner = out.filter(function(el){ return !out.some(function(o){ return o !== el && el.contains(o); }); });
  return {amount: Math.round(amount), viewport: width, elements: inner.slice(0, 5).map(name)};
})()`

// clippedTextExpr reports elements whose own text is cut off.
const clippedTextExpr = `(function(){
  ` + elementNameJS + `
  if (!document.body) return [];
  var found = [];
  var all = document.body.getElementsByTagName("*");
  for (var i = 0; i < all.length && found.length < 5; i++) {
    var el = all[i];
    if (el.clientWidth <= 1 || el.scrollWidth <= el.clientWidth + 1) continue;
    var own = Array.prototype.some.call(el.childNodes, function(n){ return n.nodeType === 3 && n.textContent.trim(); });
    if (!own) continue;
    var o = getComputedStyle(el).overflowX;
    if (o === "hidden" || o === "clip") found.push(name(el));
  }
  return found;
})()`

// layoutShiftSettleMs is how long the layout-shift check watches after the page
// has gone quiet. Content that arrives on a timer or after a fetch moves things
// after the DOM has settled, so a shorter window misses it.
const layoutShiftSettleMs = 800

// layoutShiftExpr sums the layout shifts since the page loaded, after settleMs.
func layoutShiftExpr(settleMs int) string {
	return `new Promise(function(done){
  var total = 0;
  function add(list){ list.forEach(function(e){ if (!e.hadRecentInput) total += e.value; }); }
  try {
    var observer = new PerformanceObserver(function(l){ add(l.getEntries()); });
    observer.observe({type: "layout-shift", buffered: true});
    setTimeout(function(){ add(observer.takeRecords()); observer.disconnect(); done(total); }, ` + strconv.Itoa(settleMs) + `);
  } catch (e) { done(0); }
})`
}

// Matrix implements mcpserver.AgentEmulateHub. It runs every combination of the
// request's axes on top of the page's current environment, one at a time, and
// puts that environment back afterwards.
func (h *AgentHub) Matrix(ctx context.Context, req mcpserver.MatrixRequest) (mcpserver.MatrixResult, error) {
	if h.browsers == nil {
		return mcpserver.MatrixResult{}, errNoBrowsers
	}
	cells, err := req.Cells()
	if err != nil {
		return mcpserver.MatrixResult{}, err
	}
	started := time.Now()
	deadline := started.Add(time.Duration(req.TimeoutMs) * time.Millisecond)

	var target string
	sessionID := req.SessionID
	if sessionID == "" {
		info, err := h.browsers.Open(ctx, mcpserver.BrowserOpenRequest{URL: req.URL})
		if err != nil {
			return mcpserver.MatrixResult{}, err
		}
		sessionID = info.SessionID
		defer func() {
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revertTimeout)
			defer cancel()
			if err := h.browsers.Close(cctx, sessionID); err != nil {
				h.browsers.emit(Event{Type: "browser-error", Message: err.Error()})
			}
		}()
	} else if req.URL != "" {
		if target, err = h.browsers.resolveURL(req.URL); err != nil {
			return mcpserver.MatrixResult{}, err
		}
	}
	mb, err := h.emulationTarget(sessionID, "fw_matrix")
	if err != nil {
		return mcpserver.MatrixResult{}, err
	}
	mb.inputMu.Lock()
	defer mb.inputMu.Unlock()

	dir, err := newMatrixDir(h.browsers.artifacts)
	if err != nil {
		return mcpserver.MatrixResult{}, newBrowserError(codeEmulate, "create the matrix output directory", err)
	}
	res := mcpserver.MatrixResult{SessionID: sessionID, Dir: dir, Total: len(cells), Cells: make([]mcpserver.MatrixCell, 0, len(cells))}

	before := mb.env
	if target != "" {
		if err := h.loadPage(ctx, mb, target); err != nil {
			return mcpserver.MatrixResult{}, err
		}
	}
	width := len(strconv.Itoa(len(cells)))
	for i, values := range cells {
		n := strconv.Itoa(i + 1)
		cell := mcpserver.MatrixCell{ID: "c" + strings.Repeat("0", width-len(n)) + n, Env: values}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			cell.Status, cell.Error = mcpserver.CellSkipped, "the time budget ran out"
		} else {
			cellStart := time.Now()
			end := cellStart.Add(cellTimeout)
			if deadline.Before(end) {
				end = deadline
			}
			cctx, cancel := context.WithDeadline(ctx, end)
			err := h.runCell(cctx, sessionID, mb, req, before, dir, &cell)
			cancel()
			cell.DurationMs = time.Since(cellStart).Milliseconds()
			switch {
			case err != nil && !time.Now().Before(deadline):
				cell.Status, cell.Error = mcpserver.CellSkipped, "the time budget ran out"
			case err != nil:
				cell.Status, cell.Error = mcpserver.CellError, err.Error()
			case len(cell.Findings) > 0:
				cell.Status = mcpserver.CellFail
			default:
				cell.Status = mcpserver.CellPass
			}
		}
		switch cell.Status {
		case mcpserver.CellPass:
			res.Passed++
		case mcpserver.CellFail:
			res.Failed++
		case mcpserver.CellError:
			res.Errors++
		default:
			res.Skipped++
		}
		res.Cells = append(res.Cells, cell)
	}

	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revertTimeout)
	defer cancel()
	if err := mb.setEnvironment(rctx, before); err != nil {
		return mcpserver.MatrixResult{}, newBrowserError(codeEmulate, "restore the environment after the matrix", err)
	}
	// A borrowed session goes back to a page loaded in its own environment.
	if req.SessionID != "" && req.Reload {
		if err := h.loadPage(rctx, mb, ""); err != nil {
			return mcpserver.MatrixResult{}, newBrowserError(codeEmulate, "reload the page after the matrix", err)
		}
	}
	res.DurationMs = time.Since(started).Milliseconds()
	if err := writeMatrixReport(dir, res); err != nil {
		return mcpserver.MatrixResult{}, newBrowserError(codeEmulate, "write matrix.json", err)
	}
	// The report on disk keeps what every page saw; the reply only where it matters.
	for i := range res.Cells {
		if res.Cells[i].Status == mcpserver.CellPass {
			res.Cells[i].Page = nil
		}
	}
	return res, nil
}

// runCell puts the page into one combination of the axes and runs the checks.
// The caller holds mb.inputMu.
func (h *AgentHub) runCell(ctx context.Context, sid string, mb *ManagedBrowser, req mcpserver.MatrixRequest, base mcpserver.EmulationState, dir string, cell *mcpserver.MatrixCell) error {
	env := base
	for _, axis := range req.Axes {
		change, err := axis.Change(cell.Env[axis.Name])
		if err != nil {
			return err
		}
		if env, err = change.Apply(env); err != nil {
			return err
		}
	}
	since := mb.store.Console(telemetry.ConsoleQuery{Limit: 1}).LastSeq
	if req.Reload {
		// The page loads before the network is restricted: an offline or slow
		// cell checks the running app, not whether it can be downloaded.
		load := env
		load.Network = ""
		if err := mb.setEnvironment(ctx, load); err != nil {
			return err
		}
		if err := h.loadPage(ctx, mb, ""); err != nil {
			return err
		}
	}
	if err := mb.setEnvironment(ctx, env); err != nil {
		return err
	}
	var settled bool
	if err := evaluateInto(ctx, mb.page, domQuietExpr, true, &settled); err != nil {
		return err
	}
	seen, err := readPageEnvironment(ctx, mb.page)
	if err != nil {
		return err
	}
	cell.Page = &seen

	if slices.Contains(req.Checks, "layoutShift") && req.Reload {
		var total float64
		if err := evaluateInto(ctx, mb.page, layoutShiftExpr(layoutShiftSettleMs), true, &total); err != nil {
			return err
		}
		if total > layoutShiftLimit {
			cell.Findings = append(cell.Findings, mcpserver.MatrixFinding{Check: "layoutShift",
				Message: "cumulative layout shift " + strconv.FormatFloat(total, 'f', 3, 64) + " while loading"})
		}
	}
	if slices.Contains(req.Checks, "overflow") {
		var o struct {
			Amount   int      `json:"amount"`
			Viewport int      `json:"viewport"`
			Elements []string `json:"elements"`
		}
		if err := evaluateInto(ctx, mb.page, overflowExpr, false, &o); err != nil {
			return err
		}
		if o.Amount > 0 {
			cell.Findings = append(cell.Findings, mcpserver.MatrixFinding{Check: "overflow",
				Message: "the page scrolls sideways in a " + strconv.Itoa(o.Viewport) + "px viewport", Details: o.Elements})
		}
	}
	if slices.Contains(req.Checks, "text") {
		var clipped []string
		if err := evaluateInto(ctx, mb.page, clippedTextExpr, false, &clipped); err != nil {
			return err
		}
		if len(clipped) > 0 {
			cell.Findings = append(cell.Findings, mcpserver.MatrixFinding{Check: "text", Message: "text is cut off", Details: clipped})
		}
		if err := mb.collector.Sync(ctx); err != nil {
			return err
		}
		cell.Findings = append(cell.Findings, untranslatedFindings(mb.store.Console(telemetry.ConsoleQuery{Since: since}).Entries)...)
	}
	if slices.Contains(req.Checks, "screenshot") {
		name, err := writeCellScreenshot(ctx, mb.page, dir, req, cell)
		if err != nil {
			return err
		}
		cell.Screenshot = name
	}
	if len(req.Components) > 0 {
		if err := h.matrixComponentShots(ctx, sid, dir, cell.ID, req.Components, cell); err != nil {
			return err
		}
	}
	if slices.Contains(req.Checks, "console") {
		if err := mb.collector.Sync(ctx); err != nil {
			return err
		}
		if f, ok := consoleFinding(withoutUntranslated(mb.store.Console(telemetry.ConsoleQuery{Level: "warn", Since: since}).Entries)); ok {
			cell.Findings = append(cell.Findings, f)
		}
	}
	if slices.Contains(req.Checks, "a11y") {
		// Last: the focus walk moves focus, which the other checks should not see.
		findings, err := matrixA11yFindings(ctx, mb)
		if err != nil {
			return err
		}
		cell.Findings = append(cell.Findings, findings...)
	}
	return nil
}

func consoleFinding(entries []telemetry.ConsoleEntry) (mcpserver.MatrixFinding, bool) {
	if len(entries) == 0 {
		return mcpserver.MatrixFinding{}, false
	}
	f := mcpserver.MatrixFinding{Check: "console", Message: "console warnings or errors"}
	for _, e := range entries {
		line := e.Level + " (" + e.Source + "): " + telemetry.Truncate(e.Text, 200)
		if len(f.Details) < maxFindingDetails && !slices.Contains(f.Details, line) {
			f.Details = append(f.Details, line)
		}
	}
	return f, true
}

// loadPage reloads the page, or navigates to target, and waits until the new
// document has loaded, its requests have settled, its app has mounted and its
// dev client has reconnected. Only the document load is required: the other
// waits are bounded and a page that never satisfies them is checked as it is.
func (h *AgentHub) loadPage(ctx context.Context, mb *ManagedBrowser, target string) error {
	if _, err := mb.page.Evaluate(ctx, "window.__fwStale = true", false); err != nil {
		return err
	}
	if target == "" {
		if err := mb.page.Reload(ctx); err != nil {
			return err
		}
	} else {
		nav, err := mb.page.Navigate(ctx, target)
		if err != nil {
			return err
		}
		if nav.ErrorText != "" {
			return newBrowserError(codeEmulate, "the browser could not load "+target+": "+nav.ErrorText, nil)
		}
	}
	if err := pollPage(ctx, mb.page, `!window.__fwStale && document.readyState === "complete"`); err != nil {
		return newBrowserError(codeEmulate, "the page did not finish loading", err)
	}
	idle, cancelIdle := context.WithTimeout(ctx, 3*time.Second)
	defer cancelIdle()
	var wait telemetry.WaitResult
	// A page that polls is never idle; it is checked anyway.
	_ = waitOnStore(idle, mb.store, telemetry.WaitRequest{Condition: telemetry.WaitNetworkIdle, QuietMs: loadQuietMs}, &wait)
	ready, cancelReady := context.WithTimeout(ctx, 5*time.Second)
	defer cancelReady()
	// A Wasm page that sets no ready flag is checked after the wait.
	_ = pollPage(ready, mb.page, appReadyExpr)
	connected, cancelConnected := context.WithTimeout(ctx, 3*time.Second)
	defer cancelConnected()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for !h.sessionConnected(mb.sessionID) {
		select {
		case <-connected.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

// pollPage evaluates expression until it is true or ctx ends. Errors while the
// page is between documents are expected and retried.
func pollPage(ctx context.Context, page *cdp.Session, expression string) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		ev, err := page.Evaluate(ctx, expression, false)
		if err == nil && ev.Exception == "" && string(ev.Value) == "true" {
			return nil
		}
		if cdp.CodeOf(err) == cdp.CodeClosed {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// writeCellScreenshot stores the cell's PNG and returns its file name, which
// says which combination it shows.
func writeCellScreenshot(ctx context.Context, page *cdp.Session, dir string, req mcpserver.MatrixRequest, cell *mcpserver.MatrixCell) (string, error) {
	data, err := page.CaptureScreenshot(ctx, cdp.ScreenshotOptions{FullPage: req.FullPage})
	if err != nil {
		return "", err
	}
	png, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", newBrowserError(codeEmulate, "the browser returned a damaged screenshot", err)
	}
	name := cell.ID
	for _, axis := range req.Axes {
		name += "-" + axisLabel(axis.Name, cell.Env[axis.Name])
	}
	name = telemetry.Truncate(name, 100) + ".png"
	if err := os.WriteFile(filepath.Join(dir, name), png, 0o600); err != nil {
		return "", newBrowserError(codeEmulate, "write a screenshot", err)
	}
	return name, nil
}

// axisLabel is the part of a file name for one axis value.
func axisLabel(axis string, value json.RawMessage) string {
	var v any
	if err := json.Unmarshal(value, &v); err != nil {
		return axis
	}
	var label string
	switch t := v.(type) {
	case string:
		label = t
	case float64:
		label = strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		label = axis
		if !t {
			label = "no-" + axis
		}
	}
	return strings.Map(func(r rune) rune {
		if r == '-' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '_'
	}, label)
}

// newMatrixDir creates the output directory of one run under root and removes
// the oldest runs, so repeated runs do not fill the disk.
func newMatrixDir(root string) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	var runs []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "run-") {
			runs = append(runs, e.Name())
		}
	}
	slices.Sort(runs) // the names start with the time, so this is oldest first
	for len(runs) >= keepMatrixRuns {
		if err := os.RemoveAll(filepath.Join(root, runs[0])); err != nil {
			return "", err
		}
		runs = runs[1:]
	}
	return os.MkdirTemp(root, "run-"+time.Now().UTC().Format("20060102T150405.000")+"-")
}

func writeMatrixReport(dir string, res mcpserver.MatrixResult) error {
	raw, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "matrix.json"), raw, 0o600)
}
