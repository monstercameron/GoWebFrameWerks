package devserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// failingBuildApp is a small app without dependencies. Its content package
// embeds files that do not exist, as in the report of issue #214.
var failingBuildApp = map[string]string{
	"go.mod":             "module failapp\n\ngo 1.25.0\n",
	"content/content.go": "package content\n\nimport \"embed\"\n\n//go:embed data/*.json\nvar Data embed.FS\n",
	"cmd/client/main.go": "package main\n\nimport _ \"failapp/content\"\n\nfunc main() {}\n",
	"cmd/server/main.go": failingBuildServer,
	// What an earlier run left behind. Its files must not hide the failure.
	".fw/dev/fw-manifest.json": `{"schemaVersion":1,"assets":{"loader":"loader.old.js","wasmExec":"wasm_exec.old.js","wasm":"app.old.wasm"}}`,
}

const failingBuildServer = `package main

import (
	"net/http"
	"os"
)

func main() {
	_ = http.ListenAndServe(os.Getenv("ADDR"), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("the app"))
	}))
}
`

// TestDevReportsEveryFailedBuildAndRetries is issue #214 end to end, with real
// builds: each kind of failure is printed with its reason, the page shows the
// first one, and the change that fixes it starts a build.
func TestDevReportsEveryFailedBuildAndRetries(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	tmp := filepath.Join(t.TempDir(), "gotmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOTMPDIR", tmp)

	dir := t.TempDir()
	writeTree(t, dir, failingBuildApp)
	// next returns what the terminal shows for the next finished build.
	finished := make(chan string, 64)
	var term bytes.Buffer
	printer := NewEventPrinter(nil, &term, false)
	addr := startFailingBuildServer(t, dir, func(ev Event) {
		// Only builds print here, and builds do not overlap.
		printer.Print(ev)
		if ev.Type == "build-ok" || ev.Type == "build-error" {
			finished <- term.String()
			term.Reset()
		}
	})
	expect := func(what, want string) {
		t.Helper()
		var last string
		deadline := time.After(serverE2ETimeout)
		for {
			// One edit can start two builds, so a build of the state before may come first.
			select {
			case last = <-finished:
				if strings.Contains(last, want) {
					return
				}
			case <-deadline:
				t.Fatalf("%s: the terminal never showed %q; it last showed:\n%s", what, want, last)
			}
		}
	}

	const embedError = "[FW-BUILD-TYPE] content/content.go:5: pattern data/*.json: no matching files found"
	expect("first build", embedError)
	for _, accept := range []string{"text/html", "*/*"} {
		status, body := fetch(t, addr, "/", accept)
		if status != http.StatusInternalServerError || !strings.Contains(body, embedError) {
			t.Errorf("GET / (Accept: %s) = %d, want 500 with the build error:\n%s", accept, status, body)
		}
		if strings.Contains(body, "/_fw/assets/") {
			t.Errorf("the failure page names build assets:\n%s", body)
		}
	}

	writeTree(t, dir, map[string]string{"content/data/a.json": "{}"})
	expect("after adding the embedded file", "fw dev: build ok")
	if status, body := getDocument(t, addr, "/"); status != http.StatusOK || !strings.Contains(body, "the app") {
		t.Errorf("GET / after the fix = %d %q, want the app", status, body)
	}

	writeTree(t, dir, map[string]string{"cmd/server/main.go": failingBuildServer + "\nvar _ = missingName\n"})
	expect("server compile error", "[FW-BUILD-TYPE] cmd/server/main.go:14: undefined: missingName")
	if status, body := getDocument(t, addr, "/"); status != http.StatusOK || !strings.Contains(body, "the app") {
		t.Errorf("GET / while a later build fails = %d %q, want the last good app", status, body)
	}
	writeTree(t, dir, map[string]string{"cmd/server/main.go": failingBuildServer})
	expect("after fixing the server", "fw dev: build ok")

	// The machine, not the code: the temporary directory is gone.
	if err := os.RemoveAll(tmp); err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{"cmd/server/main.go": failingBuildServer + "\n// one\n"})
	expect("missing temporary directory", "gotmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{"cmd/server/main.go": failingBuildServer + "\n// two\n"})
	expect("after restoring the temporary directory", "fw dev: build ok")
}

