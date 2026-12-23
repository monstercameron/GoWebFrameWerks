package mcpserver

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// repoRoot walks up from the test's working directory to the root module.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil && strings.HasPrefix(strings.TrimSpace(string(raw)), "module github.com/monstercameron/GoWebFrameWerks\n") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("root module go.mod not found above the test working directory")
		}
		dir = parent
	}
}

const consumerFixtureSrc = `package fixture

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Result is the output of the Load query.
type Result struct {
	Title string ` + "`json:\"title\"`" + `
}

// Load is the query the "Load" button calls.
var Load = rpc.Query[string, Result](rpc.NewRegistry(), "fixture.load")

// New returns a counter app: a button increments the number shown at testid
// "count", and a second button loads a title through the Load query.
func New() *app.App {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		count := rx.New(0)
		title := rx.New("none")
		return h.Div(
			h.P(h.TestID("count"), h.TextInt(count.Get)),
			h.P(h.TestID("title"), h.Text(func(tr *rx.Track) string { return title.Get(tr) })),
			h.Button(h.T("Load"), h.Click(func() {
				res, err := Load.Call(ctx, "x")
				if err != nil {
					title.Set("error: " + err.Error())
					return
				}
				title.Set(res.Title)
			})),
			h.Button(h.T("Increment"), h.Click(func() {
				count.Update(func(v int) int { return v + 1 })
			})),
		)
	})
	return app.New(mux, app.WithBuildHash("consumer-fixture"))
}
`

const lateSuggestionFixtureSrc = `package fixture

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Suggestion struct { Title string ` + "`json:\"title\"`" + ` }

var Suggest = rpc.Query[string, Suggestion](rpc.NewRegistry(), "fixture.suggest")

func NewLateSuggestion(fixed bool) *app.App {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		title := rx.New("Original")
		var requestedTitle string
		return h.Div(
			h.Input(h.TestID("title"), h.BindValue(title)),
			h.P(h.TestID("draft"), h.Text(func(tr *rx.Track) string { return title.Get(tr) })),
			h.Button(h.TestID("suggest"), h.T("Suggest"), h.Click(func() {
				requestedTitle = title.Peek()
				go func() {
					result, err := Suggest.Call(ctx, "draft")
					if err != nil { return }
					if fixed && title.Peek() != requestedTitle { return }
					title.Set(result.Title)
				}()
			})),
		)
	})
	return app.New(mux, app.WithBuildHash("late-suggestion-fixture"))
}
`

