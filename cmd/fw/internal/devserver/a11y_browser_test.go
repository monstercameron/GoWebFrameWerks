package devserver

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// newA11yBrowser opens testdata/a11y_fixture, a page with one of each fault
// fw_a11y_audit reports, in a managed browser.
func newA11yBrowser(t *testing.T) *fixtureBrowser {
	t.Helper()
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startNamedFixtureServer(t, "a11y_fixture")
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "a11y-test", "reason": "test", "ttlSec": 300}))
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": lease["leaseId"]}))
	sid, _ := open["sessionId"].(string)
	mb, ok := ss.srv.Browsers().BySession(sid)
	if !ok {
		t.Fatalf("no managed browser for session %q", sid)
	}
	f := &fixtureBrowser{t: t, ss: ss, sid: sid, mb: mb}
	f.waitFixture()
	f.baselineReducedMotion = prefersReducedMotion(t, mb)
	return f
}

// idOfRef returns the DOM id of the element a ref names.
func (f *fixtureBrowser) idOfRef(ref string) string {
	f.t.Helper()
	q, _ := json.Marshal(ref)
	return f.evalString(`((window.__FW_REFS__.get(` + string(q) + `) || {}).id || "")`)
}

// prefersReducedMotion reports whether the browser itself asks for reduced
// motion. A machine whose operating system has animations turned off (a
// Windows CI runner) opens Chrome with prefers-reduced-motion: reduce, and the
// product promises the browser's own environment until it is told otherwise.
func prefersReducedMotion(t *testing.T, mb *ManagedBrowser) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ev, err := mb.CDP().Evaluate(ctx, `matchMedia("(prefers-reduced-motion: reduce)").matches`, false)
	if err != nil || ev.Exception != "" {
		t.Fatalf("read prefers-reduced-motion: %v %s", err, ev.Exception)
	}
	return string(ev.Value) == "true"
}

// emulate sets the colour scheme and forced-colours media features.
func (f *fixtureBrowser) emulate(scheme, forced string) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := f.mb.CDP().Call(ctx, "Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
		{"name": "prefers-color-scheme", "value": scheme},
		{"name": "forced-colors", "value": forced},
	}}, nil)
	if err != nil {
		f.t.Fatalf("emulate %s, forced-colors %s: %v", scheme, forced, err)
	}
}

func (f *fixtureBrowser) audit(ref string) mcpserver.A11yAudit {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := f.ss.srv.Hub().A11yAudit(ctx, f.sid, mcpserver.A11yAuditRequest{Ref: ref})
	if err != nil {
		f.t.Fatalf("A11yAudit: %v", err)
	}
	return res
}

// summarize renders findings as "kind #id component source" lines, sorted.
func (f *fixtureBrowser) summarize(findings []mcpserver.A11yFinding) []string {
	f.t.Helper()
	out := make([]string, 0, len(findings))
	for _, x := range findings {
		out = append(out, x.Kind+" #"+f.idOfRef(x.Ref)+" "+x.Component+" "+x.Source)
	}
	slices.Sort(out)
	return out
}

func snapshotNodes(nodes []mcpserver.DOMSnapshotNode) []mcpserver.DOMSnapshotNode {
	var out []mcpserver.DOMSnapshotNode
	for _, n := range nodes {
		out = append(out, n)
		out = append(out, snapshotNodes(n.Children)...)
	}
	return out
}

