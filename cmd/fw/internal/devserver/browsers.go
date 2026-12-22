package devserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/netfault"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// DefaultMaxBrowsers is how many managed browsers one dev server runs at once
// unless fw.json sets dev.maxBrowsers. Leaked headless browsers have filled
// disks before, so the cap is deliberately small.
const DefaultMaxBrowsers = 4

// Canonical codes returned by the browser manager (see docs/error-codes.md).
const (
	codeBrowserLimit          = "FW-BROWSER-LIMIT"
	codeBrowserConnectTimeout = "FW-BROWSER-CONNECT-TIMEOUT"
	codeBrowserUnknown        = "FW-BROWSER-UNKNOWN"
	codeBrowserNotManaged     = "FW-BROWSER-NOT-MANAGED"
	codeBrowserLaunch         = "FW-BROWSER-LAUNCH"
	codeEmulate               = "FW-MCP-EMULATE"
)

// browserError is a coded error from the browser manager; FWCode lets the MCP
// layer report the canonical code without importing this package.
type browserError struct {
	code  string
	msg   string
	cause error
}

func (e *browserError) Error() string  { return "[" + e.code + "] " + e.msg }
func (e *browserError) Unwrap() error  { return e.cause }
func (e *browserError) FWCode() string { return e.code }

func newBrowserError(code, msg string, cause error) *browserError {
	return &browserError{code: code, msg: msg, cause: cause}
}

// ManagedBrowser is a headless browser the dev server started, with its page
// attached over the DevTools protocol. Other features reach the protocol
// through CDP; it is never exposed through MCP as raw access.
type ManagedBrowser struct {
	id        string
	sessionID string
	info      mcpserver.BrowserInfo
	browser   *cdp.Browser
	page      *cdp.Session
	// store and collector hold the console and network rings filled from the
	// DevTools protocol, from before the first navigation.
	store     *telemetry.Store
	collector *telemetry.Collector
	// inputMu serializes trusted input: two fw_drive calls on one page would interleave their pointer and key events.
	// It also guards env, which fw_emulate and fw_matrix change.
	inputMu sync.Mutex
	// perfMu serializes recordings; lock it through recordingLock.
	perfMu sync.Mutex
	// faults injects network faults into the page; its state ends with the browser.
	faults *netfault.Injector
	// baseEnv is what fw_browser_open asked for; env is what the page emulates now.
	// The overrides live in the browser process, so they end with the session.
	baseEnv, env mcpserver.EmulationState
	// parent is the browser's first session when this one is a second tab of it;
	// nil for the session that owns the process.
	parent   *ManagedBrowser
	targetID string
	// targets follows the tab's workers and frames.
	targets *targetTracker
	// stateMu guards what fw_permissions and fw_webauthn changed, so that
	// closing the session can undo it.
	stateMu        sync.Mutex
	permissions    map[string]string
	authenticators []string
}

// stopTelemetry ends protocol collection. It is safe to call after the browser
// has stopped and more than once.
func (m *ManagedBrowser) stopTelemetry() {
	if m.faults != nil {
		m.faults.Stop()
	}
	if m.targets != nil {
		m.targets.stop()
	}
	if m.collector != nil {
		m.collector.Stop()
	}
}

// recordingLock is the lock a trace or CPU profile of this page holds. Chrome
// traces the whole browser process, so second tabs share their root's lock.
func (m *ManagedBrowser) recordingLock() *sync.Mutex {
	if m.parent != nil {
		return &m.parent.perfMu
	}
	return &m.perfMu
}

// CDP returns the flattened protocol session attached to the browser's page.
func (m *ManagedBrowser) CDP() *cdp.Session { return m.page }

// Browser returns the underlying browser process and connection.
func (m *ManagedBrowser) Browser() *cdp.Browser { return m.browser }

// SessionID returns the agent-hub session of the browser's page.
func (m *ManagedBrowser) SessionID() string { return m.sessionID }

// Info returns the browser's description as MCP reports it.
func (m *ManagedBrowser) Info() mcpserver.BrowserInfo { return m.info }

// BrowserManagerOptions configures a BrowserManager.
type BrowserManagerOptions struct {
	// Hub is the agent hub the managed pages connect to.
	Hub *AgentHub
	// BaseURL returns the dev server origin, such as "http://127.0.0.1:3000".
	BaseURL func() string
	// Max caps concurrent browsers; 0 means DefaultMaxBrowsers.
	Max int
	// Executable overrides browser discovery (FW_CHROME still applies when empty).
	Executable string
	// ProfileRoot holds the temporary profiles; empty means <temp dir>/fw-browsers.
	ProfileRoot string
	// ArtifactDir holds fw_matrix output; empty means <temp dir>/fw-matrix.
	ArtifactDir string
	// OnEvent receives lifecycle messages for the dev event stream.
	OnEvent func(Event)
}

