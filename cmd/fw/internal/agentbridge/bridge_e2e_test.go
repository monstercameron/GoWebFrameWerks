package agentbridge_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// probeSecret is logged by the fixture under a password key. No tool may return it.
const probeSecret = "s3cr3t-probe-value"

// session drives one transport through one managed browser.
type session struct {
	c client
	// lease is sent with every call over HTTP; fw mcp holds its own.
	lease string
	sid   string
	calls map[string]int
}

// toolReply is the decoded envelope of one tools/call.
type toolReply struct {
	raw     string
	OK      bool            `json:"ok"`
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// call invokes a tool and returns its envelope. A JSON-RPC error becomes a
// failed envelope with code "rpc".
func (s *session) call(t *testing.T, tool string, args map[string]any) toolReply {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	if s.lease != "" {
		args["leaseId"] = s.lease
	}
	if s.sid != "" && tool != "fw_session_list" && tool != "fw_browser_list" {
		if _, has := args["sessionId"]; !has {
			args["sessionId"] = s.sid
		}
	}
	s.calls[tool]++
	r := s.c.rpc(t, "tools/call", map[string]any{"name": tool, "arguments": args})
	if r.Error != nil {
		return toolReply{Code: "rpc", Message: r.Error.Message, raw: r.Error.Message}
	}
	var res struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil || len(res.Content) == 0 {
		t.Fatalf("%s: no content in %s", tool, r.Result)
	}
	out := toolReply{raw: res.Content[0].Text}
	if err := json.Unmarshal([]byte(out.raw), &out); err != nil {
		t.Fatalf("%s: decode envelope %q: %v", tool, out.raw, err)
	}
	if strings.Contains(out.raw, probeSecret) {
		t.Errorf("%s returned the secret the probe logged: %.300s", tool, out.raw)
	}
	return out
}

// ok calls a tool that must succeed and decodes its data into out (may be nil).
func (s *session) ok(t *testing.T, tool string, args map[string]any, out any) string {
	t.Helper()
	r := s.call(t, tool, args)
	if !r.OK {
		t.Fatalf("%s failed: %.600s", tool, r.raw)
	}
	if out != nil {
		if err := json.Unmarshal(r.Data, out); err != nil {
			t.Fatalf("%s: decode %.300s: %v", tool, r.Data, err)
		}
	}
	return r.raw
}

// fails calls a tool that must fail with code.
func (s *session) fails(t *testing.T, tool string, args map[string]any, code string) toolReply {
	t.Helper()
	r := s.call(t, tool, args)
	if r.OK || r.Code != code {
		t.Errorf("%s: got %.300s, want a failure with code %s", tool, r.raw, code)
	}
	return r
}

// retry calls a tool until check accepts its reply, for the moments when a page
// is loading and the session is briefly gone.
func (s *session) retry(t *testing.T, what, tool string, args func() map[string]any, check func(toolReply) bool) {
	t.Helper()
	var last toolReply
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(60 * time.Second)
	for {
		last = s.call(t, tool, args())
		if check(last) {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %s; last %s reply: %.600s\npage: %.900s", what, tool, last.raw,
				s.call(t, "fw_snapshot", map[string]any{}).raw)
		case <-tick.C:
		}
	}
}

func (s *session) waitText(t *testing.T, text string) {
	t.Helper()
	s.retry(t, "text "+strconv.Quote(text), "fw_wait_for", func() map[string]any {
		return map[string]any{"condition": "textPresent", "text": text, "timeoutMs": 2000}
	}, func(r toolReply) bool { return r.OK })
}

// ready waits until the page's Go program has mounted and registered its signals.
func (s *session) ready(t *testing.T) {
	t.Helper()
	s.mounted(t, "count")
}

// mounted waits for the dev-keyed signal key, which exists only once the page's
// Go program has rendered and attached its handlers. Server-rendered text shows
// before that, and a click in between is lost.
func (s *session) mounted(t *testing.T, key string) {
	t.Helper()
	s.retry(t, "the hydrated page", "fw_signal_get", func() map[string]any { return map[string]any{"key": key} },
		func(r toolReply) bool { return r.OK })
}

func wantPNG(t *testing.T, what, data string) {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || !bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) || len(raw) < 100 {
		t.Errorf("%s: got %d base64 characters that are not a PNG (%v)", what, len(data), err)
	}
}

type signalValue struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

func (s *session) signal(t *testing.T, key string) any {
	t.Helper()
	var sig signalValue
	s.ok(t, "fw_signal_get", map[string]any{"key": key}, &sig)
	return sig.Value
}

type driveResult struct {
	Passed  bool `json:"passed"`
	Trusted bool `json:"trusted"`
	Steps   []struct {
		Type   string `json:"type"`
		Passed bool   `json:"passed"`
		Error  string `json:"error"`
		Hit    *struct {
			Element string `json:"element"`
		} `json:"hit"`
	} `json:"steps"`
}

func (s *session) drive(t *testing.T, actions ...map[string]any) driveResult {
	t.Helper()
	var res driveResult
	raw := s.ok(t, "fw_drive", map[string]any{"actions": actions}, &res)
	if !res.Passed || !res.Trusted {
		t.Fatalf("fw_drive: got %.800s, want a passed, trusted drive", raw)
	}
	return res
}

