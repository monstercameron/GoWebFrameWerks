package devserver

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// attachTimeout bounds setting up one worker or frame.
const attachTimeout = 5 * time.Second

// openTab returns a session on the browser's first page, or on a new tab in
// the same browser context, with the page's target ID.
func openTab(ctx context.Context, b *cdp.Browser, newTab bool) (*cdp.Session, string, error) {
	if !newTab {
		page, err := b.AttachFirstPage(ctx)
		if err != nil {
			return nil, "", err
		}
		var out struct {
			TargetInfo cdp.TargetInfo `json:"targetInfo"`
		}
		if err := page.Call(ctx, "Target.getTargetInfo", nil, &out); err != nil {
			return nil, "", err
		}
		return page, out.TargetInfo.TargetID, nil
	}
	var out struct {
		TargetID string `json:"targetId"`
	}
	// A window of its own keeps both tabs visible, so neither is throttled.
	err := b.Client().Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank", "newWindow": true}, &out)
	if err != nil {
		return nil, "", err
	}
	page, err := b.Client().Attach(ctx, out.TargetID)
	if err != nil {
		closeTarget(b, out.TargetID)
		return nil, "", err
	}
	return page, out.TargetID, nil
}

// closeTarget closes a tab, ignoring a browser that is already gone.
func closeTarget(b *cdp.Browser, targetID string) {
	ctx, cancel := context.WithTimeout(context.Background(), attachTimeout)
	defer cancel()
	// Nothing to do on failure: the tab dies with its browser.
	_ = b.Client().Call(ctx, "Target.closeTarget", map[string]any{"targetId": targetID}, nil)
}

// childTarget is a worker or frame attached to a managed tab.
type childTarget struct {
	sessionID string
	info      cdp.TargetInfo
	label     string
	collector *telemetry.Collector
}

// targetTracker attaches to a tab's workers and frames with flattened
// sessions and collects their console output and requests into the tab's
// store, labelled by target. The tracker of a browser's first tab also takes
// the service and shared workers, which belong to no single tab.
type targetTracker struct {
	client *cdp.Client
	page   string
	store  *telemetry.Store
	shared bool

	attached, detached *cdp.Subscription
	cancel             context.CancelFunc
	wg                 sync.WaitGroup
	once               sync.Once

	mu       sync.Mutex
	children map[string]*childTarget // by protocol session ID
	counts   map[string]int
}

// trackTargets starts following the workers of page. Call it before the page
// navigates.
func trackTargets(ctx context.Context, client *cdp.Client, page *cdp.Session, store *telemetry.Store, shared bool) (*targetTracker, error) {
	run, cancel := context.WithCancel(context.Background())
	t := &targetTracker{
		client: client, page: page.ID(), store: store, shared: shared, cancel: cancel,
		attached: client.Subscribe("", "Target.attachedToTarget", 256),
		detached: client.Subscribe("", "Target.detachedFromTarget", 256),
		children: map[string]*childTarget{},
		counts:   map[string]int{},
	}
	t.wg.Add(1)
	go t.loop(run)
	if err := page.Call(ctx, "Target.setAutoAttach", autoAttachParams(), nil); err != nil {
		t.stop()
		return nil, err
	}
	if shared {
		params := autoAttachParams()
		params["filter"] = []map[string]any{{"type": "service_worker"}, {"type": "shared_worker"}}
		if err := client.Browser().Call(ctx, "Target.setAutoAttach", params, nil); err != nil {
			t.stop()
			return nil, err
		}
	}
	return t, nil
}

func autoAttachParams() map[string]any {
	return map[string]any{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}
}

func (t *targetTracker) loop(ctx context.Context) {
	defer t.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-t.attached.C:
			if !ok {
				return
			}
			t.onAttached(ctx, ev)
		case ev, ok := <-t.detached.C:
			if !ok {
				return
			}
			t.onDetached(ev)
		}
	}
}

