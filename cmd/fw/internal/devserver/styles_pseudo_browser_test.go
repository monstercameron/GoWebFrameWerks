package devserver

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// TestStylesForcedPseudoStatesInManagedBrowser forces :hover, :active and :checked
// on a real page (CDP CSS.forcePseudoState) and checks that fw_styles reports the
// state's rule, and the unforced value once the force is gone.
func TestStylesForcedPseudoStatesInManagedBrowser(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss, lines := startFwdevFixture(t, "pseudo_app")
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "pseudo-test", "reason": "test", "ttlSec": 300}))
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": lease["leaseId"]}))
	sid, _ := open["sessionId"].(string)
	t.Cleanup(func() {
		ss.tool(t, "fw_browser_close", map[string]any{"leaseId": lease["leaseId"], "sessionId": sid})
	})
	dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "selectorVisible", "selector": "#agree", "timeoutMs": 60000}))

	styles := func(t *testing.T, selector string, pseudo []string, prop string) mcpserver.StyleProperty {
		t.Helper()
		args := map[string]any{"sessionId": sid, "selector": selector, "properties": []string{prop}}
		if len(pseudo) > 0 {
			args["pseudo"] = pseudo
		}
		return propertyOf(t, stylesCall[mcpserver.StylesReport](t, ss, "fw_styles", args), prop)
	}

	for _, tc := range []struct {
		name     string
		pseudo   string
		selector string
		prop     string
		base     string
		forced   string
		mark     string
	}{
		{"hover", ":hover", "#press", "background-color", "rgb(1, 1, 1)", "rgb(2, 2, 2)", "press"},
		{"active", ":active", "#press", "background-color", "rgb(1, 1, 1)", "rgb(3, 3, 3)", "press"},
		{"checked", ":checked", "#agree", "outline-style", "none", "solid", "checked"},
	} {
		t.Run("forced "+tc.name+" changes the result and is removed after the call", func(t *testing.T) {
			if p := styles(t, tc.selector, nil, tc.prop); p.Computed != tc.base {
				t.Fatalf("unforced %s = %q, want %q", tc.prop, p.Computed, tc.base)
			}
			forced := styles(t, tc.selector, []string{tc.pseudo}, tc.prop)
			if forced.Computed != tc.forced || forced.Unforced != tc.base {
				t.Errorf("forced %s = %q (unforced %q), want %q (unforced %q)", tc.prop, forced.Computed, forced.Unforced, tc.forced, tc.base)
			}
			if forced.Source != lines[tc.mark] {
				t.Errorf("forced rule source = %q, want %q", forced.Source, lines[tc.mark])
			}
			if p := styles(t, tc.selector, nil, tc.prop); p.Computed != tc.base {
				t.Errorf("after the call %s = %q, want the force gone (%q)", tc.prop, p.Computed, tc.base)
			}
		})
	}
}
