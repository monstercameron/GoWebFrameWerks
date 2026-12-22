package tools

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const bindingContract = `package shared

import "github.com/monstercameron/GoWebFrameWerks/rpc"

var Registry = rpc.NewRegistry()
var List = rpc.Query[struct{}, []string](Registry, "feed.list")
var Publish = rpc.Action[string, string](Registry, "feed.publish")
`

const bindingImports = `
import (
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"example.com/app/shared"
)
`

func TestInspectBindings(t *testing.T) {
	const serveBoth = "package main\n" + bindingImports + "func f(a rpc.Registrar) { rpc.Handle(a, shared.List, nil); rpc.Handle(a, shared.Publish, nil) }\n"
	const callBoth = "package ui\n\nimport \"example.com/app/shared\"\n\nfunc f() { shared.List.Resource(); shared.Publish.Bind() }\n"
	tests := []struct {
		name  string
		files map[string]string
		want  []string // severity, code and a message fragment
	}{
		{name: "served and called", files: map[string]string{"server.go": serveBoth, "ui/ui.go": callBoth}},
		{name: "called but not served", files: map[string]string{
			"server.go": "package main\n" + bindingImports + "func f(a rpc.Registrar) { rpc.Handle(a, shared.List, nil) }\n",
			"ui/ui.go":  callBoth,
		}, want: []string{`error FW-CHECK-BINDING "feed.publish" is called but no rpc.Handle`}},
		{name: "served but not called", files: map[string]string{
			"server.go": serveBoth,
			"ui/ui.go":  "package ui\n\nimport \"example.com/app/shared\"\n\nfunc f() { shared.List.Call() }\n",
		}, want: []string{`warning FW-CHECK-BINDING "feed.publish" is registered but nothing`}},
		{name: "client only project", files: map[string]string{"ui/ui.go": callBoth}},
		{name: "passed to a helper is not judged", files: map[string]string{
			"server.go": "package main\n" + bindingImports + "func f(a rpc.Registrar) { rpc.Handle(a, shared.List, nil); register(a, shared.Publish) }\n",
			"ui/ui.go":  callBoth,
		}},
		{name: "test files do not bind", files: map[string]string{
			"server.go":     serveBoth,
			"ui/ui.go":      "package ui\n\nimport \"example.com/app/shared\"\n\nfunc f() { shared.List.Call() }\n",
			"ui/ui_test.go": callBoth,
		}, want: []string{`warning FW-CHECK-BINDING "feed.publish"`}},
		{name: "mixed gateway and server", files: map[string]string{
			"server.go": serveBoth, "ui/ui.go": callBoth,
			"cmd/x/main.go": "package main\n\nimport (\n\t\"github.com/monstercameron/GoWebFrameWire/gateway\"\n\t\"github.com/monstercameron/GoWebFrameWire/wire\"\n)\n\nfunc main() { wire.New(); gateway.New() }\n",
		}, want: []string{"error FW-CHECK-DEPLOY both an in-app Wire server"}},
		{name: "development MCP in production", files: map[string]string{
			"server.go": serveBoth, "ui/ui.go": callBoth,
			"mount.go": "//go:build !js || !wasm\n\npackage main\n\nconst path = \"/_fw/mcp\"\n",
		}, want: []string{"error FW-CHECK-DEPLOY development MCP endpoint"}},
		{name: "development MCP behind fwdev", files: map[string]string{
			"server.go": serveBoth, "ui/ui.go": callBoth,
			"mount.go": "//go:build fwdev && (linux || darwin)\n\npackage main\n\n// Mounted at /_fw/mcp.\nconst path = \"/_fw/mcp\"\n",
		}},
		{name: "development MCP excluded from fwdev is production", files: map[string]string{
			"server.go": serveBoth, "ui/ui.go": callBoth,
			"mount.go": "//go:build !fwdev\n\npackage main\n\nconst path = \"/_fw/mcp\"\n",
		}, want: []string{"error FW-CHECK-DEPLOY development MCP endpoint"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.files["go.mod"] = "module example.com/app\n"
			tc.files["shared/feed.go"] = bindingContract
			for name, content := range tc.files {
				full := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var got []string
			for _, d := range inspectFramework(dir).Diagnostics {
				got = append(got, d.Severity+" "+d.Code+" "+d.Message)
			}
			match := len(got) == len(tc.want) && !slices.ContainsFunc(tc.want, func(want string) bool {
				parts := strings.SplitN(want, " ", 3)
				return !slices.ContainsFunc(got, func(line string) bool {
					return strings.HasPrefix(line, parts[0]+" "+parts[1]) && strings.Contains(line, parts[2])
				})
			})
			if !match {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
