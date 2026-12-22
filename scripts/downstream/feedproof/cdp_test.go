package feedproof

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// The browser is driven over --remote-debugging-pipe: commands go to fd 3 and
// replies and events come back on fd 4, each ended by a NUL byte.

type cdpMessage struct {
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type browser struct {
	version string

	mu       sync.Mutex
	w        io.Writer
	next     int
	pending  map[int]chan cdpMessage
	problems []string
	// failedLoads holds the requests Chromium gave up on, for failure messages.
	failedLoads []string
}

func startBrowser(t *testing.T, path string) *browser {
	t.Helper()
	toBrowser, commands, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	replies, fromBrowser, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run", "--disable-extensions",
		"--ignore-certificate-errors", "--remote-debugging-pipe", "--user-data-dir="+t.TempDir(), "about:blank")
	cmd.ExtraFiles = []*os.File{toBrowser, fromBrowser}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start chromium: %v", err)
	}
	_ = toBrowser.Close()
	_ = fromBrowser.Close()
	b := &browser{w: commands, pending: map[int]chan cdpMessage{}}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = b.call(ctx, "", "Browser.close", map[string]any{})
		exited := make(chan struct{})
		go func() { _ = cmd.Wait(); close(exited) }()
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		_ = commands.Close()
		_ = replies.Close()
	})
	go b.read(replies)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := b.call(ctx, "", "Browser.getVersion", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var version struct{ Product string }
	_ = json.Unmarshal(raw, &version)
	b.version = version.Product
	return b
}

func (b *browser) read(r io.Reader) {
	br := bufio.NewReader(r)
	for {
		raw, err := br.ReadBytes(0)
		if len(raw) > 0 {
			var m cdpMessage
			if json.Unmarshal(raw[:len(raw)-1], &m) == nil {
				b.mu.Lock()
				switch m.Method {
				case "":
					if ch := b.pending[m.ID]; ch != nil {
						delete(b.pending, m.ID)
						ch <- m
					}
				case "Network.loadingFailed":
					// Not a failure by itself. It explains one when a wait fails.
					b.failedLoads = append(b.failedLoads, string(m.Params))
				case "Runtime.exceptionThrown":
					b.problems = append(b.problems, "exception: "+string(m.Params))
				case "Runtime.consoleAPICalled":
					if s := string(m.Params); strings.Contains(s, `"type":"error"`) {
						b.problems = append(b.problems, "console: "+s)
					}
				}
				b.mu.Unlock()
			}
		}
		if err != nil {
			b.mu.Lock()
			for id, ch := range b.pending {
				close(ch)
				delete(b.pending, id)
			}
			b.mu.Unlock()
			return
		}
	}
}

func (b *browser) exceptions() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.problems...)
}

func (b *browser) failed() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.failedLoads...)
}

func (b *browser) call(ctx context.Context, session, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.next++
	id := b.next
	ch := make(chan cdpMessage, 1)
	b.pending[id] = ch
	message, err := json.Marshal(cdpMessage{ID: id, Method: method, SessionID: session, Params: raw})
	if err == nil {
		_, err = b.w.Write(append(message, 0))
	}
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("%s: the browser closed the pipe", method)
		}
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		return m.Result, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

type tab struct {
	t       *testing.T
	b       *browser
	session string
}

// onNewDocument runs before any page script in every document of the tab.
const onNewDocument = `addEventListener('DOMContentLoaded', () => { window.__ssr = [...document.querySelectorAll('#ssr-posts li')]; });`

func (b *browser) open(t *testing.T) *tab {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := b.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"})
	if err != nil {
		t.Fatal(err)
	}
	var target struct{ TargetID string }
	_ = json.Unmarshal(raw, &target)
	raw, err = b.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true})
	if err != nil {
		t.Fatal(err)
	}
	var attached struct{ SessionID string }
	_ = json.Unmarshal(raw, &attached)
	page := &tab{t: t, b: b, session: attached.SessionID}
	page.send("Page.enable", map[string]any{})
	page.send("Runtime.enable", map[string]any{})
	page.send("Network.enable", map[string]any{})
	page.send("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": onNewDocument})
	return page
}

func (p *tab) send(method string, params any) json.RawMessage {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := p.b.call(ctx, p.session, method, params)
	if err != nil {
		p.t.Fatal(err)
	}
	return raw
}

func (p *tab) navigate(url string) {
	p.t.Helper()
	p.send("Page.navigate", map[string]any{"url": url})
}

// eval returns the value of expression as text, or "" while the page loads.
func (p *tab) eval(expression string) string {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := p.b.call(ctx, p.session, "Runtime.evaluate", map[string]any{
		"expression": "String(" + expression + ")", "returnByValue": true,
	})
	if err != nil {
		return ""
	}
	var out struct {
		Result           struct{ Value string }
		ExceptionDetails *struct{}
	}
	if json.Unmarshal(raw, &out) != nil || out.ExceptionDetails != nil {
		return ""
	}
	return out.Result.Value
}

// wait polls expression until ok accepts its value.
func (p *tab) wait(what, expression string, ok func(string) bool) string {
	p.t.Helper()
	var last string
	// fw:realtime Chrome runs in its own process.
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if last = p.eval(expression); ok(last) {
			return last
		}
	}
	p.t.Logf("failed loads: %q", p.b.failed())
	p.t.Fatalf("%s: timed out, last value %q; connection %q; browser problems %q",
		what, last, p.eval(`document.querySelector('#connection')?.textContent`), p.b.exceptions())
	return ""
}

func (p *tab) waitText(selector, want string) {
	p.t.Helper()
	p.wait(selector+" should be "+want, fmt.Sprintf("document.querySelector(%q)?.textContent", selector),
		func(s string) bool { return s == want })
}

// click presses the mouse on the middle of the element.
func (p *tab) click(selector string) {
	p.t.Helper()
	point := p.wait("find "+selector, fmt.Sprintf(`(() => { const e = document.querySelector(%q); if (!e) return "";
		e.scrollIntoView({block: "center"}); const r = e.getBoundingClientRect(); return (r.x + r.width/2) + " " + (r.y + r.height/2); })()`, selector),
		func(s string) bool { return s != "" })
	var x, y float64
	if _, err := fmt.Sscan(point, &x, &y); err != nil {
		p.t.Fatal(err)
	}
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		p.send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y, "button": "left", "clickCount": 1})
	}
}

// typeInto focuses the element with a click and types at the end of its text.
func (p *tab) typeInto(selector, text string) {
	p.t.Helper()
	p.click(selector)
	p.eval(fmt.Sprintf(`(e => e.setSelectionRange && e.setSelectionRange(e.value.length, e.value.length))(document.querySelector(%q))`, selector))
	p.send("Input.insertText", map[string]any{"text": text})
}
