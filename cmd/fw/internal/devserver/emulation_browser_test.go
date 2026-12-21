package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// matrixFixtureHTML overflows only below 500px, clips a line only in dark mode
// and, through its script, logs an error only in Arabic.
const matrixFixtureHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>matrix fixture</title>
<link rel="stylesheet" href="/fixture.css">
</head><body>
<h1>Fixture</h1>
<div class="wide" id="wide"></div>
<p class="dark-only" id="clip">this long line of text is cut off only in the dark</p>
<script src="/_fw/dev/client.js"></script>
<script src="/fixture.js"></script></body></html>`

const matrixFixtureCSS = `.wide { width: 500px; height: 10px; }
@media (prefers-color-scheme: dark) { .dark-only { width: 60px; overflow: hidden; white-space: nowrap; } }
`

const matrixFixtureJS = `if (navigator.language.indexOf("ar") === 0) console.error("translation missing in Arabic");
`

func startMatrixFixture(t *testing.T) *startedServer {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, matrixFixtureHTML)
	})
	mux.HandleFunc("/fixture.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, matrixFixtureJS)
	})
	mux.HandleFunc("/fixture.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		_, _ = io.WriteString(w, matrixFixtureCSS)
	})
	// A missing icon would be a console error in every cell.
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	return startFixtureDevServer(t, upstream.URL)
}

func seenBy(t *testing.T, data map[string]any) mcpserver.PageEnvironment {
	t.Helper()
	raw, err := json.Marshal(data["page"])
	if err != nil {
		t.Fatal(err)
	}
	var page mcpserver.PageEnvironment
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestEmulateAndMatrixInARealBrowser(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startMatrixFixture(t)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "emulate-test", "reason": "test", "ttlSec": 300}))
	leaseID, _ := lease["leaseId"].(string)
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{
		"leaseId": leaseID, "viewport": map[string]any{"width": 1000, "height": 700}, "colorScheme": "light",
	}))
	sid, _ := open["sessionId"].(string)
	emulate := func(args map[string]any) map[string]any {
		t.Helper()
		args["leaseId"], args["sessionId"] = leaseID, sid
		return ss.tool(t, "fw_emulate", args)
	}

	mb, ok := ss.srv.Browsers().BySession(sid)
	if !ok {
		t.Fatalf("no managed browser for session %q", sid)
	}
	// The browser opens in its own environment, which has reduced motion on when
	// the operating system has animations off.
	osReducedMotion := prefersReducedMotion(t, mb)
	before := seenBy(t, dataOf(t, emulate(map[string]any{})))
	if before.Width != 1000 || before.Dark || before.ReducedMotion != osReducedMotion || !before.Online {
		t.Fatalf("got %+v, want the environment the browser was opened with", before)
	}

	got := seenBy(t, dataOf(t, emulate(map[string]any{
		"width": 375, "colorScheme": "dark", "reducedMotion": true, "contrast": "more", "touch": true,
		"locale": "ar-EG", "timezone": "Asia/Tokyo", "cpuThrottle": 2, "network": "offline", "visionDeficiency": "protanopia",
	})))
	if got.Width != 375 || !got.Dark || !got.ReducedMotion || !got.MoreContrast || !got.CoarsePointer ||
		got.Language != "ar-EG" || got.Timezone != "Asia/Tokyo" || got.Online {
		t.Errorf("got %+v, want the narrow dark offline Arabic environment", got)
	}
	// A later change keeps the fields it does not name.
	got = seenBy(t, dataOf(t, emulate(map[string]any{"forcedColors": true, "network": "none"})))
	if got.Width != 375 || !got.Dark || !got.ForcedColors || !got.Online {
		t.Errorf("got %+v, want forced colors added and the network restored", got)
	}
	got = seenBy(t, dataOf(t, emulate(map[string]any{"reset": true})))
	if got != before {
		t.Errorf("after reset got %+v, want %+v", got, before)
	}
	if env := emulate(map[string]any{"timezone": "Not/AZone"}); env["ok"] != false {
		t.Errorf("unknown timezone: got %v, want a failure", env)
	}
	if env := emulate(map[string]any{"colorScheme": "sepia"}); env["code"] != "FW-MCP-INVALID-PARAMS" {
		t.Errorf("colorScheme sepia: got %v, want FW-MCP-INVALID-PARAMS", env)
	}

	// The matrix: each fault shows up in exactly the cells that have its cause.
	args := map[string]any{
		"leaseId": leaseID, "sessionId": sid,
		"axes":   map[string]any{"colorScheme": []any{"light", "dark"}, "locale": []any{"en-US", "ar-EG"}, "width": []any{375, 768}},
		"checks": []any{"screenshot", "overflow", "console", "text", "layoutShift"},
	}
	res := matrixResult(t, ss.tool(t, "fw_matrix", args))
	if res.Total != 8 || res.Skipped != 0 || res.Errors != 0 {
		t.Fatalf("got %+v, want 8 cells that all ran", res)
	}
	for _, cell := range res.Cells {
		var dark, arabic, narrow = string(cell.Env["colorScheme"]) == `"dark"`, string(cell.Env["locale"]) == `"ar-EG"`, string(cell.Env["width"]) == "375"
		var checks []string
		for _, f := range cell.Findings {
			checks = append(checks, f.Check)
		}
		var want []string
		if narrow {
			want = append(want, "overflow")
		}
		if dark {
			want = append(want, "text")
		}
		if arabic {
			want = append(want, "console")
		}
		if !slices.Equal(checks, want) {
			t.Errorf("cell %s %s: got findings %v %+v, want %v", cell.ID, cell.Screenshot, checks, cell.Findings, want)
		}
		if info, err := os.Stat(filepath.Join(res.Dir, cell.Screenshot)); err != nil || info.Size() == 0 {
			t.Errorf("cell %s screenshot %q: %v", cell.ID, cell.Screenshot, err)
		}
	}
	if _, err := os.Stat(filepath.Join(res.Dir, "matrix.json")); err != nil {
		t.Errorf("matrix.json: %v", err)
	}
	if rel, err := filepath.Rel(ss.dir, res.Dir); err != nil || !strings.HasPrefix(filepath.ToSlash(rel), ".fw/matrix/run-") {
		t.Errorf("got output in %s, want .fw/matrix/run-* under the project", res.Dir)
	}
	// Nothing of the last cell is left in the session.
	if after := seenBy(t, dataOf(t, emulate(map[string]any{}))); after != before {
		t.Errorf("after the matrix got %+v, want %+v", after, before)
	}

	// The stdio bridge reaches both tools; give the lease back so it can take one.
	dataOf(t, ss.tool(t, "fw_lease_release", map[string]any{"leaseId": leaseID}))
	remote := mcpserver.NewRemoteHub(ss.dir)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dark := "dark"
	er, err := remote.Emulate(ctx, sid, mcpserver.EmulateRequest{EmulationChange: mcpserver.EmulationChange{ColorScheme: &dark}})
	if err != nil || !er.Page.Dark || er.State.ColorScheme != "dark" {
		t.Errorf("RemoteHub.Emulate got %+v, %v", er, err)
	}
	mreq, err := mcpserver.ParseMatrixRequest(map[string]any{"axes": map[string]any{"width": []any{375}}, "checks": []any{"overflow"}})
	if err != nil {
		t.Fatal(err)
	}
	// No sessionId: a fresh browser, closed afterwards.
	mres, err := remote.Matrix(ctx, mreq)
	if err != nil || mres.Total != 1 || mres.Failed != 1 {
		t.Errorf("RemoteHub.Matrix got %+v, %v; want one failing cell", mres, err)
	}
	if list, err := remote.ListBrowsers(ctx); err != nil || len(list) != 1 {
		t.Errorf("got browsers %+v, %v; want only the one the test opened", list, err)
	}

	// A tab a person opened has no protocol connection.
	ss.srv.Hub().RegisterSession(mcpserver.SessionInfo{ID: "manual-tab"})
	var coded interface{ FWCode() string }
	_, err = remote.Emulate(ctx, "manual-tab", mcpserver.EmulateRequest{Reset: true})
	if err == nil || !errors.As(err, &coded) || coded.FWCode() != "FW-BROWSER-NOT-MANAGED" {
		t.Errorf("Emulate on a manual tab got %v, want FW-BROWSER-NOT-MANAGED", err)
	}
	mreq.SessionID = "manual-tab"
	_, err = remote.Matrix(ctx, mreq)
	if err == nil || !errors.As(err, &coded) || coded.FWCode() != "FW-BROWSER-NOT-MANAGED" {
		t.Errorf("Matrix on a manual tab got %v, want FW-BROWSER-NOT-MANAGED", err)
	}

	// Closing the session discards the overrides: the next browser has none.
	if err := remote.CloseBrowser(ctx, sid); err != nil {
		t.Fatalf("CloseBrowser: %v", err)
	}
	fresh, err := remote.OpenBrowser(ctx, mcpserver.BrowserOpenRequest{})
	if err != nil {
		t.Fatalf("OpenBrowser: %v", err)
	}
	er, err = remote.Emulate(ctx, fresh.SessionID, mcpserver.EmulateRequest{})
	if err != nil || er.State != (mcpserver.EmulationState{}) || er.Page.Language == "ar-EG" || er.Page.Width == 375 {
		t.Errorf("a new session got %+v, %v; want nothing emulated", er, err)
	}
}

func matrixResult(t *testing.T, env map[string]any) mcpserver.MatrixResult {
	t.Helper()
	raw, err := json.Marshal(dataOf(t, env))
	if err != nil {
		t.Fatal(err)
	}
	var res mcpserver.MatrixResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func TestMatrixOutputKeepsTheLastRuns(t *testing.T) {
	root := t.TempDir()
	var last string
	for range keepMatrixRuns + 3 {
		dir, err := newMatrixDir(root)
		if err != nil {
			t.Fatal(err)
		}
		last = dir
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != keepMatrixRuns {
		t.Errorf("got %d runs, want %d", len(entries), keepMatrixRuns)
	}
	if _, err := os.Stat(last); err != nil {
		t.Errorf("the newest run is gone: %v", err)
	}
}

func TestAxisLabel(t *testing.T) {
	for _, tc := range []struct{ name, axis, value, want string }{
		{"string", "locale", `"ar-EG"`, "ar-EG"},
		{"number", "width", `375`, "375"},
		{"on", "reducedMotion", `true`, "reducedMotion"},
		{"off", "reducedMotion", `false`, "no-reducedMotion"},
		{"path characters", "timezone", `"Asia/Tokyo"`, "Asia_Tokyo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := axisLabel(tc.axis, json.RawMessage(tc.value)); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
