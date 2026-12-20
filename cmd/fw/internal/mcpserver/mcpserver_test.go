package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func callMCPHTTP(t *testing.T, h http.Handler, host, origin, authHeader, urlPath string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(http.MethodPost, urlPath, &buf)
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeToolEnvelope(t *testing.T, rec *httptest.ResponseRecorder) (rpcResponse, map[string]any) {
	t.Helper()
	var resp rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal rpcResponse: %v (body=%s)", err, rec.Body.String())
	}
	if resp.Error != nil {
		return resp, nil
	}
	b, _ := json.Marshal(resp.Result)
	var callRes mcpToolCallResult
	if err := json.Unmarshal(b, &callRes); err != nil {
		t.Fatalf("unmarshal mcpToolCallResult: %v", err)
	}
	var env map[string]any
	if len(callRes.Content) > 0 {
		_ = json.Unmarshal([]byte(callRes.Content[0].Text), &env)
	}
	return resp, env
}

func TestMCPLoopbackSecurityContract(t *testing.T) {
	srv := New(Options{ProjectDir: t.TempDir(), MCPToken: "secret-token-256"})
	h := srv.HTTPHandler()

	tests := []struct {
		name       string
		host       string
		origin     string
		auth       string
		urlPath    string
		wantStatus int
	}{
		{
			name:       "reject non-empty Origin with 403 and zero CORS",
			host:       "127.0.0.1:3000",
			origin:     "https://evil.example",
			auth:       "Bearer secret-token-256",
			urlPath:    "/_fw/mcp",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "reject localhost Origin with 403",
			host:       "localhost:3000",
			origin:     "http://localhost:3000",
			auth:       "Bearer secret-token-256",
			urlPath:    "/_fw/mcp",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "reject DNS rebinding Host with 403",
			host:       "rebind.attacker.com:3000",
			auth:       "Bearer secret-token-256",
			urlPath:    "/_fw/mcp",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "reject query-string token with 401",
			host:       "127.0.0.1:3000",
			auth:       "Bearer secret-token-256",
			urlPath:    "/_fw/mcp?token=secret-token-256",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "reject missing Bearer token with 401",
			host:       "127.0.0.1:3000",
			urlPath:    "/_fw/mcp",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "reject wrong Bearer token with 401",
			host:       "127.0.0.1:3000",
			auth:       "Bearer wrong-token",
			urlPath:    "/_fw/mcp",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "allow valid loopback Host, empty Origin, valid Bearer",
			host:       "[::1]:3000",
			auth:       "Bearer secret-token-256",
			urlPath:    "/_fw/mcp",
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := callMCPHTTP(t, h, tc.host, tc.origin, tc.auth, tc.urlPath, map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "ping",
			})
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			for k := range rec.Header() {
				if strings.HasPrefix(strings.ToLower(k), "access-control-") {
					t.Errorf("unexpected CORS header %q", k)
				}
			}
		})
	}
}

func TestMCPLeaseAndConfigOptimisticLock(t *testing.T) {
	dir := t.TempDir()
	if err := config.Save(filepath.Join(dir, "fw.json"), config.Default()); err != nil {
		t.Fatal(err)
	}
	srv := New(Options{ProjectDir: dir, MCPToken: "tok"})
	h := srv.HTTPHandler()
	auth := "Bearer tok"

	// 1. Mutation without lease -> -32001 LeaseRequired
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_feature_enable",
			"arguments": map[string]any{"feature": "pwa"},
		},
	})
	resp, _ := decodeToolEnvelope(t, rec)
	if resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
		t.Fatalf("got error %+v, want CodeLeaseRequired (%d)", resp.Error, CodeLeaseRequired)
	}

	// 2. Acquire lease
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_lease_acquire",
			"arguments": map[string]any{"holder": "agent-1", "ttlSec": 120},
		},
	})
	_, env := decodeToolEnvelope(t, rec)
	data := env["data"].(map[string]any)
	leaseID := data["leaseId"].(string)

	// 3. Second acquire -> -32002 LeaseConflict
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_lease_acquire",
			"arguments": map[string]any{"holder": "agent-2"},
		},
	})
	resp, _ = decodeToolEnvelope(t, rec)
	if resp.Error == nil || resp.Error.Code != CodeLeaseConflict {
		t.Fatalf("got error %+v, want CodeLeaseConflict (%d)", resp.Error, CodeLeaseConflict)
	}

	// 4. Reject unsafe -toolexec build flag
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "fw_config_patch",
			"arguments": map[string]any{
				"leaseId": leaseID,
				"patch":   map[string]any{"build": map[string]any{"flags": []string{"-toolexec=evil"}}},
			},
		},
	})
	_, env = decodeToolEnvelope(t, rec)
	if env["ok"] != false || env["code"] != "FW-MCP-CONFIG-INVALID" {
		t.Fatalf("expected FW-MCP-CONFIG-INVALID for -toolexec, got %+v", env)
	}

	// 5. Optimistic lock conflict on stale expectedRevision
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "fw_config_patch",
			"arguments": map[string]any{
				"leaseId":          leaseID,
				"expectedRevision": "sha256:stale",
				"patch":            map[string]any{"dev": map[string]any{"debounceMs": 90}},
			},
		},
	})
	resp, _ = decodeToolEnvelope(t, rec)
	if resp.Error == nil || resp.Error.Code != CodeOptimisticLockConflict {
		t.Fatalf("got error %+v, want CodeOptimisticLockConflict (%d)", resp.Error, CodeOptimisticLockConflict)
	}

	// 6. Release lease
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      6,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_lease_release",
			"arguments": map[string]any{"leaseId": leaseID},
		},
	})
	_, env = decodeToolEnvelope(t, rec)
	if env["ok"] != true {
		t.Fatalf("release failed: %+v", env)
	}
}

