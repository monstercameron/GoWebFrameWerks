package agentbridge_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// devInfo is the part of .fw/dev.json the test reads.
type devInfo struct {
	Addr     string `json:"addr"`
	MCPURL   string `json:"mcpUrl"`
	MCPToken string `json:"mcpToken"`
	PID      int    `json:"pid"`
}

// devFixture is the fixture app served by a real `fw dev` process.
type devFixture struct {
	fw     string
	appDir string
	// tmp is the dev server's temp directory, so its browser profiles are
	// ones this test can count.
	tmp  string
	info devInfo
}

// lockedBuffer collects a child process's output.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// eventually polls check until it returns true or the timeout passes.
func eventually(t *testing.T, timeout time.Duration, what string, check func() bool) {
	t.Helper()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(timeout)
	for !check() {
		select {
		case <-deadline:
			t.Fatalf("timed out after %v waiting for %s", timeout, what)
		case <-tick.C:
		}
	}
}

// shortTempDir is a temp directory with a short path, because browser profiles
// nest deeply, removed with retries because Windows releases files late.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "fwab")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var err error
		eventually(t, 20*time.Second, "removing "+dir, func() bool { err = os.RemoveAll(dir); return err == nil })
	})
	return dir
}

func run(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
}

// writeFixtureApp scaffolds an app with `fw new`, points it at this checkout and
// replaces its sources with the fixture's.
func writeFixtureApp(t *testing.T, fw, work string) string {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	run(t, work, fw, "new", "app")
	appDir := filepath.Join(work, "app")
	for from, to := range map[string]string{
		"ui/app.go":         "ui/app.go",
		"ui/nested.go":      "ui/nested.go",
		"ui/input.go":       "ui/input.go",
		"ui/steps.go":       "ui/steps.go",
		"ui/back_native.go": "ui/back_native.go",
		"ui/back_wasm.go":   "ui/back_wasm.go",
		"shared/rpc.go":     "shared/rpc.go",
		"server/main.go":    "cmd/server/main.go",
	} {
		raw, err := os.ReadFile(filepath.Join("testdata", "app", filepath.FromSlash(from)))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(appDir, filepath.FromSlash(to)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run(t, appDir, "go", "mod", "edit", "-replace=github.com/monstercameron/GoWebFrameWerks="+repo)
	run(t, appDir, "go", "mod", "tidy")

	cfgPath := filepath.Join(appDir, "fw.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	dev, _ := cfg["dev"].(map[string]any)
	if dev == nil {
		dev = map[string]any{}
		cfg["dev"] = dev
	}
	dev["addr"] = "127.0.0.1:0"
	if raw, err = json.MarshalIndent(cfg, "", "  "); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return appDir
}

// startDevFixture builds fw, writes the fixture app, starts `fw dev` on it and
// waits for the first build. The process is stopped on cleanup.
func startDevFixture(t *testing.T, browser string) *devFixture {
	t.Helper()
	return startDevFixtureWith(t, browser, writeFixtureApp)
}

// startDevFixtureWith is startDevFixture for a fixture app that write creates
// in the work directory and returns the path of.
func startDevFixtureWith(t *testing.T, browser string, write func(t *testing.T, fw, work string) string) *devFixture {
	t.Helper()
	work := shortTempDir(t)
	f := &devFixture{fw: filepath.Join(work, "fw"), tmp: shortTempDir(t)}
	if runtime.GOOS == "windows" {
		f.fw += ".exe"
	}
	run(t, filepath.Join("..", ".."), "go", "build", "-o", f.fw, ".")
	f.appDir = write(t, f.fw, work)

	logs := &lockedBuffer{}
	cmd := exec.Command(f.fw, "dev")
	cmd.Dir = f.appDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "FW_CHROME="+browser, "TMP="+f.tmp, "TEMP="+f.tmp, "TMPDIR="+f.tmp)
	cmd.Stdout, cmd.Stderr = logs, logs
	cmd.WaitDelay = 10 * time.Second
	newProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fw dev: %v", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		graceful := false
		if interrupt(cmd) == nil {
			select {
			case <-exited:
				graceful = true
			case <-time.After(30 * time.Second):
			}
		}
		if !graceful {
			killTree(cmd)
			<-exited
			// A console event cannot be delivered from every Windows harness;
			// elsewhere the dev server must stop by itself.
			if runtime.GOOS != "windows" {
				t.Errorf("fw dev did not stop within 30s of SIGTERM")
			}
		}
		if t.Failed() {
			t.Logf("fw dev output:\n%s", logs.String())
		}
	})

	eventually(t, 60*time.Second, ".fw/dev.json", func() bool {
		raw, err := os.ReadFile(filepath.Join(f.appDir, ".fw", "dev.json"))
		return err == nil && json.Unmarshal(raw, &f.info) == nil && f.info.MCPToken != ""
	})
	if f.info.PID != cmd.Process.Pid {
		t.Fatalf("got dev.json pid %d, want the fw dev process %d", f.info.PID, cmd.Process.Pid)
	}

	if f.info.MCPURL == "" {
		f.info.MCPURL = "http://" + f.info.Addr + "/_fw/mcp"
	}
	probe := &httpClient{info: f.info}
	eventually(t, 5*time.Minute, "the first build", func() bool {
		raw := probe.rpc(t, "resources/read", map[string]any{"uri": "fw://status"})
		var res struct {
			Contents []struct {
				Text string `json:"text"`
			} `json:"contents"`
		}
		if json.Unmarshal(raw.Result, &res) != nil || len(res.Contents) == 0 {
			return false
		}
		var st struct {
			BuildStatus string `json:"buildStatus"`
		}
		if json.Unmarshal([]byte(res.Contents[0].Text), &st) != nil {
			return false
		}
		if st.BuildStatus == "error" {
			t.Fatalf("the fixture app did not build: %s\n%s", res.Contents[0].Text, logs.String())
		}
		return st.BuildStatus == "ready"
	})
	return f
}

