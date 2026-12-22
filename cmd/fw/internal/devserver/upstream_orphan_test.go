package devserver

import (
	"bufio"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/proctree"
)

// devParentEnv turns this test binary into a stand-in for fw dev that runs the
// app server of the project it names.
const devParentEnv = "FW_TEST_DEV_PARENT"

// orphanServer is an app server that starts a process of its own, as one with a
// worker does, and records both PIDs. Both end by themselves after a few
// minutes, so a failed test cannot leave them behind for good.
const orphanServer = `package main

import (
	"net"
	"os"
	"os/exec"
	"strconv"
	"time"
)

func main() {
	if os.Getenv("ORPHAN_WORKER") != "" {
		<-time.After(3 * time.Minute)
		return
	}
	worker := exec.Command(os.Args[0])
	worker.Env = append(os.Environ(), "ORPHAN_WORKER=1")
	if err := worker.Start(); err != nil {
		os.Exit(1)
	}
	pids := strconv.Itoa(os.Getpid()) + " " + strconv.Itoa(worker.Process.Pid)
	if err := os.WriteFile("pids", []byte(pids), 0o600); err != nil {
		os.Exit(1)
	}
	ln, err := net.Listen("tcp", os.Getenv("ADDR"))
	if err != nil {
		os.Exit(1)
	}
	go func() {
		<-time.After(3 * time.Minute)
		os.Exit(0)
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		conn.Close()
	}
}
`

// orphanProject writes a project whose app server is orphanServer.
func orphanProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":         "module orphanapp\n\ngo 1.25.0\n",
		"server/main.go": orphanServer,
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	return dir
}

// startUpstream runs the app server through the code fw dev uses. A first start
// of a new binary can be slower than the ready timeout while it is scanned.
func startUpstream(ctx context.Context, u *upstreamManager) (err error) {
	for range 3 {
		if err = u.StartOrRestart(ctx); err == nil {
			return nil
		}
	}
	return err
}

// serverProcesses reads the PIDs the running app server and its worker recorded
// and makes sure neither outlives the test.
func serverProcesses(t *testing.T, dir string) (server, worker int) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "pids"))
	if err != nil {
		t.Fatalf("read the server's PIDs: %v", err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		t.Fatalf("got PIDs %q, want the server and its worker", raw)
	}
	var pids [2]int
	for i, f := range fields {
		if pids[i], err = strconv.Atoi(f); err != nil {
			t.Fatalf("PID %q: %v", f, err)
		}
		if !proctree.Running(pids[i]) {
			t.Fatalf("got process %d stopped, want it running", pids[i])
		}
		t.Cleanup(func() {
			if proctree.Running(pids[i]) {
				if p, err := os.FindProcess(pids[i]); err == nil {
					_ = p.Kill()
				}
			}
		})
	}
	return pids[0], pids[1]
}

// waitNotRunning fails the test when pid is still running after ten seconds.
func waitNotRunning(t *testing.T, what string, pid int) {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for proctree.Running(pid) {
		select {
		case <-deadline:
			t.Errorf("%s (process %d) is still running", what, pid)
			return
		case <-tick.C:
		}
	}
}

// TestHelperDevParent is not a test: it is the fw dev stand-in of
// TestAppServerDiesWithFwDev.
func TestHelperDevParent(t *testing.T) {
	dir := os.Getenv(devParentEnv)
	if dir == "" {
		t.Skip("only runs as a helper process")
	}
	u := newUpstreamManager(dir, "./server")
	if err := startUpstream(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("ready " + u.TargetURL() + "\n")
	<-time.After(3 * time.Minute)
	u.Stop()
}

// A fw dev that is killed outright runs none of its shutdown code, and must not
// leave its app server holding the port and the project.
func TestAppServerDiesWithFwDev(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("no job object or parent-death signal: an app server outlives a killed fw dev here")
	}
	dir := orphanProject(t)
	parent := exec.Command(os.Args[0], "-test.run=^TestHelperDevParent$")
	parent.Env = append(os.Environ(), devParentEnv+"="+dir)
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := parent.Start(); err != nil {
		t.Fatalf("start the fw dev stand-in: %v", err)
	}
	t.Cleanup(func() {
		_ = parent.Process.Kill()
		_ = parent.Wait()
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	url, ok := strings.CutPrefix(strings.TrimSpace(line), "ready http://")
	if !ok {
		t.Fatalf("got %q (%v) from the fw dev stand-in, want its server address", line, err)
	}
	server, worker := serverProcesses(t, dir)

	if err := parent.Process.Kill(); err != nil {
		t.Fatalf("kill the fw dev stand-in: %v", err)
	}
	waitNotRunning(t, "the app server", server)
	if runtime.GOOS == "windows" {
		// Linux sends the parent-death signal to the direct child only.
		waitNotRunning(t, "the app server's worker", worker)
	}
	waitPortClosed(t, url)
}

// waitPortClosed fails the test when addr still accepts connections after ten
// seconds. A killed process can count as stopped while its last threads exit,
// so the kernel may close its listener a moment later.
func waitPortClosed(t *testing.T, addr string) {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return
		}
		_ = conn.Close()
		select {
		case <-deadline:
			t.Errorf("the app server still accepts connections on %s", addr)
			return
		case <-tick.C:
		}
	}
}

// A restart and a shutdown stop the app server together with what it started.
func TestUpstreamStopsTheServerTree(t *testing.T) {
	dir := orphanProject(t)
	u := newUpstreamManager(dir, "./server")
	t.Cleanup(u.Stop)
	if err := startUpstream(t.Context(), u); err != nil {
		t.Fatalf("start: %v", err)
	}
	server, worker := serverProcesses(t, dir)

	if err := startUpstream(t.Context(), u); err != nil {
		t.Fatalf("restart: %v", err)
	}
	waitNotRunning(t, "the replaced server", server)
	waitNotRunning(t, "the replaced server's worker", worker)
	server, worker = serverProcesses(t, dir)

	u.Stop()
	waitNotRunning(t, "the server", server)
	waitNotRunning(t, "the server's worker", worker)
	binaries, err := filepath.Glob(filepath.Join(dir, ".fw", "dev-server-*"))
	if err != nil || len(binaries) != 0 {
		t.Errorf("got server binaries %v (%v) after Stop, want none", binaries, err)
	}
}
