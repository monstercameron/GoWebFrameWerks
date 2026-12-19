package mcpserver

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func repoRootFromMCPTest(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := wd
	for i := 0; i < 8; i++ {
		if isFrameworkRoot(dir) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Fatalf("could not locate GoWebFrameWerks repo root from %q", wd)
	return ""
}

func newAgentDXTestServer(t *testing.T, projectDir string) (*Server, http.Handler) {
	t.Helper()
	srv := New(Options{
		ProjectDir: projectDir,
		MCPToken:   "agent-dx-test-token",
	})
	srv.registerAgentDXTools()
	return srv, srv.HTTPHandler()
}

func callAgentDXTool(t *testing.T, h http.Handler, id int, toolName string, args map[string]any) (rpcResponse, map[string]any) {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer agent-dx-test-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": args,
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("%s HTTP status got %d, want 200 (body=%s)", toolName, rec.Code, rec.Body.String())
	}
	return decodeToolEnvelope(t, rec)
}

func TestAgentDXToolsRegistered(t *testing.T) {
	_, h := newAgentDXTestServer(t, repoRootFromMCPTest(t))
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer agent-dx-test-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list HTTP status got %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, name := range []string{"fw_api", "fw_claims", "fw_changelog", "fw_budget_check"} {
		if !strings.Contains(body, `"`+name+`"`) {
			t.Fatalf("tools/list missing %s", name)
		}
	}
}

func TestFWAPIExactAndFuzzy(t *testing.T) {
	root := repoRootFromMCPTest(t)
	_, h := newAgentDXTestServer(t, root)

	// 1. h.Submit exact signature.
	resp, env := callAgentDXTool(t, h, 1, "fw_api", map[string]any{"query": "h.Submit"})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_api h.Submit failed: resp=%+v env=%+v", resp, env)
	}
	data := env["data"].(map[string]any)
	if data["exact"] != true {
		t.Fatalf("expected exact=true for h.Submit, got %+v", data)
	}
	matches := data["matches"].([]any)
	if len(matches) == 0 {
		t.Fatalf("expected match for h.Submit")
	}
	m := matches[0].(map[string]any)
	if m["kind"] != "func" || m["package"] != "h" {
		t.Fatalf("unexpected h.Submit metadata: %+v", m)
	}
	if sig, _ := m["signature"].(string); sig != "func Submit(fn func()) Item" {
		t.Fatalf("h.Submit signature = %q, want %q", sig, "func Submit(fn func()) Item")
	}
	if line, _ := m["line"].(float64); line <= 0 {
		t.Fatalf("expected positive line for h.Submit, got %v", m["line"])
	}

	// 2. rx.NewMemoEqual exact argument order.
	_, env = callAgentDXTool(t, h, 2, "fw_api", map[string]any{"query": "rx.NewMemoEqual"})
	if env["ok"] != true {
		t.Fatalf("fw_api rx.NewMemoEqual failed: %+v", env)
	}
	data = env["data"].(map[string]any)
	matches = data["matches"].([]any)
	if len(matches) == 0 {
		t.Fatalf("expected match for rx.NewMemoEqual")
	}
	m = matches[0].(map[string]any)
	wantSub := "(ctx context.Context, eq func(a, b T) bool, fn func(t *Track) T)"
	if sig, _ := m["signature"].(string); !strings.Contains(sig, wantSub) {
		t.Fatalf("rx.NewMemoEqual signature = %q, want substring %q", sig, wantSub)
	}

	// 3. KeyedList.ContentVersion (receiver.method without package prefix).
	_, env = callAgentDXTool(t, h, 3, "fw_api", map[string]any{"query": "KeyedList.ContentVersion"})
	if env["ok"] != true {
		t.Fatalf("fw_api KeyedList.ContentVersion failed: %+v", env)
	}
	data = env["data"].(map[string]any)
	matches = data["matches"].([]any)
	if len(matches) == 0 {
		t.Fatalf("expected match for KeyedList.ContentVersion")
	}
	m = matches[0].(map[string]any)
	if m["package"] != "rx" || m["receiver"] != "KeyedList" || m["kind"] != "method" {
		t.Fatalf("unexpected KeyedList.ContentVersion metadata: %+v", m)
	}
	if sig, _ := m["signature"].(string); !strings.Contains(sig, "ContentVersion(t *Track) uint64") {
		t.Fatalf("ContentVersion signature = %q", sig)
	}

	// 4. Struct field lookup: virtual.Options.Height.
	_, env = callAgentDXTool(t, h, 4, "fw_api", map[string]any{"query": "virtual.Options.Height"})
	if env["ok"] != true {
		t.Fatalf("fw_api virtual.Options.Height failed: %+v", env)
	}
	data = env["data"].(map[string]any)
	matches = data["matches"].([]any)
	if len(matches) == 0 {
		t.Fatalf("expected match for virtual.Options.Height")
	}
	m = matches[0].(map[string]any)
	if m["kind"] != "field" || m["receiver"] != "Options" || m["package"] != "virtual" {
		t.Fatalf("unexpected virtual.Options.Height metadata: %+v", m)
	}

	// 5. Fuzzy lookup on typos.
	for i, tc := range []struct {
		query string
		want  string
	}{
		{query: "rx.NewMemoEqul", want: "NewMemoEqual"},
		{query: "h.Submt", want: "Submit"},
		{query: "KeyedLst.ContentVerson", want: "ContentVersion"},
	} {
		_, env = callAgentDXTool(t, h, 10+i, "fw_api", map[string]any{"query": tc.query})
		if env["ok"] != true {
			t.Fatalf("fw_api fuzzy %q failed: %+v", tc.query, env)
		}
		data = env["data"].(map[string]any)
		if data["exact"] != false {
			t.Fatalf("expected exact=false for typo %q, got %+v", tc.query, data)
		}
		fuzzy := data["fuzzyMatches"].([]any)
		if len(fuzzy) == 0 {
			t.Fatalf("expected fuzzy suggestions for typo %q", tc.query)
		}
		found := false
		for _, raw := range fuzzy {
			fm := raw.(map[string]any)
			if fm["symbol"] == tc.want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("fuzzy matches for %q missing %q: %+v", tc.query, tc.want, fuzzy)
		}
	}
}

