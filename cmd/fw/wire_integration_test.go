package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWireAdapterIntegration(t *testing.T) {
	adapter := os.Getenv("FW_TEST_WIRE_ADAPTER")
	if adapter == "" {
		t.Skip("set FW_TEST_WIRE_ADAPTER to a trusted prebuilt Wire adapter")
	}
	if !filepath.IsAbs(adapter) {
		t.Fatalf("FW_TEST_WIRE_ADAPTER must be an absolute path")
	}
	info, err := os.Stat(adapter)
	if err != nil {
		t.Fatalf("stat FW_TEST_WIRE_ADAPTER: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatal("FW_TEST_WIRE_ADAPTER must name a regular file")
	}
	if runtime.GOOS == "windows" && strings.ToLower(filepath.Ext(adapter)) != ".exe" {
		t.Fatal("FW_TEST_WIRE_ADAPTER must name a Windows executable")
	}

	t.Setenv("FW_WIRE_ADAPTER", adapter)
	t.Setenv("WIRE_STATUS_TOKEN", "")
	t.Setenv("WIRE_MIGRATION_DSN", "")

	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "migrations.json")
	manifest := `{"engine":"sqlite","steps":[{"version":1,"name":"init","sql":"CREATE TABLE records (id INTEGER PRIMARY KEY)"}]}`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
		t.Fatalf("write migration document: %v", err)
	}
	databasePath := filepath.Join(dir, "wire.db")

	planOut, planErr := runWireIntegration(t, []string{"migrate", "plan", manifestPath, "--json"})
	if planErr != 0 {
		t.Fatalf("fw migrate plan exit = %d, want 0; stdout=%q stderr=%q", planErr, planOut.stdout, planOut.stderr)
	}
	if strings.Contains(planOut.stdout+planOut.stderr, "CREATE TABLE") {
		t.Fatal("migration plan exposed SQL")
	}
	if _, err := os.Stat(databasePath); !os.IsNotExist(err) {
		t.Fatalf("migration plan database stat error = %v, want file not to exist", err)
	}

	// Wire's SQLite provider requires a filesystem path and rejects URI DSNs.
	t.Setenv("WIRE_MIGRATION_DSN", databasePath)
	for attempt := 1; attempt <= 2; attempt++ {
		out, code := runWireIntegration(t, []string{"migrate", "apply", manifestPath, "--json"})
		if code != 0 {
			t.Fatalf("fw migrate apply attempt %d exit = %d, want 0; stdout=%q stderr=%q", attempt, code, out.stdout, out.stderr)
		}
	}
	if _, err := os.Stat(databasePath); err != nil {
		t.Fatalf("migration database stat error = %v, want database file", err)
	}

	t.Setenv("WIRE_STATUS_TOKEN", "")
	status, code := runWireIntegration(t, []string{"status", "--url", "https://example.invalid/status", "--app", "feed-a", "--json"})
	if code != exitUsageOrConfig {
		t.Fatalf("fw status without token exit = %d, want %d; stdout=%q stderr=%q", code, exitUsageOrConfig, status.stdout, status.stderr)
	}
	combined := status.stdout + status.stderr
	for _, forbidden := range []string{"WIRE_STATUS_TOKEN", "feed-a", dir, manifestPath, databasePath} {
		if strings.Contains(combined, forbidden) {
			t.Errorf("status error exposed %q: stdout=%q stderr=%q", forbidden, status.stdout, status.stderr)
		}
	}
}

func TestWireApplicationIntegration(t *testing.T) {
	adapter := os.Getenv("FW_TEST_WIRE_ADAPTER")
	if adapter == "" {
		t.Skip("set FW_TEST_WIRE_ADAPTER to a trusted prebuilt Wire adapter")
	}
	t.Setenv("FW_WIRE_ADAPTER", adapter)
	t.Setenv("WIRE_STATUS_TOKEN", "")
	t.Setenv("WIRE_MIGRATION_DSN", "")
	t.Chdir(t.TempDir())
	const settings = `{ "drainDelay":"3s", "secrets":{"db":"env:UNRESOLVED_DATABASE"} }`
	for file, content := range map[string]string{
		"go.mod":    "module example.org/wirecheck\n\ngo 1.25.0\n",
		"app.go":    "// Package app exercises the normal project checks.\npackage app\n",
		"wire.json": settings,
	} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, wire := range []bool{false, true} {
		args := []string{"check", "--json"}
		if wire {
			args = append(args, "--wire", "wire.json")
		}
		output, code := runWireIntegration(t, args)
		var envelope struct {
			Data wireCheckResult `json:"data"`
		}
		if err := json.Unmarshal([]byte(output.stdout), &envelope); err != nil || code != 0 || !envelope.Data.Tests.OK {
			t.Fatalf("check %v got %v, %d, %+v, want passing project tests", args, err, code, output)
		}
		report := string(envelope.Data.Wire)
		if !wire && report != "" {
			t.Errorf("unconfigured check returned Wire data %q", report)
		}
		if wire && (!strings.Contains(report, `"drainDelay": "3s"`) || !strings.Contains(report, `"unresolvedSecrets": 1`) || strings.Contains(output.stdout, "UNRESOLVED_DATABASE")) {
			t.Errorf("got %s, want redacted Wire settings", report)
		}
	}

	t.Setenv("FW_WIRE_SERVE_FIXTURE", "echo")
	app := wireServeTestExecutable(t)
	serve := []string{"serve", "--app", app, "--wire", "wire.json"}
	if out, code := runWireIntegration(t, serve); code != 0 || out.stdout != settings {
		t.Fatalf("serve got %d and %+v, want original input bytes", code, out)
	}
	for _, invalid := range []string{`{"gateway":{}}`, `{"devMCP":true}`, `{"drainDelay":"2s","drainDelay":"4s"}`} {
		if err := os.WriteFile("wire.json", []byte(invalid), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{serve, {"check", "--wire", "wire.json"}} {
			if out, code := runWireIntegration(t, args); code != exitUsageOrConfig || out.stdout != "" {
				t.Fatalf("invalid config with %q got %d and %+v, want rejection before launch", args, code, out)
			}
		}
	}
}

type wireIntegrationOutput struct {
	stdout string
	stderr string
}

func runWireIntegration(t *testing.T, args []string) (wireIntegrationOutput, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr)
	return wireIntegrationOutput{stdout: stdout.String(), stderr: stderr.String()}, code
}
