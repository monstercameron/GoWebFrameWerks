package cdp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// scriptedServer replies to each command with a canned result keyed by method
// and records the commands, so wrapper tests can assert on both directions.
func scriptedServer(results map[string]any, record chan<- command) func(f *fakeConn) {
	return func(f *fakeConn) {
		for {
			c, ok := f.readCommand()
			if !ok {
				return
			}
			record <- c
			res, found := results[c.Method]
			if !found {
				res = map[string]any{}
			}
			f.result(c.ID, res)
		}
	}
}

func TestSessionWrappersSendTheRightCommands(t *testing.T) {
	record := make(chan command, 32)
	c := dialFake(t, scriptedServer(map[string]any{
		"Browser.getVersion":          map[string]any{"product": "HeadlessChrome/1", "protocolVersion": "1.3"},
		"Target.getTargets":           map[string]any{"targetInfos": []map[string]any{{"targetId": "T1", "type": "page", "url": "about:blank"}}},
		"Target.attachToTarget":       map[string]any{"sessionId": "S1"},
		"Page.navigate":               map[string]any{"frameId": "F", "errorText": "net::ERR_X"},
		"Page.captureScreenshot":      map[string]any{"data": "iVBORw0KGgo="},
		"Runtime.evaluate":            map[string]any{"result": map[string]any{"type": "number", "value": 2}},
		"Accessibility.getFullAXTree": map[string]any{"nodes": []int{1, 2}},
	}, record))
	ctx := context.Background()

	v, err := c.Version(ctx)
	if err != nil || v.Product != "HeadlessChrome/1" || v.ProtocolVersion != "1.3" {
		t.Fatalf("Version got %+v, %v", v, err)
	}
	targets, err := c.Targets(ctx)
	if err != nil || len(targets) != 1 || targets[0].TargetID != "T1" {
		t.Fatalf("Targets got %+v, %v", targets, err)
	}
	s, err := c.Attach(ctx, "T1")
	if err != nil || s.ID() != "S1" {
		t.Fatalf("Attach got session %v, %v", s, err)
	}
	if err := s.AutoAttach(ctx); err != nil {
		t.Fatalf("AutoAttach: %v", err)
	}
	if err := s.Enable(ctx, "Log"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if err := s.Enable(ctx, "Bogus"); CodeOf(err) != CodeProtocol {
		t.Fatalf("Enable(Bogus) got %v, want FW-CDP-PROTOCOL", err)
	}
	nav, err := s.Navigate(ctx, "http://127.0.0.1/")
	if err != nil || nav.ErrorText != "net::ERR_X" {
		t.Fatalf("Navigate got %+v, %v", nav, err)
	}
	png, err := s.CaptureScreenshot(ctx, ScreenshotOptions{Format: "jpeg", Quality: 50, FullPage: true})
	if err != nil || png != "iVBORw0KGgo=" {
		t.Fatalf("CaptureScreenshot got %q, %v", png, err)
	}
	ev, err := s.Evaluate(ctx, "1+1", true)
	if err != nil || string(ev.Value) != "2" || ev.Type != "number" || ev.Exception != "" {
		t.Fatalf("Evaluate got %+v, %v", ev, err)
	}
	env := Environment{Width: 800, Height: 600, DeviceScaleFactor: 1, Locale: "de-DE", ColorScheme: "dark", ReducedMotion: true}
	if err := s.ApplyEnvironment(ctx, Environment{}, env); err != nil {
		t.Fatalf("ApplyEnvironment: %v", err)
	}
	if err := s.ApplyEnvironment(ctx, env, env); err != nil {
		t.Fatalf("ApplyEnvironment(unchanged): %v", err)
	}
	if err := s.DispatchMouse(ctx, MouseEvent{Type: "mousePressed", X: 1, Y: 2, Button: "left", ClickCount: 1}); err != nil {
		t.Fatalf("DispatchMouse: %v", err)
	}
	if err := s.DispatchKey(ctx, KeyEvent{Type: "keyDown", Key: "a"}); err != nil {
		t.Fatalf("DispatchKey: %v", err)
	}
	nodes, err := s.FullAXTree(ctx)
	if err != nil || string(nodes) != "[1,2]" {
		t.Fatalf("FullAXTree got %s, %v", nodes, err)
	}

	want := []struct {
		method, session, params string
	}{
		{"Browser.getVersion", "", ""},
		{"Target.getTargets", "", ""},
		{"Target.attachToTarget", "", `"flatten":true`},
		{"Target.setAutoAttach", "S1", `"flatten":true`},
		{"Log.enable", "S1", ""},
		{"Page.navigate", "S1", `"url":"http://127.0.0.1/"`},
		{"Page.captureScreenshot", "S1", `"captureBeyondViewport":true`},
		{"Runtime.evaluate", "S1", `"awaitPromise":true`},
		{"Emulation.setDeviceMetricsOverride", "S1", `"width":800`},
		{"Emulation.setEmulatedMedia", "S1", `"prefers-reduced-motion"`},
		{"Emulation.setLocaleOverride", "S1", `"locale":"de-DE"`},
		{"Emulation.setUserAgentOverride", "S1", `"acceptLanguage":"de-DE"`},
		{"Input.dispatchMouseEvent", "S1", `"type":"mousePressed"`},
		{"Input.dispatchKeyEvent", "S1", `"key":"a"`},
		{"Accessibility.getFullAXTree", "S1", ""},
	}
	for _, w := range want {
		got := within(t, record, w.method)
		if got.Method != w.method || got.SessionID != w.session || !strings.Contains(string(got.Params), w.params) {
			t.Errorf("got command %s on %q with %s, want %s on %q containing %s", got.Method, got.SessionID, got.Params, w.method, w.session, w.params)
		}
	}
	if len(record) != 0 {
		t.Errorf("%d unexpected extra commands were sent", len(record))
	}
}

func TestEvaluateReportsExceptions(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		for {
			cmd, ok := f.readCommand()
			if !ok {
				return
			}
			var res map[string]any
			if strings.Contains(string(cmd.Params), "throw") {
				res = map[string]any{
					"result":           map[string]any{"type": "object"},
					"exceptionDetails": map[string]any{"text": "Uncaught", "exception": map[string]any{"description": "Error: boom\n    at <anonymous>:1:7"}},
				}
			} else {
				res = map[string]any{
					"result":           map[string]any{"type": "object"},
					"exceptionDetails": map[string]any{"text": "Uncaught"},
				}
			}
			f.result(cmd.ID, res)
		}
	})
	s := c.Session("S")
	ev, err := s.Evaluate(context.Background(), "throw new Error('boom')", false)
	if err != nil || !strings.HasPrefix(ev.Exception, "Error: boom") {
		t.Fatalf("got %+v, %v; want the exception description", ev, err)
	}
	ev, err = s.Evaluate(context.Background(), "x", false)
	if err != nil || ev.Exception != "Uncaught" {
		t.Fatalf("got %+v, %v; want the exception text as a fallback", ev, err)
	}
}