func TestMCPASTCRUDDryRunAndRealMutation(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "shared"), 0o755); err != nil {
		t.Fatal(err)
	}

	appGo := `package ui

// AppRouter configures application routes.
var AppRouter = router.New(
	router.Route("/", HomePage),
)
`
	rpcGo := `package shared

import "github.com/monstercameron/GoWebFrameWerks/rpc"

var Hello = rpc.Query[struct{}, string]("hello")
`
	themeGo := `package ui

var ThemeTokens = map[string]string{
	"--fw-primary": "#1d4ed8",
}
`
	if err := os.WriteFile(filepath.Join(dir, "ui", "app.go"), []byte(appGo), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shared", "rpc.go"), []byte(rpcGo), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ui", "theme.go"), []byte(themeGo), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := New(Options{ProjectDir: dir, Config: cfg, MCPToken: "tok"})
	h := srv.HTTPHandler()
	auth := "Bearer tok"

	// dryRun: true requires NO lease and must not modify disk.
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "fw_route_create",
			"arguments": map[string]any{
				"path":    "/users",
				"handler": "UsersPage",
				"dryRun":  true,
			},
		},
	})
	_, env := decodeToolEnvelope(t, rec)
	if env["ok"] != true {
		t.Fatalf("dryRun route_create failed: %+v", env)
	}
	data := env["data"].(map[string]any)
	if !strings.Contains(data["diff"].(string), `+"/users"`) && !strings.Contains(data["diff"].(string), `router.Route("/users", UsersPage)`) {
		t.Errorf("unexpected diff: %s", data["diff"])
	}
	onDisk, _ := os.ReadFile(filepath.Join(dir, "ui", "app.go"))
	if string(onDisk) != appGo {
		t.Fatal("dryRun modified ui/app.go on disk")
	}

	// Acquire lease for real AST mutations.
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_lease_acquire",
			"arguments": map[string]any{"holder": "ast-test"},
		},
	})
	_, leaseEnv := decodeToolEnvelope(t, rec)
	leaseID := leaseEnv["data"].(map[string]any)["leaseId"].(string)

	// Real route create
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "fw_route_create",
			"arguments": map[string]any{
				"leaseId": leaseID,
				"path":    "/users",
				"handler": "UsersPage",
			},
		},
	})
	_, env = decodeToolEnvelope(t, rec)
	if env["ok"] != true {
		t.Fatalf("route_create failed: %+v", env)
	}
	onDisk, _ = os.ReadFile(filepath.Join(dir, "ui", "app.go"))
	if !strings.Contains(string(onDisk), `router.Route("/users", UsersPage)`) || !strings.Contains(string(onDisk), "// AppRouter configures application routes.") {
		t.Errorf("route_create did not preserve comments or add route: %s", string(onDisk))
	}

	// Real rpc create
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "fw_rpc_create",
			"arguments": map[string]any{
				"leaseId": leaseID,
				"varName": "GetUser",
				"kind":    "Query",
				"name":    "getUser",
				"reqType": "string",
				"resType": "string",
			},
		},
	})
	_, env = decodeToolEnvelope(t, rec)
	if env["ok"] != true {
		t.Fatalf("rpc_create failed: %+v", env)
	}

	// Real theme token set
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "fw_theme_set_token",
			"arguments": map[string]any{
				"leaseId": leaseID,
				"name":    "--fw-accent",
				"value":   "#10b981",
			},
		},
	})
	_, env = decodeToolEnvelope(t, rec)
	if env["ok"] != true {
		t.Fatalf("theme_set_token failed: %+v", env)
	}
}