// BrowserManager owns the headless browsers of one dev server. It records each
// browser's PID, caps how many run, and stops exactly those browsers on close,
// on dev server exit and when the process behind one exits by itself.
type BrowserManager struct {
	hub     *AgentHub
	baseURL func() string
	max     int
	exe     string
	root    string
	// artifacts is the directory of fw_matrix runs.
	artifacts string
	onEvent   func(Event)
	launch    func(ctx context.Context, opts cdp.LaunchOptions) (*cdp.Browser, error)

	mu       sync.Mutex
	browsers map[string]*ManagedBrowser
	pending  int
	closed   bool
	// stopping counts the browsers Close and watch have taken from browsers
	// and are still stopping, so that CloseAll can wait for them.
	stopping sync.WaitGroup
}

// NewBrowserManager returns a manager with no browsers running.
func NewBrowserManager(opts BrowserManagerOptions) *BrowserManager {
	max := opts.Max
	if max <= 0 {
		max = DefaultMaxBrowsers
	}
	root := opts.ProfileRoot
	if root == "" {
		root = filepath.Join(os.TempDir(), "fw-browsers")
	}
	artifacts := opts.ArtifactDir
	if artifacts == "" {
		artifacts = filepath.Join(os.TempDir(), "fw-matrix")
	}
	return &BrowserManager{
		artifacts: artifacts,
		hub:       opts.Hub,
		baseURL:   opts.BaseURL,
		max:       max,
		exe:       opts.Executable,
		root:      root,
		onEvent:   opts.OnEvent,
		launch:    cdp.Launch,
		browsers:  make(map[string]*ManagedBrowser),
	}
}

// ProfileRoot returns the directory that holds this manager's profiles.
func (m *BrowserManager) ProfileRoot() string { return m.root }

// CleanStale removes profiles a crashed earlier run left under ProfileRoot,
// stopping a browser that run orphaned. Only profiles whose lock file names a
// dead owner are touched. It returns how many profiles were removed.
func (m *BrowserManager) CleanStale() int { return cdp.CleanStaleProfiles(m.root) }

func (m *BrowserManager) emit(ev Event) {
	if m.onEvent != nil {
		m.onEvent(ev)
	}
}

// Open starts a headless browser, points it at the dev server and returns once
// its page has connected to the agent hub.
func (m *BrowserManager) Open(ctx context.Context, req mcpserver.BrowserOpenRequest) (mcpserver.BrowserInfo, error) {
	target, err := m.resolveURL(req.URL)
	if err != nil {
		return mcpserver.BrowserInfo{}, err
	}
	timeout := 30 * time.Second
	if req.TimeoutMs > 0 {
		timeout = time.Duration(req.TimeoutMs) * time.Millisecond
	}

	var parent *ManagedBrowser
	if req.SameContext != "" {
		p, ok := m.BySession(req.SameContext)
		if !ok {
			return mcpserver.BrowserInfo{}, newBrowserError(codeBrowserUnknown, "no managed browser has session "+strconv.Quote(req.SameContext)+" to open a tab in; list them with fw_browser_list", nil)
		}
		if parent = p; p.parent != nil {
			parent = p.parent
		}
	}

	m.mu.Lock()
	switch {
	case m.closed:
		m.mu.Unlock()
		return mcpserver.BrowserInfo{}, newBrowserError(codeBrowserLaunch, "the dev server is shutting down", nil)
	case len(m.browsers)+m.pending >= m.max:
		n := len(m.browsers) + m.pending
		m.mu.Unlock()
		return mcpserver.BrowserInfo{}, newBrowserError(codeBrowserLimit,
			"the dev server already owns "+strconv.Itoa(n)+" browsers (the limit is "+strconv.Itoa(m.max)+"); close one with fw_browser_close or raise dev.maxBrowsers", nil)
	}
	m.pending++
	m.mu.Unlock()
	released := false
	release := func() {
		if !released {
			released = true
			m.mu.Lock()
			m.pending--
			m.mu.Unlock()
		}
	}
	defer release()

	var b *cdp.Browser
	if parent != nil {
		b = parent.browser
	} else if b, err = m.launch(ctx, cdp.LaunchOptions{Executable: m.exe, ProfileRoot: m.root}); err != nil {
		return mcpserver.BrowserInfo{}, err
	}
	mb, err := m.attach(ctx, b, parent, target, req, timeout)
	if err != nil {
		if parent == nil {
			m.stop(b)
		}
		return mcpserver.BrowserInfo{}, err
	}

	m.mu.Lock()
	if m.closed || (parent != nil && m.browsers[parent.id] != parent) {
		m.mu.Unlock()
		if parent == nil {
			m.stop(b)
		}
		mb.stopTelemetry()
		return mcpserver.BrowserInfo{}, newBrowserError(codeBrowserLaunch, "the dev server is shutting down", nil)
	}
	m.browsers[mb.id] = mb
	m.mu.Unlock()
	release()
	if parent == nil {
		go m.watch(mb)
	}
	m.emit(Event{Type: "browser-open", Message: mb.sessionID})
	return mb.info, nil
}

