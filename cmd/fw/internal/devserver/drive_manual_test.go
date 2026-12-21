package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// TestDriveManualTabKeepsTheInPageDriver covers a tab a person opened: it has no
// protocol connection, so clicks run in the page and the result says trusted:false,
// and an action that needs real input is refused before anything reaches the page.
func TestDriveManualTabKeepsTheInPageDriver(t *testing.T) {
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: t.TempDir(), Config: cfg})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	conn, br := dialAgentWS(t, ts.Listener.Addr().String(), srv.BrowserSessionToken(), "tab-manual")
	defer conn.Close()
	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool { return len(srv.Hub().Sessions()) > 0 }) {
		t.Fatal("timed out waiting for WS session registration")
	}

	var rpcs atomic.Int32
	go func() {
		for {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			op, data, err := readWSFrame(br)
			if err != nil || op != 0x1 {
				return
			}
			var req struct {
				Type, ID, Method string
			}
			if json.Unmarshal(data, &req) != nil || req.Type != "rpc:request" {
				continue
			}
			rpcs.Add(1)
			b, _ := json.Marshal(map[string]any{
				"type": "rpc:response", "id": req.ID, "ok": true,
				"result": map[string]any{
					"passed": true, "route": "/",
					"steps": []map[string]any{{"index": 0, "type": "click", "target": "#go", "passed": true}},
				},
			})
			_ = writeMaskedClientFrame(conn, 0x1, b)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := srv.Hub().Drive(ctx, "tab-manual", []mcpserver.DriveAction{{Type: "click", Selector: "#go"}})
	if err != nil {
		t.Fatalf("Drive click: %v", err)
	}
	if res.Trusted || !res.Passed || len(res.Steps) != 1 || res.Steps[0].Trusted {
		t.Errorf("result = %+v, want a passed click that is not trusted", res)
	}
	raw, _ := json.Marshal(res)
	var wire map[string]any
	_ = json.Unmarshal(raw, &wire)
	if trusted, present := wire["trusted"]; !present || trusted != false {
		t.Errorf("wire result %s, want an explicit trusted:false", raw)
	}

	// Performance recording needs the protocol connection too.
	for name, record := range map[string]func() error{
		"Trace": func() error { _, err := srv.Hub().Trace(ctx, "tab-manual", mcpserver.TraceRequest{}); return err },
		"CPUProfile": func() error {
			_, err := srv.Hub().CPUProfile(ctx, "tab-manual", mcpserver.CPUProfileRequest{})
			return err
		},
		"Metrics": func() error { _, err := srv.Hub().Metrics(ctx, "tab-manual"); return err },
	} {
		var coded interface{ FWCode() string }
		if err := record(); !errors.As(err, &coded) || coded.FWCode() != codeBrowserNotManaged {
			t.Errorf("%s on a manual tab: got %v, want %s", name, err, codeBrowserNotManaged)
		}
	}

	before := rpcs.Load()
	for _, typ := range []string{"hover", "doubleClick", "drag", "tap", "swipe", "wheel", "focus", "pressChord", "paste"} {
		_, err := srv.Hub().Drive(ctx, "tab-manual", []mcpserver.DriveAction{{Type: "click", Selector: "#go"}, {Type: typ, Selector: "#go"}})
		var coded interface{ FWCode() string }
		if err == nil || !errors.As(err, &coded) || coded.FWCode() != codeBrowserNotManaged {
			t.Errorf("Drive %s on a manual tab = %v, want FW-BROWSER-NOT-MANAGED", typ, err)
		}
	}
	if got := rpcs.Load(); got != before {
		t.Errorf("%d RPCs reached the page for refused actions, want 0", got-before)
	}
}