// rpcReply is one JSON-RPC response.
type rpcReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// client is one MCP transport.
type client interface {
	name() string
	rpc(t *testing.T, method string, params any) rpcReply
}

// httpClient speaks to the dev server's /_fw/mcp.
type httpClient struct {
	info devInfo
	id   int
}

func (c *httpClient) name() string { return "http" }

func (c *httpClient) rpc(t *testing.T, method string, params any) rpcReply {
	t.Helper()
	c.id++
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, c.info.MCPURL, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.info.MCPToken)
	resp, err := (&http.Client{Timeout: 3 * time.Minute}).Do(req)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	var out rpcReply
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: decode %q: %v", method, raw, err)
	}
	return out
}

// stdioClient runs `fw mcp` and speaks newline-delimited JSON-RPC to it, the way
// most agents connect.
type stdioClient struct {
	in    io.WriteCloser
	lines chan []byte
	logs  *lockedBuffer
	id    int
}

func startStdioClient(t *testing.T, f *devFixture) *stdioClient {
	t.Helper()
	cmd := exec.Command(f.fw, "mcp")
	cmd.Dir = f.appDir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	c := &stdioClient{lines: make(chan []byte, 16), logs: &lockedBuffer{}}
	cmd.Stderr = c.logs
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	c.in = in
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fw mcp: %v", err)
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		defer close(c.lines)
		scan := bufio.NewScanner(out)
		scan.Buffer(make([]byte, 0, 64<<10), 64<<20)
		for scan.Scan() {
			c.lines <- bytes.Clone(scan.Bytes())
		}
	}()
	t.Cleanup(func() {
		_ = in.Close()
		timer := time.AfterFunc(20*time.Second, func() {
			t.Errorf("fw mcp did not exit within 20s of its input closing")
			_ = cmd.Process.Kill()
		})
		defer timer.Stop()
		for range c.lines {
		}
		<-read
		if err := cmd.Wait(); err != nil {
			t.Errorf("fw mcp: %v\n%s", err, c.logs.String())
		}
	})
	if r := c.rpc(t, "initialize", map[string]any{"protocolVersion": "2024-11-05"}); r.Error != nil {
		t.Fatalf("initialize: %v", r.Error)
	}
	return c
}

func (c *stdioClient) name() string { return "stdio" }

func (c *stdioClient) rpc(t *testing.T, method string, params any) rpcReply {
	t.Helper()
	c.id++
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.in.Write(append(body, '\n')); err != nil {
		t.Fatalf("%s: write to fw mcp: %v\n%s", method, err, c.logs.String())
	}
	deadline := time.After(3 * time.Minute)
	for {
		select {
		case line, ok := <-c.lines:
			if !ok {
				t.Fatalf("%s: fw mcp closed its output\n%s", method, c.logs.String())
			}
			var out rpcReply
			if err := json.Unmarshal(line, &out); err != nil {
				t.Fatalf("%s: decode %q: %v", method, line, err)
			}
			if len(out.ID) == 0 {
				continue // a notification
			}
			return out
		case <-deadline:
			t.Fatalf("%s: no reply from fw mcp\n%s", method, c.logs.String())
		}
	}
}
