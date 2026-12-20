package mcpserver

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// New returns a counter app: a button increments the number shown at testid "count".
func New() *app.App {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		count := rx.New(0)
		return h.Div(
			h.P(h.TestID("count"), h.TextInt(count.Get)),
			h.Button(h.T("Increment"), h.Click(func() {
				count.Update(func(v int) int { return v + 1 })
			})),
		)
	})
	return app.New(mux, app.WithBuildHash("consumer-fixture"))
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
