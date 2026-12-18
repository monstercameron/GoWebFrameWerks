package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func callTestTool(t *testing.T, s *Server, tool string, args map[string]any) (map[string]any, *rpcError) {
	t.Helper()
	params, err := json.Marshal(map[string]any{
		"name":      tool,
		"arguments": args,
	})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	res, rpcErr := s.dispatch(context.Background(), "tools/call", params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	callRes, ok := res.(mcpToolCallResult)
	if !ok {
		t.Fatalf("unexpected result type %T", res)
	}
	if len(callRes.Content) == 0 {
		t.Fatalf("empty tool content for %s", tool)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(callRes.Content[0].Text), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	return env, nil
}

func newTestI18nParallelServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	s := New(Options{ProjectDir: dir})
	s.registerI18nAndParallelTools()
	return s, dir
}

func TestI18nAndParallelAuditAndAddKey(t *testing.T) {
	s, dir := newTestI18nParallelServer(t)

	if err := os.MkdirAll(filepath.Join(dir, "locales"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package locales

import "github.com/monstercameron/GoWebFrameWerks/i18n"

func Register(b *i18n.Bundle) {
	b.AddMessages("en", map[string]string{
		"hello": "Hello",
		"bye":   "Goodbye",
	})
	b.AddPlurals("en", map[string]i18n.PluralForms{
		"items": {One: "%d item", Other: "%d items"},
	})
	b.AddMessages("es", map[string]string{
		"hello": "Hola",
	})
	b.AddPlurals("es", map[string]i18n.PluralForms{
		"items": {One: "%d artículo", Other: "%d artículos"},
	})
}
`
	locPath := filepath.Join(dir, "locales", "messages.go")
	if err := os.WriteFile(locPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Audit should report "bye" missing in "es".
	env, rpcErr := callTestTool(t, s, "fw_i18n_audit", map[string]any{})
	if rpcErr != nil {
		t.Fatalf("fw_i18n_audit rpcErr: %+v", rpcErr)
	}
	if env["ok"] != true {
		t.Fatalf("fw_i18n_audit failed: %+v", env)
	}
	data := env["data"].(map[string]any)
	if got, want := data["defaultLocale"], "en"; got != want {
		t.Fatalf("defaultLocale got %v, want %v", got, want)
	}
	if got, want := int(data["totalKeys"].(float64)), 3; got != want {
		t.Fatalf("totalKeys got %v, want %v", got, want)
	}
	missing := data["missingByLocale"].(map[string]any)
	esMissing := missing["es"].([]any)
	if len(esMissing) != 1 || esMissing[0] != "bye" {
		t.Fatalf("missingByLocale[es] got %v, want [bye]", esMissing)
	}

	// 2. dryRun add_key is lease-free and returns unified diff without modifying disk.
	env, rpcErr = callTestTool(t, s, "fw_i18n_add_key", map[string]any{
		"file":   "locales/messages.go",
		"locale": "es",
		"key":    "bye",
		"value":  "Adiós",
		"dryRun": true,
	})
	if rpcErr != nil {
		t.Fatalf("fw_i18n_add_key dryRun rpcErr: %+v", rpcErr)
	}
	if env["ok"] != true {
		t.Fatalf("fw_i18n_add_key dryRun failed: %+v", env)
	}
	dryData := env["data"].(map[string]any)
	diffStr, _ := dryData["diff"].(string)
	if !strings.Contains(diffStr, `"bye":`) || !strings.Contains(diffStr, "Adiós") {
		t.Fatalf("expected unified diff to contain added \"bye\": \"Adiós\", got:\n%s", diffStr)
	}
	onDisk, err := os.ReadFile(locPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(onDisk), "Adiós") {
		t.Fatalf("dryRun modified file on disk")
	}

	// 3. Mutate without lease should fail with CodeLeaseRequired.
	_, rpcErr = callTestTool(t, s, "fw_i18n_add_key", map[string]any{
		"file":   "locales/messages.go",
		"locale": "es",
		"key":    "bye",
		"value":  "Adiós",
	})
	if rpcErr == nil || rpcErr.Code != CodeLeaseRequired {
		t.Fatalf("expected CodeLeaseRequired, got %+v", rpcErr)
	}

	// 4. Acquire lease and write key.
	lease, err, _ := s.leases.Acquire("test-agent", "add i18n key", 60)
	if err != nil {
		t.Fatal(err)
	}
	env, rpcErr = callTestTool(t, s, "fw_i18n_add_key", map[string]any{
		"leaseId": lease.LeaseID,
		"file":    "locales/messages.go",
		"locale":  "es",
		"key":     "bye",
		"value":   "Adiós",
	})
	if rpcErr != nil {
		t.Fatalf("fw_i18n_add_key write rpcErr: %+v", rpcErr)
	}
	if env["ok"] != true {
		t.Fatalf("fw_i18n_add_key write failed: %+v", env)
	}

	// 5. Re-audit should report 0 missing keys.
	env, rpcErr = callTestTool(t, s, "fw_i18n_audit", map[string]any{"dir": "locales"})
	if rpcErr != nil {
		t.Fatalf("re-audit rpcErr: %+v", rpcErr)
	}
	reData := env["data"].(map[string]any)
	reMissing := reData["missingByLocale"].(map[string]any)
	if len(reMissing) != 0 {
		t.Fatalf("expected 0 missing keys after add_key, got %+v", reMissing)
	}

	// 6. Update existing key value.
	env, rpcErr = callTestTool(t, s, "fw_i18n_add_key", map[string]any{
		"leaseId": lease.LeaseID,
		"file":    "locales/messages.go",
		"locale":  "es",
		"key":     "bye",
		"value":   "Hasta luego",
	})
	if rpcErr != nil || env["ok"] != true {
		t.Fatalf("update existing key failed: env=%+v rpcErr=%+v", env, rpcErr)
	}
	updData := env["data"].(map[string]any)
	if updData["updated"] != true {
		t.Fatalf("expected updated=true, got %+v", updData)
	}
	onDisk, _ = os.ReadFile(locPath)
	if !strings.Contains(string(onDisk), "Hasta luego") {
		t.Fatalf("expected updated value on disk, got:\n%s", string(onDisk))
	}

	// 7. Ambiguous target returns FW-MCP-AMBIGUOUS-TARGET.
	ambigSrc := `package locales

import "github.com/monstercameron/GoWebFrameWerks/i18n"

func RegisterDup(b *i18n.Bundle) {
	b.AddMessages("es", map[string]string{"a": "1"})
	b.AddMessages("es", map[string]string{"b": "2"})
}
`
	if err := os.WriteFile(filepath.Join(dir, "locales", "dup.go"), []byte(ambigSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	env, rpcErr = callTestTool(t, s, "fw_i18n_add_key", map[string]any{
		"file":   "locales/dup.go",
		"locale": "es",
		"key":    "c",
		"value":  "3",
		"dryRun": true,
	})
	if rpcErr != nil {
		t.Fatalf("unexpected rpcErr: %+v", rpcErr)
	}
	if env["ok"] != false || env["code"] != "FW-MCP-AMBIGUOUS-TARGET" {
		t.Fatalf("expected FW-MCP-AMBIGUOUS-TARGET, got %+v", env)
	}
}

func TestI18nAndParallelListAndCreate(t *testing.T) {
	s, dir := newTestI18nParallelServer(t)

	if err := os.MkdirAll(filepath.Join(dir, "workers"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package workers

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

var Reg = parallel.NewRegistry()

var HashData = parallel.Define[string, string](Reg, "hashData", func(ctx context.Context, in string) (string, error) {
	return in, nil
})
`
	workerPath := filepath.Join(dir, "workers", "tasks.go")
	if err := os.WriteFile(workerPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. List existing tasks.
	env, rpcErr := callTestTool(t, s, "fw_parallel_list", map[string]any{})
	if rpcErr != nil || env["ok"] != true {
		t.Fatalf("fw_parallel_list failed: env=%+v rpcErr=%+v", env, rpcErr)
	}
	tasks := env["data"].(map[string]any)["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("expected 1 task, got %d (%+v)", len(tasks), tasks)
	}
	first := tasks[0].(map[string]any)
	if first["name"] != "hashData" || first["kind"] != "task" || first["registry"] != "Reg" {
		t.Fatalf("unexpected first task: %+v", first)
	}

	// 2. dryRun create is lease-free and returns unified diff.
	env, rpcErr = callTestTool(t, s, "fw_parallel_create", map[string]any{
		"file":     "workers/tasks.go",
		"registry": "Reg",
		"varName":  "IndexDocs",
		"taskName": "indexDocs",
		"kind":     "task",
		"inType":   "[]string",
		"outType":  "int",
		"dryRun":   true,
	})
	if rpcErr != nil || env["ok"] != true {
		t.Fatalf("fw_parallel_create dryRun failed: env=%+v rpcErr=%+v", env, rpcErr)
	}
	diffStr := env["data"].(map[string]any)["diff"].(string)
	if !strings.Contains(diffStr, "+var IndexDocs = parallel.Define[[]string, int](Reg, \"indexDocs\", handleIndexDocs)") {
		t.Fatalf("unexpected dryRun diff:\n%s", diffStr)
	}

	// 3. Acquire lease and create both a task and a stream task.
	lease, err, _ := s.leases.Acquire("test-agent", "create parallel tasks", 60)
	if err != nil {
		t.Fatal(err)
	}
	env, rpcErr = callTestTool(t, s, "fw_parallel_create", map[string]any{
		"leaseId":  lease.LeaseID,
		"file":     "workers/tasks.go",
		"registry": "Reg",
		"varName":  "IndexDocs",
		"taskName": "indexDocs",
		"kind":     "task",
		"inType":   "[]string",
		"outType":  "int",
	})
	if rpcErr != nil || env["ok"] != true {
		t.Fatalf("fw_parallel_create task failed: env=%+v rpcErr=%+v", env, rpcErr)
	}

	env, rpcErr = callTestTool(t, s, "fw_parallel_create", map[string]any{
		"leaseId":  lease.LeaseID,
		"file":     "workers/tasks.go",
		"registry": "Reg",
		"varName":  "StreamLogs",
		"taskName": "streamLogs",
		"kind":     "stream",
		"inType":   "string",
		"outType":  "string",
	})
	if rpcErr != nil || env["ok"] != true {
		t.Fatalf("fw_parallel_create stream failed: env=%+v rpcErr=%+v", env, rpcErr)
	}

	// 4. Re-list should return all 3 tasks (2 task, 1 stream).
	env, rpcErr = callTestTool(t, s, "fw_parallel_list", map[string]any{"dir": "workers"})
	if rpcErr != nil || env["ok"] != true {
		t.Fatalf("re-list failed: env=%+v rpcErr=%+v", env, rpcErr)
	}
	tasks = env["data"].(map[string]any)["tasks"].([]any)
	if len(tasks) != 3 {
		t.Fatalf("expected 3 tasks after create, got %d (%+v)", len(tasks), tasks)
	}
	gotKinds := map[string]string{}
	for _, raw := range tasks {
		m := raw.(map[string]any)
		gotKinds[m["name"].(string)] = m["kind"].(string)
	}
	if gotKinds["hashData"] != "task" || gotKinds["indexDocs"] != "task" || gotKinds["streamLogs"] != "stream" {
		t.Fatalf("unexpected task kinds: %+v", gotKinds)
	}

	// 5. Duplicate task creation returns FW-MCP-AMBIGUOUS-TARGET.
	env, rpcErr = callTestTool(t, s, "fw_parallel_create", map[string]any{
		"file":     "workers/tasks.go",
		"registry": "Reg",
		"varName":  "IndexDocs",
		"taskName": "indexDocs",
		"dryRun":   true,
	})
	if rpcErr != nil {
		t.Fatalf("unexpected rpcErr: %+v", rpcErr)
	}
	if env["ok"] != false || env["code"] != "FW-MCP-AMBIGUOUS-TARGET" {
		t.Fatalf("expected FW-MCP-AMBIGUOUS-TARGET on duplicate, got %+v", env)
	}
}

func TestParallelHandlerNameUnicode(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", "handleTask"},
		{"pdfTask", "handlePdfTask"},
		{"éclair", "handleÉclair"},
		{"überWorker", "handleÜberWorker"},
		{"δelta", "handleΔelta"},
	}
	for _, tc := range tests {
		got := parallelHandlerName(tc.in)
		if !utf8.ValidString(got) {
			t.Errorf("parallelHandlerName(%q) produced invalid UTF-8: %q", tc.in, got)
		}
		if got != tc.want {
			t.Errorf("parallelHandlerName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
