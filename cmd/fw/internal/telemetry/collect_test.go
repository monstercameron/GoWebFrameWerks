package telemetry

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

func feed(t *testing.T, c *Collector, method string, params any) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	c.handle(cdp.Event{Method: method, Params: raw})
}

func newTestCollector() (*Collector, *Store) {
	s := NewStore()
	return &Collector{store: s, skip: map[string]bool{}}, s
}

func TestCollectorConsoleAndExceptions(t *testing.T) {
	c, s := newTestCollector()
	feed(t, c, "Runtime.consoleAPICalled", map[string]any{
		"type": "log",
		"args": []any{map[string]any{"type": "string", "value": "hello"}, map[string]any{"type": "number", "value": 3}},
		"stackTrace": map[string]any{"callFrames": []any{
			map[string]any{"functionName": "writeSync", "url": "http://h/wasm_exec.js", "lineNumber": 9, "columnNumber": 4},
		}},
	})
	feed(t, c, "Runtime.consoleAPICalled", map[string]any{"type": "warning", "args": []any{map[string]any{"type": "string", "value": "FW-APP-BLOCKING-HANDLER: await in handler"}}})
	feed(t, c, "Runtime.consoleAPICalled", map[string]any{"type": "clear"})
	feed(t, c, "Runtime.exceptionThrown", map[string]any{"exceptionDetails": map[string]any{
		"text": "Uncaught (in promise)", "exception": map[string]any{"type": "string", "value": "nope"},
	}})
	feed(t, c, "Runtime.exceptionThrown", map[string]any{"exceptionDetails": map[string]any{
		"text": "Uncaught", "url": "http://h/app.js", "lineNumber": 4,
		"exception": map[string]any{"type": "object", "description": "TypeError: x is undefined\n    at f (http://h/app.js:5:3)"},
	}})
	feed(t, c, "Log.entryAdded", map[string]any{"entry": map[string]any{
		"source": "security", "level": "error", "text": "Refused to execute inline script because it violates the Content Security Policy",
	}})
	feed(t, c, "Log.entryAdded", map[string]any{"entry": map[string]any{
		"source": "network", "level": "error", "text": "Failed to load resource: the server responded with a status of 403 ()", "url": "http://h/x?token=abc123",
	}})
	feed(t, c, "Audits.issueAdded", map[string]any{"issue": map[string]any{
		"code": "ContentSecurityPolicyIssue",
		"details": map[string]any{"contentSecurityPolicyIssueDetails": map[string]any{
			"violatedDirective": "script-src-elem", "blockedURL": "http://evil/x.js?key=secret1",
		}},
	}})

	got := s.Console(ConsoleQuery{}).Entries
	type want struct{ level, source, kind string }
	wants := []want{
		{"log", SourceGo, KindConsole},
		{"warn", SourceFramework, KindConsole},
		{"error", SourceJS, KindRejection},
		{"error", SourceJS, KindException},
		{"error", SourceCSP, KindLog},
		{"error", SourceNetwork, KindLog},
		{"error", SourceAudit, KindIssue},
	}
	if len(got) != len(wants) {
		t.Fatalf("got %d entries %+v, want %d", len(got), got, len(wants))
	}
	for i, w := range wants {
		if got[i].Level != w.level || got[i].Source != w.source || got[i].Kind != w.kind {
			t.Errorf("entry %d = {%s %s %s}, want %+v", i, got[i].Level, got[i].Source, got[i].Kind, w)
		}
	}
	if got[0].Text != "hello 3" || len(got[0].Stack) != 1 || got[0].Stack[0].Line != 10 {
		t.Errorf("console entry = %+v, want text %q with a 1-based stack line", got[0], "hello 3")
	}
	if got[1].Code != "FW-APP-BLOCKING-HANDLER" {
		t.Errorf("framework code = %q, want FW-APP-BLOCKING-HANDLER", got[1].Code)
	}
	if !strings.HasPrefix(got[2].Text, "Uncaught (in promise)") {
		t.Errorf("rejection text = %q, want the in-promise label", got[2].Text)
	}
	if strings.Contains(got[5].URL, "abc123") || strings.Contains(got[6].Text, "secret1") {
		t.Errorf("secrets leaked: %q / %q", got[5].URL, got[6].Text)
	}
}

