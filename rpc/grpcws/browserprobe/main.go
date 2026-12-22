//go:build !js || !wasm

// Command browserprobe runs the grpc-ws.v1 messaging, cancellation and drain
// fixtures in an installed Chrome, once over RFC 8441 Extended CONNECT and once
// over HTTP/1.1 Upgrade, through grpcws.UpstreamProxy. The browser-to-edge hop
// and the proxy-to-backend hop are recorded separately by the server handlers
// and, for the browser, by Chrome's NetLog. A lane passes only when its own
// hops carry the protocol it names.
//
// It needs Go 1.28 (for HTTP2Config.EnableConnectProtocol) and a Chromium binary
// named by FW_CHROME. It has no npm or other external dependencies.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

//go:embed page.html
var pageHTML string

const (
	echoMethod = "/probe.Service/Echo"
	slowMethod = "/probe.Service/Slow"
	lanePath   = "/_fw/grpc-ws"
)

// hop is one observed request on a hop of the path.
type hop struct {
	Hop      string `json:"hop"`
	Proto    string `json:"proto"`
	Method   string `json:"method"`
	Protocol string `json:"protocol,omitempty"`
	Upgrade  string `json:"upgrade,omitempty"`
	Path     string `json:"path"`
}

// laneReport is the JSON result of one lane.
type laneReport struct {
	Lane       string          `json:"lane"`
	Chrome     string          `json:"chrome"`
	Go         string          `json:"go"`
	Hops       []hop           `json:"hops"`
	Page       json.RawMessage `json:"page"`
	NetLogHits int             `json:"netLogExtendedConnectHeaders"`
	DrainErr   string          `json:"drainError,omitempty"`
	CancelSeen bool            `json:"backendCancelObserved"`
	Failures   []string        `json:"failures,omitempty"`
	Passed     bool            `json:"passed"`
}

type pageResult struct {
	Lane string `json:"lane"`
	Echo *struct {
		Subprotocol string   `json:"subprotocol"`
		Data        []string `json:"data"`
		Trailers    string   `json:"trailers"`
	} `json:"echo"`
	Cancel *struct {
		ResetSent bool `json:"resetSent"`
	} `json:"cancel"`
	Drain *struct {
		Data              []string `json:"data"`
		Trailers          string   `json:"trailers"`
		RefusedAfterDrain bool     `json:"refusedAfterDrain"`
	} `json:"drain"`
	Error string `json:"error"`
}

// recorder collects hops and backend events for one lane.
type recorder struct {
	mu   sync.Mutex
	hops []hop
}

func (r *recorder) add(h hop) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hops = append(r.hops, h)
}

func (r *recorder) snapshot() []hop {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hop(nil), r.hops...)
}

func main() {
	chrome := flag.String("chrome", os.Getenv("FW_CHROME"), "path to a Chromium binary (default $FW_CHROME)")
	flag.Parse()
	if *chrome == "" {
		*chrome = "/usr/bin/google-chrome-stable"
	}
	lanes := []struct {
		name  string
		http2 bool
	}{
		{"extended-connect", true},
		{"upgrade", false},
	}
	var reports []laneReport
	failed := false
	for _, l := range lanes {
		report, err := runLane(*chrome, l.name, l.http2)
		if err != nil {
			log.Fatalf("lane %s: %v", l.name, err)
		}
		failed = failed || !report.Passed
		reports = append(reports, report)
	}
	out, err := json.MarshalIndent(reports, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(out))
	if failed {
		os.Exit(1)
	}
}

