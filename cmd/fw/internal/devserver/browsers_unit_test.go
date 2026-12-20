package devserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

func newTestManager(t *testing.T, max int) *BrowserManager {
	t.Helper()
	hub := NewAgentHub("tok", "127.0.0.1:3000", 3000, 1)
	return NewBrowserManager(BrowserManagerOptions{
		Hub:         hub,
		BaseURL:     func() string { return "http://127.0.0.1:3000" },
		Max:         max,
		ProfileRoot: t.TempDir(),
	})
}

func codeOf(err error) string {
	var coded interface{ FWCode() string }
	if errors.As(err, &coded) {
		return coded.FWCode()
	}
	return ""
}

func TestResolveBrowserURL(t *testing.T) {
	m := newTestManager(t, 0)
	tests := []struct {
		name, in, want string
		wantErr        bool
	}{
		{"empty is the root", "", "http://127.0.0.1:3000/", false},
		{"path", "/about", "http://127.0.0.1:3000/about", false},
		{"path with query and fragment", "/a?b=1#c", "http://127.0.0.1:3000/a?b=1#c", false},
		{"same-origin absolute", "http://127.0.0.1:3000/x", "http://127.0.0.1:3000/x", false},
		{"other host", "http://example.com/", "", true},
		{"other port", "http://127.0.0.1:9/", "", true},
		{"scheme-relative", "//example.com/x", "", true},
		{"relative path", "about", "", true},
		{"javascript scheme", "javascript:alert(1)", "", true},
		{"file scheme", "file:///etc/passwd", "", true},
		{"userinfo", "http://u:p@127.0.0.1:3000/", "", true},
		{"bad escape", "/%zz", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := m.resolveURL(tc.in)
			if tc.wantErr {
				if codeOf(err) != "FW-BROWSER-LAUNCH" {
					t.Fatalf("got %q, %v; want FW-BROWSER-LAUNCH", got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestBrowserManagerWithoutBrowsers(t *testing.T) {
	m := newTestManager(t, 0)
	if m.max != DefaultMaxBrowsers {
		t.Errorf("got max %d, want the default %d", m.max, DefaultMaxBrowsers)
	}
	if got := m.List(); len(got) != 0 {
		t.Errorf("List = %v, want empty", got)
	}
	if err := m.Close(context.Background(), "nope"); codeOf(err) != "FW-BROWSER-UNKNOWN" {
		t.Errorf("Close(unknown) = %v, want FW-BROWSER-UNKNOWN", err)
	}
	if _, ok := m.BySession("nope"); ok {
		t.Errorf("BySession(unknown) found a browser")
	}
	if err := m.CloseAll(); err != nil {
		t.Errorf("CloseAll on an empty manager: %v", err)
	}
	if _, err := m.Open(context.Background(), mcpserver.BrowserOpenRequest{}); codeOf(err) != "FW-BROWSER-LAUNCH" {
		t.Errorf("Open after CloseAll = %v, want FW-BROWSER-LAUNCH (shutting down)", err)
	}
	m.reopen()
	if m.closed {
		t.Errorf("reopen left the manager closed")
	}
}

func TestBrowserManagerEnforcesCapBeforeLaunching(t *testing.T) {
	m := newTestManager(t, 2)
	m.launch = nil // a launch would panic: the cap must refuse first
	m.mu.Lock()
	m.pending = 2
	m.mu.Unlock()
	_, err := m.Open(context.Background(), mcpserver.BrowserOpenRequest{})
	if codeOf(err) != "FW-BROWSER-LIMIT" {
		t.Fatalf("Open at the cap = %v, want FW-BROWSER-LIMIT", err)
	}
}

func TestHubWithoutManager(t *testing.T) {
	hub := NewAgentHub("tok", "127.0.0.1:3000", 3000, 1)
	ctx := context.Background()
	if _, err := hub.OpenBrowser(ctx, mcpserver.BrowserOpenRequest{}); !errors.Is(err, errNoBrowsers) {
		t.Errorf("OpenBrowser = %v, want errNoBrowsers", err)
	}
	if err := hub.CloseBrowser(ctx, "x"); !errors.Is(err, errNoBrowsers) {
		t.Errorf("CloseBrowser = %v, want errNoBrowsers", err)
	}
	if _, err := hub.ListBrowsers(ctx); !errors.Is(err, errNoBrowsers) {
		t.Errorf("ListBrowsers = %v, want errNoBrowsers", err)
	}
}

func TestSnapshotScreenshotNeedsManagedBrowser(t *testing.T) {
	hub := NewAgentHub("tok", "127.0.0.1:3000", 3000, 1)
	hub.RegisterSession(mcpserver.SessionInfo{ID: "tab-1"})
	_, err := hub.Snapshot(context.Background(), "tab-1", true)
	if codeOf(err) != "FW-BROWSER-NOT-MANAGED" {
		t.Fatalf("manual tab with includeScreenshot = %v, want FW-BROWSER-NOT-MANAGED", err)
	}
	if _, err := hub.Snapshot(context.Background(), "missing", true); err == nil || codeOf(err) != "" {
		t.Fatalf("unknown session = %v, want a plain session error", err)
	}
}

func TestSortBrowserInfos(t *testing.T) {
	list := []mcpserver.BrowserInfo{
		{BrowserID: "b", StartedAt: "2026-01-02T00:00:00Z"},
		{BrowserID: "c", StartedAt: "2026-01-01T00:00:00Z"},
		{BrowserID: "a", StartedAt: "2026-01-02T00:00:00Z"},
	}
	sortBrowserInfos(list)
	got := list[0].BrowserID + list[1].BrowserID + list[2].BrowserID
	if got != "cab" {
		t.Fatalf("order = %s, want cab", got)
	}
}

// TestStartCleansStaleBrowserProfiles checks that a dev server removes the
// profile of a crashed earlier run (owner no longer running) and leaves
// anything it cannot prove is its own.
func TestStartCleansStaleBrowserProfiles(t *testing.T) {
	root := t.TempDir()
	write := func(name, lock string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if lock != "" {
			if err := os.WriteFile(filepath.Join(dir, "fw-browser.lock"), []byte(lock), 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
		}
		return dir
	}
	stale := write("p-stale", `{"ownerPid":99999999,"browserPid":0}`)
	foreign := write("p-foreign", "")
	live := write("p-live", `{"ownerPid":`+strconv.Itoa(os.Getpid())+`}`)

	ss := startDevServerWithRoot(t, root)
	deadline := time.After(10 * time.Second)
	for {
		if _, err := os.Stat(stale); os.IsNotExist(err) {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("stale profile %s was not removed at start", stale)
		case <-time.After(20 * time.Millisecond):
		}
	}
	ss.stop(t)
	for _, dir := range []string{foreign, live} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("profile %s should have been left alone: %v", dir, err)
		}
	}
}