func TestWrappersSurfaceCallErrors(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		for {
			cmd, ok := f.readCommand()
			if !ok {
				return
			}
			f.send(map[string]any{"id": cmd.ID, "error": map[string]any{"code": -32000, "message": "nope"}})
		}
	})
	ctx := context.Background()
	s := c.Session("S")
	if _, err := c.Version(ctx); CodeOf(err) != CodeProtocol {
		t.Errorf("Version got %v, want FW-CDP-PROTOCOL", err)
	}
	if _, err := c.Targets(ctx); err == nil {
		t.Errorf("Targets succeeded, want an error")
	}
	if _, err := c.Attach(ctx, "T"); err == nil {
		t.Errorf("Attach succeeded, want an error")
	}
	if _, err := s.Navigate(ctx, "x"); err == nil {
		t.Errorf("Navigate succeeded, want an error")
	}
	if _, err := s.CaptureScreenshot(ctx, ScreenshotOptions{}); err == nil {
		t.Errorf("CaptureScreenshot succeeded, want an error")
	}
	if _, err := s.Evaluate(ctx, "1", false); err == nil {
		t.Errorf("Evaluate succeeded, want an error")
	}
	if _, err := s.FullAXTree(ctx); err == nil {
		t.Errorf("FullAXTree succeeded, want an error")
	}
	for _, o := range []Environment{{Width: 1, Height: 1}, {Locale: "en"}, {ColorScheme: "dark"}, {Network: "dial-up"}} {
		if err := s.ApplyEnvironment(ctx, Environment{}, o); err == nil {
			t.Errorf("ApplyEnvironment(%+v) succeeded, want an error", o)
		}
	}
}

func TestSessionSubscribe(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		cmd, ok := f.readCommand()
		if !ok {
			return
		}
		f.event("S1", "Log.entryAdded", json.RawMessage(`{"entry":{"text":"hello"}}`))
		f.result(cmd.ID, map[string]any{})
		for {
			if _, ok := f.readCommand(); !ok {
				return
			}
		}
	})
	sub := c.Session("S1").Subscribe("Log.entryAdded", 1)
	if err := c.Session("S1").Enable(context.Background(), "Log"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if ev := within(t, sub.C, "log event"); !strings.Contains(string(ev.Params), "hello") {
		t.Fatalf("got %s, want the log entry", ev.Params)
	}
}
