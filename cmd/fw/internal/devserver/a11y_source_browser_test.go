package devserver

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// TestA11yFindingsNameTheirSource audits the fixture in a managed browser and checks
// that each finding's Via names the source that produced it: the page scan for
// contrast, duplicate IDs, missing focusability and the orphan form label (the scan
// checks label targets and runs first, so Chrome's Audits report of the same label
// is dropped as a duplicate), Chrome's accessibility tree for an unnamed button, and
// the Tab walk for the trap.
func TestA11yFindingsNameTheirSource(t *testing.T) {
	f := newA11yBrowser(t)
	res := f.audit("")
	want := map[string]string{
		"low-contrast":  viaPageJS,
		"duplicate-id":  viaPageJS,
		"not-focusable": viaPageJS,
		"missing-name":  viaChromeAX,
		"form-label":    viaPageJS,
		"focus-trap":    viaFocusWalk,
	}
	seen := map[string]string{}
	for _, fd := range res.Findings {
		if _, ok := want[fd.Kind]; ok {
			seen[fd.Kind] = fd.Via
		}
	}
	for kind, via := range want {
		got, ok := seen[kind]
		if !ok {
			t.Errorf("no %s finding in the fixture audit (findings %+v)", kind, res.Findings)
			continue
		}
		if got != via {
			t.Errorf("%s finding via %q, want %q", kind, got, via)
		}
	}
	for _, fd := range res.Findings {
		if fd.Via == "" {
			t.Errorf("%s finding %q has no source", fd.Kind, fd.Element)
		}
	}
}

// TestA11yManualTabIsRefusedInBrowser runs the audit on a tab a person opened. The
// audit needs Chrome's accessibility tree from a managed browser, so it refuses with
// the coded error and says how to get one.
func TestA11yManualTabIsRefusedInBrowser(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startNamedFixtureServer(t, "a11y_fixture")
	_, tabSID := openManualTab(t, ss)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := ss.srv.Hub().A11yAudit(ctx, tabSID, mcpserver.A11yAuditRequest{})
	if codeOf(err) != "FW-BROWSER-NOT-MANAGED" {
		t.Fatalf("A11yAudit on a person's tab: got %v, want FW-BROWSER-NOT-MANAGED", err)
	}
}