func TestA11yInManagedBrowser(t *testing.T) {
	f := newA11yBrowser(t)
	seeded := []string{
		"broken-aria-reference #broken fixture.SaveBar fixture/savebar.go:12",
		"duplicate-id #dup fixture.Ids fixture/ids.go:16",
		"focus-trap #trap fixture.Stuck fixture/stuck.go:18",
		"form-label #orphan fixture.Orphan fixture/orphan.go:19",
		"hidden-focusable #hid fixture.Hidden fixture/hidden.go:17",
		"low-contrast #grey fixture.Notice fixture/notice.go:14",
		"missing-name #icon fixture.IconBar fixture/iconbar.go:11",
		"not-focusable #fake fixture.FakeButton fixture/fakebutton.go:13",
	}

	t.Run("fw_snapshot is Chrome's tree with working refs", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		snap, err := f.ss.srv.Hub().Snapshot(ctx, f.sid, false)
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		if snap.Source != "chrome" || snap.Route != "/" || snap.RefCount == 0 {
			t.Errorf("got source %q route %q refCount %d, want chrome, / and refs", snap.Source, snap.Route, snap.RefCount)
		}
		byID := map[string]mcpserver.DOMSnapshotNode{}
		for _, n := range snapshotNodes(snap.Nodes) {
			if n.Ref != "" {
				if id := f.idOfRef(n.Ref); id != "" {
					byID[id] = n
				}
			}
		}
		for _, tc := range []struct{ id, role, name string }{
			{"icon", "button", ""},
			// The ID aria-labelledby names is missing, so Chrome falls back to the content.
			{"broken", "button", "Save"},
			{"fake", "button", "Fake button"},
			{"good", "textbox", "Email address"},
			{"trap", "dialog", "Stuck"},
		} {
			if got := byID[tc.id]; got.Role != tc.role || got.Name != tc.name {
				t.Errorf("#%s: got role %q name %q, want %q %q", tc.id, got.Role, got.Name, tc.role, tc.name)
			}
		}
		if _, ok := byID["hid"]; ok {
			t.Errorf("got a node for the button under aria-hidden, want none")
		}
		if got := byID["good"].Properties["focusable"]; got != true {
			t.Errorf("#good focusable: got %v, want true", got)
		}

		// The page's own builder names the same element with the same ref.
		var page mcpserver.DOMSnapshot
		if _, err := f.ss.srv.Hub().callSessionRPC(ctx, f.sid, "snapshot", map[string]any{}, 10*time.Second, &page); err != nil {
			t.Fatalf("page snapshot: %v", err)
		}
		if got, want := findRef(page.Nodes, "Email address"), byID["good"].Ref; got != want || want == "" {
			t.Errorf("ref of #good: page builder got %q, want Chrome's %q", got, want)
		}
		// Both builders take a control's name from the label around it.
		if got, want := findRef(page.Nodes, "Agree to terms"), byID["wrap"].Ref; got != want || want == "" {
			t.Errorf("page builder's ref named by a wrapping label: got %q, want %q", got, want)
		}
	})

	for _, mode := range []struct{ name, scheme, forced string }{
		{"light", "light", "none"},
		{"dark", "dark", "none"},
		{"forced colours", "light", "active"},
	} {
		t.Run("fw_a11y_audit finds each fault once in "+mode.name, func(t *testing.T) {
			f.emulate(mode.scheme, mode.forced)
			f.reset()
			res := f.audit("")
			if got := f.summarize(res.Findings); !slices.Equal(got, seeded) {
				t.Errorf("findings:\ngot  %s\nwant %s\nnotes %v", strings.Join(got, "\n     "), strings.Join(seeded, "\n     "), res.Notes)
			}
			want := mcpserver.A11yEnvironment{ColorScheme: mode.scheme, ForcedColors: mode.forced == "active", ReducedMotion: f.baselineReducedMotion}
			if res.Environment != want || res.Source != "chrome" {
				t.Errorf("got environment %+v source %q, want %+v chrome", res.Environment, res.Source, want)
			}
			order := make([]string, 0, len(res.FocusOrder))
			for _, s := range res.FocusOrder {
				order = append(order, f.idOfRef(s.Ref))
			}
			if wantOrder := []string{"icon", "broken", "good", "wrap", "when", "hid", "t1", "t2"}; !slices.Equal(order, wantOrder) {
				t.Errorf("focus order: got %v, want %v", order, wantOrder)
			}
			if got := f.evalString(`document.activeElement.tagName`); got != "BODY" {
				t.Errorf("focus after the audit: got %s, want BODY, where it was", got)
			}
		})
	}
	f.emulate("light", "none")

	t.Run("Chrome's own form issues are read", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		faults, note, err := auditIssues(ctx, f.mb.CDP())
		if err != nil {
			t.Fatalf("auditIssues: %v", err)
		}
		if !slices.ContainsFunc(faults, func(n nodeFault) bool { return n.kind == findingFormLabel && n.node != 0 }) {
			t.Errorf("got faults %+v (note %q), want Chrome's form-label issue for the orphan label", faults, note)
		}
	})

	t.Run("ref limits the findings to one element", func(t *testing.T) {
		f.reset()
		all := f.audit("")
		i := slices.IndexFunc(all.Findings, func(x mcpserver.A11yFinding) bool { return x.Kind == "low-contrast" })
		if i < 0 {
			t.Fatalf("got findings %+v, want a low-contrast one", all.Findings)
		}
		res := f.audit(all.Findings[i].Ref)
		if got, want := f.summarize(res.Findings), seeded[5:6]; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		_, err := f.ss.srv.Hub().A11yAudit(context.Background(), f.sid, mcpserver.A11yAuditRequest{Ref: "e9999"})
		if codeOf(err) != "FW-MCP-INVALID-PARAMS" {
			t.Errorf("unknown ref: got %v, want FW-MCP-INVALID-PARAMS", err)
		}
	})

	t.Run("a dialog that Escape leaves is not a trap", func(t *testing.T) {
		f.reset()
		f.eval(`window.__escapeReleases = true`)
		defer f.eval(`window.__escapeReleases = false`)
		// The date input's inner tab stops are no trap either.
		for _, x := range f.audit("").Findings {
			if x.Kind == "focus-trap" {
				t.Errorf("got %+v, want no focus trap", x)
			}
		}
	})

	t.Run("fw_component returns the component's subtree", func(t *testing.T) {
		data := dataOf(t, f.ss.tool(t, "fw_component", map[string]any{"ownerId": 6, "includeScreenshot": false}))
		raw, _ := json.Marshal(data["accessibility"])
		var got componentA11y
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		var names []string
		for _, n := range snapshotNodes(got.Nodes) {
			if n.Role == "textbox" || n.Role == "checkbox" {
				// Chrome keeps the source whitespace of a wrapping label's text
				// (" Agree to terms"); whitespace is not part of the name.
				names = append(names, n.Role+" "+strconv.Quote(strings.TrimSpace(n.Name)))
			}
		}
		if want := []string{`textbox "Email address"`, `checkbox "Agree to terms"`}; got.Source != "chrome" || !slices.Equal(names, want) {
			t.Errorf("got source %q controls %v (%s), want chrome %v", got.Source, names, raw, want)
		}
	})
}

func TestA11yNeedsManagedBrowser(t *testing.T) {
	hub := NewAgentHub("tok", "127.0.0.1:3000", 3000, 1)
	hub.RegisterSession(mcpserver.SessionInfo{ID: "tab-1"})
	ctx := context.Background()
	_, err := hub.A11yAudit(ctx, "tab-1", mcpserver.A11yAuditRequest{})
	if codeOf(err) != "FW-BROWSER-NOT-MANAGED" || !strings.Contains(err.Error(), "managed browser") {
		t.Errorf("A11yAudit on a manual tab: got %v, want FW-BROWSER-NOT-MANAGED naming a managed browser", err)
	}
	if _, err := hub.ComponentAccessibility(ctx, "tab-1", 1); err == nil || !strings.Contains(err.Error(), "requires managed session") {
		t.Errorf("ComponentAccessibility on a manual tab: got %v, want requires managed session", err)
	}
}
