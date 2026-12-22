// Command browser drives an installed Chromium through the DevTools protocol
// over --remote-debugging-pipe, using only the standard library. The downstream
// compatibility workflow uses it in two scenarios.
//
//   - feed (default): signs in with a session cookie to a generated feed app,
//     records the server-rendered list nodes before hydration, waits for
//     window.__FW_WASM_READY__, checks that those same nodes are still in the
//     document, types into the Widgets form with real key input, submits it, and
//     waits until the new post is listed.
//   - cancel: loads the cancelled-stream consumer, which opens a server stream
//     from the browser and resets it after the first message, then asks the
//     server whether its backend stream context ended.
//
// Both scenarios report every page exception, console warning or error, and
// Log entry at warning or error level. A passing run has none.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type message struct {
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// cdp is a DevTools client over Chromium's pipe transport. Commands go to fd 3
// and replies and events come back on fd 4, each message ended by a NUL byte.
type cdp struct {
	w       io.Writer
	mu      sync.Mutex
	nextID  int
	pending map[int]chan message
	events  chan message
}

func newCDP(w io.Writer, r io.Reader) *cdp {
	c := &cdp{w: w, nextID: 1, pending: map[int]chan message{}, events: make(chan message, 256)}
	go func() {
		br := bufio.NewReader(r)
		for {
			raw, err := br.ReadBytes(0)
			if len(raw) > 0 {
				var m message
				if json.Unmarshal(raw[:len(raw)-1], &m) == nil {
					c.dispatch(m)
				}
			}
			if err != nil {
				close(c.events)
				c.mu.Lock()
				for id, ch := range c.pending {
					close(ch)
					delete(c.pending, id)
				}
				c.mu.Unlock()
				return
			}
		}
	}()
	return c
}

func (c *cdp) dispatch(m message) {
	if m.ID == 0 {
		select {
		case c.events <- m:
		default:
		}
		return
	}
	c.mu.Lock()
	ch := c.pending[m.ID]
	delete(c.pending, m.ID)
	c.mu.Unlock()
	if ch != nil {
		ch <- m
	}
}

func (c *cdp) call(ctx context.Context, session, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	id := c.nextID
	c.nextID++
	ch := make(chan message, 1)
	c.pending[id] = ch
	msg, err := json.Marshal(struct {
		ID        int             `json:"id"`
		Method    string          `json:"method"`
		SessionID string          `json:"sessionId,omitempty"`
		Params    json.RawMessage `json:"params"`
	}{id, method, session, raw})
	if err == nil {
		_, err = c.w.Write(append(msg, 0))
	}
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("%s: browser closed the pipe", method)
		}
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		return m.Result, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

