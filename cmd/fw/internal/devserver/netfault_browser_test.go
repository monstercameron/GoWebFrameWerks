package devserver

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// recordString encodes v as the fixture's packed procedure does on the wire
// (rpc.WireWriter.WriteString: an unsigned varint length, then the bytes). It is
// written out here because the fw module does not depend on the framework module.
func recordString(v string) []byte {
	return append(binary.AppendUvarint(nil, uint64(len(v))), v...)
}

const netFaultHTML = `<!doctype html>
<html><head><meta charset="utf-8"><title>net fault fixture</title></head>
<body><script src="/_fw/dev/client.js"></script><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`

// buildNetFaultApp compiles testdata/netfault_app against this checkout of the
// framework and returns the Wasm and the toolchain's wasm_exec.js.
func buildNetFaultApp(t *testing.T) (wasm, wasmExec []byte) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found: cannot build the Wasm fixture")
	}
	_, wasmExec = buildGoFixture(t)
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join("testdata", "netfault_app", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mod := "module netfaultapp\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\n" +
		"replace github.com/monstercameron/GoWebFrameWerks => " + strconv.Quote(filepath.ToSlash(repo)) + "\n"
	for name, data := range map[string][]byte{"go.mod": []byte(mod), "main.go": src} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(goBin, "build", "-o", filepath.Join(dir, "main.wasm"), ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the fixture app: %v\n%s", err, out)
	}
	if wasm, err = os.ReadFile(filepath.Join(dir, "main.wasm")); err != nil {
		t.Fatal(err)
	}
	return wasm, wasmExec
}

// netFaultServer is the application behind the dev server: the procedures the
// fixture calls, a resumable stream and two WebSocket endpoints.
type netFaultServer struct {
	srv *httptest.Server
	mu  sync.Mutex
	// calls counts the requests that reached each procedure.
	calls map[string]int
}

func (s *netFaultServer) reached(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[name]
}

// count records one request for name and returns how many have arrived.
func (s *netFaultServer) count(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[name]++
	return s.calls[name]
}