// attach prepares the page, navigates and waits for the dev client to connect.
func (m *BrowserManager) attach(ctx context.Context, b *cdp.Browser, parent *ManagedBrowser, target string, req mcpserver.BrowserOpenRequest, timeout time.Duration) (mb *ManagedBrowser, err error) {
	setupCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	page, targetID, err := openTab(setupCtx, b, parent != nil)
	if err != nil {
		return nil, err
	}
	var tracker *targetTracker
	defer func() {
		if err != nil {
			if tracker != nil {
				tracker.stop()
			}
			if parent != nil {
				closeTarget(b, targetID)
			}
		}
	}()
	base := openEnvironment(req)
	if err := page.ApplyEnvironment(setupCtx, cdp.Environment{}, cdpEnvironment(base)); err != nil {
		return nil, err
	}
	if err := page.Focus(setupCtx); err != nil {
		return nil, err
	}
	id, err := randomID()
	if err != nil {
		return nil, newBrowserError(codeBrowserLaunch, "generate browser id", err)
	}
	// Collection starts before the first navigation so nothing the page logs or
	// requests while loading is missed.
	store := telemetry.NewStore()
	var sidForAlerts atomic.Pointer[string]
	store.SetAlertHandler(func(a telemetry.Alert) { m.broadcastAlert(a, id, sidForAlerts.Load()) })
	if m.hub != nil {
		store.SetSymbolizer(m.hub.symbolizeWasm)
	}
	collector, err := telemetry.Start(setupCtx, page, store)
	if err != nil {
		return nil, err
	}
	if err := startMetrics(setupCtx, page); err != nil {
		collector.Stop()
		return nil, err
	}
	// Workers are attached paused, so their first output is captured.
	tracker, err = trackTargets(setupCtx, b.Client(), page, store, parent == nil)
	if err != nil {
		collector.Stop()
		return nil, err
	}
	// devtools.Break reads this flag: a managed page only records, so an agent never
	// freezes it. The script runs before any page script and is not subject to CSP.
	if err := page.AddScriptOnNewDocument(setupCtx, "window.__FW_AGENT_SESSION__ = true;"); err != nil {
		collector.Stop()
		return nil, err
	}
	nav, err := page.Navigate(setupCtx, target)
	if err != nil {
		collector.Stop()
		return nil, err
	}
	if nav.ErrorText != "" {
		collector.Stop()
		return nil, newBrowserError(codeBrowserLaunch, "the browser could not load "+target+": "+nav.ErrorText, nil)
	}
	sid, err := m.waitForHubSession(setupCtx, b, page)
	if err != nil {
		collector.Stop()
		return nil, err
	}
	sidForAlerts.Store(&sid)
	info := mcpserver.BrowserInfo{
		SessionID: sid,
		BrowserID: id,
		PID:       b.PID(),
		URL:       target,
		Mode:      string(b.Mode()),
		Product:   b.Version().Product,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		Viewport:  req.Viewport,
	}
	if parent != nil {
		info.SameContext = parent.sessionID
	}
	return &ManagedBrowser{id: id, sessionID: sid, info: info, browser: b, page: page, store: store, collector: collector, faults: netfault.New(page), parent: parent, targetID: targetID, targets: tracker, baseEnv: base, env: base}, nil
}

// waitForHubSession returns the agent-hub session ID of the page. The dev
// client keeps its session ID in sessionStorage and sends it when it
// connects, so reading that value from the page and waiting for the hub to
// hold a live connection for exactly that ID is deterministic: no guessing
// from "the newest session".
func (m *BrowserManager) waitForHubSession(ctx context.Context, b *cdp.Browser, page *cdp.Session) (string, error) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		ev, err := page.Evaluate(ctx, `sessionStorage.getItem("fw_tab_session_id")`, false)
		if err == nil && ev.Exception == "" {
			var sid string
			if json.Unmarshal(ev.Value, &sid) == nil && sid != "" && m.hub.sessionConnected(sid) {
				return sid, nil
			}
		} else if cdp.CodeOf(err) == cdp.CodeClosed {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", newBrowserError(codeBrowserConnectTimeout, "the page did not connect to the agent hub before the timeout; check that the URL is served by this dev server and the page loads", ctx.Err())
		case <-b.Done():
			return "", newBrowserError(codeBrowserLaunch, "the browser exited before its page connected"+tailSuffix(b), nil)
		case <-ticker.C:
		}
	}
}