func TestMCPStdioAndResourcesPrompts(t *testing.T) {
	dir := t.TempDir()
	if err := config.Save(filepath.Join(dir, "fw.json"), config.Default()); err != nil {
		t.Fatal(err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"prompts/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"fw_feature_enable","arguments":{"feature":"pwa"}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	err := ServeStdio(context.Background(), Options{
		ProjectDir: dir,
		In:         strings.NewReader(input),
		Out:        &out,
	})
	if err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d JSON-RPC lines, want 4: %s", len(lines), out.String())
	}
	for i, line := range lines {
		var r rpcResponse
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("line %d invalid JSON: %v", i, err)
		}
		if r.Error != nil {
			t.Fatalf("line %d unexpected rpcError: %+v", i, r.Error)
		}
	}
}

func TestMCPLeaseDryRunBypassAndEmptyReleaseRejected(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
		t.Fatal(err)
	}
	srv := New(Options{ProjectDir: dir, Config: cfg, MCPToken: "tok"})
	h := srv.HTTPHandler()
	auth := "Bearer tok"

	// (a) Mutating tools without SupportsDryRun MUST require a lease even with dryRun: true.
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{
			name: "fw_config_set",
			args: map[string]any{"dryRun": true, "config": cfg},
		},
		{
			name: "fw_flag_create",
			args: map[string]any{"dryRun": true, "name": "beta", "type": "bool", "default": true},
		},
		{
			name: "fw_export",
			args: map[string]any{"dryRun": true, "target": "nginx", "outDir": "out/nginx"},
		},
	} {
		rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      tc.name,
				"arguments": tc.args,
			},
		})
		resp, _ := decodeToolEnvelope(t, rec)
		if resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
			t.Fatalf("%s with dryRun=true and no lease: got error %+v, want CodeLeaseRequired (%d)", tc.name, resp.Error, CodeLeaseRequired)
		}
	}

	// (b) Acquire lease, then verify fw_lease_release with leaseId: "" is rejected while active holder keeps lease.
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_lease_acquire",
			"arguments": map[string]any{"holder": "holder-a", "ttlSec": 120},
		},
	})
	_, env := decodeToolEnvelope(t, rec)
	leaseID := env["data"].(map[string]any)["leaseId"].(string)

	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_lease_release",
			"arguments": map[string]any{"leaseId": ""},
		},
	})
	resp, _ := decodeToolEnvelope(t, rec)
	if resp.Error == nil || resp.Error.Code != CodeLeaseConflict {
		t.Fatalf("fw_lease_release with empty leaseId: got error %+v, want CodeLeaseConflict (%d)", resp.Error, CodeLeaseConflict)
	}

	// Verify active holder still owns the lease and can mutate.
	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_lease_status",
			"arguments": map[string]any{},
		},
	})
	_, statusEnv := decodeToolEnvelope(t, rec)
	activeLease := statusEnv["data"].(map[string]any)["lease"].(map[string]any)
	if activeLease["leaseId"] != leaseID {
		t.Fatalf("active leaseId = %v, want %q", activeLease["leaseId"], leaseID)
	}

	rec = callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_feature_enable",
			"arguments": map[string]any{"leaseId": leaseID, "feature": "pwa"},
		},
	})
	resp, env = decodeToolEnvelope(t, rec)
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("holder mutation after rejected empty release failed: respErr=%+v env=%+v", resp.Error, env)
	}
}