func newNetFaultServer(t *testing.T, wasm, wasmExec []byte) *netFaultServer {
	t.Helper()
	s := &netFaultServer{calls: map[string]int{}}
	mux := http.NewServeMux()
	static := func(path, contentType string, body []byte) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write(body)
		})
	}
	static("/{$}", "text/html; charset=utf-8", []byte(netFaultHTML))
	static("/wasm_exec.js", "text/javascript", wasmExec)
	static("/boot.js", "text/javascript", []byte(`const go = new Go();
WebAssembly.instantiateStreaming(fetch("/main.wasm"), go.importObject).then((r) => go.run(r.instance));`))
	static("/main.wasm", "application/wasm", wasm)
	for _, name := range []string{"flaky", "save", "ping", "slow"} {
		mux.HandleFunc("/_fw/rpc/"+name, func(w http.ResponseWriter, _ *http.Request) {
			s.count(name)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"message":"from the server"}`)
		})
	}
	// cached answers with a new version each time, so a refresh is visible.
	mux.HandleFunc("/_fw/rpc/cached", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"message":"v`+strconv.Itoa(s.count("cached"))+`"}`)
	})
	mux.HandleFunc("/_fw/rpc/ticks", func(w http.ResponseWriter, r *http.Request) {
		s.count("ticks")
		var in struct {
			From int `json:"from"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 1; i <= 3; i++ {
			_, _ = io.WriteString(w, "data: {\"value\":"+strconv.Itoa(in.From+i)+"}\n\n")
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/grpc", func(w http.ResponseWriter, r *http.Request) {
		serveWebSocket(w, r, "grpc-ws.v1", grpcEcho)
	})
	mux.HandleFunc("/realtime", func(w http.ResponseWriter, r *http.Request) {
		serveWebSocket(w, r, "", func(opcode byte, payload []byte, send func(byte, []byte)) {
			send(opcode, payload)
		})
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		s.srv.CloseClientConnections()
		s.srv.Close()
	})
	return s
}

// grpcEcho answers a unary grpc-ws.v1 call: the DATA frame is echoed back and
// the half close is answered with OK trailers.
func grpcEcho(_ byte, payload []byte, send func(byte, []byte)) {
	if len(payload) < 10 {
		return
	}
	switch payload[4] {
	case 2: // data
		send(2, payload)
	case 3: // half close: answer with trailers, status 0 and an empty message
		out := make([]byte, 10+6)
		copy(out, payload[:4])
		out[4] = 4
		binary.BigEndian.PutUint32(out[6:], 6)
		send(2, out)
	}
}

// serveWebSocket is the smallest server side of RFC 6455 the fixture needs:
// unfragmented messages in both directions and a close reply.
func serveWebSocket(w http.ResponseWriter, r *http.Request, protocol string, on func(byte, []byte, func(byte, []byte))) {
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	conn, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	head := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n"
	if protocol != "" {
		head += "Sec-WebSocket-Protocol: " + protocol + "\r\n"
	}
	if _, err := io.WriteString(conn, head+"\r\n"); err != nil {
		return
	}
	send := func(opcode byte, p []byte) { writeServerFrame(conn, opcode, p) }
	for {
		opcode, payload, err := readClientFrame(rw.Reader)
		if err != nil {
			return
		}
		switch opcode {
		case 8:
			send(8, payload)
			return
		case 1, 2:
			on(opcode, payload, send)
		}
	}
}

func readClientFrame(r *bufio.Reader) (byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := int(head[1] & 0x7f)
	if n >= 126 {
		ext := make([]byte, 2)
		if n == 127 {
			ext = make([]byte, 8)
		}
		if _, err := io.ReadFull(r, ext); err != nil {
			return 0, nil, err
		}
		n = 0
		for _, b := range ext {
			n = n<<8 | int(b)
		}
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return 0, nil, err
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return head[0] & 0x0f, payload, nil
}

func writeServerFrame(conn net.Conn, opcode byte, p []byte) {
	head := []byte{0x80 | opcode, byte(len(p))}
	if len(p) >= 126 {
		head = []byte{0x80 | opcode, 126, byte(len(p) >> 8), byte(len(p))}
	}
	_, _ = conn.Write(append(head, p...))
}

// faultFixture drives the fixture app in one managed browser, only through MCP tools.
type faultFixture struct {
	ss      *startedServer
	app     *netFaultServer
	leaseID string
	sid     string
	// since is the console cursor of the current step.
	since float64
}

func (f *faultFixture) tool(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	call := map[string]any{"leaseId": f.leaseID, "sessionId": f.sid}
	for k, v := range args {
		call[k] = v
	}
	return dataOf(t, f.ss.tool(t, name, call))
}

func (f *faultFixture) click(t *testing.T, id string) {
	t.Helper()
	res := f.tool(t, "fw_drive", map[string]any{"actions": []map[string]any{{"type": "click", "selector": "#" + id}}})
	if res["passed"] != true {
		t.Fatalf("click #%s: %v", id, res)
	}
}

// mark moves the console cursor past everything logged so far.
func (f *faultFixture) mark(t *testing.T) {
	t.Helper()
	f.since, _ = f.tool(t, "fw_console", map[string]any{"limit": 1})["lastSeq"].(float64)
}

// wait blocks until the app logs a line containing text after the cursor.
func (f *faultFixture) wait(t *testing.T, text string) string {
	t.Helper()
	env := f.ss.tool(t, "fw_wait_for", map[string]any{"sessionId": f.sid, "condition": "consoleMatch", "contains": "APP " + text, "since": f.since, "timeoutMs": 20000})
	if env["ok"] != true {
		t.Fatalf("wait for %q: %v; app lines since the cursor: %v", text, env["code"], f.lines(t, ""))
	}
	data, _ := env["data"].(map[string]any)
	entry, _ := data["entry"].(map[string]any)
	line, _ := entry["text"].(string)
	return line
}

// waitUntil polls cond until it holds, failing the test after 20 seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		case <-tick.C:
		}
	}
}

// lines returns the app's log lines after the cursor that contain text.
func (f *faultFixture) lines(t *testing.T, text string) []string {
	t.Helper()
	var out []string
	res := f.ss.tool(t, "fw_console", map[string]any{"sessionId": f.sid, "since": f.since})
	for _, e := range entriesOf(t, res) {
		if s, _ := e["text"].(string); strings.HasPrefix(s, "APP ") && strings.Contains(s, text) {
			out = append(out, strings.TrimPrefix(s, "APP "))
		}
	}
	return out
}

func (f *faultFixture) network(t *testing.T, args map[string]any) []map[string]any {
	t.Helper()
	call := map[string]any{"sessionId": f.sid}
	for k, v := range args {
		call[k] = v
	}
	return entriesOf(t, f.ss.tool(t, "fw_network", call))
}

func (f *faultFixture) open(t *testing.T) {
	t.Helper()
	open := dataOf(t, f.ss.tool(t, "fw_browser_open", map[string]any{"leaseId": f.leaseID, "url": "/"}))
	f.sid, _ = open["sessionId"].(string)
	f.since = 0
	f.wait(t, "ready")
}

func hits(state map[string]any, rule int) float64 {
	rules, _ := state["rules"].([]any)
	if rule >= len(rules) {
		return -1
	}
	r, _ := rules[rule].(map[string]any)
	n, _ := r["hits"].(float64)
	return n
}

// TestNetFaultManagedBrowser drives each rpc error path of the framework in a
// real browser with fw_net_fault and fw_offline, lists gRPC-WS and realtime
// frames with fw_network, and checks no fault outlives its session.
func TestNetFaultManagedBrowser(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	wasm, wasmExec := buildNetFaultApp(t)
	fx := newNetFaultServer(t, wasm, wasmExec)
	ss := startFixtureDevServer(t, fx.srv.URL)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "netfault-test", "reason": "test", "ttlSec": 300}))
	f := &faultFixture{ss: ss, app: fx}
	f.leaseID, _ = lease["leaseId"].(string)
	f.open(t)
	t.Cleanup(func() {
		ss.tool(t, "fw_browser_close", map[string]any{"leaseId": f.leaseID, "sessionId": f.sid})
	})

	t.Run("retry after two failures", func(t *testing.T) {
		f.mark(t)
		f.tool(t, "fw_net_fault", map[string]any{"rules": []map[string]any{{"rpc": "flaky", "status": 503, "times": 2}}})
		f.click(t, "flaky")
		f.wait(t, "flaky ok from the server")
		state := f.tool(t, "fw_net_fault", nil)
		if got := hits(state, 0); got != 2 {
			t.Errorf("rule hits = %v, want 2", got)
		}
		if got := fx.reached("flaky"); got != 1 {
			t.Errorf("the server saw %d flaky requests, want 1", got)
		}
		var statuses []any
		for _, e := range f.network(t, map[string]any{"filter": "flaky"}) {
			statuses = append(statuses, e["status"])
		}
		if len(statuses) != 3 || statuses[0] != float64(503) || statuses[1] != float64(503) || statuses[2] != float64(200) {
			t.Errorf("fw_network flaky statuses = %v, want [503 503 200]", statuses)
		}
	})

	for _, tc := range []struct {
		name string
		rule map[string]any
		want string
	}{
		{"csrf 403", map[string]any{"rpc": "save", "status": 403}, "status=403 code=FW-RPC-CSRF"},
		{"size 413", map[string]any{"rpc": "save", "status": 413}, "status=413 code=FW-RPC-TOO-LARGE"},
		{"typed body", map[string]any{"url": "*/_fw/rpc/save", "status": 422, "body": map[string]any{"code": "APP-NAME", "message": "bad name", "fields": map[string]any{"name": "too long"}}}, "status=422 code=APP-NAME message=bad name field=too long"},
		{"network error", map[string]any{"rpc": "save", "abort": true}, "network"},
		{"delay then status", map[string]any{"rpc": "save", "delayMs": 50, "status": 500, "once": true}, "status=500 code=FW-RPC-INTERNAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.mark(t)
			before := fx.reached("save")
			f.tool(t, "fw_net_fault", map[string]any{"rules": []map[string]any{tc.rule}})
			f.click(t, "save")
			if line := f.wait(t, "save failed"); !strings.Contains(line, tc.want) {
				t.Errorf("app saw %q, want %q", line, tc.want)
			}
			if got := fx.reached("save"); got != before {
				t.Errorf("the faulted request reached the server")
			}
		})
	}

	t.Run("delay only reaches the server", func(t *testing.T) {
		f.mark(t)
		f.tool(t, "fw_net_fault", map[string]any{"rules": []map[string]any{{"rpc": "save", "delayMs": 100}}})
		f.click(t, "save")
		f.wait(t, "save ok from the server")
		entries := f.network(t, map[string]any{"filter": "save"})
		if d, _ := entries[len(entries)-1]["durationMs"].(float64); d < 90 {
			t.Errorf("duration = %vms, want at least the 100ms delay", d)
		}
	})

	t.Run("csrf 403 shows in the form", func(t *testing.T) {
		f.mark(t)
		before := fx.reached("save")
		f.tool(t, "fw_net_fault", map[string]any{"rules": []map[string]any{{"rpc": "save", "status": 403}}})
		f.click(t, "form")
		// The page text, not the log, must carry the typed error.
		env := f.ss.tool(t, "fw_wait_for", map[string]any{"sessionId": f.sid, "condition": "textPresent", "text": "FW-RPC-CSRF", "timeoutMs": 20000})
		if env["ok"] != true {
			t.Fatalf("wait for the CSRF error in the page: %v", env["code"])
		}
		if got := fx.reached("save"); got != before {
			t.Errorf("the faulted request reached the server")
		}
	})

	t.Run("offline and resume from cursor", func(t *testing.T) {
		f.tool(t, "fw_net_fault", map[string]any{"clear": true})
		f.mark(t)
		f.click(t, "stream")
		f.wait(t, "tick 3")
		if state := f.tool(t, "fw_offline", map[string]any{"offline": true}); state["offline"] != true {
			t.Errorf("state = %v, want offline", state)
		}
		f.wait(t, "offline onLine=false")
		f.click(t, "save")
		f.wait(t, "save failed network")
		f.tool(t, "fw_offline", map[string]any{"offline": false})
		f.wait(t, "online cursor=3")
		f.wait(t, "tick 6")
		var ticks []string
		for _, line := range f.lines(t, "tick ") {
			// Going offline may end the stream before the app's offline handler cancels it.
			if !strings.HasPrefix(line, "tick stream error") {
				ticks = append(ticks, line)
			}
		}
		got := strings.Join(ticks, ",")
		if want := "tick 1,tick 2,tick 3,tick 4,tick 5,tick 6"; got != want {
			t.Errorf("ticks = %q, want %q", got, want)
		}
	})

	t.Run("hang cancelled by owner disposal", func(t *testing.T) {
		f.mark(t)
		f.tool(t, "fw_net_fault", map[string]any{"rules": []map[string]any{{"rpc": "slow", "hang": true}}})
		f.click(t, "hang")
		f.wait(t, "slow started")
		f.click(t, "dispose")
		f.wait(t, "slow ended canceled=true")
		var failed bool
		for _, e := range f.network(t, map[string]any{"filter": "slow"}) {
			failed = failed || e["failed"] == true
		}
		if !failed || fx.reached("slow") != 0 {
			t.Errorf("got failed=%v server=%d, want a canceled request that never reached the server", failed, fx.reached("slow"))
		}
	})

	t.Run("websocket frames", func(t *testing.T) {
		f.tool(t, "fw_net_fault", map[string]any{"clear": true})
		f.mark(t)
		f.click(t, "grpc")
		f.wait(t, "grpc ok")
		f.click(t, "socket")
		f.wait(t, "socket message")

		socket := func(args map[string]any, path string) []map[string]any {
			t.Helper()
			e := findEntry(f.network(t, args), func(e map[string]any) bool { u, _ := e["url"].(string); return strings.HasSuffix(u, path) })
			if e == nil {
				t.Fatalf("fw_network has no socket %s", path)
			}
			raw, _ := e["frames"].([]any)
			var frames []map[string]any
			for _, r := range raw {
				m, _ := r.(map[string]any)
				frames = append(frames, m)
			}
			return frames
		}
		frames := socket(nil, "/grpc")
		for _, want := range []struct{ dir, kind string }{
			{"sent", "open"}, {"sent", "data"}, {"sent", "halfClose"}, {"received", "data"}, {"received", "trailers"},
		} {
			fr := findEntry(frames, func(m map[string]any) bool { return m["dir"] == want.dir && m["type"] == want.kind })
			if fr == nil {
				t.Errorf("no %s %s frame in %s", want.dir, want.kind, toolText(map[string]any{"frames": frames}))
				continue
			}
			if fr["method"] != "/chat.Echo/Say" || fr["streamId"] == nil || fr["size"] == nil || fr["payload"] != nil {
				t.Errorf("frame = %v, want method, stream ID and size and no payload", fr)
			}
		}
		for _, path := range []string{"/grpc", "/realtime"} {
			with := toolText(map[string]any{"f": socket(map[string]any{"includeBodies": true}, path)})
			if strings.Contains(with, "WSSECRET") || !strings.Contains(with, "[REDACTED]") || !strings.Contains(with, "hello") {
				t.Errorf("%s frames with payloads = %s, want the text and no secret", path, with)
			}
			if without := toolText(map[string]any{"f": socket(nil, path)}); strings.Contains(without, "hello") {
				t.Errorf("%s frames carry payloads without includeBodies: %s", path, without)
			}
		}
		last, _ := dataOf(t, ss.tool(t, "fw_network", map[string]any{"sessionId": f.sid}))["lastFrameSeq"].(float64)
		if newer := f.network(t, map[string]any{"sinceFrame": last, "filter": "/grpc"}); len(newer) == 1 && newer[0]["frames"] != nil {
			t.Errorf("sinceFrame returned old frames: %v", newer[0]["frames"])
		}
	})

	t.Run("close socket with a code", func(t *testing.T) {
		f.mark(t)
		state := f.tool(t, "fw_net_fault", map[string]any{"closeSockets": map[string]any{"url": "/realtime", "code": 4001}})
		if state["closedSockets"] != float64(1) {
			t.Errorf("closedSockets = %v, want 1", state["closedSockets"])
		}
		f.wait(t, "socket closed code=4001")
		env := ss.tool(t, "fw_net_fault", map[string]any{"leaseId": f.leaseID, "sessionId": f.sid, "closeSockets": map[string]any{"url": "/nothing"}})
		if !strings.Contains(toolText(env), "FW-NETFAULT-NO-SOCKET") {
			t.Errorf("result = %v, want FW-NETFAULT-NO-SOCKET", env)
		}
	})

	t.Run("bad rule", func(t *testing.T) {
		for _, rule := range []map[string]any{{"status": 500}, {"rpc": "save"}, {"rpc": "save", "staus": 500}} {
			env := ss.tool(t, "fw_net_fault", map[string]any{"leaseId": f.leaseID, "sessionId": f.sid, "rules": []map[string]any{rule}})
			if env["ok"] != false || !strings.Contains(toolText(env), "FW-NETFAULT-INVALID") {
				t.Errorf("rule %v = %v, want FW-NETFAULT-INVALID", rule, env)
			}
		}
	})

	t.Run("build retirement reloads once", func(t *testing.T) {
		f.mark(t)
		f.tool(t, "fw_net_fault", map[string]any{"rules": []map[string]any{{"rpc": "ping", "status": 426}}})
		f.click(t, "retire")
		f.wait(t, "ready")
		// A second reload would log ready again: give it time to show up.
		t.Logf("DEBUG realtime since=%v lines=%v", f.since, f.lines(t, ""))
		again := ss.tool(t, "fw_wait_for", map[string]any{"sessionId": f.sid, "condition": "consoleMatch", "contains": "APP never logged", "since": f.since, "timeoutMs": 1500})
		if again["code"] != "FW-TELEMETRY-WAIT-TIMEOUT" {
			t.Fatalf("wait = %v, want a timeout", again)
		}
		for _, e := range f.network(t, nil) {
			if e["pending"] == true {
				t.Logf("pending after the reload: %v %v", e["type"], e["url"])
			}
		}
		if got := f.lines(t, "ready"); len(got) != 1 {
			t.Errorf("the page loaded %d more times, want exactly one reload", len(got))
		}
		if got := hits(f.tool(t, "fw_net_fault", nil), 0); got != 2 {
			t.Errorf("rule hits = %v, want both 426 calls (and the rules kept across the reload)", got)
		}
	})

	t.Run("typed codec body", func(t *testing.T) {
		f.mark(t)
		body := recordString("from the codec")
		f.tool(t, "fw_net_fault", map[string]any{"rules": []map[string]any{{"rpc": "packed", "status": 200, "bodyBase64": base64.StdEncoding.EncodeToString(body)}}})
		f.click(t, "packed")
		f.wait(t, "packed ok from the codec")
	})

	t.Run("stale while revalidate with a held refresh", func(t *testing.T) {
		f.tool(t, "fw_net_fault", map[string]any{"clear": true})
		f.mark(t)
		f.click(t, "cached")
		f.wait(t, "cached ok v1")
		f.tool(t, "fw_net_fault", map[string]any{"rules": []map[string]any{{"rpc": "cached", "delayMs": 3000, "once": true}}})
		f.mark(t)
		f.click(t, "cached")
		// The stale value is answered while the refresh is still held.
		f.wait(t, "cached ok v1")
		if got := fx.reached("cached"); got != 1 {
			t.Errorf("the server saw %d requests while the refresh was held, want 1", got)
		}
		waitUntil(t, "the held refresh reaching the server", func() bool { return fx.reached("cached") == 2 })
		f.mark(t)
		f.click(t, "cached")
		f.wait(t, "cached ok v2")
	})

	t.Run("realtime reconnects after a close and waits out an offline period", func(t *testing.T) {
		f.tool(t, "fw_net_fault", map[string]any{"clear": true})
		f.mark(t)
		f.click(t, "live")
		f.wait(t, "live state Open")
		f.click(t, "livesend")
		f.wait(t, "live echo ping")
		f.mark(t)
		f.tool(t, "fw_net_fault", map[string]any{"closeSockets": map[string]any{"url": "/realtime", "code": 4001}})
		f.wait(t, "live state Reconnecting")
		f.wait(t, "live state Open")
		f.click(t, "livesend")
		f.wait(t, "live echo ping")

		// Offline, every reconnect attempt fails, so the client stays Reconnecting.
		f.mark(t)
		f.tool(t, "fw_offline", map[string]any{"offline": true})
		f.tool(t, "fw_net_fault", map[string]any{"closeSockets": map[string]any{"url": "/realtime", "code": 4002}})
		f.wait(t, "live state Reconnecting")
		again := ss.tool(t, "fw_wait_for", map[string]any{"sessionId": f.sid, "condition": "consoleMatch", "contains": "APP live state Open", "since": f.since, "timeoutMs": 1500})
		if again["code"] != "FW-TELEMETRY-WAIT-TIMEOUT" {
			t.Fatalf("wait = %v, want no reconnect while offline", again)
		}
		f.tool(t, "fw_offline", map[string]any{"offline": false})
		f.wait(t, "live state Open")
		f.click(t, "livesend")
		f.wait(t, "live echo ping")
	})

	t.Run("grpc call reconnects after its socket is closed by method", func(t *testing.T) {
		f.tool(t, "fw_net_fault", map[string]any{"clear": true})
		f.mark(t)
		f.click(t, "grpc")
		f.wait(t, "grpc ok")
		env := ss.tool(t, "fw_net_fault", map[string]any{"leaseId": f.leaseID, "sessionId": f.sid, "closeSockets": map[string]any{"method": "/nothing.Here/Call"}})
		if !strings.Contains(toolText(env), "FW-NETFAULT-NO-SOCKET") {
			t.Errorf("result = %v, want FW-NETFAULT-NO-SOCKET for a method no socket carried", env)
		}
		state := f.tool(t, "fw_net_fault", map[string]any{"closeSockets": map[string]any{"method": "/chat.Echo/Say", "code": 4003}})
		if state["closedSockets"] != float64(1) {
			t.Errorf("closedSockets = %v, want the one socket that carried /chat.Echo/Say", state["closedSockets"])
		}
		f.mark(t)
		f.click(t, "grpc")
		// A call that starts before the client has seen the close fails with it: calls
		// are not repeated. The next call must use a new connection.
		if line := f.wait(t, "grpc "); !strings.Contains(line, "grpc ok") {
			f.mark(t)
			f.click(t, "grpc")
			f.wait(t, "grpc ok")
		}
	})

	t.Run("no fault outlives its session", func(t *testing.T) {
		f.tool(t, "fw_net_fault", map[string]any{"rules": []map[string]any{{"url": "*", "abort": true}}})
		f.tool(t, "fw_offline", map[string]any{"offline": true})
		f.tool(t, "fw_browser_close", nil)
		f.open(t)
		state := f.tool(t, "fw_net_fault", nil)
		if rules, _ := state["rules"].([]any); len(rules) != 0 || state["offline"] != false {
			t.Errorf("state of a new session = %v, want no rules and online", state)
		}
		f.mark(t)
		f.click(t, "save")
		f.wait(t, "save ok from the server")
	})

	t.Run("manual tab", func(t *testing.T) {
		_, manual := openManualTab(t, ss)
		for name, args := range map[string]map[string]any{
			"fw_net_fault": {"rules": []map[string]any{{"url": "*", "abort": true}}},
			"fw_offline":   {"offline": true},
		} {
			args["leaseId"], args["sessionId"] = f.leaseID, manual
			env := ss.tool(t, name, args)
			if env["ok"] != false || !strings.Contains(toolText(env), "FW-BROWSER-NOT-MANAGED") {
				t.Errorf("%s = %v, want FW-BROWSER-NOT-MANAGED", name, env)
			}
		}
	})
}
