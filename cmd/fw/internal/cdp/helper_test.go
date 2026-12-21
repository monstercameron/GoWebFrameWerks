package cdp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The test binary doubles as a fake browser: Launch runs os.Args[0] with
// FW_CDP_FAKE_BROWSER set, and TestMain turns that process into a minimal
// DevTools endpoint. This exercises the real launch, port discovery, pipe
// wiring and shutdown code without needing an installed browser.
const (
	fakeBrowserEnv  = "FW_CDP_FAKE_BROWSER"
	fakeStubbornEnv = "FW_CDP_FAKE_STUBBORN"
	// fakeExitDelayEnv is how long the browser takes to exit after it has
	// answered Browser.close.
	fakeExitDelayEnv = "FW_CDP_FAKE_EXIT_DELAY"
)

type stderrReporter struct{}

func (stderrReporter) Errorf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "fake browser: "+format+"\n", args...)
}

// fakeBrowserMain implements the DevTools methods Launch and the session
// helpers use. It never returns.
func fakeBrowserMain() {
	profile, pipe := "", false
	for _, a := range os.Args[1:] {
		if v, ok := strings.CutPrefix(a, "--user-data-dir="); ok {
			profile = v
		}
		if a == "--remote-debugging-pipe" {
			pipe = true
		}
	}
	// Without a profile the port file would land in the working directory, which
	// is the package directory under go test. Refuse instead of polluting it.
	if profile == "" {
		fmt.Fprintln(os.Stderr, "fake browser: --user-data-dir is required; refusing to write DevToolsActivePort into the working directory")
		os.Exit(2)
	}
	if os.Getenv(fakeHelpersEnv) != "" {
		if err := startFakeHelper(profile, fakeHelperDepth); err != nil {
			fmt.Fprintln(os.Stderr, "fake browser: start helper:", err)
			os.Exit(2)
		}
	}
	if os.Getenv("FW_CDP_FAKE_EXIT_EARLY") != "" {
		fmt.Fprintln(os.Stderr, "fake browser: refusing to start")
		os.Exit(3)
	}
	answer := func(method string) (any, *ProtocolError, bool) {
		switch method {
		case "Browser.getVersion":
			return map[string]any{"product": "FakeChrome/1.0", "protocolVersion": "1.3"}, nil, false
		case "Target.getTargets":
			return map[string]any{"targetInfos": []map[string]any{{"targetId": "FT1", "type": "page", "url": "about:blank"}}}, nil, false
		case "Target.attachToTarget":
			return map[string]any{"sessionId": "FS1"}, nil, false
		case "Browser.close":
			return map[string]any{}, nil, os.Getenv(fakeStubbornEnv) == ""
		case "Nope.method":
			return nil, &ProtocolError{Code: methodNotFoundCode, Message: "'Nope.method' wasn't found"}, false
		}
		return map[string]any{}, nil, false
	}

	if pipe {
		serveFakePipe(answer)
		os.Exit(0)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake browser: listen:", err)
		os.Exit(2)
	}
	serve := func(f *fakeConn) {
		for {
			c, ok := f.readCommand()
			if !ok {
				return
			}
			res, perr, quit := answer(c.Method)
			if perr != nil {
				f.send(map[string]any{"id": c.ID, "error": perr})
			} else {
				f.result(c.ID, res)
			}
			if quit {
				if d, err := time.ParseDuration(os.Getenv(fakeExitDelayEnv)); err == nil {
					<-time.After(d)
				}
				os.Exit(0)
			}
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	body := fmt.Sprintf("%d\n/devtools/browser/fake-guid\n", port)
	// Written after the listener exists, like a real browser.
	if err := os.WriteFile(filepath.Join(profile, "DevToolsActivePort"), []byte(body), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "fake browser: write port file:", err)
		os.Exit(2)
	}
	srv := &http.Server{Handler: fakeHandler(stderrReporter{}, serve), ReadHeaderTimeout: 5 * time.Second}
	_ = srv.Serve(ln)
	os.Exit(0)
}

// serveFakePipe speaks the pipe protocol on fds 3 (commands in) and 4 (replies out).
func serveFakePipe(answer func(string) (any, *ProtocolError, bool)) {
	in, out := os.NewFile(3, "cdp-in"), os.NewFile(4, "cdp-out")
	if in == nil || out == nil {
		fmt.Fprintln(os.Stderr, "fake browser: pipe descriptors 3 and 4 missing")
		os.Exit(2)
	}
	br := bufio.NewReader(in)
	for {
		raw, err := br.ReadBytes(0)
		if err != nil {
			return // the parent closed the pipe: exit like a real browser
		}
		var c command
		if json.Unmarshal(raw[:len(raw)-1], &c) != nil {
			continue
		}
		res, perr, quit := answer(c.Method)
		msg := map[string]any{"id": c.ID}
		if perr != nil {
			msg["error"] = perr
		} else {
			msg["result"] = res
		}
		enc, _ := json.Marshal(msg)
		_, _ = out.Write(append(enc, 0))
		if quit {
			return
		}
	}
}