// evaluate runs an async expression in the page and returns its JSON value.
func (c *cdp) evaluate(ctx context.Context, session, expression string) (json.RawMessage, error) {
	res, err := c.call(ctx, session, "Runtime.evaluate", map[string]any{
		"expression": expression, "awaitPromise": true, "returnByValue": true,
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, err
	}
	if out.ExceptionDetails != nil {
		return nil, fmt.Errorf("evaluate: %s", out.ExceptionDetails.Text)
	}
	return out.Result.Value, nil
}

// waitScript resolves with the value of expression once its condition holds.
// A MutationObserver rechecks after DOM changes and a short in-page interval
// covers state that changes without a DOM mutation, such as a window flag. It
// rejects after timeoutMs.
func waitScript(condition, value string, timeoutMs int) string {
	return fmt.Sprintf(`new Promise((resolve, reject) => {
  const done = () => { const v = (%[1]s); return v ? v : null; };
  const finish = (r) => { clearTimeout(timer); clearInterval(poll); obs.disconnect(); resolve(r); };
  const check = () => { const r = done(); if (r !== null) finish(%[2]s); };
  const obs = new MutationObserver(check);
  obs.observe(document.documentElement, { subtree: true, childList: true, characterData: true, attributes: true });
  const poll = setInterval(check, 50);
  const timer = setTimeout(() => { clearInterval(poll); obs.disconnect(); reject(new Error("timed out waiting for: %[3]s")); }, %[4]d);
  check();
})`, condition, value, strings.ReplaceAll(condition, `"`, `'`), timeoutMs)
}

// ssrMarkScript runs before any page script. At DOMContentLoaded it records the
// server-rendered list items and whether the framework was already ready. The
// marks are JavaScript references only, so they add nothing to the DOM.
const ssrMarkScript = `document.addEventListener("DOMContentLoaded", () => {
  window.__ssrReadyAtMark = window.__FW_WASM_READY__ === true;
  window.__ssrNodes = Array.from(document.querySelectorAll("ul li"));
});`

type ssrCheck struct {
	Count       int  `json:"count"`
	Connected   int  `json:"connected"`
	ReadyAtMark bool `json:"readyAtMark"`
}

type streamResult struct {
	Subprotocol   string `json:"subprotocol"`
	ReceivedReady bool   `json:"receivedReady"`
	ResetSent     bool   `json:"resetSent"`
	Error         string `json:"error"`
}

type report struct {
	Scenario        string        `json:"scenario"`
	Chrome          string        `json:"chrome"`
	BaseURL         string        `json:"baseURL"`
	Hydrated        string        `json:"hydratedStatus,omitempty"`
	SSRNodes        *ssrCheck     `json:"ssrNodes,omitempty"`
	PostBody        string        `json:"postBody,omitempty"`
	PostListed      bool          `json:"postListed,omitempty"`
	StatusAfter     string        `json:"statusAfterPublish,omitempty"`
	Items           []string      `json:"listItems,omitempty"`
	Stream          *streamResult `json:"streamResult,omitempty"`
	ServerSawCancel bool          `json:"serverSawCancel,omitempty"`
	Problems        []string      `json:"pageProblems"`
	Ignored         []string      `json:"ignoredProblems,omitempty"`
	Passed          bool          `json:"passed"`
}

func main() {
	chromePath := flag.String("chrome", os.Getenv("FW_CHROME"), "Chromium binary (default $FW_CHROME)")
	base := flag.String("base", "", "app base URL, e.g. http://127.0.0.1:8080")
	token := flag.String("token", "", "FEED_TOKEN used to create the session cookie (feed scenario)")
	body := flag.String("post", "downstream browser post", "text typed into the form (feed scenario)")
	scenario := flag.String("scenario", "feed", "feed or cancel")
	timeout := flag.Duration("timeout", 60*time.Second, "overall deadline")
	flag.Parse()
	if *chromePath == "" || *base == "" {
		log.Fatal("usage: browser -chrome PATH -base URL [-scenario feed -token TOKEN | -scenario cancel]")
	}
	if *scenario == "feed" && *token == "" {
		log.Fatal("the feed scenario needs -token")
	}
	if *scenario != "feed" && *scenario != "cancel" {
		log.Fatalf("unknown -scenario %q", *scenario)
	}
	u, err := url.Parse(*base)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		log.Fatalf("invalid -base %q", *base)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	rep, err := run(ctx, *chromePath, *base, *scenario, *token, *body)
	out, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(out))
	if err != nil {
		log.Fatal(err)
	}
	if !rep.Passed {
		os.Exit(1)
	}
}