// runConsumerTest writes a consumer module with the fixture app and the
// generated test, then runs go test there.
func runConsumerTest(t *testing.T, generated string, extra ...string) (string, error) {
	t.Helper()
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not on PATH")
	}
	dir := t.TempDir()
	gomod := "module example.com/consumer\n\ngo 1.25.0\n\n" +
		"require github.com/monstercameron/GoWebFrameWerks v0.0.0\n\n" +
		"replace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(repoRoot(t)) + "\n"
	files := map[string]string{
		"go.mod":                    gomod,
		"fixture/fixture.go":        consumerFixtureSrc,
		"fixture/generated_test.go": generated,
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	args := append([]string{"test", "-count=1"}, extra...)
	args = append(args, "./fixture/")
	cmd := exec.Command(gobin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	return out.String(), err
}

func runLateSuggestionConsumerTest(t *testing.T, generated, fixed string) (string, error) {
	t.Helper()
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not on PATH")
	}
	dir := t.TempDir()
	gomod := "module example.com/consumer\n\ngo 1.25.0\n\n" +
		"require github.com/monstercameron/GoWebFrameWerks v0.0.0\n\n" +
		"replace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(repoRoot(t)) + "\n"
	files := map[string]string{
		"go.mod":                    gomod,
		"fixture/fixture.go":        lateSuggestionFixtureSrc,
		"fixture/generated_test.go": strings.Replace(generated, "fixture.NewLateSuggestion(false)", "fixture.NewLateSuggestion("+fixed+")", 1),
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(gobin, "test", "-count=1", "-v", "./fixture/")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	return out.String(), err
}

func TestRecordedLateSuggestionFailsThenPassesAfterFix(t *testing.T) {
	if testing.Short() {
		t.Skip("consumer module build is slow")
	}
	_, dir, h := newReplayTestServer(t)
	fixturePath := filepath.Join(repoRoot(t), "cmd", "fw", "internal", "mcpserver", "testdata", "late-suggestion.fwreplay.json")
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	const relPath = "late-suggestion.fwreplay.json"
	if err := os.WriteFile(filepath.Join(dir, relPath), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	resp, env := callReplayTool(t, h, 1, "fw_replay_to_test", map[string]any{
		"path":        relPath,
		"packageName": "fixture_test",
		"testName":    "TestRecordedLateSuggestion",
		"appFactory":  "fixture.NewLateSuggestion(false)",
	})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_replay_to_test failed: rpc=%+v result=%+v", resp.Error, env)
	}
	code, _ := env["data"].(map[string]any)["goTestCode"].(string)
	if code == "" {
		t.Fatal("fw_replay_to_test returned empty code")
	}
	code = strings.Replace(code, "import (\n", "import (\n\t\"example.com/consumer/fixture\"\n", 1)

	faultyOut, faultyErr := runLateSuggestionConsumerTest(t, code, "false")
	if faultyErr == nil || !strings.Contains(faultyOut, `signal observation draft: got "Assistant suggestion", want "Human edit"`) {
		t.Fatalf("faulty app result got (%v) and output:\n%s\n--- generated ---\n%s", faultyErr, faultyOut, code)
	}
	fixedOut, fixedErr := runLateSuggestionConsumerTest(t, code, "true")
	if fixedErr != nil {
		t.Fatalf("fixed app failed: %v\n%s\n--- generated ---\n%s", fixedErr, fixedOut, code)
	}
}

func TestGeneratedTestsRunInConsumerModule(t *testing.T) {
	if testing.Short() {
		t.Skip("consumer module build is slow")
	}
	replay := func(signal string, factory string) string {
		sess := replaySession{
			FormatVersion: 1,
			InitialURL:    "/",
			Steps: []replayStep{
				{Seq: 1, Kind: "click", Selector: "role:button:Increment"},
				{Seq: 2, Kind: "signal_set", Target: "testid:count", Value: signal},
				{Seq: 3, Kind: "rpc_response", Target: "Save"},
			},
			ExpectedError: "Increment",
		}
		code, err := renderReplayRegressionTest("fixture_test", "TestReplayCounter", sess, factory)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	recording := func(signal string) string {
		rec := recordingSession{
			ID:         "rec-1",
			InitialURL: "/",
			Steps: []recordingStep{
				{Kind: "click", By: "role", Role: "button", Name: "Increment"},
				{Kind: "click", By: "role", Role: "button", Name: "Increment"},
			},
			Signals: []SignalSnapshot{{Key: "testid:count", Value: signal}},
		}
		code, err := renderTestkitFile(rec, "TestRecordedCounter", "fixture_test", "fixture.New()")
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	withImport := func(code string) string {
		return strings.Replace(code, "import (\n", "import (\n\t\"example.com/consumer/fixture\"\n", 1)
	}

	tests := []struct {
		name     string
		code     string
		wantPass bool
		wantOut  string
	}{
		{name: "replay correct expectation passes", code: withImport(replay("1", "fixture.New()")), wantPass: true},
		{name: "replay wrong signal observation fails", code: withImport(replay("5", "fixture.New()")), wantOut: "signal observation"},
		{name: "recording correct observation passes", code: withImport(recording("2")), wantPass: true},
		{name: "recording wrong observation fails", code: withImport(recording("9")), wantOut: "signal observation"},
		{name: "missing binding skips as incomplete scaffold", code: replay("1", ""), wantPass: true, wantOut: "incomplete scaffold"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runConsumerTest(t, tc.code, "-v")
			if tc.wantPass && err != nil {
				t.Fatalf("go test failed: %v\n%s\n--- generated ---\n%s", err, out, tc.code)
			}
			if !tc.wantPass && err == nil {
				t.Fatalf("go test passed, want failure\n%s\n--- generated ---\n%s", out, tc.code)
			}
			if !strings.Contains(out, tc.wantOut) {
				t.Errorf("output missing %q\n%s", tc.wantOut, out)
			}
		})
	}
}

// mockReplay builds a replay whose recorded rpc_response is mocked and whose
// outcome is observed at testid "title".
func mockReplay(t *testing.T, meta map[string]string, payload, wantTitle, wantHash string) string {
	t.Helper()
	sess := replaySession{
		FormatVersion: 1,
		InitialURL:    "/",
		Steps: []replayStep{
			{Seq: 1, Kind: "rpc_response", Target: "fixture.load", Value: payload, Meta: meta},
			{Seq: 2, Kind: "click", Selector: "role:button:Load"},
			{Seq: 3, Kind: "signal_set", Target: "testid:title", Value: wantTitle},
		},
		ExpectedDOMHash: wantHash,
	}
	code, err := renderReplayRegressionTest("fixture_test", "TestReplayMock", sess, "fixture.New()")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(code, "import (\n", "import (\n\t\"example.com/consumer/fixture\"\n", 1)
}

func TestGeneratedRPCMocksRunInConsumerModule(t *testing.T) {
	if testing.Short() {
		t.Skip("consumer module build is slow")
	}
	meta := map[string]string{"proc": "fixture.Load"}
	tests := []struct {
		name     string
		code     string
		wantPass bool
		wantOut  string
	}{
		{name: "mocked response reaches the app", code: mockReplay(t, meta, `{"title":"hello"}`, "hello", ""), wantPass: true},
		{name: "wrong observation fails", code: mockReplay(t, meta, `{"title":"hello"}`, "other", ""), wantOut: "signal observation"},
		{name: "payload of the wrong shape fails to decode", code: mockReplay(t, meta, `{"nope":1}`, "hello", ""), wantOut: "does not decode"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runConsumerTest(t, tc.code, "-v")
			if tc.wantPass && err != nil {
				t.Fatalf("go test failed: %v\n%s\n--- generated ---\n%s", err, out, tc.code)
			}
			if !tc.wantPass && err == nil {
				t.Fatalf("go test passed, want failure\n%s\n--- generated ---\n%s", out, tc.code)
			}
			if !strings.Contains(out, tc.wantOut) {
				t.Errorf("output missing %q\n%s", tc.wantOut, out)
			}
		})
	}
}

func TestGeneratedRPCMockPlanning(t *testing.T) {
	tests := []struct {
		name       string
		step       replayStep
		wantReason string
	}{
		{name: "no proc binding", step: replayStep{Seq: 1, Target: "A", Value: `{}`}, wantReason: "no Meta proc"},
		{name: "proc is not an expression", step: replayStep{Seq: 1, Target: "A", Value: `{}`, Meta: map[string]string{"proc": "a b"}}, wantReason: "not a Go expression"},
		{name: "invalid JSON", step: replayStep{Seq: 1, Target: "A", Value: `{`, Meta: map[string]string{"proc": "p.A"}}, wantReason: "not valid JSON"},
		{name: "payload does not fit type", step: replayStep{Seq: 1, Target: "A", Value: `"x"`, Meta: map[string]string{"proc": "p.A", "outType": "int"}}, wantReason: "cannot be decoded into int"},
		{name: "action has no mock", step: replayStep{Seq: 1, Target: "A", Value: `{}`, Meta: map[string]string{"proc": "p.A", "kind": "action"}}, wantReason: "no testkit mock"},
		{name: "deferred query needs a valid call identifier", step: replayStep{Seq: 1, Target: "A", Value: `{}`, Meta: map[string]string{"proc": "p.A", "deferred": "true", "call": "for"}}, wantReason: "valid Meta call identifier"},
		{name: "query is planned", step: replayStep{Seq: 1, Target: "A", Value: `{}`, Meta: map[string]string{"proc": "p.A"}}},
		{name: "task is planned", step: replayStep{Seq: 1, Target: "A", Value: `1`, Meta: map[string]string{"proc": "p.A", "kind": "task", "outType": "int"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestGen(nil).planRPCMock(tc.step)
			if tc.wantReason == "" {
				if p.reason != "" || p.line == "" {
					t.Fatalf("got reason %q line %q, want a planned mock", p.reason, p.line)
				}
				return
			}
			if !strings.Contains(p.reason, tc.wantReason) {
				t.Errorf("got reason %q, want it to contain %q", p.reason, tc.wantReason)
			}
		})
	}
}

func TestGeneratedDOMHashAssertionRunsInConsumerModule(t *testing.T) {
	if testing.Short() {
		t.Skip("consumer module build is slow")
	}
	meta := map[string]string{"proc": "fixture.Load"}
	const payload = `{"title":"hello"}`
	// A first run with a hash that cannot match reports the real final DOM
	// hash; that value is then recorded as the matching expectation.
	probe, err := runConsumerTest(t, mockReplay(t, meta, payload, "hello", strings.Repeat("0", 16)), "-v")
	if err == nil {
		t.Fatalf("zero hash passed, want failure\n%s", probe)
	}
	m := regexp.MustCompile(`final DOM hash: got ([0-9a-f]{16}), want`).FindStringSubmatch(probe)
	if m == nil {
		t.Fatalf("no final DOM hash in output\n%s", probe)
	}
	tests := []struct {
		name     string
		hash     string
		wantPass bool
	}{
		{name: "recorded hash matches", hash: "fnv1a64:" + m[1], wantPass: true},
		{name: "recorded hash differs", hash: "fnv1a64:" + strings.Repeat("a", 16)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code := mockReplay(t, meta, payload, "hello", tc.hash)
			out, err := runConsumerTest(t, code, "-v")
			if tc.wantPass && err != nil {
				t.Fatalf("go test failed: %v\n%s\n--- generated ---\n%s", err, out, code)
			}
			if !tc.wantPass {
				if err == nil {
					t.Fatalf("go test passed, want failure\n%s", out)
				}
				if !strings.Contains(out, "final DOM hash") {
					t.Errorf("output missing the DOM hash failure\n%s", out)
				}
			}
		})
	}
}

func TestGeneratedTestHeaderListsUnsupportedSteps(t *testing.T) {
	sess := replaySession{Steps: []replayStep{
		{Seq: 1, Kind: "rpc_response", Target: "Save"},
		{Seq: 2, Kind: "signal_set", Target: "draft", Value: "x"},
	}}
	code, err := renderReplayRegressionTest("p_test", "TestX", sess)
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(code, "package ")
	for _, want := range []string{"INCOMPLETE SCAFFOLD", "Unsupported steps", "rpc_response Save", "signal_set draft"} {
		if !strings.Contains(head, want) {
			t.Errorf("header missing %q\n%s", want, head)
		}
	}
	if !strings.Contains(code, "t.Skip(") {
		t.Errorf("scaffold must skip\n%s", code)
	}
	for _, line := range strings.Split(code, "\n") {
		if t2 := strings.TrimSpace(line); strings.HasPrefix(t2, "// Signal") || strings.HasPrefix(t2, "// RPC") {
			t.Errorf("assertion-looking comment emitted: %q", line)
		}
	}
}
