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

// issue156Routes registers routes in every form the framework accepts. The
// handlers are declared so the file compiles as written; the tool reads the
// source only.
const issue156Routes = `package ui

import (
	"context"
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/router"
)

type pages struct{}

func (pages) Method(ctx context.Context, _ *router.Context) {}

func AboutPage(ctx context.Context, _ *router.Context) {}

func wrap(p router.PageFunc) router.PageFunc { return p }

func App(mux *router.Mux, pg pages, dynamic string) {
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) {})
	mux.Handle("/encores", func(ctx context.Context, _ *router.Context) {})
	mux.Handle("/about", AboutPage)
	mux.Handle("/method", pg.Method)
	mux.Handle("/wrapped", wrap(AboutPage))
	mux.HandleFunc("/func", AboutPage)
	mux.Handle(dynamic, AboutPage)
	mux.Prefix("/admin", func(r *router.Mux) {
		r.Handle("/users", AboutPage)
	})
	http.Handle("/health", http.NotFoundHandler())
}
`

func issue156Server(t *testing.T, files map[string]string) http.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := config.Save(filepath.Join(dir, "fw.json"), config.Default()); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv := New(Options{ProjectDir: dir, MCPToken: "route-list-test-token"})
	return srv.HTTPHandler()
}

// issue156Call calls a read-only tool and returns the tool's data and warnings.
// It also returns the raw data JSON, so a null can be told from an empty list.
func issue156Call(t *testing.T, h http.Handler, tool string) (map[string]json.RawMessage, []string) {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer route-list-test-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": tool, "arguments": map[string]any{}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("%s HTTP status got %d, want 200", tool, rec.Code)
	}
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal %s response: %v", tool, err)
	}
	if len(resp.Result.Content) == 0 {
		t.Fatalf("%s returned no content: %s", tool, rec.Body.String())
	}
	var env struct {
		OK       bool                       `json:"ok"`
		Data     map[string]json.RawMessage `json:"data"`
		Warnings []string                   `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &env); err != nil {
		t.Fatalf("unmarshal %s envelope: %v", tool, err)
	}
	if !env.OK {
		t.Fatalf("%s not ok: %s", tool, resp.Result.Content[0].Text)
	}
	return env.Data, env.Warnings
}

type issue156Route struct {
	Path        string `json:"path"`
	Handler     string `json:"handler"`
	HandlerKind string `json:"handlerKind"`
	Line        int    `json:"line"`
}

func TestRouteListFindsEveryRegistrationForm(t *testing.T) {
	h := issue156Server(t, map[string]string{"ui/app.go": issue156Routes})
	data, _ := issue156Call(t, h, "fw_route_list")

	var routes []issue156Route
	if err := json.Unmarshal(data["routes"], &routes); err != nil {
		t.Fatalf("unmarshal routes: %v", err)
	}
	want := []struct{ path, kind string }{
		{"/", "funcLiteral"},
		{"/encores", "funcLiteral"},
		{"/about", "function"},
		{"/method", "method"},
		{"/wrapped", "call"},
		{"/func", "function"},
		{"dynamic", "function"},
		{"/users", "function"},
	}
	if len(routes) != len(want) {
		t.Fatalf("routes got %d (%+v), want %d; net/http.Handle must not be listed", len(routes), routes, len(want))
	}
	for i, w := range want {
		if routes[i].Path != w.path || routes[i].HandlerKind != w.kind {
			t.Errorf("route %d got path %q kind %q, want %q %q", i, routes[i].Path, routes[i].HandlerKind, w.path, w.kind)
		}
	}
	if routes[1].Handler != "func literal" {
		t.Errorf("closure handler got %q, want %q", routes[1].Handler, "func literal")
	}
	if routes[2].Handler != "AboutPage" {
		t.Errorf("named handler got %q, want AboutPage", routes[2].Handler)
	}
}

func TestRouteListWarnsWhenUnresolved(t *testing.T) {
	h := issue156Server(t, map[string]string{"ui/app.go": issue156Routes})
	_, warnings := issue156Call(t, h, "fw_route_list")
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{
		`route path dynamic is not a string literal`,
		`inside Prefix("/admin")`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings %q do not mention %q", joined, want)
		}
	}
}

// TestRouteListEmptyIsArray covers the null-versus-[] problem: a list tool with
// nothing to list must encode an empty array, as the route, RPC and theme
// lists do.
func TestRouteListEmptyIsArray(t *testing.T) {
	tests := []struct {
		name  string
		tool  string
		key   string
		files map[string]string
	}{
		{name: "routes with no registrations", tool: "fw_route_list", key: "routes",
			files: map[string]string{"ui/app.go": "package ui\n"}},
		{name: "routes with no file", tool: "fw_route_list", key: "routes"},
		{name: "rpcs with no declarations", tool: "fw_rpc_list", key: "rpcs",
			files: map[string]string{"shared/rpc.go": "package shared\n"}},
		{name: "theme with no tokens", tool: "fw_theme_get", key: "tokens",
			files: map[string]string{"ui/theme.go": "package ui\n"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := issue156Server(t, tc.files)
			data, _ := issue156Call(t, h, tc.tool)
			if got := string(data[tc.key]); got != "[]" {
				t.Errorf("%s %s got %s, want []", tc.tool, tc.key, got)
			}
		})
	}
}

// emptyListHub reports no sessions and no signals as nil, as a remote hub does
// when it cannot reach the dev server.
type emptyListHub struct{ *bridgeMockHub }

func (emptyListHub) Sessions() []SessionInfo { return nil }

func (emptyListHub) Signals(string) ([]SignalSnapshot, error) { return nil, nil }

// TestRuntimeListsAreArrays covers the runtime list tools: a hub that returns
// nil must still encode an empty array.
func TestRuntimeListsAreArrays(t *testing.T) {
	srv := New(Options{ProjectDir: t.TempDir(), MCPToken: "route-list-test-token", Runtime: emptyListHub{newBridgeMockHub()}})
	h := srv.HTTPHandler()
	for _, tc := range []struct{ tool, key string }{
		{tool: "fw_session_list", key: "sessions"},
		{tool: "fw_signal_list", key: "signals"},
	} {
		data, _ := issue156Call(t, h, tc.tool)
		if got := string(data[tc.key]); got != "[]" {
			t.Errorf("%s %s got %s, want []", tc.tool, tc.key, got)
		}
	}
}
