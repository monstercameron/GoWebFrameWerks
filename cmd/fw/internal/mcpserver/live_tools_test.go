package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// liveToolCalls is, for every live-session tool, arguments that pass its
// validation and the request `fw mcp` must send to the dev server for it. In
// args, $REC stands for the ID of a recording the test starts first.
var liveToolCalls = map[string]struct{ args, forwards string }{
	"fw_a11y_audit":      {`{}`, "fw_a11y_audit"},
	"fw_break_config":    {`{"label":"a","mode":"record"}`, "fw_break_config"},
	"fw_breaks":          {`{}`, "fw_breaks"},
	"fw_browser_close":   {`{"sessionId":"s1"}`, "fw_browser_close"},
	"fw_browser_list":    {`{}`, "fw_browser_list"},
	"fw_browser_open":    {`{"url":"/"}`, "fw_browser_open"},
	"fw_component":       {`{"name":"Row"}`, "fw_component"},
	"fw_component_tree":  {`{}`, "fw_component_tree"},
	"fw_console":         {`{}`, "fw_console"},
	"fw_crash_report":    {`{}`, "fw_crash_report"},
	"fw_css_coverage":    {`{}`, "fw_css_coverage"},
	"fw_emulate":         {`{"colorScheme":"dark"}`, "fw_emulate"},
	"fw_matrix":          {`{"url":"/","axes":{"width":[375]}}`, "fw_matrix"},
	"fw_drive":           {`{"actions":[{"type":"click","selector":"#a"}]}`, "fw_drive"},
	"fw_replay_run":      {`{"sessionId":"s1","sessionJson":"{}"}`, "fw_replay_run"},
	"fw_highlight":       {`{"name":"Row"}`, "fw_highlight"},
	"fw_inspect":         {`{}`, "fw_inspect"},
	"fw_navigate":        {`{"url":"/about"}`, "fw_navigate"},
	"fw_cpu_profile":     {`{}`, "fw_cpu_profile"},
	"fw_metrics":         {`{}`, "fw_metrics"},
	"fw_trace":           {`{}`, "fw_trace"},
	"fw_wasm_debug":      {`{"file":"ui/app.go","line":109}`, "fw_wasm_debug"},
	"fw_net_fault":       {`{"rules":[{"rpc":"hello","status":500}]}`, "fw_net_fault"},
	"fw_network":         {`{}`, "fw_network"},
	"fw_offline":         {`{"offline":true}`, "fw_offline"},
	"fw_owner_tree":      {`{}`, "fw_owner_tree"},
	"fw_permissions":     {`{"grant":["geolocation"]}`, "fw_permissions"},
	"fw_probes":          {`{}`, "fw_probes"},
	"fw_profile":         {`{"actions":[{"type":"click","selector":"#a"}]}`, "fw_profile"},
	"fw_recording_start": {`{}`, "fw_session_list"},
	"fw_recording_stop":  {`{"recordingId":"$REC"}`, "fw_signal_list"},
	"fw_reload":          {`{}`, "fw_reload"},
	"fw_screenshot":      {`{}`, "fw_screenshot"},
	"fw_session_list":    {`{}`, "fw_session_list"},
	"fw_signal_get":      {`{"key":"count"}`, "fw_signal_get"},
	"fw_signal_list":     {`{}`, "fw_signal_list"},
	"fw_signal_set":      {`{"key":"count","value":1}`, "fw_signal_set"},
	"fw_snapshot":        {`{}`, "fw_snapshot"},
	"fw_stack":           {`{}`, "fw_stack"},
	"fw_storage":         {`{"op":"list","area":"localStorage"}`, "fw_storage"},
	"fw_styles":          {`{"selector":"#a"}`, "fw_styles"},
	"fw_targets":         {`{}`, "fw_targets"},
	"fw_trace_causal":    {`{}`, "fw_trace_causal"},
	"fw_wait_for":        {`{"condition":"textPresent","text":"a"}`, "fw_wait_for"},
	"fw_webauthn":        {`{"op":"add"}`, "fw_webauthn"},
	"fw_why":             {`{"ref":"e1"}`, "fw_why"},
}