type consoleResult struct {
	Entries []struct {
		Level  string `json:"level"`
		Source string `json:"source"`
		Kind   string `json:"kind"`
		Code   string `json:"code"`
		Text   string `json:"text"`
	} `json:"entries"`
}

func (s *session) console(t *testing.T, args map[string]any) consoleResult {
	t.Helper()
	var res consoleResult
	s.ok(t, "fw_console", args, &res)
	return res
}

type treeNode struct {
	OwnerID  uint64     `json:"ownerId"`
	Name     string     `json:"name"`
	Kind     string     `json:"kind"`
	Key      *string    `json:"key"`
	Children []treeNode `json:"children"`
}

func flatten[N any](nodes []N, children func(N) []N) []N {
	var out []N
	for _, n := range nodes {
		out = append(out, n)
		out = append(out, flatten(children(n), children)...)
	}
	return out
}

type domNode struct {
	Ref      string    `json:"ref"`
	Role     string    `json:"role"`
	Name     string    `json:"name"`
	Children []domNode `json:"children"`
}

type breakFrame struct {
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

type breakField struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func appFrame(frames []breakFrame) bool {
	return slices.ContainsFunc(frames, func(f breakFrame) bool {
		return strings.HasSuffix(filepath.ToSlash(f.File), "ui/app.go") && f.Line > 0 && strings.Contains(f.Function, "HomePage")
	})
}

// exercise calls every live-session tool over one transport and checks what each
// returns against what the fixture app does.
func exercise(t *testing.T, s *session) {
	t.Helper()
	// Managed browser.
	var opened struct {
		SessionID string `json:"sessionId"`
		PID       int    `json:"pid"`
	}
	s.ok(t, "fw_browser_open", map[string]any{"url": "/", "viewport": map[string]any{"width": 900, "height": 700}}, &opened)
	if opened.SessionID == "" || opened.PID <= 0 {
		t.Fatalf("fw_browser_open: got %+v, want a sessionId and a pid", opened)
	}
	s.sid = opened.SessionID
	closed := false
	defer func() {
		if !closed {
			s.call(t, "fw_browser_close", map[string]any{"sessionId": s.sid})
		}
	}()
	s.ready(t)
	for _, tool := range []string{"fw_browser_list", "fw_session_list"} {
		if raw := s.ok(t, tool, nil, nil); !strings.Contains(raw, s.sid) {
			t.Errorf("%s: got %s, want it to list session %s", tool, raw, s.sid)
		}
	}

	// Accessibility snapshot, with pixels.
	var snap struct {
		Route      string    `json:"route"`
		Nodes      []domNode `json:"nodes"`
		Screenshot string    `json:"screenshot"`
	}
	s.ok(t, "fw_snapshot", map[string]any{"includeScreenshot": true}, &snap)
	wantPNG(t, "fw_snapshot screenshot", snap.Screenshot)
	ref := ""
	for _, n := range flatten(snap.Nodes, func(n domNode) []domNode { return n.Children }) {
		if n.Role == "button" && n.Name == "Increment" {
			ref = n.Ref
		}
	}
	if snap.Route != "/" || ref == "" {
		t.Fatalf("fw_snapshot: route %q, nodes %+v, want / and the Increment button with a ref", snap.Route, snap.Nodes)
	}

	// Debug tools, configured before the click that fires them.
	var probes struct {
		Patterns []string `json:"patterns"`
		Records  []struct {
			Label  string       `json:"label"`
			Fields []breakField `json:"fields"`
		} `json:"records"`
	}
	s.ok(t, "fw_probes", map[string]any{"enable": []string{"counter.*"}}, &probes)
	if !slices.Contains(probes.Patterns, "counter.*") {
		t.Errorf("fw_probes enable: got patterns %v, want counter.*", probes.Patterns)
	}
	var configured struct {
		BreakPoint struct {
			Label string `json:"label"`
			Mode  string `json:"mode"`
		} `json:"breakPoint"`
	}
	s.ok(t, "fw_break_config", map[string]any{"label": "counter.inc", "mode": "record"}, &configured)
	if configured.BreakPoint.Label != "counter.inc" || configured.BreakPoint.Mode != "record" {
		t.Errorf("fw_break_config: got %+v, want counter.inc in record mode", configured.BreakPoint)
	}
	if r := s.fails(t, "fw_break_config", map[string]any{"label": "counter.inc", "mode": "record", "condition": "count =="}, "FW-DEVTOOLS-BREAK-CONDITION"); r.Message == "" {
		t.Errorf("fw_break_config with a broken condition: got no message")
	}

	// Trusted input, then the state it changed.
	res := s.drive(t,
		map[string]any{"type": "click", "selector": "#inc"},
		map[string]any{"type": "assertText", "selector": "#count", "text": "Count: 1"})
	if res.Steps[0].Hit == nil || !strings.Contains(res.Steps[0].Hit.Element, "inc") {
		t.Errorf("fw_drive click: got hit %+v, want button#inc", res.Steps[0].Hit)
	}
	if got := s.signal(t, "count"); got != float64(1) {
		t.Errorf("fw_signal_get count: got %v, want 1", got)
	}
	var list struct {
		Signals []signalValue `json:"signals"`
	}
	s.ok(t, "fw_signal_list", nil, &list)
	for _, key := range []string{"count", "name", "greeting"} {
		if !slices.ContainsFunc(list.Signals, func(v signalValue) bool { return v.Key == key }) {
			t.Errorf("fw_signal_list: got %+v, want key %q", list.Signals, key)
		}
	}
	var inspect struct {
		Route      string        `json:"route"`
		OwnerCount int           `json:"ownerCount"`
		Signals    []signalValue `json:"signals"`
	}
	s.ok(t, "fw_inspect", nil, &inspect)
	if inspect.Route != "/" || inspect.OwnerCount == 0 || len(inspect.Signals) == 0 {
		t.Errorf("fw_inspect: got %+v, want route /, owners and signals", inspect)
	}

	// An int signal must take a JSON number.
	var set signalValue
	s.ok(t, "fw_signal_set", map[string]any{"key": "count", "value": 41}, &set)
	if set.Value != float64(41) {
		t.Errorf("fw_signal_set: got %v, want 41", set.Value)
	}
	s.ok(t, "fw_wait_for", map[string]any{"condition": "textPresent", "text": "Count: 41"}, nil)
	s.ok(t, "fw_wait_for", map[string]any{"condition": "signalEquals", "key": "count", "value": 41}, nil)
	s.fails(t, "fw_signal_set", map[string]any{"key": "count", "value": "not a number"}, "FW-MCP-SIGNAL")
	s.fails(t, "fw_signal_set", map[string]any{"key": "nope", "value": 1}, "FW-MCP-SIGNAL")
	s.drive(t,
		map[string]any{"type": "click", "ref": ref},
		map[string]any{"type": "assertText", "selector": "#count", "text": "Count: 42"})

	var why struct {
		Found bool `json:"found"`
		Owner *struct {
			Name string `json:"name"`
		} `json:"owner"`
		Explanation string `json:"explanation"`
	}
	s.ok(t, "fw_why", map[string]any{"selector": "#count"}, &why)
	if !why.Found || why.Owner == nil || !strings.Contains(why.Owner.Name, "HomePage") {
		t.Errorf("fw_why: got %+v (%+v), want an owner named after HomePage", why, why.Owner)
	}

	var trace struct {
		Events []struct {
			Kind   string `json:"kind"`
			Target string `json:"target"`
		} `json:"events"`
	}
	raw := s.ok(t, "fw_trace_causal", nil, &trace)
	wrote := false
	for _, e := range trace.Events {
		wrote = wrote || (e.Kind == "signal.set" && e.Target == "count")
	}
	if !wrote {
		t.Errorf("fw_trace_causal: got %s, want the write to count", raw)
	}

	var owners struct {
		Name     string     `json:"name"`
		Children []treeNode `json:"children"`
	}
	raw = s.ok(t, "fw_owner_tree", nil, &owners)
	if len(owners.Children) == 0 || !strings.Contains(raw, "HomePage") || !strings.Contains(raw, "ItemRow") {
		t.Errorf("fw_owner_tree: got %.600s, want a tree naming HomePage and ItemRow", raw)
	}

	var breaks struct {
		Breaks []struct {
			Label  string       `json:"label"`
			Fields []breakField `json:"fields"`
			Stack  []breakFrame `json:"stack"`
		} `json:"breaks"`
	}
	raw = s.ok(t, "fw_breaks", map[string]any{"label": "counter.inc"}, &breaks)
	if len(breaks.Breaks) == 0 {
		t.Fatalf("fw_breaks: got %s, want a snapshot of counter.inc", raw)
	}
	first := breaks.Breaks[0]
	if first.Label != "counter.inc" || !slices.Contains(first.Fields, breakField{"count", "1"}) || !appFrame(first.Stack) {
		t.Errorf("fw_breaks: got %+v, want label counter.inc, count=1 and a Go frame in ui/app.go", first)
	}

	s.ok(t, "fw_probes", nil, &probes)
	if len(probes.Records) == 0 {
		t.Fatalf("fw_probes: got no records, want counter.probe")
	}
	fields := probes.Records[0].Fields
	if probes.Records[0].Label != "counter.probe" || !slices.Contains(fields, breakField{"count", "1"}) {
		t.Errorf("fw_probes: got %+v, want counter.probe with count=1", probes.Records[0])
	}
	if !slices.ContainsFunc(fields, func(f breakField) bool {
		return f.Key == "password" && strings.Contains(strings.ToLower(f.Value), "redacted")
	}) {
		t.Errorf("fw_probes: got %+v, want the password redacted", fields)
	}

	var stack struct {
		Text       string `json:"text"`
		Goroutines []struct {
			ID     int          `json:"id"`
			Frames []breakFrame `json:"frames"`
		} `json:"goroutines"`
	}
	s.ok(t, "fw_stack", nil, &stack)
	if len(stack.Goroutines) == 0 || len(stack.Goroutines[0].Frames) == 0 || !strings.Contains(stack.Text, "goroutine ") {
		t.Errorf("fw_stack: got %d goroutines and %d bytes of text, want stacks with frames", len(stack.Goroutines), len(stack.Text))
	}

	logged := s.console(t, map[string]any{"source": "go"})
	if !strings.Contains(fmt.Sprint(logged.Entries), "counter clicked 1") {
		t.Errorf("fw_console source=go: got %+v, want the println of the click", logged.Entries)
	}

	// RPC.
	s.drive(t,
		map[string]any{"type": "type", "selector": "#who", "text": "Ada"},
		map[string]any{"type": "click", "selector": "#greet"},
		map[string]any{"type": "waitFor", "condition": "textPresent", "text": "Hello Ada from the server", "timeoutMs": 30000})
	var network struct {
		Entries []struct {
			RPC    string `json:"rpc"`
			Status int    `json:"status"`
		} `json:"entries"`
	}
	raw = s.ok(t, "fw_network", map[string]any{"filter": "hello", "includeBodies": true}, &network)
	if len(network.Entries) != 1 || network.Entries[0].RPC != "hello" || network.Entries[0].Status != 200 {
		t.Errorf("fw_network: got %s, want one hello RPC with status 200", raw)
	}

	// Network faults: a rule that never matches the app's traffic is set and
	// cleared, and the page goes offline and back.
	var fault struct {
		Rules   []any `json:"rules"`
		Offline bool  `json:"offline"`
	}
	raw = s.ok(t, "fw_net_fault", map[string]any{"rules": []map[string]any{{"url": "/no-such-path", "status": 503}}}, &fault)
	if len(fault.Rules) != 1 {
		t.Errorf("fw_net_fault: got %s, want one rule", raw)
	}
	raw = s.ok(t, "fw_net_fault", map[string]any{"clear": true}, &fault)
	if len(fault.Rules) != 0 {
		t.Errorf("fw_net_fault clear: got %s, want no rules", raw)
	}
	for _, offline := range []bool{true, false} {
		raw = s.ok(t, "fw_offline", map[string]any{"offline": offline}, &fault)
		if fault.Offline != offline {
			t.Errorf("fw_offline %v: got %s", offline, raw)
		}
	}

	// Emulation: the page reads back the dark scheme and the 375 px viewport
	// through matchMedia and innerWidth. Reset returns the environment the browser
	// was opened with, so the page's colour scheme goes back to its baseline
	// reading (the machine's own preference when no override is set).
	type pageEnv struct {
		Width int  `json:"width"`
		Dark  bool `json:"dark"`
	}
	var emu struct {
		Page pageEnv `json:"page"`
	}
	s.ok(t, "fw_emulate", map[string]any{"reset": true}, &emu)
	baseline := emu.Page
	raw = s.ok(t, "fw_emulate", map[string]any{"colorScheme": "dark", "width": 375}, &emu)
	if emu.Page.Width != 375 || !emu.Page.Dark {
		t.Errorf("fw_emulate dark 375: got %s, want the page at width 375 and dark", raw)
	}
	raw = s.ok(t, "fw_emulate", map[string]any{"reset": true}, &emu)
	if emu.Page != baseline {
		t.Errorf("fw_emulate reset: got %s, want the page back at %+v", raw, baseline)
	}

	// Matrix: a 2x2 grid of themes and widths. Every cell reloads the page in its
	// environment; the reply gives each cell's status, and the report written
	// beside it keeps what the page read back in every cell.
	var matrix struct {
		Total int    `json:"total"`
		Dir   string `json:"dir"`
		Cells []struct {
			ID     string                     `json:"id"`
			Env    map[string]json.RawMessage `json:"env"`
			Status string                     `json:"status"`
			Error  string                     `json:"error"`
		} `json:"cells"`
	}
	raw = s.ok(t, "fw_matrix", map[string]any{
		"axes":   map[string]any{"theme": []string{"light", "dark"}, "width": []int{375, 1280}},
		"checks": []string{"overflow", "console"},
	}, &matrix)
	if matrix.Total != 4 || len(matrix.Cells) != 4 {
		t.Fatalf("fw_matrix: got %s, want 4 cells", raw)
	}
	report, err := os.ReadFile(filepath.Join(matrix.Dir, "matrix.json"))
	if err != nil {
		t.Fatalf("fw_matrix report: %v", err)
	}
	var kept struct {
		Cells []struct {
			ID   string   `json:"id"`
			Page *pageEnv `json:"page"`
		} `json:"cells"`
	}
	if err := json.Unmarshal(report, &kept); err != nil {
		t.Fatalf("fw_matrix report: decode: %v", err)
	}
	pages := map[string]*pageEnv{}
	for _, c := range kept.Cells {
		pages[c.ID] = c.Page
	}
	for _, c := range matrix.Cells {
		if c.Status != "pass" && c.Status != "fail" {
			t.Errorf("fw_matrix cell %s: got status %q (%s), want pass or fail", c.ID, c.Status, c.Error)
		}
		var theme string
		var width int
		if err := json.Unmarshal(c.Env["theme"], &theme); err != nil {
			t.Fatalf("fw_matrix cell %s: env theme %s: %v", c.ID, c.Env["theme"], err)
		}
		if err := json.Unmarshal(c.Env["width"], &width); err != nil {
			t.Fatalf("fw_matrix cell %s: env width %s: %v", c.ID, c.Env["width"], err)
		}
		page := pages[c.ID]
		if page == nil {
			t.Errorf("fw_matrix cell %s: no page reading in the report, want the one the cell set", c.ID)
			continue
		}
		if wantDark := theme == "dark"; page.Dark != wantDark || page.Width != width {
			t.Errorf("fw_matrix cell %s (%s, %dpx): got page width %d dark %v, want width %d dark %v",
				c.ID, theme, width, page.Width, page.Dark, width, wantDark)
		}
	}

	// Workers, storage, permissions and virtual passkeys (#144).
	var targets struct {
		Targets []struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionId"`
		} `json:"targets"`
	}
	raw = s.ok(t, "fw_targets", nil, &targets)
	if !slices.ContainsFunc(targets.Targets, func(x struct {
		Type      string `json:"type"`
		SessionID string `json:"sessionId"`
	}) bool {
		return x.Type == "page" && x.SessionID == s.sid
	}) {
		t.Errorf("fw_targets: got %s, want the session's page", raw)
	}
	raw = s.ok(t, "fw_storage", map[string]any{"op": "list", "area": "localStorage"}, nil)
	if !strings.Contains(raw, `"localStorage"`) {
		t.Errorf("fw_storage list: got %s", raw)
	}
	s.ok(t, "fw_storage", map[string]any{"op": "clear", "area": "sessionStorage", "key": "no-such-key"}, nil)
	raw = s.ok(t, "fw_permissions", map[string]any{"grant": []string{"geolocation"}}, nil)
	if !strings.Contains(raw, "granted") {
		t.Errorf("fw_permissions grant: got %s, want granted", raw)
	}
	s.ok(t, "fw_permissions", map[string]any{"reset": true}, nil)
	var passkeys struct {
		Authenticators []string `json:"authenticators"`
	}
	raw = s.ok(t, "fw_webauthn", map[string]any{"op": "add"}, &passkeys)
	if len(passkeys.Authenticators) != 1 {
		t.Errorf("fw_webauthn add: got %s, want one authenticator", raw)
	}
	s.ok(t, "fw_webauthn", map[string]any{"op": "list"}, nil)
	s.ok(t, "fw_webauthn", map[string]any{"op": "remove"}, nil)

	// Components.
	var tree struct {
		Components []treeNode `json:"components"`
	}
	raw = s.ok(t, "fw_component_tree", nil, &tree)
	var page, keys []string
	for _, n := range flatten(tree.Components, func(n treeNode) []treeNode { return n.Children }) {
		if strings.Contains(n.Name, "HomePage") {
			page = append(page, n.Name)
		}
		if n.Name == "ItemRow" && n.Key != nil {
			keys = append(keys, *n.Key)
		}
	}
	slices.Sort(keys)
	if len(page) == 0 || !slices.Equal(keys, []string{"1", "2", "3"}) {
		t.Errorf("fw_component_tree: got %.900s, want HomePage and ItemRow keys 1, 2 and 3", raw)
	}
	var filtered struct {
		Matched int `json:"matched"`
	}
	s.ok(t, "fw_component_tree", map[string]any{"filter": map[string]any{"name": "ItemRow", "key": 2}}, &filtered)
	if filtered.Matched != 1 {
		t.Errorf("fw_component_tree filtered by name and key: got %d matches, want 1", filtered.Matched)
	}
	var component struct {
		Found       bool   `json:"found"`
		Name        string `json:"name"`
		HTML        string `json:"html"`
		Screenshot  string `json:"screenshot"`
		BoundingBox *struct {
			Width float64 `json:"width"`
		} `json:"boundingBox"`
		Source struct {
			File string `json:"file"`
		} `json:"source"`
		Accessibility any `json:"accessibility"`
	}
	raw = s.ok(t, "fw_component", map[string]any{"name": "ItemRow", "key": "2"}, &component)
	if !component.Found || component.Name != "ItemRow" || !strings.Contains(component.HTML, "pear") || component.BoundingBox == nil || component.BoundingBox.Width <= 0 || component.Source.File == "" {
		t.Errorf("fw_component: got %.900s, want ItemRow 2 with its HTML, box and source", raw)
	}
	wantPNG(t, "fw_component screenshot", component.Screenshot)
	if strings.Contains(raw, `"screenshot":"requires`) {
		t.Errorf("fw_component: got %.900s, want no unavailable screenshot in a managed browser", raw)
	}
	missing := s.fails(t, "fw_component", map[string]any{"name": "ItemRow", "key": "99"}, "FW-MCP-COMPONENT-NOT-FOUND")
	if !strings.Contains(missing.raw, `"details":{`) || !strings.Contains(missing.raw, `"candidates"`) {
		t.Errorf("fw_component not found: got %s, want the candidates and owner details", missing.raw)
	}
	var highlight struct {
		Highlighted bool  `json:"highlighted"`
		Cleared     bool  `json:"cleared"`
		Rects       []any `json:"rects"`
	}
	raw = s.ok(t, "fw_highlight", map[string]any{"name": "ItemRow", "key": "2", "durationMs": 0}, &highlight)
	if !highlight.Highlighted || len(highlight.Rects) == 0 {
		t.Errorf("fw_highlight: got %s, want an outline", raw)
	}
	raw = s.ok(t, "fw_highlight", map[string]any{"clear": true}, &highlight)
	if !highlight.Cleared {
		t.Errorf("fw_highlight clear: got %s, want cleared", raw)
	}

	// Accessibility audit, from Chrome's tree.
	var audit struct {
		Source     string `json:"source"`
		Findings   []any  `json:"findings"`
		FocusOrder []any  `json:"focusOrder"`
	}
	raw = s.ok(t, "fw_a11y_audit", map[string]any{}, &audit)
	if audit.Source != "chrome" || audit.Findings == nil || len(audit.FocusOrder) == 0 {
		t.Errorf("fw_a11y_audit: got %.900s, want Chrome's findings and a focus order", raw)
	}
	raw = s.ok(t, "fw_component", map[string]any{"name": "ItemRow", "key": "2", "includeScreenshot": false}, &component)
	a11y, _ := json.Marshal(component.Accessibility)
	if !strings.Contains(string(a11y), `"source":"chrome"`) || !strings.Contains(string(a11y), `"role":"listitem"`) || !strings.Contains(string(a11y), "pear") {
		t.Errorf("fw_component accessibility: got %.900s, want Chrome's subtree of ItemRow 2", raw)
	}

	// Styles and CSS coverage, over CDP.
	var styled struct {
		Element    string `json:"element"`
		Properties []struct {
			Property string `json:"property"`
			Computed string `json:"computed"`
		} `json:"properties"`
	}
	raw = s.ok(t, "fw_styles", map[string]any{"selector": "#inc", "properties": []string{"display"}, "pseudo": []string{"hover"}}, &styled)
	if !strings.HasPrefix(styled.Element, "button#inc") || len(styled.Properties) != 1 || styled.Properties[0].Computed == "" {
		t.Errorf("fw_styles: got %.900s, want the computed display of #inc", raw)
	}
	var cover struct {
		Routes []string `json:"routes"`
		Total  int      `json:"total"`
	}
	raw = s.ok(t, "fw_css_coverage", map[string]any{"routes": []string{"/about"}}, &cover)
	if !slices.Equal(cover.Routes, []string{"/about"}) {
		t.Errorf("fw_css_coverage: got %.900s, want the /about route", raw)
	}
	s.waitText(t, "Bridge fixture")

	// Screenshots.
	var shot struct {
		Data   string `json:"data"`
		Format string `json:"format"`
		Width  int    `json:"width"`
	}
	s.ok(t, "fw_screenshot", map[string]any{"fullPage": true}, &shot)
	wantPNG(t, "fw_screenshot", shot.Data)
	s.ok(t, "fw_screenshot", map[string]any{"selector": "#count"}, &shot)
	wantPNG(t, "fw_screenshot selector", shot.Data)
	if shot.Width <= 0 {
		t.Errorf("fw_screenshot selector: got width %d, want the element's", shot.Width)
	}

	// Profile with an action.
	var profile struct {
		Summary string       `json:"summary"`
		Drive   *driveResult `json:"drive"`
	}
	s.ok(t, "fw_profile", map[string]any{"reset": true, "actions": []map[string]any{{"type": "click", "selector": "#inc"}}}, &profile)
	if profile.Drive == nil || !profile.Drive.Passed || !strings.Contains(profile.Summary, "Scale Profile") {
		t.Errorf("fw_profile: got %+v, want a passed drive and a summary", profile)
	}
	// The actions run as trusted input in a managed browser, between the start and the stop of the profile.
	if profile.Drive != nil && !profile.Drive.Trusted {
		t.Errorf("fw_profile drive: got trusted=false, want trusted input in a managed browser")
	}

	checkPerformanceTools(t, s)

	// Recording.
	var started struct {
		RecordingID string `json:"recordingId"`
	}
	s.ok(t, "fw_recording_start", map[string]any{"label": "bridge " + s.c.name()}, &started)
	s.drive(t, map[string]any{"type": "click", "selector": "#inc"})
	var stopped struct {
		Signals      []signalValue `json:"signals"`
		CausalEvents []any         `json:"causalEvents"`
	}
	raw = s.ok(t, "fw_recording_stop", map[string]any{"recordingId": started.RecordingID}, &stopped)
	if len(stopped.Signals) == 0 || len(stopped.CausalEvents) == 0 {
		t.Errorf("fw_recording_stop: got %.600s, want the signals and causal events of the page", raw)
	}
	var exported struct {
		Code string `json:"code"`
	}
	s.ok(t, "fw_export_test", map[string]any{"recordingId": started.RecordingID, "dryRun": true}, &exported)
	if !strings.Contains(exported.Code, "func Test") {
		t.Errorf("fw_export_test: got %.300s, want a Go test", exported.Code)
	}

	// Replay: a stamped run of a navigate and a click records the hash of every
	// step, and the stamped session replays against the same page with the same
	// hashes on every step.
	const bridgeReplay = `{"formatVersion":1,"initialURL":"/","steps":[` +
		`{"seq":1,"offsetMs":0,"kind":"navigate","target":"/"},` +
		`{"seq":2,"offsetMs":1,"kind":"click","selector":"#inc"}]}`
	var stamped struct {
		OK      bool            `json:"ok"`
		Session json.RawMessage `json:"session"`
		Steps   []struct {
			Status   string `json:"status"`
			DOMHash  string `json:"domHash"`
			Expected string `json:"expectedDOMHash"`
			Error    string `json:"error"`
		} `json:"steps"`
	}
	// A hard reload resets the page's state, so each run starts from the same page.
	freshPage := func() {
		t.Helper()
		s.ok(t, "fw_reload", map[string]any{"hard": true}, nil)
		s.waitText(t, "Bridge fixture")
		s.ready(t)
	}
	replayArgs := func(sessionJSON string, extra map[string]any) map[string]any {
		args := map[string]any{"sessionId": s.sid, "sessionJson": sessionJSON}
		if s.lease != "" {
			args["leaseId"] = s.lease
		}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}
	freshPage()
	s.ok(t, "fw_replay_run", replayArgs(bridgeReplay, map[string]any{"stampHashes": true, "withHTML": true}), &stamped)
	if !stamped.OK || len(stamped.Steps) != 2 || len(stamped.Session) == 0 {
		t.Fatalf("fw_replay_run stamp: got ok=%v steps=%+v session=%d bytes, want a stamped session of 2 steps", stamped.OK, stamped.Steps, len(stamped.Session))
	}
	var replayed struct {
		OK         bool            `json:"ok"`
		Divergence json.RawMessage `json:"divergence"`
		Steps      []struct {
			Status   string `json:"status"`
			DOMHash  string `json:"domHash"`
			Expected string `json:"expectedDOMHash"`
			Error    string `json:"error"`
		} `json:"steps"`
	}
	freshPage()
	s.ok(t, "fw_replay_run", replayArgs(string(stamped.Session), nil), &replayed)
	if !replayed.OK || (len(replayed.Divergence) > 0 && string(replayed.Divergence) != "null") {
		t.Errorf("fw_replay_run: got ok=%v divergence=%s, want the stamped session to replay clean", replayed.OK, replayed.Divergence)
	}
	for i, st := range replayed.Steps {
		if st.Status != "ok" || st.Expected == "" || st.Expected != st.DOMHash {
			t.Errorf("fw_replay_run step %d: got status %q hash %q, want ok with the recorded hash %q", i+1, st.Status, st.DOMHash, st.Expected)
		}
	}

	// No CSP violation and no console error up to here.
	if errs := s.console(t, map[string]any{"level": "error"}); len(errs.Entries) != 0 {
		t.Errorf("console errors before the deliberate panic: %+v\nnetwork: %.2000s", errs.Entries,
			s.call(t, "fw_network", map[string]any{}).raw)
	}
	if csp := s.console(t, map[string]any{"source": "csp"}); len(csp.Entries) != 0 {
		t.Errorf("securitypolicyviolation before the faults: %+v", csp.Entries)
	}

	// A panic in a handler.
	var crash struct {
		Crash *struct {
			Message string `json:"message"`
		} `json:"crash"`
	}
	raw = s.ok(t, "fw_crash_report", nil, &crash)
	if crash.Crash != nil {
		t.Errorf("fw_crash_report before any crash: got %s, want null", raw)
	}
	s.drive(t, map[string]any{"type": "click", "selector": "#crash"})
	s.ok(t, "fw_wait_for", map[string]any{"condition": "consoleMatch", "contains": "fixture handler panic"}, nil)
	raw = s.ok(t, "fw_crash_report", nil, &crash)
	if crash.Crash == nil || !strings.Contains(crash.Crash.Message, "fixture handler panic") {
		t.Errorf("fw_crash_report: got %.600s, want the panic", raw)
	}
	checkNestedPanic(t, s)

	// Going back may restore the first page from the back-forward cache, where it
	// held no socket: it must reconnect and answer again.
	s.ok(t, "fw_navigate", map[string]any{"url": "/about"}, nil)
	s.waitText(t, "About the fixture")
	s.mounted(t, "about.mounted")
	s.drive(t, map[string]any{"type": "click", "selector": "#back"})
	s.waitText(t, "Bridge fixture")
	s.ready(t)
	t.Logf("after history.back: %s", s.ok(t, "fw_signal_get", map[string]any{"key": "count"}, nil))

	// Navigate, then reload keeping and dropping state.
	s.ok(t, "fw_navigate", map[string]any{"url": "/about"}, nil)
	s.waitText(t, "About the fixture")
	s.ok(t, "fw_navigate", map[string]any{"url": "/"}, nil)
	s.waitText(t, "Bridge fixture")
	s.ready(t)
	reload := func(hard bool, want float64) {
		t.Helper()
		s.ok(t, "fw_signal_set", map[string]any{"key": "count", "value": 7}, nil)
		s.ok(t, "fw_break_config", map[string]any{"label": "reload.marker", "mode": "record"}, nil)
		s.ok(t, "fw_reload", map[string]any{"hard": hard}, nil)
		// Break settings live in the page's memory: their absence proves a new page.
		s.retry(t, "the reloaded page", "fw_breaks", func() map[string]any { return map[string]any{} },
			func(r toolReply) bool { return r.OK && !strings.Contains(r.raw, "reload.marker") })
		s.retry(t, "count after reload", "fw_signal_get", func() map[string]any { return map[string]any{"key": "count"} },
			func(r toolReply) bool {
				return r.OK && strings.Contains(r.raw, `"value":`+strconv.FormatFloat(want, 'f', -1, 64))
			})
	}
	reload(false, 7)
	reload(true, 0)

	// The #faults button raises three cases through the app's own handler: a
	// rejected promise, a framework warning and a CSP violation. fw_console must
	// show each, and they are the only errors the session has apart from the panic.
	s.drive(t, map[string]any{"type": "click", "selector": "#faults"})
	s.ok(t, "fw_wait_for", map[string]any{"condition": "consoleMatch", "contains": "fixture rejection"}, nil)
	s.ok(t, "fw_wait_for", map[string]any{"condition": "consoleMatch", "contains": "FW-APP-BLOCKING-HANDLER"}, nil)
	s.ok(t, "fw_wait_for", map[string]any{"condition": "consoleMatch", "source": "csp"}, nil)
	all := s.console(t, map[string]any{}).Entries
	var rejected, warned, violated bool
	for _, e := range all {
		rejected = rejected || (e.Source == "js" && e.Kind == "rejection" && strings.Contains(e.Text, "fixture rejection"))
		warned = warned || (e.Source == "framework" && e.Code == "FW-APP-BLOCKING-HANDLER" && e.Level == "warn")
		violated = violated || e.Source == "csp"
	}
	if !rejected || !warned || !violated {
		t.Errorf("fw_console after #faults: rejection=%v framework warning=%v csp=%v, want all three: %+v", rejected, warned, violated, all)
	}
	for _, e := range s.console(t, map[string]any{"level": "error"}).Entries {
		// The CSP violation also comes back as an audit issue, which is the same fault.
		if e.Source == "csp" || (e.Source == "audit" && strings.Contains(e.Code, "ContentSecurityPolicy")) ||
			strings.Contains(e.Text, "fixture handler panic") || strings.Contains(e.Text, "fixture rejection") ||
			// The panic checkNestedPanic raises.
			strings.Contains(e.Text, "index out of range [7]") {
			continue
		}
		t.Errorf("unexpected console error: %+v", e)
	}

	// Closing leaves no process.
	s.ok(t, "fw_browser_close", map[string]any{"sessionId": s.sid}, nil)
	closed = true
	eventually(t, 15*time.Second, "the browser process to exit", func() bool { return !processAlive(opened.PID) })
	var left struct {
		Browsers []any `json:"browsers"`
	}
	s.ok(t, "fw_browser_list", nil, &left)
	if len(left.Browsers) != 0 {
		t.Errorf("fw_browser_list after close: got %v, want none", left.Browsers)
	}
	s.fails(t, "fw_browser_close", map[string]any{"sessionId": s.sid}, "FW-BROWSER-UNKNOWN")
}