func TestFWClaimsParsingAndFiltering(t *testing.T) {
	_, h := newAgentDXTestServer(t, repoRootFromMCPTest(t))

	_, env := callAgentDXTool(t, h, 1, "fw_claims", map[string]any{"status": "Verified"})
	if env["ok"] != true {
		t.Fatalf("fw_claims failed: %+v", env)
	}
	data := env["data"].(map[string]any)
	claims := data["claims"].([]any)
	if len(claims) < 10 {
		t.Fatalf("expected >= 10 verified claims, got %d", len(claims))
	}
	first := claims[0].(map[string]any)
	if id, _ := first["id"].(string); !strings.HasPrefix(id, "CLM-") {
		t.Fatalf("unexpected claim id: %+v", first)
	}
	if vc, _ := first["verifyCommand"].(string); !strings.Contains(vc, "claims-check") {
		t.Fatalf("expected verifyCommand containing claims-check, got %q", vc)
	}

	// Exact ID filter.
	_, env = callAgentDXTool(t, h, 2, "fw_claims", map[string]any{"id": "CLM-PERF-01"})
	if env["ok"] != true {
		t.Fatalf("fw_claims CLM-PERF-01 failed: %+v", env)
	}
	claims = env["data"].(map[string]any)["claims"].([]any)
	if len(claims) != 1 || claims[0].(map[string]any)["id"] != "CLM-PERF-01" {
		t.Fatalf("unexpected CLM-PERF-01 result: %+v", claims)
	}

	// Unknown ID returns structured error.
	_, env = callAgentDXTool(t, h, 3, "fw_claims", map[string]any{"id": "CLM-DOES-NOT-EXIST"})
	if env["ok"] != false || env["code"] != "FW-MCP-CLAIM-NOT-FOUND" {
		t.Fatalf("expected FW-MCP-CLAIM-NOT-FOUND, got %+v", env)
	}
}