func TestMCPASTCodeInjectionRejected(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"ui", "shared", "workers"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	appGo := "package ui\nvar AppRouter = router.New(\n\trouter.Route(\"/\", HomePage),\n)\n"
	rpcGo := "package shared\nimport \"github.com/monstercameron/GoWebFrameWerks/rpc\"\nvar Hello = rpc.Query[struct{}, string](\"hello\")\n"
	tasksGo := "package workers\nimport \"github.com/monstercameron/GoWebFrameWerks/parallel\"\nvar Reg = parallel.NewRegistry()\n"
	_ = os.WriteFile(filepath.Join(dir, "ui", "app.go"), []byte(appGo), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "shared", "rpc.go"), []byte(rpcGo), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "workers", "tasks.go"), []byte(tasksGo), 0o644)

	srv := New(Options{ProjectDir: dir, Config: cfg, MCPToken: "tok"})
	h := srv.HTTPHandler()
	auth := "Bearer tok"

	badCalls := []struct {
		name string
		tool string
		args map[string]any
	}{
		{
			name: "route_create call injection in handler",
			tool: "fw_route_create",
			args: map[string]any{"path": "/pwn", "handler": "func(){}()", "dryRun": true},
		},
		{
			name: "route_create statement injection in handler",
			tool: "fw_route_create",
			args: map[string]any{"path": "/pwn", "handler": "HomePage), func(){}()", "dryRun": true},
		},
		{
			name: "route_update comment/newline injection in handler",
			tool: "fw_route_update",
			args: map[string]any{"path": "/", "handler": "HomePage\nvar evil = 1", "dryRun": true},
		},
		{
			name: "rpc_create injection in varName",
			tool: "fw_rpc_create",
			args: map[string]any{"varName": "X = 1; func init(){}", "kind": "Query", "name": "x", "reqType": "string", "resType": "string", "dryRun": true},
		},
		{
			name: "rpc_create invalid kind",
			tool: "fw_rpc_create",
			args: map[string]any{"varName": "Evil", "kind": "Query[int,int](nil); func(){}", "name": "x", "reqType": "string", "resType": "string", "dryRun": true},
		},
		{
			name: "rpc_create func literal injection in reqType",
			tool: "fw_rpc_create",
			args: map[string]any{"varName": "Evil", "kind": "Query", "name": "x", "reqType": "func(){}()", "resType": "string", "dryRun": true},
		},
		{
			name: "rpc_create struct fields injection in resType",
			tool: "fw_rpc_create",
			args: map[string]any{"varName": "Evil", "kind": "Query", "name": "x", "reqType": "string", "resType": "struct{ a int }", "dryRun": true},
		},
		{
			name: "parallel_create injection in inType",
			tool: "fw_parallel_create",
			args: map[string]any{"file": "workers/tasks.go", "registry": "Reg", "varName": "Evil", "taskName": "evil", "inType": "func(){}()", "outType": "string", "dryRun": true},
		},
		{
			name: "parallel_create array len call injection in inType",
			tool: "fw_parallel_create",
			args: map[string]any{"file": "workers/tasks.go", "registry": "Reg", "varName": "Evil", "taskName": "evil", "inType": "[evil()]byte", "outType": "string", "dryRun": true},
		},
		{
			name: "parallel_create injection in registry",
			tool: "fw_parallel_create",
			args: map[string]any{"file": "workers/tasks.go", "registry": "Reg); func(){}(", "varName": "Evil", "taskName": "evil", "inType": "string", "outType": "string", "dryRun": true},
		},
	}

	for _, tc := range badCalls {
		t.Run(tc.name, func(t *testing.T) {
			rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", auth, "/_fw/mcp", map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "tools/call",
				"params": map[string]any{
					"name":      tc.tool,
					"arguments": tc.args,
				},
			})
			resp, env := decodeToolEnvelope(t, rec)
			if resp.Error == nil && env["ok"] != false {
				t.Fatalf("%s unexpectedly succeeded: %+v", tc.name, env)
			}
		})
	}
}

func TestForwardRuntimeToolUsesDiscoverDevFile(t *testing.T) {
	dir := t.TempDir()
	writeDevDiscoveryFile(t, dir, DevDiscovery{
		Addr:     "evil.com:3000",
		MCPToken: "secret",
		PID:      1234,
	})
	srv := New(Options{ProjectDir: dir, MCPToken: "tok"})
	_, rpcErr := srv.forwardRuntimeTool(context.Background(), "fw_session_list", map[string]any{})
	if rpcErr == nil || rpcErr.Code != CodeDevServerOffline {
		t.Fatalf("expected CodeDevServerOffline for non-loopback dev.json, got %+v", rpcErr)
	}
}

