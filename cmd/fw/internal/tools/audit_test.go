package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunAuditCleanProject(t *testing.T) {
	dir := t.TempDir()
	writeTempGoFile(t, dir, "cmd/server/main.go", `package main

import (
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/app"
)

func main() {
	srv := app.NewServer(":8080", http.NewServeMux())
	_ = srv
}
`)
	writeTempGoFile(t, dir, "cmd/client/main.go", `//go:build js && wasm

package main

import (
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func View() h.Node {
	return h.Div(css.Style(), h.T("hello"))
}

func main() {}
`)
	if err := os.WriteFile(filepath.Join(dir, "fw.toml"), []byte("# Strict CSP\ncsp = \"default-src 'self'\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := RunAudit(dir)
	if err != nil {
		t.Fatalf("RunAudit() err = %v", err)
	}
	if !res.OK || res.Passed != 7 || res.Warned != 0 || res.Failed != 0 || res.Total != 7 {
		t.Fatalf("expected 7/7 clean pass, got %+v", res)
	}
	if res.Score != "7/7 checks passed" {
		t.Fatalf("score = %q, want %q", res.Score, "7/7 checks passed")
	}
}

func TestRunAuditDetectsAllSevenIssues(t *testing.T) {
	dir := t.TempDir()

	// Check 1 & 2: RawHTML, UnsafeURL, RawDecl, UnsafeExternalClass.
	writeTempGoFile(t, dir, "ui/raw.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func BadView() h.Node {
	return h.Div(
		h.RawHTML("<b>x</b>"),
		h.UnsafeURL("https://example.com"),
		css.RawDecl("color", "red"),
		css.UnsafeExternalClass("ext"),
	)
}
`)

	// Check 3: Leaked *.sym.json in public/.
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "public", "app.deadbeef.sym.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Check 4: Strict CSP violations in fw.toml and JS helper.
	if err := os.WriteFile(filepath.Join(dir, "fw.toml"), []byte("csp = \"script-src 'self' 'unsafe-inline' 'unsafe-eval'\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "helper.js"), []byte("// safe comment\nel.innerHTML = data;\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Check 5 & 6: Legacy AccountLockout + unhardened http.ListenAndServe / http.Server.
	writeTempGoFile(t, dir, "cmd/server/main.go", `package main

import (
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/auth"
)

func handle(lock *auth.AccountLockout) {
	_, _ = lock.Check("alice")
}

func main() {
	s := &http.Server{Addr: ":8080"}
	_ = s
	_ = http.ListenAndServe(":8081", nil)
}
`)

	// Check 7: Banned Wasm import in cmd/client.
	writeTempGoFile(t, dir, "cmd/client/main.go", `//go:build js && wasm

package main

import "reflect"

func main() { _ = reflect.TypeOf(1) }
`)

	res, err := RunAudit(dir)
	if err != nil {
		t.Fatalf("RunAudit() err = %v", err)
	}
	if res.OK || res.Passed != 0 || res.Failed != 3 || res.Warned != 4 || res.Total != 7 {
		t.Fatalf("expected 0 passed, 4 warned, 3 failed, got %+v", res)
	}
	if !strings.HasPrefix(res.Score, "0/7 checks passed") {
		t.Fatalf("unexpected score: %q", res.Score)
	}
	for _, c := range res.Checks {
		if c.Status == "pass" {
			t.Errorf("expected check %s to flag issue, got pass", c.ID)
		}
		if c.Hint == "" {
			t.Errorf("expected remediation hint for %s", c.ID)
		}
		if len(c.Findings) == 0 {
			t.Errorf("expected findings for %s", c.ID)
		}
	}
}

func TestRunAuditSkipsFalsePositives(t *testing.T) {
	dir := t.TempDir()
	// Benchmark harness under bench/ must be skipped.
	writeTempGoFile(t, dir, "bench/app/main.go", `package main
import "net/http"
func main() {
	s := &http.Server{Addr: ":8080"}
	_ = s
}
`)
	// cmd/fw/internal/tools/audit.go itself must be skipped.
	writeTempGoFile(t, dir, "cmd/fw/internal/tools/audit.go", `package tools
const msg = "remove 'unsafe-inline' and 'unsafe-eval'"
`)
	// 'wasm-unsafe-eval' and unquoted prose mentioning unsafe-inline/unsafe-eval must pass.
	writeTempGoFile(t, dir, "app/headers.go", `package app
const csp = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'"
const hint = "avoid unsafe-inline and unsafe-eval directives"
`)
	res, err := RunAudit(dir)
	if err != nil {
		t.Fatalf("RunAudit() err = %v", err)
	}
	if !res.OK || res.Passed != 7 || res.Failed != 0 || res.Warned != 0 {
		t.Fatalf("expected 7/7 clean audit when only bench/audit.go/'wasm-unsafe-eval'/prose exist, got %+v", res)
	}
}

func TestRunAuditDetectsConfigCSPHeadersAndQuotedGoDirective(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "_headers"), []byte("/*\n  Content-Security-Policy: script-src 'self' unsafe-inline\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vercel.json"), []byte(`{"headers":[{"value":"script-src 'self' 'unsafe-eval'"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTempGoFile(t, dir, "app/csp.go", `package app
const bad = "script-src 'self' 'unsafe-inline'"
`)
	res, err := RunAudit(dir)
	if err != nil {
		t.Fatalf("RunAudit() err = %v", err)
	}
	if res.OK || res.Failed != 1 {
		t.Fatalf("expected SEC-AUDIT-STRICT-CSP failure, got %+v", res)
	}
	for _, c := range res.Checks {
		if c.ID == "SEC-AUDIT-STRICT-CSP" {
			if len(c.Findings) != 3 {
				t.Fatalf("expected 3 CSP findings (_headers, vercel.json, app/csp.go), got %+v", c.Findings)
			}
		}
	}
}