func TestFWChangelogRangeAndPackageFilter(t *testing.T) {
	_, h := newAgentDXTestServer(t, repoRootFromMCPTest(t))

	_, env := callAgentDXTool(t, h, 1, "fw_changelog", map[string]any{
		"fromVersion": "1.0.0",
		"toVersion":   "1.3.0",
	})
	if env["ok"] != true {
		t.Fatalf("fw_changelog failed: %+v", env)
	}
	data := env["data"].(map[string]any)
	verRaw, err := os.ReadFile(filepath.Join(repoRootFromMCPTest(t), "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	wantVersion := strings.TrimSpace(string(verRaw))
	if data["currentVersion"] != wantVersion {
		t.Fatalf("currentVersion = %v, want %s", data["currentVersion"], wantVersion)
	}
	versions := data["versions"].([]any)
	if len(versions) != 5 {
		t.Fatalf("expected 5 versions (1.0.0..1.3.0), got %d", len(versions))
	}

	addedJSON, _ := json.Marshal(data["added"])
	for _, sym := range []string{
		"KeyedList.ContentVersion",
		"NewDerivedList",
		"CommandHistory",
		"MapRead",
		"WithSetup",
		"WithProvide",
		"Expose",
		"Invariant",
		"Collection.PutMany",
		"Collection.DeleteMany",
		"NewKeyedCollection",
		"ScrollController",
		"DataGrid.Select",
		"DataGrid.IsSelected",
		"Menu.Panel",
		"MenuButton",
		"Combobox.Panel",
		"TextOf",
		"ShowSignal",
		"BindIntValue",
		"BindFloatValue",
		"BindCheckedFn",
		"GridTemplateCols",
		"ScaleProfile",
	} {
		if !strings.Contains(string(addedJSON), `"`+sym+`"`) {
			t.Fatalf("changelog added missing %q", sym)
		}
	}

	renamedJSON, _ := json.Marshal(data["renamed"])
	for _, want := range []string{"a11y.*Attrs()", "idbsync", "app.OnBeforeUnload"} {
		if !strings.Contains(string(renamedJSON), want) {
			t.Fatalf("changelog renamed missing %q: %s", want, string(renamedJSON))
		}
	}

	// Exclude lower bound + package filter.
	_, env = callAgentDXTool(t, h, 2, "fw_changelog", map[string]any{
		"fromVersion": "1.2.1",
		"toVersion":   "1.3.0",
		"excludeFrom": true,
		"package":     "rx",
	})
	if env["ok"] != true {
		t.Fatalf("fw_changelog filtered failed: %+v", env)
	}
	data = env["data"].(map[string]any)
	if len(data["versions"].([]any)) != 1 {
		t.Fatalf("expected only v1.3.0, got %+v", data["versions"])
	}
	for _, raw := range data["added"].([]any) {
		item := raw.(map[string]any)
		if item["package"] != "rx" {
			t.Fatalf("unexpected non-rx entry: %+v", item)
		}
	}

	// Invalid version rejected cleanly.
	_, env = callAgentDXTool(t, h, 3, "fw_changelog", map[string]any{"fromVersion": "not-a-semver"})
	if env["ok"] != false || env["code"] != "FW-MCP-INVALID-ARGS" {
		t.Fatalf("expected FW-MCP-INVALID-ARGS for bad semver, got %+v", env)
	}
}

func TestFWBudgetCheckPassAndFail(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Budgets.MaxWasmRawBytes = 1024
	if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
		t.Fatal(err)
	}
	_, h := newAgentDXTestServer(t, dir)

	// Passing report + wasm artifact.
	wasmFile := filepath.Join(dir, "app.wasm")
	if err := os.WriteFile(wasmFile, make([]byte, 512), 0o600); err != nil {
		t.Fatal(err)
	}
	passReport := filepath.Join(dir, "pass.json")
	passJSON := `{
		"scenarios": [
			{"name": "click-counter", "medianMs": 1.2, "p95Ms": 4.5, "sourceHint": "ui/counter.go"},
			{"name": "filter-1k", "medianMs": 18.0, "p95Ms": 42.0}
		]
	}`
	if err := os.WriteFile(passReport, []byte(passJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	_, env := callAgentDXTool(t, h, 1, "fw_budget_check", map[string]any{
		"wasmPath":            "app.wasm",
		"reportPath":          "pass.json",
		"interactionBudgetMs": 100,
	})
	if env["ok"] != true {
		t.Fatalf("fw_budget_check pass failed: %+v", env)
	}
	data := env["data"].(map[string]any)
	if data["passed"] != true || data["violationCount"].(float64) != 0 {
		t.Fatalf("expected budget pass, got %+v", data)
	}

	// Failing report exceeding both interactionBudgetMs and sizeBudgetBytes.
	failReport := filepath.Join(dir, "fail.json")
	failJSON := `{
		"fwWasmBytes": 2048,
		"fw": {
			"scenarios": {
				"fast-update": {"median": 2.0, "p95": 5.0},
				"hydrate-1k-rows": {"median": 112.4, "p95": 148.7}
			}
		}
	}`
	if err := os.WriteFile(failReport, []byte(failJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	_, env = callAgentDXTool(t, h, 2, "fw_budget_check", map[string]any{
		"reportPath":          "fail.json",
		"sizeBudgetBytes":     1024,
		"interactionBudgetMs": 100,
	})
	if env["ok"] != true {
		t.Fatalf("fw_budget_check fail envelope unexpected: %+v", env)
	}
	data = env["data"].(map[string]any)
	if data["passed"] != false {
		t.Fatalf("expected budget fail, got %+v", data)
	}
	violations := data["violations"].([]any)
	if len(violations) != 2 {
		t.Fatalf("expected 2 violations (interaction + size), got %+v", violations)
	}
	foundScenario := false
	foundSize := false
	for _, raw := range violations {
		v := raw.(map[string]any)
		switch v["name"] {
		case "hydrate-1k-rows":
			foundScenario = true
			if v["actual"].(float64) != 148.7 || v["budget"].(float64) != 100 || v["sourceHint"] != "app/hydrate_wasm.go" {
				t.Fatalf("unexpected hydrate-1k-rows violation: %+v", v)
			}
		case "wasmRawBytes":
			foundSize = true
			if v["actual"].(float64) != 2048 || v["budget"].(float64) != 1024 {
				t.Fatalf("unexpected size violation: %+v", v)
			}
		}
	}
	if !foundScenario || !foundSize {
		t.Fatalf("missing expected violations in %+v", violations)
	}

	// Path traversal rejected.
	_, env = callAgentDXTool(t, h, 3, "fw_budget_check", map[string]any{"reportPath": "../escape.json"})
	if env["ok"] != false || env["code"] != "FW-MCP-PATH-ESCAPE" {
		t.Fatalf("expected FW-MCP-PATH-ESCAPE, got %+v", env)
	}
}