func TestCollectorNetwork(t *testing.T) {
	c, s := newTestCollector()
	feed(t, c, "Network.requestWillBeSent", map[string]any{
		"requestId": "1", "timestamp": 100.0, "wallTime": 1700000000.5, "type": "Fetch",
		"request": map[string]any{
			"url": "http://h/_fw/rpc/Cart.Add?token=SECRET1&page=2", "method": "POST",
			"headers":  map[string]string{"Authorization": "Bearer SECRET2", "Content-Type": "application/json"},
			"postData": `{"password":"SECRET3","qty":2}`,
		},
	})
	feed(t, c, "Network.requestWillBeSent", map[string]any{
		"requestId": "dev", "timestamp": 100.0, "type": "EventSource",
		"request": map[string]any{"url": "http://h/_fw/dev/events", "method": "GET"},
	})
	if got := s.InFlight(); got != 1 {
		t.Fatalf("InFlight = %d, want 1 (dev traffic is not counted)", got)
	}
	feed(t, c, "Network.responseReceived", map[string]any{
		"requestId": "1", "type": "Fetch",
		"response": map[string]any{
			"url": "http://h/_fw/rpc/Cart.Add", "status": 403, "statusText": "Forbidden", "mimeType": "application/json",
			"headers": map[string]string{"Set-Cookie": "sid=SECRET4", "X-FW-Error": "FW-RPC-FORBIDDEN"},
		},
	})
	// A 403 on an RPC asks for its body; with no session the fetch fails and ends harmlessly.
	feed(t, c, "Network.loadingFinished", map[string]any{"requestId": "dev", "timestamp": 100.1})
	res := s.Network(NetworkQuery{IncludeHeaders: true, IncludeBodies: true})
	if len(res.Entries) != 1 {
		t.Fatalf("entries = %+v, want only the app request", res.Entries)
	}
	e := res.Entries[0]
	if e.Method != "POST" || e.RPC != "Cart.Add" || e.Status != 403 || e.Code != "FW-RPC-FORBIDDEN" {
		t.Errorf("entry = %+v, want a POST to Cart.Add with status 403 and the header's code", e)
	}
	blob, _ := json.Marshal(res)
	for _, secret := range []string{"SECRET1", "SECRET2", "SECRET3", "SECRET4"} {
		if strings.Contains(string(blob), secret) {
			t.Errorf("output contains %s: %s", secret, blob)
		}
	}
	if !strings.Contains(e.URL, "page=2") || !strings.Contains(e.URL, "token="+Redacted) {
		t.Errorf("URL = %q, want the token redacted and page kept", e.URL)
	}
}

func TestCollectorFailedAndRedirect(t *testing.T) {
	c, s := newTestCollector()
	feed(t, c, "Network.requestWillBeSent", map[string]any{
		"requestId": "1", "timestamp": 1.0, "request": map[string]any{"url": "http://h/a", "method": "GET"},
	})
	feed(t, c, "Network.requestWillBeSent", map[string]any{
		"requestId": "1", "timestamp": 1.5, "request": map[string]any{"url": "http://h/b", "method": "GET"},
		"redirectResponse": map[string]any{"url": "http://h/a", "status": 302},
	})
	feed(t, c, "Network.loadingFailed", map[string]any{"requestId": "1", "timestamp": 2.0, "errorText": "net::ERR_CONNECTION_REFUSED"})
	entries := s.Network(NetworkQuery{}).Entries
	if len(entries) != 2 || entries[0].Status != 302 || !entries[1].Failed || entries[1].ErrorText == "" {
		t.Fatalf("entries = %+v, want a 302 hop then a failed request", entries)
	}
	if got := s.InFlight(); got != 0 {
		t.Errorf("InFlight = %d, want 0", got)
	}
}

