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