func TestStdioLeasePeriodicRenewalAndDispatchRefresh(t *testing.T) {
	dir := t.TempDir()
	if err := config.Save(filepath.Join(dir, "fw.json"), config.Default()); err != nil {
		t.Fatal(err)
	}

	pr, pw := io.Pipe()
	var outBuf bytes.Buffer
	srv := New(Options{
		ProjectDir: dir,
		In:         pr,
		Out:        &outBuf,
	})
	srv.stdioRenewInterval = 15 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- srv.ServeStdio(ctx)
	}()

	// Wait for ServeStdio to acquire its initial lease. The renewal goroutine runs
	// on a real ticker, so these waits poll under a deadline instead of sleeping.
	deadline := time.Now().Add(2 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	var firstExp time.Time
	for {
		srv.leases.mu.Lock()
		if srv.leases.active != nil {
			firstExp = srv.leases.expiresAt
		}
		srv.leases.mu.Unlock()
		if !firstExp.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("timed out waiting for stdio lease acquisition")
		}
		<-tick.C
	}

	// Verify periodic background renewal advances expiresAt.
	deadline = time.Now().Add(2 * time.Second)
	for {
		srv.leases.mu.Lock()
		curExp := srv.leases.expiresAt
		srv.leases.mu.Unlock()
		if curExp.After(firstExp) {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("stdio lease was not periodically renewed (firstExp=%v curExp=%v)", firstExp, curExp)
		}
		<-tick.C
	}

	// Simulate an expired stdio lease (e.g. >300s idle/sleep) and verify dispatch refreshes it.
	srv.leases.mu.Lock()
	srv.leases.expiresAt = time.Now().Add(-5 * time.Second)
	srv.leases.mu.Unlock()

	params, _ := json.Marshal(map[string]any{
		"name":      "fw_feature_enable",
		"arguments": map[string]any{"feature": "pwa"},
	})
	res, rpcErr := srv.dispatch(ctx, "tools/call", params)
	if rpcErr != nil {
		cancel()
		t.Fatalf("mutating stdio call failed after simulated expiry: %+v", rpcErr)
	}
	if callRes, ok := res.(mcpToolCallResult); !ok || callRes.IsError {
		cancel()
		t.Fatalf("unexpected mutating stdio call result: %+v", res)
	}

	_ = pw.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ServeStdio exit err: %v", err)
	}
}

func TestConfigConcurrentReadWriteRace(t *testing.T) {
	srv := New(Options{Config: config.Default()})
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				cfg := config.Default()
				cfg.Dev.DebounceMs = 50 + idx + j
				if _, err := srv.saveConfig(cfg); err != nil {
					t.Errorf("saveConfig failed: %v", err)
				}
			}
		}(i)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				if _, _, err := srv.currentConfig(); err != nil {
					t.Errorf("currentConfig failed: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}

func TestASTSingleLineCommaInsertion(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "ui"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Single-line router.New without trailing comma (and a block comment containing a comma).
	appGo := `package ui

var AppRouter = router.New(router.Route("/", HomePage) /* keep, safe */)
`
	// Single-line theme map without trailing comma.
	themeGo := `package ui

var ThemeTokens = map[string]string{"--fw-primary": "#1d4ed8"}
`
	if err := os.WriteFile(filepath.Join(dir, "ui", "app.go"), []byte(appGo), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ui", "theme.go"), []byte(themeGo), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := New(Options{ProjectDir: dir, Config: cfg, MCPToken: "tok"})
	lease, err, _ := srv.leases.Acquire("test", "ast comma test", 60)
	if err != nil {
		t.Fatal(err)
	}

	// 1. mutateRouteCreate must insert missing comma and produce valid Go.
	res, rpcErr := srv.mutateRouteCreate("/about", "AboutPage", "", false)
	if rpcErr != nil || res.IsError {
		t.Fatalf("mutateRouteCreate failed: res=%+v err=%+v", res, rpcErr)
	}
	gotApp, err := os.ReadFile(filepath.Join(dir, "ui", "app.go"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "app.go", gotApp, parser.AllErrors); err != nil {
		t.Fatalf("edited app.go invalid Go: %v\n%s", err, string(gotApp))
	}
	if !strings.Contains(string(gotApp), `router.Route("/about", AboutPage)`) {
		t.Fatalf("edited app.go missing new route:\n%s", string(gotApp))
	}

	// 2. mutateThemeSet must insert missing comma and produce valid Go.
	res, rpcErr = srv.mutateThemeSet("--fw-accent", "#0f766e", "", false)
	if rpcErr != nil || res.IsError {
		t.Fatalf("mutateThemeSet failed: res=%+v err=%+v", res, rpcErr)
	}
	gotTheme, err := os.ReadFile(filepath.Join(dir, "ui", "theme.go"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "theme.go", gotTheme, parser.AllErrors); err != nil {
		t.Fatalf("edited theme.go invalid Go: %v\n%s", err, string(gotTheme))
	}
	if !strings.Contains(string(gotTheme), `"--fw-accent":`) {
		t.Fatalf("edited theme.go missing new token:\n%s", string(gotTheme))
	}
	_ = srv.leases.Release(lease.LeaseID)
}