func run(ctx context.Context, chromePath, base, scenario, token, body string) (report, error) {
	rep := report{Scenario: scenario, BaseURL: base, PostBody: body}
	tmp, err := os.MkdirTemp("", "downstream-browser-")
	if err != nil {
		return rep, err
	}
	defer os.RemoveAll(tmp)
	inR, inW, err := os.Pipe()
	if err != nil {
		return rep, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return rep, err
	}
	cmd := exec.Command(chromePath, "--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run",
		"--disable-extensions", "--remote-debugging-pipe", "--user-data-dir="+filepath.Join(tmp, "profile"), "about:blank")
	cmd.ExtraFiles = []*os.File{inR, outW}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		return rep, fmt.Errorf("start chromium: %w", err)
	}
	inR.Close()
	outW.Close()
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	defer func() {
		// Stop only the Chromium process this run started.
		_ = cmd.Process.Kill()
		<-done
		inW.Close()
		outR.Close()
	}()

	c := newCDP(inW, outR)
	ver, err := c.call(ctx, "", "Browser.getVersion", map[string]any{})
	if err != nil {
		return rep, err
	}
	var v struct {
		Product string `json:"product"`
	}
	_ = json.Unmarshal(ver, &v)
	rep.Chrome = v.Product

	created, err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"})
	if err != nil {
		return rep, err
	}
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(created, &target); err != nil {
		return rep, err
	}
	attached, err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true})
	if err != nil {
		return rep, err
	}
	var sess struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(attached, &sess); err != nil {
		return rep, err
	}
	s := sess.SessionID
	for _, m := range []string{"Page.enable", "Runtime.enable", "Network.enable", "Log.enable"} {
		if _, err := c.call(ctx, s, m, map[string]any{}); err != nil {
			return rep, err
		}
	}
	if scenario == "feed" {
		if _, err := c.call(ctx, s, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": ssrMarkScript}); err != nil {
			return rep, err
		}
	}

	// Problems are page exceptions, console warnings and errors, and Log entries
	// at warning or error level. A passing run has none.
	var problems, ignored []string
	var pmu sync.Mutex
	addProblem := func(p string) {
		pmu.Lock()
		problems = append(problems, p)
		pmu.Unlock()
	}
	go func() {
		for m := range c.events {
			if m.SessionID != s {
				continue
			}
			switch m.Method {
			case "Runtime.exceptionThrown":
				addProblem("exception: " + string(m.Params))
			case "Runtime.consoleAPICalled":
				var p struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(m.Params, &p) == nil && (p.Type == "error" || p.Type == "warning") {
					addProblem("console." + p.Type + ": " + string(m.Params))
				}
			case "Log.entryAdded":
				var p struct {
					Entry struct {
						Level  string `json:"level"`
						Source string `json:"source"`
						URL    string `json:"url"`
					} `json:"entry"`
				}
				if json.Unmarshal(m.Params, &p) != nil || (p.Entry.Level != "error" && p.Entry.Level != "warning") {
					break
				}
				// Browsers request /favicon.ico on their own. An app without an
				// icon answers 404, which is not a page fault, so that one request
				// is recorded in ignoredProblems instead of pageProblems.
				if p.Entry.Source == "network" && strings.HasSuffix(p.Entry.URL, "/favicon.ico") {
					pmu.Lock()
					ignored = append(ignored, string(m.Params))
					pmu.Unlock()
					break
				}
				addProblem("log." + p.Entry.Level + ": " + string(m.Params))
			}
		}
	}()
	snapshotIgnored := func() []string {
		pmu.Lock()
		defer pmu.Unlock()
		return append([]string(nil), ignored...)
	}
	snapshotProblems := func() []string {
		pmu.Lock()
		defer pmu.Unlock()
		return append([]string(nil), problems...)
	}

	if scenario == "cancel" {
		return runCancel(ctx, c, s, base, rep, snapshotProblems, snapshotIgnored)
	}

	cookieURL := base + "/"
	if _, err := c.call(ctx, s, "Network.setCookie", map[string]any{
		"name": "feed_session", "value": token, "url": cookieURL, "httpOnly": true, "sameSite": "Strict", "path": "/",
	}); err != nil {
		return rep, err
	}
	if _, err := c.call(ctx, s, "Page.navigate", map[string]any{"url": cookieURL}); err != nil {
		return rep, err
	}
	// The server-rendered list can show before the page handles clicks. The
	// framework sets window.__FW_WASM_READY__ only after hydration, event
	// handler attachment and the first effect flush, so wait for that flag.
	hydrateErr := func(err error) error {
		return fmt.Errorf("%w; page problems: %v", err, snapshotProblems())
	}
	hydrated, err := c.evaluate(ctx, s, waitScript(
		`window.__FW_WASM_READY__ === true && document.querySelector("ul li") !== null`,
		`document.querySelector("ul li").textContent`, 30000))
	if err != nil {
		return rep, hydrateErr(err)
	}
	_ = json.Unmarshal(hydrated, &rep.Hydrated)

	// The server-rendered nodes must be the nodes that are in the document once
	// the page is ready. Replacing them would re-create the list after hydration.
	ssr, err := c.evaluate(ctx, s, `(() => {
		const nodes = window.__ssrNodes || [];
		return {
			count: nodes.length,
			connected: nodes.filter(n => n.isConnected).length,
			readyAtMark: window.__ssrReadyAtMark === true,
		};
	})()`)
	if err != nil {
		return rep, err
	}
	var check ssrCheck
	if err := json.Unmarshal(ssr, &check); err != nil {
		return rep, err
	}
	rep.SSRNodes = &check

	// Type with real key events, then submit through the form's button.
	focus, err := c.evaluate(ctx, s, `(() => { const t = document.getElementById("feed-body"); if (!t) return false; t.focus(); return true; })()`)
	if err != nil {
		return rep, err
	}
	if string(focus) != "true" {
		return rep, errors.New("feed-body textarea not found after hydration")
	}
	if _, err := c.call(ctx, s, "Input.insertText", map[string]any{"text": body}); err != nil {
		return rep, err
	}
	if _, err := c.evaluate(ctx, s, `(() => { document.querySelector('button[type="submit"]').click(); return true; })()`); err != nil {
		return rep, err
	}
	listed, err := c.evaluate(ctx, s, waitScript(
		fmt.Sprintf(`Array.from(document.querySelectorAll("ul li")).some(li => li.textContent === %q)`, body),
		`true`, 30000))
	if err != nil {
		// Attach the visible page text so a failed lane shows what the user saw.
		text, textErr := c.evaluate(ctx, s, `document.body.innerText`)
		if textErr == nil {
			err = fmt.Errorf("%w; page text: %s", err, text)
		}
		return rep, err
	}
	rep.PostListed = string(listed) == "true"
	// The status line updates after the list does, so wait for the published text.
	status, err := c.evaluate(ctx, s, waitScript(
		`((document.querySelector('[role="status"]') || {}).textContent || "").includes("Published")`,
		`(document.querySelector('[role="status"]') || {}).textContent || ""`, 30000))
	if err != nil {
		return rep, err
	}
	_ = json.Unmarshal(status, &rep.StatusAfter)
	items, err := c.evaluate(ctx, s, `Array.from(document.querySelectorAll("ul li")).map(li => li.textContent)`)
	if err != nil {
		return rep, err
	}
	_ = json.Unmarshal(items, &rep.Items)

	// A round trip through the page's event loop lets queued console and Log
	// events reach the collector before the problem list is read.
	_, _ = c.evaluate(ctx, s, `new Promise(r => setTimeout(r, 0))`)
	rep.Problems = snapshotProblems()
	rep.Ignored = snapshotIgnored()
	rep.Passed = rep.PostListed && len(rep.Problems) == 0 && strings.Contains(rep.StatusAfter, "Published") &&
		rep.Hydrated != "" && check.Count > 0 && check.Connected == check.Count && !check.ReadyAtMark
	if !rep.Passed && check.Count > 0 && check.Connected != check.Count {
		return rep, fmt.Errorf("server-rendered nodes were replaced: %d of %d still in the document", check.Connected, check.Count)
	}
	return rep, nil
}

