//go:build !js || !wasm

package grpcws

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// previousReleaseTag is the last published release before this tree. The test
// builds the previous server and Wasm client from this tag at test time, so no
// binaries are committed.
const previousReleaseTag = "v1.19.0"

// TestWasmClientPreviousReleaseCompatibility runs the grpc-ws.v1 messaging,
// cancellation and drain scenarios between the current server and a Wasm client
// from the previous release, and between the previous server and the current
// Wasm client. The Wasm clients run under Node.js, whose WebSocket global is the
// one the grpcws Wasm client uses. Set FW_REQUIRE_RELEASE_COMPAT=1 to fail
// instead of skipping when the tag, git, Node.js or the Go root is missing.
func TestWasmClientPreviousReleaseCompatibility(t *testing.T) {
	required := os.Getenv("FW_REQUIRE_RELEASE_COMPAT") == "1"
	missing := func(format string, args ...any) {
		t.Helper()
		msg := fmt.Sprintf(format, args...)
		if required {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
	pkgDir := sourceDir(t)
	root := filepath.Clean(filepath.Join(pkgDir, "..", ".."))
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		missing("node is not on PATH; the Wasm compatibility test needs Node.js")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		missing("go is not on PATH")
	}
	if err := exec.Command("git", "-C", root, "rev-parse", "--verify", "-q", previousReleaseTag+"^{commit}").Run(); err != nil {
		missing("release tag %s is absent from the local git objects; run git fetch --tags", previousReleaseTag)
	}
	goroot, err := exec.Command(goBin, "env", "GOROOT").Output()
	if err != nil {
		missing("go env GOROOT failed: %v", err)
	}
	wasmExec := filepath.Join(strings.TrimSpace(string(goroot)), "lib", "wasm", "wasm_exec.js")
	if _, err := os.Stat(wasmExec); err != nil {
		missing("wasm_exec.js not found at %s: %v", wasmExec, err)
	}

	previousTree := t.TempDir()
	if err := extractGitTree(root, previousReleaseTag, previousTree); err != nil {
		t.Fatalf("extract %s: %v", previousReleaseTag, err)
	}
	trees := map[string]string{"current": root, "previous": previousTree}
	servers := map[string]string{}
	clients := map[string]string{}
	for name, tree := range trees {
		servers[name] = buildFixture(t, goBin, pkgDir, tree, "server")
		clients[name] = buildFixture(t, goBin, pkgDir, tree, "client")
	}
	harness := filepath.Join(pkgDir, "testdata", "wasmcompat", "run.mjs")

	for _, c := range []struct{ name, server, client string }{
		{"current-server-previous-client", "current", "previous"},
		{"previous-server-current-client", "previous", "current"},
		{"current-server-current-client", "current", "current"},
	} {
		t.Run(c.name, func(t *testing.T) {
			runWasmCompatCombo(t, nodeBin, harness, wasmExec, servers[c.server], clients[c.client])
		})
	}
}

// buildFixture compiles one fixture (server or Wasm client) in a temporary
// module whose grpcws dependency is replaced by tree.
func buildFixture(t *testing.T, goBin, pkgDir, tree, kind string) string {
	t.Helper()
	dir := t.TempDir()
	mod := "module compatfixture\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\nreplace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(tree) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(pkgDir, "testdata", "wasmcompat", kind, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, kind+".bin")
	if kind == "client" {
		out = filepath.Join(dir, "client.wasm")
	}
	cmd := exec.Command(goBin, "build", "-o", out, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if kind == "client" {
		cmd.Env = append(cmd.Env, "GOOS=js", "GOARCH=wasm")
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s from %s: %v\n%s", kind, tree, err, output)
	}
	return out
}

func runWasmCompatCombo(t *testing.T, nodeBin, harness, wasmExec, serverBin, clientWasm string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	server := exec.CommandContext(ctx, serverBin)
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	server.Stderr = testWriter{t}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Stop only the fixture process this test started.
		_ = server.Process.Kill()
		_ = server.Wait()
	})
	readyLine := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		readyLine <- strings.TrimSpace(line)
	}()
	var ready string
	select {
	case ready = <-readyLine:
	case <-ctx.Done():
		t.Fatal("fixture server did not print READY")
	}
	if !strings.HasPrefix(ready, "READY ws://") {
		t.Fatalf("fixture server output = %q", ready)
	}
	wsURL := strings.TrimPrefix(ready, "READY ")
	base := "http://" + strings.TrimSuffix(strings.TrimPrefix(wsURL, "ws://"), "/_fw/grpc-ws")

	node := exec.CommandContext(ctx, nodeBin, harness, wasmExec, clientWasm, wsURL)
	node.Stderr = testWriter{t}
	type nodeResult struct {
		out []byte
		err error
	}
	done := make(chan nodeResult, 1)
	go func() {
		out, err := node.Output()
		done <- nodeResult{out, err}
	}()

	// The Wasm client drives the cancel and the held call. These control calls
	// wait for each of those steps on the server side, in order.
	for _, step := range []string{"/ctl/canceled", "/ctl/hold-ready"} {
		status := ctlGet(t, ctx, base+step)
		if status != http.StatusOK {
			t.Fatalf("%s returned %d", step, status)
		}
	}
	drain := ctlDrain(t, ctx, base+"/ctl/drain")

	res := <-done
	if res.err != nil {
		t.Fatalf("node Wasm host: %v", res.err)
	}
	var got struct {
		Echo              string   `json:"echo"`
		TicksFirst        string   `json:"ticksFirst"`
		CancelRecvError   string   `json:"cancelRecvError"`
		HoldFirst         string   `json:"holdFirst"`
		HoldDone          string   `json:"holdDone"`
		HoldEnd           string   `json:"holdEnd"`
		RefusedAfterDrain bool     `json:"refusedAfterDrain"`
		Failures          []string `json:"failures"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(res.out), &got); err != nil {
		t.Fatalf("decode Wasm result %q: %v", res.out, err)
	}
	t.Logf("Wasm client result: %s", bytes.TrimSpace(res.out))
	t.Logf("server drain reply: %+v", drain)
	if len(got.Failures) != 0 {
		t.Fatalf("Wasm client failures: %v", got.Failures)
	}
	checks := []struct {
		name string
		ok   bool
		got  any
	}{
		{"messaging echo", got.Echo == "echo:hello", got.Echo},
		{"cancel: first message before cancel", got.TicksFirst == "ready", got.TicksFirst},
		{"cancel: Recv fails after cancel", got.CancelRecvError != "", got.CancelRecvError},
		{"drain: in-flight call first message", got.HoldFirst == "ready", got.HoldFirst},
		{"drain: in-flight call completes", got.HoldDone == "done", got.HoldDone},
		{"drain: in-flight call ends with EOF", got.HoldEnd == "EOF", got.HoldEnd},
		{"drain: new connection refused after drain", got.RefusedAfterDrain, got.RefusedAfterDrain},
		{"drain: refused during drain (server side)", drain.RefusedDuringDrain, drain.RefusedDuringDrain},
		{"drain: Drain returned nil", drain.DrainError == "", drain.DrainError},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s: got %v", c.name, c.got)
		}
	}
}

type drainReply struct {
	RefusedDuringDrain bool   `json:"refusedDuringDrain"`
	DrainError         string `json:"drainError"`
}

func ctlGet(t *testing.T, ctx context.Context, url string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func ctlDrain(t *testing.T, ctx context.Context, url string) drainReply {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST %s returned %d", url, resp.StatusCode)
	}
	var out drainReply
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// extractGitTree writes the tree of rev from the repository at root into dest.
func extractGitTree(root, rev, dest string) error {
	archive, err := exec.Command("git", "-C", root, "archive", "--format=tar", rev).Output()
	if err != nil {
		return err
	}
	tr := tar.NewReader(bytes.NewReader(archive))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dest, filepath.FromSlash(hdr.Name))
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(filepath.Separator)) {
			return fmt.Errorf("archive entry escapes destination: %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				return err
			}
			if err := os.WriteFile(target, data, 0o644); err != nil {
				return err
			}
		}
	}
}

func sourceDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test source directory")
	}
	return filepath.Dir(file)
}

// testWriter forwards child process output to the test log.
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Logf("%s", bytes.TrimRight(p, "\n"))
	return len(p), nil
}