func tailSuffix(b *cdp.Browser) string {
	if tail := b.StderrTail(); tail != "" {
		return "\nbrowser stderr (tail):\n" + tail
	}
	return ""
}

// stop stops a browser whose result no caller receives, reporting a process
// or profile it left behind as a "browser-error" event.
func (m *BrowserManager) stop(b *cdp.Browser) {
	if err := b.Stop(); err != nil {
		m.emit(Event{Type: "browser-error", Message: err.Error()})
	}
}

// watch frees a browser's slots and profile when its process exits on its own.
func (m *BrowserManager) watch(mb *ManagedBrowser) {
	<-mb.browser.Done()
	m.mu.Lock()
	_, owned := m.browsers[mb.id]
	delete(m.browsers, mb.id)
	tabs := m.takeTabsLocked(mb)
	if owned {
		m.stopping.Add(1)
	}
	m.mu.Unlock()
	for _, tab := range tabs {
		tab.stopTelemetry()
	}
	mb.stopTelemetry()
	if owned {
		defer m.stopping.Done()
		m.stop(mb.browser) // removes the profile of a browser that died by itself
		m.emit(Event{Type: "browser-exit", Message: mb.sessionID})
	}
}

// takeTabsLocked removes and returns the second tabs of root's browser.
func (m *BrowserManager) takeTabsLocked(root *ManagedBrowser) []*ManagedBrowser {
	var tabs []*ManagedBrowser
	for key, cand := range m.browsers {
		if cand.parent == root {
			tabs = append(tabs, cand)
			delete(m.browsers, key)
		}
	}
	return tabs
}

// Close ends the session with the given agent-hub session ID (or browser ID).
// Closing a browser's first session stops the process, with any second tabs,
// and removes its profile; closing a second tab undoes what that session
// changed and closes only the tab.
func (m *BrowserManager) Close(ctx context.Context, id string) error {
	m.mu.Lock()
	var mb *ManagedBrowser
	var tabs []*ManagedBrowser
	for key, cand := range m.browsers {
		if key == id || cand.sessionID == id {
			mb = cand
			delete(m.browsers, key)
			m.stopping.Add(1)
			break
		}
	}
	if mb != nil && mb.parent == nil {
		tabs = m.takeTabsLocked(mb)
	}
	m.mu.Unlock()
	if mb == nil {
		return newBrowserError(codeBrowserUnknown, "no managed browser has session "+strconv.Quote(id)+"; list them with fw_browser_list", nil)
	}
	// A browser closed on purpose is not a dropped page: its ID is not held for a
	// reconnect (#180).
	if m.hub != nil {
		m.hub.markClosing(mb.sessionID)
		for _, tab := range tabs {
			m.hub.markClosing(tab.sessionID)
		}
	}
	defer m.stopping.Done()
	var err error
	if mb.parent != nil {
		err = m.closeTab(ctx, mb)
	} else {
		err = mb.browser.Stop()
		for _, tab := range tabs {
			tab.stopTelemetry()
			m.waitHubSessionGone(ctx, tab.sessionID)
			m.emit(Event{Type: "browser-close", Message: tab.sessionID})
		}
		mb.stopTelemetry()
	}
	m.waitHubSessionGone(ctx, mb.sessionID)
	m.emit(Event{Type: "browser-close", Message: mb.sessionID})
	return err
}

// waitHubSessionGone gives the hub a moment to notice the closed socket, so a
// list taken right after Close does not still show the session.
func (m *BrowserManager) waitHubSessionGone(ctx context.Context, sid string) {
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for m.hub.sessionConnected(sid) {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-ticker.C:
		}
	}
}

