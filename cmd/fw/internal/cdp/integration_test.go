package cdp

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// processesMentioning returns the command lines of running processes that
// mention needle. It proves that no browser helper outlives a profile.
func processesMentioning(t *testing.T, needle string) []string {
	t.Helper()
	var out []byte
	var err error
	if runtime.GOOS == "windows" {
		script := "Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($env:FW_NEEDLE) } | ForEach-Object { $_.CommandLine }"
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
		cmd.Env = append(os.Environ(), "FW_NEEDLE="+needle)
		out, err = cmd.Output()
	} else {
		out, err = exec.Command("ps", "-eo", "args=").Output()
	}
	if err != nil {
		t.Fatalf("list processes: %v", err)
	}
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" && strings.Contains(line, needle) {
			found = append(found, line)
		}
	}
	return found
}

// TestRealBrowser launches an installed Chrome, Chromium or Edge, attaches,
// navigates, evaluates 1+1, captures a screenshot and closes, then checks that
// neither a process nor a profile is left. It skips when no browser is installed.
func TestRealBrowser(t *testing.T) {
	runRealBrowser(t, ModeAuto)
}

// TestRealBrowserPortMode runs the same end-to-end checks with the browser
// reached over its DevTools port instead of the pipe, which Linux forces here.
func TestRealBrowserPortMode(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the port-mode check is pinned to Linux")
	}
	runRealBrowser(t, ModePort)
}

func runRealBrowser(t *testing.T, mode Mode) {
	exe := FindBrowser()
	if exe == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>cdp</title><body style="background:#fc0"><h1 id="x">Hello CDP</h1></body>`))
	}))
	t.Cleanup(site.Close)

	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := Launch(ctx, LaunchOptions{Executable: exe, ProfileRoot: root, Mode: mode})
	if err != nil {
		t.Fatalf("Launch(%s, mode %q): %v", exe, mode, err)
	}
	if mode == ModePort && (b.Mode() != ModePort || b.Port() == 0) {
		t.Fatalf("asked for port mode, got mode %q port %d", b.Mode(), b.Port())
	}
	t.Cleanup(func() { _ = b.Stop() })
	t.Logf("browser %s mode=%s pid=%d version=%+v", exe, b.Mode(), b.PID(), b.Version())
	if !strings.Contains(strings.ToLower(b.Version().Product), "chrome") && !strings.Contains(strings.ToLower(b.Version().Product), "edg") {
		t.Errorf("got product %q, want a Chromium-family browser", b.Version().Product)
	}

	page, err := b.AttachFirstPage(ctx)
	if err != nil {
		t.Fatalf("AttachFirstPage: %v", err)
	}
	if err := page.Enable(ctx, "Page"); err != nil {
		t.Fatalf("Page.enable: %v", err)
	}
	loaded := page.Subscribe("Page.loadEventFired", 4)
	defer loaded.Close()
	if err := page.ApplyEnvironment(ctx, Environment{}, Environment{Width: 640, Height: 480, DeviceScaleFactor: 1, ColorScheme: "dark"}); err != nil {
		t.Fatalf("ApplyEnvironment: %v", err)
	}
	nav, err := page.Navigate(ctx, site.URL)
	if err != nil || nav.ErrorText != "" {
		t.Fatalf("Navigate got %+v, %v", nav, err)
	}
	within(t, loaded.C, "page load")

	sum, err := page.Evaluate(ctx, "1+1", false)
	if err != nil || string(sum.Value) != "2" {
		t.Fatalf("Evaluate(1+1) got %s, %v; want 2", sum.Value, err)
	}
	h1, err := page.Evaluate(ctx, "document.getElementById('x').textContent", false)
	if err != nil || string(h1.Value) != `"Hello CDP"` {
		t.Fatalf("Evaluate(h1) got %s, %v", h1.Value, err)
	}
	width, err := page.Evaluate(ctx, "innerWidth + 'x' + innerHeight + ' ' + matchMedia('(prefers-color-scheme: dark)').matches", false)
	if err != nil || string(width.Value) != `"640x480 true"` {
		t.Fatalf("emulation got %s, %v; want \"640x480 true\"", width.Value, err)
	}
	thrown, err := page.Evaluate(ctx, "throw new Error('boom')", false)
	if err != nil || !strings.Contains(thrown.Exception, "boom") {
		t.Fatalf("exception got %+v, %v", thrown, err)
	}

	shot, err := page.CaptureScreenshot(ctx, ScreenshotOptions{})
	if err != nil {
		t.Fatalf("CaptureScreenshot: %v", err)
	}
	png, err := base64.StdEncoding.DecodeString(shot)
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("screenshot is not a base64 PNG (%d bytes, err %v)", len(png), err)
	}
	if ax, err := page.FullAXTree(ctx); err != nil || len(ax) < 3 {
		t.Errorf("FullAXTree got %s, %v; want a node list", ax, err)
	}
	if err := page.Call(ctx, "Nope.nothing", nil, nil); CodeOf(err) != CodeUnsupported {
		t.Errorf("unknown method got %v, want FW-CDP-UNSUPPORTED", err)
	}

	profile := b.ProfileDir()
	if err := b.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if isProcessAlive(b.PID()) {
		t.Errorf("browser process %d is still running after Stop", b.PID())
	}
	if _, err := os.Stat(profile); !os.IsNotExist(err) {
		t.Errorf("profile %s still exists after Stop (stat err %v)", profile, err)
	}
	if left := processesMentioning(t, filepath.Base(profile)); len(left) != 0 {
		t.Errorf("%d browser processes still reference the profile: %v", len(left), left)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("profile root not empty after Stop: %v", entries)
	}
}

func TestClientCall(t *testing.T) {
	c := dialFake(t, echoServer(nil))
	var out struct{ Method string }
	if err := c.Call(context.Background(), "Browser.getVersion", nil, &out); err != nil || out.Method != "Browser.getVersion" {
		t.Fatalf("Call got %+v, %v", out, err)
	}
}

func TestErrorFormatting(t *testing.T) {
	if got := (&Error{Code: CodeClosed}).Error(); got != "[FW-CDP-CLOSED]" {
		t.Errorf("got %q, want the bare code", got)
	}
	if got := (&ProtocolError{Code: -1, Message: "bad"}).Error(); !strings.Contains(got, "-1") || !strings.Contains(got, "bad") {
		t.Errorf("got %q, want the code and message", got)
	}
	if CodeOf(nil) != "" || CodeOf(os.ErrNotExist) != "" {
		t.Errorf("CodeOf should be empty for uncoded errors")
	}
}
