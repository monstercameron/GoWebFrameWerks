//go:build !js || !wasm

package replay_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/replay"
)

const artifactHelperEnv = "FW_REPLAY_ARTIFACT_HELPER"

// TestFailingReplayWritesReproducibleArtifacts runs a failing replay in a child
// test binary, so the failure does not fail this run. The child records a good
// baseline, replays against the broken counter and fails. The artifacts must
// name the divergence, and the session they carry must reproduce the failure:
// replaying it against the same broken app gives the same final hash.
func TestFailingReplayWritesReproducibleArtifacts(t *testing.T) {
	if os.Getenv(artifactHelperEnv) == "1" {
		good := buildCounterApp(1)
		rec := replay.NewRecorder("/counter")
		rec.RecordClick("testid:inc")
		rec.RecordClick("testid:inc")
		baseline := replay.Run(t, good, rec.Snapshot())
		stamped, err := replay.Stamp(rec.Snapshot(), baseline, true)
		if err != nil {
			t.Fatal(err)
		}
		res := replay.Run(t, buildCounterApp(2), stamped)
		if res.Divergence == nil {
			t.Fatal("broken counter did not diverge")
		}
		t.Errorf("replay diverged at step %d", res.Divergence.Seq)
		return
	}

	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestFailingReplayWritesReproducibleArtifacts$", "-test.v=false")
	cmd.Env = append(os.Environ(), artifactHelperEnv+"=1", replay.EnvArtifactDir+"="+dir)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err == nil {
		t.Fatalf("the helper replay should fail; output:\n%s", out.String())
	}

	// The helper replays twice (baseline, then the broken counter), so the broken run is run-2.
	base := filepath.Join(dir, "TestFailingReplayWritesReproducibleArtifacts", "run-2")
	failure, err := os.ReadFile(filepath.Join(base, replay.ArtifactFailure))
	if err != nil {
		t.Fatalf("no failure artifact: %v (helper output: %s)", err, out.String())
	}
	for _, want := range []string{`"divergence"`, `"seq": 1`, `"finalDOMHash"`} {
		if !strings.Contains(string(failure), want) {
			t.Errorf("failure.json lacks %s:\n%s", want, failure)
		}
	}
	dom, err := os.ReadFile(filepath.Join(base, replay.ArtifactDOM))
	if err != nil || !strings.Contains(string(dom), "Counter") {
		t.Fatalf("dom.html: %v %q", err, dom)
	}

	raw, err := os.ReadFile(filepath.Join(base, replay.ArtifactSession))
	if err != nil {
		t.Fatalf("no session artifact: %v", err)
	}
	sess, err := replay.DecodeJSON(raw)
	if err != nil {
		t.Fatalf("session artifact does not decode: %v", err)
	}
	again := replay.Run(t, buildCounterApp(2), sess)
	if again.Divergence != nil || again.Error != nil {
		t.Fatalf("the artifact session does not reproduce the run: divergence=%+v err=%v", again.Divergence, again.Error)
	}
	if !strings.Contains(string(failure), again.FinalDOMHash) {
		t.Errorf("reproduced final hash %s is not the recorded failure hash", again.FinalDOMHash)
	}
}

// TestWriteFailureArtifactsRedactsSecrets checks that sensitive step values and
// personal data in the DOM never reach an artifact in clear text.
func TestWriteFailureArtifactsRedactsSecrets(t *testing.T) {
	sess := replay.Session{InitialURL: "/counter", Steps: []replay.Step{
		{Seq: 1, Kind: replay.EventInput, Selector: "testid:password", Value: "hunter2-secret"},
	}}
	res := replay.ReplayResult{
		Trace:     []replay.StepTrace{{Seq: 1, Kind: replay.EventInput, Selector: "testid:password", DOMHash: "fnv1a64:0000000000000001"}},
		FinalHTML: `<p>ada@example.com</p>`,
	}
	dir, err := replay.WriteFailureArtifacts("TestRedact", sess, res, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{replay.ArtifactDOM, replay.ArtifactSession, replay.ArtifactFailure} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), "hunter2-secret") || strings.Contains(string(raw), "ada@example.com") {
			t.Errorf("%s holds a secret in clear text", name)
		}
	}
}
