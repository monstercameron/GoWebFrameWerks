package devserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// gateClientBroken is a client whose build fails: fwGateMissing is undefined.
const gateClientBroken = `//go:build js && wasm

package main

import "syscall/js"

var _ = fwGateMissing

func main() {
	mark()
	select {}
}

func mark() {
	doc := js.Global().Get("document")
	el := doc.Call("createElement", "p")
	el.Set("id", "fw-gate-app")
	el.Set("textContent", "gate app ready")
	doc.Get("body").Call("appendChild", el)
}
`

// gateClientFixed is the same client with the undefined name removed.
const gateClientFixed = `//go:build js && wasm

package main

import "syscall/js"

func main() {
	mark()
	select {}
}

func mark() {
	doc := js.Global().Get("document")
	el := doc.Call("createElement", "p")
	el.Set("id", "fw-gate-app")
	el.Set("textContent", "gate app ready")
	doc.Get("body").Call("appendChild", el)
}
`

// writeGateProject writes a Go app whose client is the given source. The project
// uses the framework from this checkout, as the builder fixtures do.
func writeGateProject(t *testing.T, client string) string {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module gatefixture\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v1.0.0\n\n" +
			"replace github.com/monstercameron/GoWebFrameWerks => " + repo + "\n",
		"cmd/client/main.go": client,
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// startGateServer runs the dev server the way fw dev --browser does: it opens a
// managed browser once the first build succeeds.
func startGateServer(t *testing.T, dir string) *startedServer {
	t.Helper()
	root := t.TempDir()
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: dir, Config: cfg, BrowserProfileRoot: root, OpenBrowser: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ss := &startedServer{srv: srv, dir: dir, root: root, cancel: cancel, done: make(chan error, 1)}
	go func() { ss.done <- srv.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-ss.done:
		case <-time.After(time.Minute):
			t.Errorf("dev server did not stop within a minute of cancel")
		}
	})
	if !pollUntil(30*time.Second, 20*time.Millisecond, func() bool {
		raw, err := os.ReadFile(filepath.Join(dir, ".fw", "dev.json"))
		return err == nil && json.Unmarshal(raw, &ss.info) == nil && ss.info.Port > 0
	}) {
		t.Fatal("dev.json was not written")
	}
	return ss
}

// TestDevBrowserOpensAfterFirstBuildInChrome runs fw dev --browser on source that
// does not compile. While the first build fails there is no managed browser; a
// page that connects meanwhile is shown the build error. Once the source is
// fixed the build succeeds, the browser opens, and it shows the app (#180).
func TestDevBrowserOpensAfterFirstBuildInChrome(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an app and starts a browser")
	}
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	dir := writeGateProject(t, gateClientBroken)
	ss := startGateServer(t, dir)
	hub := ss.srv.hub

	// The first build fails. Wait for the failure to reach the hub, then check that
	// no managed browser was opened for it.
	if !pollUntil(4*time.Minute, 50*time.Millisecond, func() bool { return hub.Status().BuildStatus == "error" }) {
		t.Fatalf("the first build did not fail; status %q", hub.Status().BuildStatus)
	}
	if n := len(ss.srv.browsers.List()); n != 0 {
		t.Fatalf("%d managed browsers exist while the first build fails, want none", n)
	}

	// A page connects during the failing build and is shown the build error.
	page, _ := openManualTab(t, ss)
	if !pollUntil(time.Minute, 50*time.Millisecond, func() bool {
		return pageHasText(ctx, page, "fwGateMissing")
	}) {
		t.Fatal("the connected page does not show the build error")
	}
	if n := len(ss.srv.browsers.List()); n != 0 {
		t.Fatalf("%d managed browsers opened while the build failed, want none", n)
	}

	// Fix the source. The watcher rebuilds, the build succeeds, and the browser
	// opens only then.
	if err := os.WriteFile(filepath.Join(dir, "cmd", "client", "main.go"), []byte(gateClientFixed), 0o600); err != nil {
		t.Fatal(err)
	}
	var opened string
	if !pollUntil(6*time.Minute, 100*time.Millisecond, func() bool {
		list := ss.srv.browsers.List()
		if len(list) == 0 {
			return false
		}
		opened = list[0].SessionID
		return true
	}) {
		t.Fatalf("no managed browser opened after the fix; build status %q", hub.Status().BuildStatus)
	}
	select {
	case <-hub.builtSignal():
	default:
		t.Fatal("the managed browser opened before the first build succeeded")
	}

	mb, ok := ss.srv.browsers.BySession(opened)
	if !ok {
		t.Fatalf("the managed browser %q is not held by the manager", opened)
	}
	if !pollUntil(2*time.Minute, 50*time.Millisecond, func() bool {
		return pageHasElement(ctx, mb.page, "fw-gate-app")
	}) {
		t.Fatal("the managed browser does not show the app")
	}
}

// pageHasText reports whether the page's body text contains want.
func pageHasText(ctx context.Context, page *cdp.Session, want string) bool {
	return pageEvalBool(ctx, page, `document.body !== null && document.body.innerText.includes(`+jsString(want)+`)`)
}

// pageHasElement reports whether the page has an element with the given ID.
func pageHasElement(ctx context.Context, page *cdp.Session, id string) bool {
	return pageEvalBool(ctx, page, `document.getElementById(`+jsString(id)+`) !== null`)
}

// pageEvalBool evaluates a boolean expression in the page; an error or an
// exception counts as false, so the caller's poll simply tries again.
func pageEvalBool(ctx context.Context, page *cdp.Session, expr string) bool {
	if page == nil {
		return false
	}
	ev, err := page.Evaluate(ctx, expr, false)
	if err != nil || ev.Exception != "" {
		return false
	}
	var v bool
	return json.Unmarshal(ev.Value, &v) == nil && v
}

// jsString returns s as a JavaScript string literal.
func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
