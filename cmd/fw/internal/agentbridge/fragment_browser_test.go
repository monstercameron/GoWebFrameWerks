package agentbridge_test

import (
	"os"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// writeFragmentApp scaffolds the RawFragment fixture.
func writeFragmentApp(t *testing.T, fw, work string) string {
	t.Helper()
	return scaffoldFixture(t, fw, work, "fragment", "ui/app.go", "server/main.go")
}

// TestRawFragmentInManagedBrowser runs the RawFragment fixture under `fw dev` in
// a managed browser. The server-rendered page holds every fragment between its
// markers, with no wrapper. After hydration the fragments keep their place at
// the edges of text, as several roots, as table rows, next to marker-looking
// comments and as nothing. An IfElse replaces one, and a keyed For swaps two
// rows. fw_console must report no FW-HYDRATE entry.
func TestRawFragmentInManagedBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs an app in a browser; skipped with -short")
	}
	browser := cdp.FindBrowser()
	if browser == "" {
		if os.Getenv("FW_REQUIRE_BROWSER") == "1" {
			t.Fatal("FW_REQUIRE_BROWSER=1 but no Chrome, Chromium or Edge was found (set FW_CHROME)")
		}
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	f := startDevFixtureWith(t, browser, writeFragmentApp)

	page := fetchText(t, "http://"+f.info.Addr+"/")
	if n := strings.Count(page, "<!--fw:rf-->"); n != 9 {
		t.Errorf("server-rendered page has %d fragment starts, want 9 (eight fragments, three of them list rows)", n)
	}
	if strings.Contains(page, `<div id="prose"><div`) {
		t.Errorf("server-rendered prose has a wrapper around its fragment")
	}
	for _, want := range []string{"lead <!--fw:rf--><b>bold</b> text<!--/fw:rf--> tail", "<tr><td>r1</td></tr>"} {
		if !strings.Contains(page, want) {
			t.Errorf("server-rendered page lacks %q", want)
		}
	}

	f.info.MCPURL = "http://" + f.info.Addr + "/_fw/mcp"
	s := &session{c: &httpClient{info: f.info}, calls: map[string]int{}}
	var lease struct {
		LeaseID string `json:"leaseId"`
	}
	s.ok(t, "fw_lease_acquire", map[string]any{"holder": "fragment-proof", "reason": "test", "ttlSec": 300}, &lease)
	s.lease = lease.LeaseID
	defer s.call(t, "fw_lease_release", nil)
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	s.ok(t, "fw_browser_open", map[string]any{"viewport": map[string]any{"width": 800, "height": 600}}, &opened)
	s.sid = opened.SessionID
	defer s.call(t, "fw_browser_close", map[string]any{"sessionId": s.sid})

	s.ok(t, "fw_wait_for", map[string]any{"condition": "textPresent", "text": "root-b"}, nil)
	s.drive(t,
		map[string]any{"type": "assertText", "selector": "#prose", "text": "lead bold text tail"},
		map[string]any{"type": "assertText", "selector": "#tbl", "text": "r1r2"},
		map[string]any{"type": "assertText", "selector": "#roots", "text": "root-amidroot-b"},
		map[string]any{"type": "assertText", "selector": "#marker", "text": "look"},
		map[string]any{"type": "assertText", "selector": "#swap", "text": "off"},
		map[string]any{"type": "assertText", "selector": "#list", "text": "a1b2c3"},
	)
	s.drive(t, map[string]any{"type": "click", "selector": "#toggle"})
	s.ok(t, "fw_wait_for", map[string]any{"condition": "textPresent", "text": "extra"}, nil)
	s.drive(t, map[string]any{"type": "assertText", "selector": "#swap", "text": "onextra"})
	s.drive(t, map[string]any{"type": "click", "selector": "#swapkeys"})
	s.drive(t, map[string]any{"type": "assertText", "selector": "#list", "text": "c3b2a1"})

	for _, e := range s.console(t, map[string]any{}).Entries {
		if strings.HasPrefix(e.Code, "FW-HYDRATE") || strings.HasPrefix(e.Code, "FW-SEC") {
			t.Errorf("fw_console reports %s: %s", e.Code, e.Text)
		}
	}
}