func runLane(chromePath, name string, http2 bool) (laneReport, error) {
	rec := &recorder{}
	release := make(chan struct{})
	var releaseOnce sync.Once
	canceled := make(chan struct{}, 1)
	started := map[string]chan struct{}{"cancel": make(chan struct{}, 1), "drain": make(chan struct{}, 1)}
	backend := httptest.NewUnstartedServer(backendHandler(rec, release, canceled, started))
	backend.EnableHTTP2 = true
	backend.StartTLS()
	defer backend.Close()

	proxy := grpcws.NewDrainableUpstreamProxy(backend.URL, backend.Client())
	drainErr := make(chan error, 1)
	results := make(chan pageResult, 1)
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case lanePath:
			h := hop{Hop: "browser-to-edge", Proto: r.Proto, Method: r.Method, Path: r.URL.Path, Upgrade: r.Header.Get("Upgrade")}
			h.Protocol = r.Header.Get(":protocol")
			rec.add(h)
			proxy.ServeHTTP(w, r)
		case "/_probe/started":
			// The page calls this once its call is in flight at the backend.
			// For drain, the driver starts Drain only after that point, then
			// releases the call, so drain must let it finish rather than cancel it.
			kind := r.URL.Query().Get("kind")
			ch, ok := started[kind]
			if !ok {
				http.Error(w, "unknown kind", http.StatusBadRequest)
				return
			}
			select {
			case <-ch:
			case <-r.Context().Done():
				return
			case <-time.After(30 * time.Second):
				http.Error(w, "call did not start", http.StatusGatewayTimeout)
				return
			}
			if kind == "drain" {
				go func() { drainErr <- proxy.Drain(context.Background()) }()
				releaseOnce.Do(func() { close(release) })
			}
			w.WriteHeader(http.StatusNoContent)
		case "/_probe/result":
			var res pageResult
			if err := json.NewDecoder(r.Body).Decode(&res); err != nil {
				http.Error(w, "bad result", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			select {
			case results <- res:
			default:
			}
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, strings.Replace(pageHTML, "__LANE__", name, 1))
		default:
			http.NotFound(w, r)
		}
	}))
	front.EnableHTTP2 = http2
	if http2 {
		if err := enableExtendedConnect(front.Config); err != nil {
			return laneReport{}, err
		}
	}
	front.StartTLS()
	defer front.Close()

	tmp, err := os.MkdirTemp("", "grpcws-browserprobe-")
	if err != nil {
		return laneReport{}, err
	}
	defer os.RemoveAll(tmp)
	netLog := filepath.Join(tmp, "netlog.json")
	cmd := exec.Command(chromePath,
		"--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run",
		"--disable-extensions", "--ignore-certificate-errors",
		"--user-data-dir="+filepath.Join(tmp, "profile"),
		"--log-net-log="+netLog,
		front.URL+"/",
	)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		return laneReport{}, fmt.Errorf("start chromium: %w", err)
	}
	chromeDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(chromeDone)
	}()
	defer func() {
		// The probe started this Chromium process, so it stops only that PID.
		_ = cmd.Process.Kill()
		<-chromeDone
	}()

	var res pageResult
	select {
	case res = <-results:
	case <-time.After(90 * time.Second):
		return laneReport{}, errors.New("timed out waiting for the browser result")
	}
	report := laneReport{Lane: name, Hops: rec.snapshot()}
	report.Chrome = chromeVersion(chromePath)
	report.Go = runtime.Version()
	if raw, err := json.Marshal(res); err == nil {
		report.Page = raw
	}
	report.Failures = verify(&report, res, http2, canceled, drainErr)
	// Stop Chromium before reading NetLog so the file is complete.
	_ = cmd.Process.Kill()
	<-chromeDone
	if data, err := os.ReadFile(netLog); err == nil {
		report.NetLogHits = countExtendedConnectHeaders(data)
	} else {
		report.Failures = append(report.Failures, "NetLog not written: "+err.Error())
	}
	if http2 && report.NetLogHits == 0 {
		report.Failures = append(report.Failures, "NetLog has no HTTP/2 HEADERS frame with :protocol=websocket")
	}
	report.Passed = len(report.Failures) == 0
	return report, nil
}