func (t *targetTracker) onAttached(ctx context.Context, ev cdp.Event) {
	var p struct {
		SessionID          string         `json:"sessionId"`
		TargetInfo         cdp.TargetInfo `json:"targetInfo"`
		WaitingForDebugger bool           `json:"waitingForDebugger"`
	}
	if json.Unmarshal(ev.Params, &p) != nil {
		return
	}
	kind := p.TargetInfo.Type
	shared := kind == "service_worker" || kind == "shared_worker"
	t.mu.Lock()
	_, nested := t.children[ev.SessionID]
	mine := ev.SessionID == t.page || nested || (t.shared && shared && ev.SessionID == "")
	if !mine {
		t.mu.Unlock()
		return
	}
	if shared && !appURL(p.TargetInfo.URL) {
		t.mu.Unlock()
		t.release(ctx, p.SessionID)
		return
	}
	t.counts[kind]++
	child := &childTarget{sessionID: p.SessionID, info: p.TargetInfo, label: kind + "-" + strconv.Itoa(t.counts[kind])}
	t.children[p.SessionID] = child
	t.mu.Unlock()

	sess := t.client.Session(p.SessionID)
	setup, cancel := context.WithTimeout(ctx, attachTimeout)
	defer cancel()
	// A service worker that is paused on start answers Runtime.enable only after
	// it has been resumed, so waiting for the answer first held it paused until
	// the setup timed out; Chrome then started a second instance, and both ran
	// the install handler. Its console output from before the answer is replayed
	// by Runtime.enable, so nothing is lost by resuming first.
	var started chan error
	if p.WaitingForDebugger && shared {
		started = make(chan error, 1)
		go func() { started <- t.collect(setup, sess, child) }()
		t.resume(ctx, sess)
	}
	if started == nil {
		// A target that exits while it is being set up only loses its own output.
		_ = t.collect(setup, sess, child)
	}
	if !shared {
		_ = sess.Call(setup, "Target.setAutoAttach", autoAttachParams(), nil) // nested workers
	}
	if started != nil {
		<-started
	} else if p.WaitingForDebugger {
		t.resume(ctx, sess)
	}
}

// collect starts the console and network collection of a child target.
func (t *targetTracker) collect(ctx context.Context, sess *cdp.Session, child *childTarget) error {
	collector, err := telemetry.StartTarget(ctx, sess, t.store, child.label)
	if err != nil {
		return err
	}
	t.mu.Lock()
	child.collector = collector
	t.mu.Unlock()
	return nil
}

// resume lets a target that waits for a debugger run. It has its own deadline:
// a paused target must be resumed even if setup timed out.
func (t *targetTracker) resume(ctx context.Context, sess *cdp.Session) {
	ctx, cancel := context.WithTimeout(ctx, attachTimeout)
	defer cancel()
	_ = sess.Call(ctx, "Runtime.runIfWaitingForDebugger", nil, nil)
}

// appURL reports whether a worker's script can belong to the app. The browser
// runs service workers for its own built-in extensions too.
func appURL(url string) bool {
	return !strings.Contains(url, "-extension://")
}

// release resumes a target that is not the app's and lets it go.
func (t *targetTracker) release(ctx context.Context, sessionID string) {
	ctx, cancel := context.WithTimeout(ctx, attachTimeout)
	defer cancel()
	// Failure means the target is already gone.
	_ = t.client.Session(sessionID).Call(ctx, "Runtime.runIfWaitingForDebugger", nil, nil)
	_ = t.client.Browser().Call(ctx, "Target.detachFromTarget", map[string]any{"sessionId": sessionID}, nil)
}

func (t *targetTracker) onDetached(ev cdp.Event) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(ev.Params, &p) != nil {
		return
	}
	t.mu.Lock()
	child := t.children[p.SessionID]
	delete(t.children, p.SessionID)
	t.mu.Unlock()
	if child != nil && child.collector != nil {
		child.collector.Stop()
	}
}

// list returns the attached children.
func (t *targetTracker) list() []childTarget {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]childTarget, 0, len(t.children))
	for _, c := range t.children {
		out = append(out, *c)
	}
	return out
}

// stop ends tracking and the children's collectors. It is safe to call more
// than once.
func (t *targetTracker) stop() {
	t.once.Do(func() {
		t.cancel()
		t.attached.Close()
		t.detached.Close()
		t.wg.Wait()
		t.mu.Lock()
		children := t.children
		t.children = map[string]*childTarget{}
		t.mu.Unlock()
		for _, c := range children {
			if c.collector != nil {
				c.collector.Stop()
			}
		}
	})
}