// offlineTools are the tools that need no live browser session: they read or
// write the project, run the toolchain, or own their process (fw_debug_*).
var offlineTools = []string{
	"fw_api", "fw_budget_check", "fw_build", "fw_build_report", "fw_changelog", "fw_claims",
	"fw_config_get", "fw_config_patch", "fw_config_reset", "fw_config_set",
	"fw_debug_break", "fw_debug_clear", "fw_debug_continue", "fw_debug_eval",
	"fw_debug_list", "fw_debug_start", "fw_debug_state", "fw_debug_step", "fw_debug_stop",
	"fw_doclint", "fw_doctor", "fw_error_code_lookup", "fw_export", "fw_export_test",
	"fw_feature_disable", "fw_feature_enable", "fw_feature_list", "fw_flag_create",
	"fw_flag_delete", "fw_flag_update", "fw_i18n_add_key", "fw_i18n_audit",
	"fw_import_html", "fw_job_cancel", "fw_job_status", "fw_lease_acquire",
	"fw_lease_release", "fw_lease_renew", "fw_lease_status", "fw_parallel_create",
	"fw_parallel_list", "fw_replay_inspect", "fw_replay_to_test", "fw_test_failures", "fw_reprobuild", "fw_server_log",
	"fw_route_create", "fw_route_delete", "fw_route_list", "fw_route_update",
	"fw_rpc_create", "fw_rpc_delete", "fw_rpc_list", "fw_scaffold_new", "fw_size_analyze",
	"fw_skill_read", "fw_skills_list", "fw_symbolicate", "fw_test_run",
	"fw_theme_delete_token", "fw_theme_get", "fw_theme_set_token", "fw_verify_headless",
	"fw_vet",
}

// recordingDevServer answers every bridge request with an empty success and
// remembers the tools it was asked to run.
type recordingDevServer struct {
	mu    sync.Mutex
	calls []string
}

func (d *recordingDevServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     any `json:"id"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	d.calls = append(d.calls, req.Params.Name)
	d.mu.Unlock()
	env := `{"ok":true,"data":{}}`
	if req.Params.Name == "fw_lease_acquire" {
		env = `{"ok":true,"data":{"leaseId":"remote-lease"}}`
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0", "id": req.ID,
		"result": map[string]any{"content": []map[string]string{{"type": "text", "text": env}}},
	})
}

func (d *recordingDevServer) take() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	calls := d.calls
	d.calls = nil
	return calls
}

// stdioProject returns a project directory whose .fw/dev.json names a dev
// server that records what reaches it.
func stdioProject(t *testing.T) (string, *recordingDevServer) {
	t.Helper()
	dev := &recordingDevServer{}
	srv := httptest.NewServer(dev)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".fw"), 0o700); err != nil {
		t.Fatal(err)
	}
	disc, err := json.Marshal(DevDiscovery{MCPURL: srv.URL + "/_fw/mcp", MCPToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".fw", "dev.json"), disc, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, dev
}

// stdioSession is one running `fw mcp` server, spoken to line by line.
type stdioSession struct {
	in  *io.PipeWriter
	out *bufio.Scanner
}

// startStdio serves dir the way `fw mcp` does, with no hub configured, so the
// server picks RemoteHub itself.
func startStdio(t *testing.T, dir string) *stdioSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- New(Options{ProjectDir: dir, In: inR, Out: outW}).ServeStdio(context.Background())
		_ = outW.Close()
	}()
	t.Cleanup(func() {
		_ = inW.Close()
		_, _ = io.Copy(io.Discard, outR)
		if err := <-done; err != nil {
			t.Errorf("ServeStdio: %v", err)
		}
	})
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	return &stdioSession{in: inW, out: sc}
}

// call runs one tool and returns the reply line.
func (s *stdioSession) call(t *testing.T, tool, args string) string {
	t.Helper()
	request := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}` + "\n"
	if _, err := io.WriteString(s.in, request); err != nil {
		t.Fatalf("write %s: %v", tool, err)
	}
	if !s.out.Scan() {
		t.Fatalf("no reply to %s: %v", tool, s.out.Err())
	}
	return s.out.Text()
}