// runCancel loads the cancelled-stream consumer, waits for its result, and asks
// the server whether the backend stream context ended.
func runCancel(ctx context.Context, c *cdp, s, base string, rep report, snapshotProblems func() []string, snapshotIgnored func() []string) (report, error) {
	if _, err := c.call(ctx, s, "Page.navigate", map[string]any{"url": base + "/"}); err != nil {
		return rep, err
	}
	result, err := c.evaluate(ctx, s, waitScript(`window.__streamCancelDone === true`, `window.__streamCancelResult`, 30000))
	if err != nil {
		return rep, err
	}
	var sr streamResult
	if err := json.Unmarshal(result, &sr); err != nil {
		return rep, err
	}
	rep.Stream = &sr
	// The server records the cancel when its backend context ends. The endpoint
	// waits for that, so this read does not race the reset.
	seen, err := c.evaluate(ctx, s, `fetch("/ctl/canceled").then(r => r.json()).then(j => j.canceled === true)`)
	if err != nil {
		return rep, err
	}
	rep.ServerSawCancel = string(seen) == "true"
	_, _ = c.evaluate(ctx, s, `new Promise(r => setTimeout(r, 0))`)
	rep.Problems = snapshotProblems()
	rep.Ignored = snapshotIgnored()
	rep.Passed = sr.Error == "" && sr.Subprotocol == "grpc-ws.v1" && sr.ReceivedReady && sr.ResetSent &&
		rep.ServerSawCancel && len(rep.Problems) == 0
	return rep, nil
}