func TestSanitizePageResults(t *testing.T) {
	cons := ConsoleResult{Entries: []ConsoleEntry{{Level: "WARNING", Source: "bogus", Kind: "bogus", Text: "token=abc123 FW-X-Y", URL: "http://h/?key=zz"}}}
	SanitizeConsole(&cons)
	e := cons.Entries[0]
	if strings.Contains(e.Text, "abc123") || e.Source != SourceFramework && e.Source != SourceJS || e.Level != "warn" || e.Kind != KindConsole || strings.Contains(e.URL, "zz") {
		t.Errorf("sanitized console entry = %+v", e)
	}
	net := NetworkResult{Entries: []NetworkEntry{{
		URL: "http://h/_fw/rpc/Do?token=zzz", Method: "POST",
		RequestHeaders: map[string]string{"Cookie": "a=b"}, ResponseBody: `{"code":"FW-RPC-FORBIDDEN","password":"p"}`,
	}}}
	SanitizeNetwork(&net)
	n := net.Entries[0]
	blob, _ := json.Marshal(n)
	if n.RPC != "Do" || n.Code != "FW-RPC-FORBIDDEN" || strings.Contains(string(blob), "zzz") || strings.Contains(string(blob), `"p"`) || n.RequestHeaders["Cookie"] != Redacted {
		t.Errorf("sanitized network entry = %s", blob)
	}
}

func TestCollectorElevatesRecoveredFrameworkPanic(t *testing.T) {
	c, s := newTestCollector()
	feed(t, c, "Runtime.consoleAPICalled", map[string]any{
		"type": "log",
		"args": []any{map[string]any{"type": "string", "value": "[fw] unhandled error (register app.WithOnError to handle it): [FW-CONC-PANIC] boom"}},
	})
	feed(t, c, "Runtime.consoleAPICalled", map[string]any{
		"type": "log",
		"args": []any{map[string]any{"type": "string", "value": "panic: boom from go"}},
	})
	got := s.Console(ConsoleQuery{}).Entries
	if len(got) != 2 {
		t.Fatalf("got %d entries, want 2", len(got))
	}
	if got[0].Level != "error" || got[0].Source != SourceFramework || got[0].Code != "FW-CONC-PANIC" {
		t.Errorf("recovered framework panic = %+v, want an error-level framework entry with FW-CONC-PANIC", got[0])
	}
	if got[1].Level != "error" || got[1].Source != SourceGo {
		t.Errorf("go panic = %+v, want an error-level go entry", got[1])
	}
}

func TestCollectorDropsDevClientFramesAndBoundsText(t *testing.T) {
	c, s := newTestCollector()
	feed(t, c, "Runtime.consoleAPICalled", map[string]any{
		"type": "log",
		"args": []any{map[string]any{"type": "string", "value": strings.Repeat("a", 3*maxTextBytes)}},
		"stackTrace": map[string]any{"callFrames": []any{
			map[string]any{"functionName": "console.<computed>", "url": "http://h/_fw/dev/client.js", "lineNumber": 141},
			map[string]any{"functionName": "handler", "url": "http://h/app.js", "lineNumber": 6},
		}},
	})
	e := s.Console(ConsoleQuery{}).Entries[0]
	if e.URL != "http://h/app.js" || e.Line != 7 || len(e.Stack) != 1 {
		t.Errorf("entry points at %s:%d with %d frames, want http://h/app.js:7 with 1", e.URL, e.Line, len(e.Stack))
	}
	if len(e.Text) > maxTextBytes+8 {
		t.Errorf("len(Text) = %d, want at most %d", len(e.Text), maxTextBytes+8)
	}
}

// TestBrowserGenericIssueNamesItsErrorType covers a generic audit issue. Chrome
// reports these under one code, so the entry must say which form problem it is
// or the page author cannot find the element.
func TestBrowserGenericIssueNamesItsErrorType(t *testing.T) {
	c, s := newTestCollector()
	feed(t, c, "Audits.issueAdded", map[string]any{"issue": map[string]any{
		"code": "GenericIssue",
		"details": map[string]any{"genericIssueDetails": map[string]any{
			"errorType": "FormEmptyIdAndNameAttributesForInputError",
		}},
	}})
	got := s.Console(ConsoleQuery{}).Entries
	if len(got) != 1 {
		t.Fatalf("got %d entries, want 1: %+v", len(got), got)
	}
	if want := "audit issue GenericIssue: FormEmptyIdAndNameAttributesForInputError"; got[0].Text != want {
		t.Errorf("text %q, want %q", got[0].Text, want)
	}
}
