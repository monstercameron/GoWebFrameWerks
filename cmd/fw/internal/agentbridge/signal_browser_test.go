package agentbridge_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// listedSignal is one entry of fw_signal_list.
type listedSignal struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
	Auto  bool   `json:"auto"`
}

// writeSignalApp scaffolds the automatic signal name fixture.
func writeSignalApp(t *testing.T, fw, work string) string {
	t.Helper()
	return scaffoldFixture(t, fw, work, "signals", "ui/app.go", "server/main.go")
}

// fixtureLines returns the line of each marker comment in the signal fixture.
func fixtureLines(t *testing.T) func(marker string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "signals", "ui", "app.go"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	return func(marker string) string {
		t.Helper()
		for i, l := range lines {
			if strings.HasSuffix(l, "// "+marker) {
				return "ui/app.go:" + strconv.Itoa(i+1)
			}
		}
		t.Fatalf("no line marked %q", marker)
		return ""
	}
}

// pageSignals polls fw_signal_list until the fixture's signals are listed, which
// a page that is loading or reloading does not do yet.
func pageSignals(t *testing.T, s *session) []listedSignal {
	t.Helper()
	var list []listedSignal
	eventually(t, 2*time.Minute, "fw_signal_list to show the page", func() bool {
		r := s.call(t, "fw_signal_list", map[string]any{})
		if !r.OK {
			return false
		}
		var res struct {
			Signals []listedSignal `json:"signals"`
		}
		if err := json.Unmarshal(r.Data, &res); err != nil {
			t.Fatalf("fw_signal_list: decode %.300s: %v", r.Data, err)
		}
		list = res.Signals
		return slices.ContainsFunc(list, func(v listedSignal) bool { return v.Key == "named" })
	})
	return list
}

// appNames returns the sorted names of the fixture's own signals. The list also
// holds the signals the framework creates for itself.
func appNames(list []listedSignal) []string {
	var out []string
	for _, v := range list {
		if v.Key == "named" || strings.HasPrefix(v.Key, "ui/app.go:") {
			out = append(out, v.Key)
		}
	}
	slices.Sort(out)
	return out
}

// TestAutomaticSignalNamesInManagedBrowser runs the fixture under `fw dev` in a
// managed browser. fw_signal_list shows each automatic name with its variable
// and the explicit name without the auto mark; fw_signal_set by automatic name
// changes the page; a hundred signals from a loop and every list row take one
// entry each, also after rows are added; and a reload lists the same names.
func TestAutomaticSignalNamesInManagedBrowser(t *testing.T) {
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
	at := fixtureLines(t)
	f := startDevFixtureWith(t, browser, writeSignalApp)
	f.info.MCPURL = "http://" + f.info.Addr + "/_fw/mcp"
	s := &session{c: &httpClient{info: f.info}, calls: map[string]int{}}
	var lease struct {
		LeaseID string `json:"leaseId"`
	}
	s.ok(t, "fw_lease_acquire", map[string]any{"holder": "signal-proof", "reason": "test", "ttlSec": 300}, &lease)
	s.lease = lease.LeaseID
	defer s.call(t, "fw_lease_release", nil)
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	s.ok(t, "fw_browser_open", map[string]any{"viewport": map[string]any{"width": 800, "height": 600}}, &opened)
	s.sid = opened.SessionID
	defer s.call(t, "fw_browser_close", map[string]any{"sessionId": s.sid})
	s.ok(t, "fw_wait_for", map[string]any{"condition": "textPresent", "text": "Add"}, nil)

	want := []string{
		"named",
		at("define") + " menuOpen",
		at("field") + " p.zoom",
		at("literal") + " title",
		at("pair") + " left",
		at("pair") + "#2 right",
		at("loop") + " scratch",
		at("row") + " picked",
	}
	slices.Sort(want)
	list := pageSignals(t, s)
	if got := appNames(list); !slices.Equal(got, want) {
		t.Fatalf("fw_signal_list names:\n got %q\nwant %q", got, want)
	}
	for _, v := range list {
		if v.Key == "named" && v.Auto {
			t.Errorf("explicit name is marked automatic")
		}
		if strings.HasPrefix(v.Key, "ui/app.go:") && !v.Auto {
			t.Errorf("automatic name %q is not marked automatic", v.Key)
		}
	}

	// By the listed name, and by the bare location.
	s.ok(t, "fw_signal_set", map[string]any{"key": at("define") + " menuOpen", "value": true}, nil)
	s.drive(t, map[string]any{"type": "assertText", "selector": "#menu", "text": "true"})
	s.ok(t, "fw_signal_set", map[string]any{"key": at("pair") + "#2", "value": 77}, nil)
	s.drive(t, map[string]any{"type": "assertText", "selector": "#pair", "text": "10/77"})
	var got listedSignal
	s.ok(t, "fw_signal_get", map[string]any{"key": at("field") + " p.zoom"}, &got)
	if got.Key != at("field")+" p.zoom" || got.Value != float64(1) {
		t.Errorf("fw_signal_get by automatic name = %+v, want value 1", got)
	}

	s.drive(t, map[string]any{"type": "click", "selector": "#add"}, map[string]any{"type": "click", "selector": "#add"})
	s.ok(t, "fw_wait_for", map[string]any{"condition": "textPresent", "text": "r5"}, nil)
	if after := appNames(pageSignals(t, s)); !slices.Equal(after, want) {
		t.Errorf("names after adding rows:\n got %q\nwant %q", after, want)
	}

	s.ok(t, "fw_reload", map[string]any{"hard": true}, nil)
	// The state from before the reload is gone once the new page lists.
	eventually(t, 2*time.Minute, "the reloaded page", func() bool {
		r := s.call(t, "fw_signal_get", map[string]any{"key": at("pair") + "#2"})
		return r.OK && strings.Contains(string(r.Data), `"value":20`)
	})
	if after := appNames(pageSignals(t, s)); !slices.Equal(after, want) {
		t.Errorf("names after a reload:\n got %q\nwant %q", after, want)
	}
}
