package devserver

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// TestPageEnvironmentReadsAPageWithoutADocumentElement reads the environment of
// a page whose root element is gone, as a page can be while its document is
// being replaced. The read must not fail: fw_emulate reads the environment
// before and after every change, and a throw there breaks the whole call.
func TestPageEnvironmentReadsAPageWithoutADocumentElement(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startMatrixFixture(t)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "nodoc-test", "reason": "test", "ttlSec": 300}))
	leaseID, _ := lease["leaseId"].(string)
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID}))
	sid, _ := open["sessionId"].(string)
	mb, ok := ss.srv.Browsers().BySession(sid)
	if !ok {
		t.Fatalf("no managed browser for session %q", sid)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := mb.CDP().Evaluate(ctx, `document.removeChild(document.documentElement)`, false); err != nil {
		t.Fatalf("remove the root element: %v", err)
	}
	if _, err := readPageEnvironment(ctx, mb.CDP()); err != nil {
		t.Fatalf("readPageEnvironment on a page with no root element: %v", err)
	}
	if env := ss.tool(t, "fw_emulate", map[string]any{"leaseId": leaseID, "sessionId": sid, "colorScheme": "dark"}); env["ok"] == false {
		t.Fatalf("fw_emulate on a page with no root element failed: %v", env)
	}
}