// CloseAll stops every browser and refuses new ones. It is called when the dev
// server shuts down, waits for browsers already being stopped, and returns the
// errors of those it stopped itself, joined.
func (m *BrowserManager) CloseAll() error {
	m.mu.Lock()
	m.closed = true
	all := make([]*ManagedBrowser, 0, len(m.browsers))
	for key, mb := range m.browsers {
		all = append(all, mb)
		delete(m.browsers, key)
	}
	m.mu.Unlock()
	// Together, so that shutdown waits for the slowest browser, not for their sum.
	// A second tab shares its root's process, so only the root stops it.
	errs := make([]error, len(all))
	var wg sync.WaitGroup
	for i, mb := range all {
		wg.Go(func() {
			if mb.parent == nil {
				errs[i] = mb.browser.Stop()
			}
			mb.stopTelemetry()
		})
	}
	wg.Wait()
	m.stopping.Wait()
	return errors.Join(errs...)
}

// reopen lets a manager that was closed accept browsers again, for a server
// that is started a second time.
func (m *BrowserManager) reopen() {
	m.mu.Lock()
	m.closed = false
	m.mu.Unlock()
}

// List returns the managed browsers, oldest first.
func (m *BrowserManager) List() []mcpserver.BrowserInfo {
	m.mu.Lock()
	out := make([]mcpserver.BrowserInfo, 0, len(m.browsers))
	for _, mb := range m.browsers {
		out = append(out, mb.info)
	}
	m.mu.Unlock()
	sortBrowserInfos(out)
	return out
}

// BySession returns the managed browser behind an agent-hub session, if the
// dev server started it. Sessions from tabs a person opened are not managed.
func (m *BrowserManager) BySession(sessionID string) (*ManagedBrowser, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mb := range m.browsers {
		if mb.sessionID == sessionID {
			return mb, true
		}
	}
	return nil, false
}

// resolveURL turns the requested URL into an absolute URL on the dev server's
// own origin. Anything else is refused: a managed browser only loads the app.
func (m *BrowserManager) resolveURL(raw string) (string, error) {
	base, err := url.Parse(m.baseURL())
	if err != nil || base.Host == "" {
		return "", newBrowserError(codeBrowserLaunch, "the dev server address is not known yet", err)
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "/"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", newBrowserError(codeBrowserLaunch, "invalid url "+strconv.Quote(raw), err)
	}
	if u.IsAbs() || u.Host != "" {
		if (u.Scheme != "http" && u.Scheme != "https") || !sameDevHost(u, base) || u.User != nil {
			return "", newBrowserError(codeBrowserLaunch, "url must be a path on the dev server or an absolute URL on "+base.Host, nil)
		}
	} else if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "", newBrowserError(codeBrowserLaunch, "url must start with a single / (a path on the dev server)", nil)
	}
	return base.ResolveReference(u).String(), nil
}

// sameDevHost reports whether u names the dev server: its own address, or
// "localhost" on the same port when it listens on loopback. Passkeys need the
// name, because an IP address is not a valid relying party ID.
func sameDevHost(u, base *url.URL) bool {
	if u.Host == base.Host {
		return true
	}
	ip := net.ParseIP(base.Hostname())
	return ip != nil && ip.IsLoopback() && u.Hostname() == "localhost" && u.Port() == base.Port()
}

func randomID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "br-" + hex.EncodeToString(b[:]), nil
}

// sortBrowserInfos orders browsers by start time, then ID.
func sortBrowserInfos(list []mcpserver.BrowserInfo) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && (list[j].StartedAt < list[j-1].StartedAt ||
			(list[j].StartedAt == list[j-1].StartedAt && list[j].BrowserID < list[j-1].BrowserID)); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// OpenBrowser implements mcpserver.BrowserHub on the agent hub.
func (h *AgentHub) OpenBrowser(ctx context.Context, req mcpserver.BrowserOpenRequest) (mcpserver.BrowserInfo, error) {
	if h.browsers == nil {
		return mcpserver.BrowserInfo{}, errNoBrowsers
	}
	// A session is not reported ready until the first build has succeeded (#180).
	if err := h.awaitFirstBuild(ctx); err != nil {
		return mcpserver.BrowserInfo{}, err
	}
	return h.browsers.Open(ctx, req)
}

// CloseBrowser implements mcpserver.BrowserHub on the agent hub.
func (h *AgentHub) CloseBrowser(ctx context.Context, sessionID string) error {
	if h.browsers == nil {
		return errNoBrowsers
	}
	return h.browsers.Close(ctx, sessionID)
}

// ListBrowsers implements mcpserver.BrowserHub on the agent hub.
func (h *AgentHub) ListBrowsers(context.Context) ([]mcpserver.BrowserInfo, error) {
	if h.browsers == nil {
		return nil, errNoBrowsers
	}
	return h.browsers.List(), nil
}

var errNoBrowsers = errors.New("managed browsers are not available on this hub")

var _ mcpserver.BrowserHub = (*AgentHub)(nil)