// startFailingBuildServer starts the dev server for dir and returns its address.
func startFailingBuildServer(t *testing.T, dir string, onEvent func(Event)) string {
	t.Helper()
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: dir, Config: cfg, OnEvent: onEvent})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	var info DevRuntimeInfo
	if !pollUntil(serverE2ETimeout, 10*time.Millisecond, func() bool {
		raw, err := os.ReadFile(filepath.Join(dir, ".fw", "dev.json"))
		return err == nil && json.Unmarshal(raw, &info) == nil && info.Addr != ""
	}) {
		t.Fatal("dev.json was never written")
	}
	return info.Addr
}

// TestBuildErrorWithoutDiagnosticsIsReported covers an error that is no compiler
// error: the event, the hub and the page all carry its text.
func TestBuildErrorWithoutDiagnosticsIsReported(t *testing.T) {
	var events []Event
	fail := true
	srv, err := New(Options{
		ProjectDir: t.TempDir(),
		Config:     config.Default(),
		OnEvent:    func(ev Event) { events = append(events, ev) },
		BuildFunc: func(context.Context) (builder.BuildResult, error) {
			if fail {
				return builder.BuildResult{}, errors.New("create outDir: no space left on device")
			}
			return builder.BuildResult{BuildHash: "h"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	get := func(h http.Handler) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3000/", nil)
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	srv.TriggerBuild(context.Background())
	last := events[len(events)-1]
	if last.Type != "build-error" || len(last.Diagnostics) != 1 || !strings.Contains(last.Diagnostics[0].Message, "no space left") {
		t.Fatalf("last event = %+v, want a build-error with the reason as its diagnostic", last)
	}
	if code, body := get(srv.Handler()); code != http.StatusInternalServerError || !strings.Contains(body, "no space left on device") {
		t.Errorf("page = %d, want 500 with the reason:\n%s", code, body)
	}
	if code, body := get(srv.previewHandler("192.0.2.1:3001")); code != http.StatusInternalServerError || strings.Contains(body, "<script") {
		t.Errorf("preview page = %d, want 500 without the dev client, which the preview does not serve:\n%s", code, body)
	}

	// A client-only app keeps its last good build when a later build fails.
	fail = false
	srv.TriggerBuild(context.Background())
	fail = true
	srv.TriggerBuild(context.Background())
	if code, _ := get(srv.Handler()); code != http.StatusOK {
		t.Errorf("page after a good build and a failed one = %d, want 200", code)
	}
}

func TestEventPrinter(t *testing.T) {
	events := []Event{
		{Type: "build-start"},
		{Type: "build-ok", DurationMs: 5},
		{Type: "build-error", Message: "exit status 1", Diagnostics: []diag.Diagnostic{{Code: "FW-BUILD-TYPE", File: "a.go", Line: 3, Message: "undefined: x"}}},
		{Type: "build-error", Message: "disk full"},
		{Type: "build-error", Diagnostics: []diag.Diagnostic{{Code: serverStartCode, Message: "exited during startup\npanic: boom"}}},
		{Type: "build-ok", DurationMs: 7},
		{Type: "build-ok", DurationMs: 9},
		{Type: "watch-error", Message: "limit reached"},
	}
	const again = "fw dev: build failed; it runs again when a file changes\n"
	want := "[FW-BUILD-TYPE] a.go:3: undefined: x\n" + again +
		"[FW-BUILD-FAILED] disk full\n" + again +
		"[FW-DEV-SERVER] exited during startup\n" + again +
		"fw dev: build ok (7 ms)\n" +
		"fw dev: watch-error: limit reached\n"

	var out, errOut bytes.Buffer
	p := NewEventPrinter(&out, &errOut, false)
	for _, ev := range events {
		p.Print(ev)
	}
	if errOut.String() != want || out.Len() != 0 {
		t.Errorf("stderr:\n%swant:\n%sstdout: %q, want none", errOut.String(), want, out.String())
	}

	errOut.Reset()
	p = NewEventPrinter(&out, &errOut, true)
	for _, ev := range events {
		p.Print(ev)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != len(events) || errOut.Len() != 0 {
		t.Fatalf("%d JSON lines and stderr %q, want %d lines and no stderr", len(lines), errOut.String(), len(events))
	}
	for i, line := range lines {
		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil || ev.Type != events[i].Type {
			t.Errorf("line %d = %q (%v), want the %s event", i, line, err, events[i].Type)
		}
	}
}