// TestRemoteHubForwardsEveryLiveSessionTool drives each live-session tool
// through the same server `fw mcp` runs, whose hub is RemoteHub, and checks the
// call reaches the dev server instead of failing as unsupported.
func TestRemoteHubForwardsEveryLiveSessionTool(t *testing.T) {
	dir, dev := stdioProject(t)
	for _, tool := range LiveSessionTools() {
		t.Run(tool, func(t *testing.T) {
			call, ok := liveToolCalls[tool]
			if !ok {
				t.Fatalf("no entry in liveToolCalls for %s", tool)
			}
			session := startStdio(t, dir)
			args := call.args
			if strings.Contains(args, "$REC") {
				id := regexp.MustCompile(`rec-[0-9a-f]+`).FindString(session.call(t, "fw_recording_start", `{}`))
				if id == "" {
					t.Fatal("fw_recording_start returned no recording ID")
				}
				args = strings.ReplaceAll(args, "$REC", id)
			}
			dev.take()
			reply := session.call(t, tool, args)
			if strings.Contains(reply, "FW-MCP-UNSUPPORTED") || strings.Contains(reply, `"error":{`) {
				t.Errorf("got %s, want a forwarded call", reply)
			}
			if calls := dev.take(); !slices.Contains(calls, call.forwards) {
				t.Errorf("dev server got %v, want %s (reply %s)", calls, call.forwards, reply)
			}
		})
	}
}

// TestEveryToolIsClassified fails when a tool is registered without saying
// whether it needs a live session, so a new live tool cannot skip the two
// transport tests.
func TestEveryToolIsClassified(t *testing.T) {
	s := New(Options{ProjectDir: t.TempDir()})
	live := LiveSessionTools()
	for _, name := range s.toolOrder {
		if slices.Contains(live, name) == slices.Contains(offlineTools, name) {
			t.Errorf("tool %s: want it in exactly one of liveSessionTools (live_tools.go) and offlineTools", name)
		}
	}
	for _, name := range slices.Concat(live, offlineTools) {
		if _, ok := s.tools[name]; !ok {
			t.Errorf("tool %s is listed but not registered", name)
		}
	}
	if len(liveToolCalls) != len(live) {
		t.Errorf("liveToolCalls has %d entries, want %d", len(liveToolCalls), len(live))
	}
}

// The tools that change the running page need the write lease, and must not
// report a project mutation: that rebuilds and reloads the page, which would
// throw the change away.
func TestPageWritingToolsNeedALeaseAndDoNotRebuild(t *testing.T) {
	rebuilds := 0
	s := New(Options{ProjectDir: t.TempDir(), Runtime: newBridgeMockHub(), OnMutate: func() { rebuilds++ }})
	lease, err, _ := s.leases.Acquire("test", "page writes", 60)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"fw_signal_set", map[string]any{"key": "count", "value": 1}},
		{"fw_navigate", map[string]any{"url": "/about"}},
		{"fw_reload", map[string]any{}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			handler := s.tools[tc.tool].Handler
			if _, rpcErr := handler(context.Background(), tc.args); rpcErr == nil {
				t.Error("without the lease: got no error, want the call refused")
			}
			params, err := json.Marshal(map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": tc.tool, "arguments": withLease(tc.args, lease.LeaseID)},
			})
			if err != nil {
				t.Fatal(err)
			}
			reply, err := json.Marshal(s.handleRawJSONRPC(context.Background(), params))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(reply), `\"ok\":true`) {
				t.Errorf("with a lease: got %s, want success", reply)
			}
			if rebuilds != 0 {
				t.Errorf("rebuilds: got %d, want 0", rebuilds)
			}
		})
	}
}

func withLease(args map[string]any, leaseID string) map[string]any {
	out := maps.Clone(args)
	out["leaseId"] = leaseID
	return out
}