// verify checks each hop and each fixture and returns the failures.
func verify(report *laneReport, res pageResult, http2 bool, canceled chan struct{}, drainErr chan error) []string {
	var failures []string
	fail := func(format string, args ...any) { failures = append(failures, fmt.Sprintf(format, args...)) }
	if res.Error != "" {
		fail("page error: %s", res.Error)
	}
	var edge *hop
	for i := range report.Hops {
		if report.Hops[i].Hop == "browser-to-edge" {
			edge = &report.Hops[i]
			break
		}
	}
	switch {
	case edge == nil:
		fail("no browser-to-edge hop observed")
	case http2:
		if edge.Proto != "HTTP/2.0" || edge.Method != http.MethodConnect || edge.Protocol != "websocket" {
			fail("browser-to-edge hop was not HTTP/2 Extended CONNECT: %+v", *edge)
		}
	default:
		if edge.Proto != "HTTP/1.1" || edge.Method != http.MethodGet || !strings.EqualFold(edge.Upgrade, "websocket") {
			fail("browser-to-edge hop was not HTTP/1.1 Upgrade: %+v", *edge)
		}
	}
	backendHTTP2 := 0
	for _, h := range report.Hops {
		if h.Hop == "proxy-to-backend" && h.Proto == "HTTP/2.0" && h.Method == http.MethodPost {
			backendHTTP2++
		}
	}
	if backendHTTP2 < 3 {
		fail("proxy-to-backend HTTP/2 gRPC POST count = %d, want at least 3", backendHTTP2)
	}
	if res.Echo == nil || res.Echo.Subprotocol != grpcws.Subprotocol {
		fail("echo did not select %s: %+v", grpcws.Subprotocol, res.Echo)
	} else {
		if len(res.Echo.Data) != 1 || res.Echo.Data[0] != "echo:hello" {
			fail("echo data = %v, want [echo:hello]", res.Echo.Data)
		}
		if code := trailerCode(res.Echo.Trailers); code != grpcws.OK {
			fail("echo trailer code = %v, want OK", code)
		}
	}
	select {
	case <-canceled:
		report.CancelSeen = true
	case <-time.After(10 * time.Second):
		fail("backend did not observe the browser cancellation")
	}
	if res.Cancel == nil || !res.Cancel.ResetSent {
		fail("cancellation fixture did not send RESET")
	}
	if res.Drain == nil {
		fail("drain fixture did not finish")
	} else {
		if len(res.Drain.Data) != 1 || res.Drain.Data[0] != "slow:drain" {
			fail("in-flight call during drain returned %v, want [slow:drain]", res.Drain.Data)
		}
		if code := trailerCode(res.Drain.Trailers); code != grpcws.OK {
			fail("in-flight call trailer code during drain = %v, want OK", code)
		}
		if !res.Drain.RefusedAfterDrain {
			fail("a new WebSocket was accepted after drain")
		}
	}
	select {
	case err := <-drainErr:
		if err != nil {
			report.DrainErr = err.Error()
			fail("drain returned %v", err)
		}
	case <-time.After(10 * time.Second):
		fail("drain did not return")
	}
	return failures
}

func backendHandler(rec *recorder, release chan struct{}, canceled chan struct{}, started map[string]chan struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(hop{Hop: "proxy-to-backend", Proto: r.Proto, Method: r.Method, Path: r.URL.Path})
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read request", http.StatusBadRequest)
			return
		}
		message, compressed, _, err := grpcws.DecodeLPM(body, grpcws.DefaultMaxMessageBytes)
		if err != nil || compressed {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		var reply string
		switch r.URL.Path {
		case echoMethod:
			reply = "echo:" + string(message)
		case slowMethod:
			// Report that the call is in flight before blocking, so the page
			// resets or drain starts only after the proxy has admitted it.
			if ch, ok := started[string(message)]; ok {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
			if string(message) == "cancel" {
				select {
				case <-r.Context().Done():
					select {
					case canceled <- struct{}{}:
					default:
					}
				case <-time.After(30 * time.Second):
				}
				return
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			reply = "slow:" + string(message)
		default:
			http.NotFound(w, r)
			return
		}
		frame, err := grpcws.EncodeLPM([]byte(reply), false)
		if err != nil {
			http.Error(w, "encode response", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Add("Trailer", "Grpc-Status")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(frame)
		w.Header().Set("Grpc-Status", "0")
	})
}

// trailerCode decodes a hex TRAILERS payload and returns its status code.
func trailerCode(hexPayload string) grpcws.Code {
	raw, err := hex.DecodeString(hexPayload)
	if err != nil {
		return grpcws.Unknown
	}
	trailers, err := grpcws.DecodeTrailersPayload(raw)
	if err != nil {
		return grpcws.Unknown
	}
	return trailers.Code
}

// countExtendedConnectHeaders counts NetLog HTTP/2 header frames that carried
// the :protocol pseudo-header with the websocket value.
func countExtendedConnectHeaders(netLog []byte) int {
	count := 0
	for _, event := range bytes.Split(netLog, []byte("\n")) {
		if bytes.Contains(event, []byte("HTTP2_SESSION_SEND_HEADERS")) || bytes.Contains(event, []byte(":protocol")) {
			if bytes.Contains(event, []byte(":protocol")) && bytes.Contains(event, []byte("websocket")) {
				count++
			}
		}
	}
	return count
}

func chromeVersion(path string) string {
	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		return "unknown: " + err.Error()
	}
	return strings.TrimSpace(string(out))
}