// checkToolList compares tools/list with the golden file of names and schemas.
func checkToolList(t *testing.T, c client) {
	t.Helper()
	r := c.rpc(t, "tools/list", map[string]any{})
	if r.Error != nil {
		t.Fatalf("tools/list: %v", r.Error)
	}
	got, err := mcpserver.CanonicalToolList(r.Result)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "mcpserver", "testdata", "mcp-tools.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
		t.Errorf("tools/list over %s differs from the golden file; see TestToolListGolden in mcpserver", c.name())
	}
}

// TestAgentBridgeContract runs a fixture app under `fw dev` and calls every
// live-session MCP tool against a managed browser, once through `fw mcp` and
// once through /_fw/mcp. It needs Chrome, Chromium or Edge: without one it is
// skipped, or fails when FW_REQUIRE_BROWSER=1 (as in CI).
func TestAgentBridgeContract(t *testing.T) {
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
	f := startDevFixture(t, browser)

	for _, transport := range []string{"stdio", "http"} {
		t.Run(transport, func(t *testing.T) {
			s := &session{calls: map[string]int{}}
			if transport == "stdio" {
				s.c = startStdioClient(t, f)
			} else {
				s.c = &httpClient{info: f.info}
				var lease struct {
					LeaseID string `json:"leaseId"`
				}
				s.ok(t, "fw_lease_acquire", map[string]any{"holder": "bridge-e2e", "reason": "contract test", "ttlSec": 300}, &lease)
				s.lease = lease.LeaseID
				defer s.call(t, "fw_lease_release", nil)
			}
			checkToolList(t, s.c)
			exercise(t, s)
			if t.Failed() {
				return
			}
			for _, tool := range mcpserver.LiveSessionTools() {
				if s.calls[tool] == 0 {
					t.Errorf("live-session tool %s was not exercised", tool)
				}
				t.Logf("%-6s %-20s ok (%d calls)", transport, tool, s.calls[tool])
			}
		})
	}

	// Every browser is closed, so no profile may remain.
	eventually(t, 20*time.Second, "browser profiles to be removed", func() bool {
		entries, err := os.ReadDir(filepath.Join(f.tmp, "fw-browsers"))
		return os.IsNotExist(err) || (err == nil && len(entries) == 0)
	})
}
