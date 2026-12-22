//go:build js && wasm

package device_test

import (
	"context"
	"errors"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

const pngHead = "\x89PNG\r\n\x1a\n"

// openEnv records what OpenBlob does with window.open, URL and setInterval.
const openEnv = `(() => {
	const env = { created: [], revoked: [], log: [], tick: null, every: 0, cleared: 0 };
	env.tab = {
		closed: false,
		set opener(v) { env.log.push("opener=" + v); },
		location: { replace(u) { env.log.push("replace"); env.shown = u; } },
		close() { env.log.push("close"); },
	};
	env.open = (url, target) => { env.log.push("open " + url + target); return env.tab; };
	env.setInterval = (fn, ms) => { env.tick = fn; env.every = ms; return 7; };
	env.clearInterval = (id) => { env.cleared = id; };
	env.URL = {
		createObjectURL(b) { env.created.push(b); return "blob:test/" + env.created.length; },
		revokeObjectURL(u) { env.revoked.push(u); },
	};
	env.logText = () => env.log.join("; ");
	return env;
})()`

func installOpenEnv(t *testing.T) js.Value {
	t.Helper()
	env := evalJS(openEnv)
	for _, name := range []string{"open", "setInterval", "clearInterval", "URL"} {
		patchGlobalProp(t, name, env.Get(name))
	}
	return env
}

func TestMemoryFilePreviewIsNotEmpty(t *testing.T) {
	env := installOpenEnv(t)
	ctx, owner := rx.NewRootContext(context.Background())
	p := device.NewMemoryFile("a.png", "image/png", []byte(pngHead+"rest")).PreviewURL(ctx)
	if p.IsZero() {
		t.Fatal("PreviewURL of a memory PNG is zero, want a URL")
	}
	blob := env.Get("created").Index(0)
	if got := blob.Get("type").String(); got != "image/png" {
		t.Errorf("Blob type got %q, want image/png", got)
	}
	if got, want := blob.Get("size").Int(), len(pngHead)+4; got != want {
		t.Errorf("Blob size got %d, want %d", got, want)
	}
	if got := env.Get("revoked").Length(); got != 0 {
		t.Errorf("revoked before disposal: got %d, want 0", got)
	}
	owner.Dispose()
	if got := env.Get("revoked").Length(); got != 1 {
		t.Errorf("revoked after disposal: got %d, want 1", got)
	}
}

func TestPreviewBytesRefuses(t *testing.T) {
	env := installOpenEnv(t)
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		mime string
		data string
	}{
		{"html as png", ctx, "image/png", "<script>alert(1)</script>"},
		{"svg", ctx, "image/svg+xml", "<svg xmlns='http://www.w3.org/2000/svg'/>"},
		{"pdf", ctx, "application/pdf", "%PDF-1.7"},
		{"no owner", context.Background(), "image/png", pngHead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if p := device.PreviewBytes(tc.ctx, tc.mime, []byte(tc.data)); !p.IsZero() {
				t.Error("PreviewBytes returned a URL, want the zero value")
			}
			if f := device.NewMemoryFile("f", tc.mime, []byte(tc.data)); !f.PreviewURL(tc.ctx).IsZero() {
				t.Error("File.PreviewURL returned a URL, want the zero value")
			}
		})
	}
	if got := env.Get("created").Length(); got != 0 {
		t.Errorf("object URLs created: got %d, want 0", got)
	}
}

func TestOpenBlobCutsOpenerAndRevokesAfterClose(t *testing.T) {
	env := installOpenEnv(t)
	if err := device.OpenBlob(context.Background(), "../bill.pdf", "application/pdf", []byte("%PDF-1.7")); err != nil {
		t.Fatalf("OpenBlob() error = %v, want nil", err)
	}
	if got, want := env.Call("logText").String(), "open _blank; opener=null; replace"; got != want {
		t.Errorf("calls got %q, want %q", got, want)
	}
	if got, want := env.Get("shown").String(), "blob:test/1"; got != want {
		t.Errorf("tab shows %q, want %q", got, want)
	}
	file := env.Get("created").Index(0)
	if got := file.Get("type").String(); got != "application/pdf" {
		t.Errorf("type got %q, want application/pdf", got)
	}
	if got := file.Get("name").String(); got != "bill.pdf" {
		t.Errorf("name got %q, want bill.pdf", got)
	}

	env.Call("tick")
	if got := env.Get("revoked").Length(); got != 0 {
		t.Fatalf("revoked while the tab is open: got %d, want 0", got)
	}
	env.Get("tab").Set("closed", true)
	env.Call("tick")
	if got := env.Get("revoked").Length(); got != 1 {
		t.Errorf("revoked after the tab closed: got %d, want 1", got)
	}
	if got := env.Get("cleared").Int(); got != 7 {
		t.Errorf("clearInterval got %d, want 7", got)
	}
}

func TestOpenBlobFailuresLeaveNothingBehind(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup string
		want  error
	}{
		{"window.open returns null", `env.open = () => null`, device.ErrBlocked},
		{"blocker closes the tab at once", `env.tab.closed = true`, device.ErrBlocked},
		{"navigation throws", `env.tab.location.replace = () => { const e = new Error("no"); e.name = "SecurityError"; throw e; }`, device.ErrPermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := evalJS(openEnv)
			js.Global().Get("Function").New("env", tc.setup).Invoke(env)
			for _, name := range []string{"open", "setInterval", "clearInterval", "URL"} {
				patchGlobalProp(t, name, env.Get(name))
			}
			err := device.OpenBlob(context.Background(), "a", "image/png", []byte(pngHead))
			if !errors.Is(err, tc.want) {
				t.Errorf("OpenBlob() error = %v, want %v", err, tc.want)
			}
			if got := env.Get("revoked").Length(); got != 1 {
				t.Errorf("revoked: got %d, want 1", got)
			}
			if !env.Get("tick").IsNull() {
				t.Error("a timer was started, want none")
			}
		})
	}
}

func TestOpenBlobRefusesBeforeOpeningATab(t *testing.T) {
	env := installOpenEnv(t)
	for _, mime := range []string{"text/html", "image/svg+xml", "image/png"} {
		if err := device.OpenBlob(context.Background(), "a", mime, []byte("<script>alert(1)</script>")); !errors.Is(err, device.ErrUnsupportedType) {
			t.Errorf("OpenBlob(%s) error = %v, want ErrUnsupportedType", mime, err)
		}
	}
	if got := env.Call("logText").String(); got != "" {
		t.Errorf("window calls got %q, want none", got)
	}
}
