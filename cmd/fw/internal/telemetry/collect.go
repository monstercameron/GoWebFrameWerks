package telemetry

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// infraPrefixes are the dev server's own routes. Their traffic (the event
// stream, the agent socket, MCP) is not the application's and never ends, so it
// is neither reported nor counted as in flight.
var infraPrefixes = []string{"/_fw/dev/", "/_fw/dev", "/_fw/agent-ws", "/_fw/mcp"}

// IsInfraPath reports whether path belongs to the dev server itself.
func IsInfraPath(path string) bool {
	for _, p := range infraPrefixes {
		if path == p || strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// RPCName returns the procedure name for an fw rpc endpoint path, or "".
func RPCName(path string) string {
	for _, prefix := range []string{"/_fw/rpc/", "/_rpc/form/"} {
		if name, ok := strings.CutPrefix(path, prefix); ok && name != "" {
			if prefix == "/_rpc/form/" {
				return "form:" + name
			}
			return name
		}
	}
	if path == "/_rpc/batch" {
		return "batch"
	}
	return ""
}

// maxBodyFetch is the largest response a collector reads the body of; bigger
// responses keep only their status and size.
const maxBodyFetch = 256 << 10

// Collector fills a Store from one page's DevTools events. Start it before the
// page navigates, so nothing the page does is missed.
type Collector struct {
	sess   *cdp.Session
	store  *Store
	sub    *cdp.Subscription
	cancel context.CancelFunc
	ctx    context.Context
	wg     sync.WaitGroup
	sem    chan struct{}
	skip   map[string]bool
	// syncs carries Sync requests to the event loop.
	syncs chan chan struct{}
	// target labels entries from a worker or frame; empty for the page. open
	// holds its unfinished request IDs, which Stop ends.
	target string
	open   map[string]bool
	// stopOnce makes Stop safe when a closing session and the exit of its
	// browser both call it.
	stopOnce sync.Once
}

// Start subscribes to the page's console, log, audit and network events and
// enables the protocol domains that produce them. The returned collector runs
// until Stop is called or the connection closes.
func Start(ctx context.Context, sess *cdp.Session, store *Store) (*Collector, error) {
	return start(ctx, sess, store, "")
}

// StartTarget collects from a worker or child frame session into store,
// labelling every entry with target. A worker implements fewer domains than a
// page, so only Runtime is required.
func StartTarget(ctx context.Context, sess *cdp.Session, store *Store, target string) (*Collector, error) {
	return start(ctx, sess, store, target)
}

func start(ctx context.Context, sess *cdp.Session, store *Store, target string) (*Collector, error) {
	cctx, cancel := context.WithCancel(context.Background())
	c := &Collector{
		sess: sess, store: store, cancel: cancel, ctx: cctx,
		sem:    make(chan struct{}, 4),
		skip:   make(map[string]bool),
		syncs:  make(chan chan struct{}),
		target: target,
		open:   make(map[string]bool),
	}
	// Subscribe first: events the browser sends while a domain is being enabled
	// (for example Log.entryAdded for entries it already holds) must not be lost.
	c.sub = sess.Subscribe("", 8192)
	for _, domain := range []string{"Runtime", "Log", "Network", "Audits"} {
		if err := sess.Enable(ctx, domain); err != nil {
			if target != "" && domain != "Runtime" {
				continue
			}
			// Audits is missing from some builds; the other domains are enough.
			if domain == "Audits" && cdp.CodeOf(err) == cdp.CodeUnsupported {
				continue
			}
			c.sub.Close()
			cancel()
			return nil, err
		}
	}
	c.wg.Add(1)
	go c.loop()
	return c, nil
}

// Sync waits until the protocol events received before the call are in the
// store. A caller that has just had a reply from the page therefore reads
// everything the page logged before answering. It returns nil for a collector
// that has stopped, and ctx's error when ctx ends first.
func (c *Collector) Sync(ctx context.Context) error {
	done := make(chan struct{})
	select {
	case c.syncs <- done:
	case <-c.ctx.Done():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-done:
	case <-c.ctx.Done():
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

// Stop ends collection and waits for the collector's goroutines.
func (c *Collector) Stop() {
	c.stopOnce.Do(c.stop)
}

func (c *Collector) stop() {
	c.cancel()
	c.sub.Close()
	c.wg.Wait()
	// A worker that went away never reports its requests as finished.
	for id := range c.open {
		c.store.FinishRequest(id, nil)
	}
}

// key namespaces a request ID, which is unique only within its target.
func (c *Collector) key(id string) string {
	if c.target == "" {
		return id
	}
	return c.target + "/" + id
}

func (c *Collector) addConsole(e ConsoleEntry) {
	e.Target = c.target
	c.store.AddConsole(e)
}

func (c *Collector) loop() {
	defer c.wg.Done()
	for {
		select {
		case ev, ok := <-c.sub.C:
			if !ok {
				return
			}
			c.store.NoteDropped(c.sub.Dropped())
			c.handle(ev)
		case done := <-c.syncs:
			// The connection's reader queues events before it delivers a later
			// reply, so what is queued now is all the caller has to wait for.
			for n := len(c.sub.C); n > 0; n-- {
				ev, ok := <-c.sub.C
				if !ok {
					break
				}
				c.handle(ev)
			}
			close(done)
		case <-c.ctx.Done():
			return
		}
	}
}

func (c *Collector) handle(ev cdp.Event) {
	switch ev.Method {
	case cdp.EventRuntimeConsoleAPICalled:
		c.onConsoleAPI(ev.Params)
	case cdp.EventRuntimeExceptionThrown:
		c.onException(ev.Params)
	case cdp.EventLogEntryAdded:
		c.onLogEntry(ev.Params)
	case cdp.EventAuditIssueAdded:
		c.onIssue(ev.Params)
	case cdp.EventNetworkRequestWillBeSent:
		c.onRequest(ev.Params)
	case cdp.EventNetworkResponseReceived:
		c.onResponse(ev.Params)
	case cdp.EventNetworkLoadingFinished:
		c.onFinished(ev.Params)
	case cdp.EventNetworkLoadingFailed:
		c.onFailed(ev.Params)
	case cdp.EventNetworkWebSocketCreated:
		c.onWebSocketCreated(ev.Params)
	case cdp.EventNetworkWebSocketHandshakeResponseReceived:
		c.onWebSocketHandshake(ev.Params)
	case cdp.EventNetworkWebSocketFrameSent:
		c.onWebSocketFrame(ev.Params, DirSent)
	case cdp.EventNetworkWebSocketFrameReceived:
		c.onWebSocketFrame(ev.Params, DirReceived)
	case cdp.EventNetworkWebSocketClosed:
		c.onWebSocketClosed(ev.Params)
	}
}

type remoteObject struct {
	Type        string          `json:"type"`
	Subtype     string          `json:"subtype"`
	Value       json.RawMessage `json:"value"`
	Description string          `json:"description"`
}

type callFrame struct {
	FunctionName string `json:"functionName"`
	URL          string `json:"url"`
	LineNumber   int    `json:"lineNumber"`
	ColumnNumber int    `json:"columnNumber"`
}

type stackTrace struct {
	CallFrames []callFrame `json:"callFrames"`
}

// devClientPath is the dev client script, whose console wrapper is on the stack
// of every console call a page makes.
const devClientPath = "/_fw/dev/client.js"

// frames converts protocol frames (0-based lines) to Frames (1-based lines).
// Leading frames of the dev client's console wrapper are dropped, so an entry
// points at the code that logged.
func (st *stackTrace) frames() []Frame {
	if st == nil || len(st.CallFrames) == 0 {
		return nil
	}
	out := make([]Frame, 0, len(st.CallFrames))
	for _, f := range st.CallFrames {
		if len(out) == 0 && strings.HasSuffix(f.URL, devClientPath) {
			continue
		}
		out = append(out, Frame{Function: f.FunctionName, URL: f.URL, Line: f.LineNumber + 1, Column: f.ColumnNumber + 1})
	}
	return out
}

// text renders one console argument the way the DevTools console prints it.
func (o remoteObject) text() string {
	if len(o.Value) > 0 && string(o.Value) != "null" {
		var s string
		if json.Unmarshal(o.Value, &s) == nil {
			return s
		}
		return string(o.Value)
	}
	if o.Description != "" {
		return o.Description
	}
	if o.Subtype == "null" {
		return "null"
	}
	return o.Type
}

func (c *Collector) onConsoleAPI(raw json.RawMessage) {
	var p struct {
		Type       string         `json:"type"`
		Args       []remoteObject `json:"args"`
		StackTrace *stackTrace    `json:"stackTrace"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	switch p.Type {
	case "clear", "startGroup", "startGroupCollapsed", "endGroup", "profile", "profileEnd", "timeStamp":
		return
	}
	parts := make([]string, 0, len(p.Args))
	for _, a := range p.Args {
		parts = append(parts, a.text())
	}
	text := strings.Join(parts, " ")
	frames := p.StackTrace.frames()
	level := p.Type
	if p.Type == "assert" {
		text = "Assertion failed: " + text
	}
	e := ConsoleEntry{Level: level, Kind: KindConsole, Text: RedactText(text), Stack: frames}
	e.Source = Classify(KindConsole, "", text, frames)
	e.Code = FindCode(text)
	if (e.Source == SourceGo || e.Source == SourceFramework) && IsFailureText(text) {
		e.Level = "error"
	}
	if len(frames) > 0 {
		e.URL, e.Line = frames[0].URL, frames[0].Line
	}
	c.addConsole(e)
}

func (c *Collector) onException(raw json.RawMessage) {
	var p struct {
		ExceptionDetails struct {
			Text       string        `json:"text"`
			LineNumber int           `json:"lineNumber"`
			URL        string        `json:"url"`
			StackTrace *stackTrace   `json:"stackTrace"`
			Exception  *remoteObject `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	d := p.ExceptionDetails
	text := d.Text
	if d.Exception != nil {
		if desc := d.Exception.text(); desc != "" && desc != "object" {
			text = desc
		}
	}
	kind := KindException
	if strings.Contains(d.Text, "in promise") {
		kind = KindRejection
		if !strings.Contains(text, "(in promise)") {
			text = "Uncaught (in promise) " + text
		}
	}
	frames := d.StackTrace.frames()
	e := ConsoleEntry{Level: "error", Kind: kind, Text: RedactText(text), URL: d.URL, Line: d.LineNumber + 1, Stack: frames}
	e.Source = Classify(kind, "", text, frames)
	e.Code = FindCode(text)
	c.addConsole(e)
}

func (c *Collector) onLogEntry(raw json.RawMessage) {
	var p struct {
		Entry struct {
			Source     string      `json:"source"`
			Level      string      `json:"level"`
			Text       string      `json:"text"`
			URL        string      `json:"url"`
			LineNumber int         `json:"lineNumber"`
			StackTrace *stackTrace `json:"stackTrace"`
			WorkerID   string      `json:"workerId"`
		} `json:"entry"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	en := p.Entry
	// The page's log repeats a worker's messages; the worker's own collector
	// has them, labelled.
	if en.WorkerID != "" && c.target == "" {
		return
	}
	frames := en.StackTrace.frames()
	e := ConsoleEntry{Level: en.Level, Kind: KindLog, Text: RedactText(en.Text), URL: RedactURL(en.URL), Line: en.LineNumber, Stack: frames}
	e.Source = Classify(KindLog, en.Source, en.Text, frames)
	e.Code = FindCode(en.Text)
	c.addConsole(e)
}

func (c *Collector) onIssue(raw json.RawMessage) {
	var p struct {
		Issue struct {
			Code    string `json:"code"`
			Details struct {
				CSP *struct {
					BlockedURL         string `json:"blockedURL"`
					ViolatedDirective  string `json:"violatedDirective"`
					IsReportOnly       bool   `json:"isReportOnly"`
					SourceCodeLocation *struct {
						URL        string `json:"url"`
						LineNumber int    `json:"lineNumber"`
					} `json:"sourceCodeLocation"`
				} `json:"contentSecurityPolicyIssueDetails"`
				Generic *struct {
					ErrorType string `json:"errorType"`
				} `json:"genericIssueDetails"`
			} `json:"details"`
		} `json:"issue"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	is := p.Issue
	e := ConsoleEntry{Level: "warn", Kind: KindIssue, Source: SourceAudit, Code: is.Code, Text: "audit issue " + is.Code}
	if g := is.Details.Generic; g != nil && g.ErrorType != "" {
		e.Text = "audit issue " + is.Code + ": " + g.ErrorType
	}
	if csp := is.Details.CSP; csp != nil {
		e.Text = "CSP issue: " + csp.ViolatedDirective + " blocked " + RedactURL(csp.BlockedURL)
		if csp.BlockedURL == "" {
			e.Text = "CSP issue: " + csp.ViolatedDirective + " blocked an inline resource"
		}
		if !csp.IsReportOnly {
			e.Level = "error"
		}
		if loc := csp.SourceCodeLocation; loc != nil {
			e.URL, e.Line = RedactURL(loc.URL), loc.LineNumber+1
		}
	}
	c.addConsole(e)
}

type requestInfo struct {
	URL      string            `json:"url"`
	Method   string            `json:"method"`
	Headers  map[string]string `json:"headers"`
	PostData string            `json:"postData"`
}

type responseInfo struct {
	URL               string            `json:"url"`
	Status            float64           `json:"status"`
	StatusText        string            `json:"statusText"`
	Headers           map[string]string `json:"headers"`
	MimeType          string            `json:"mimeType"`
	EncodedDataLength float64           `json:"encodedDataLength"`
}

func (c *Collector) onRequest(raw json.RawMessage) {
	var p struct {
		RequestID        string        `json:"requestId"`
		Timestamp        float64       `json:"timestamp"`
		WallTime         float64       `json:"wallTime"`
		Type             string        `json:"type"`
		Request          requestInfo   `json:"request"`
		RedirectResponse *responseInfo `json:"redirectResponse"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	u, err := url.Parse(p.Request.URL)
	if err != nil || strings.HasPrefix(p.Request.URL, "data:") {
		return
	}
	if IsInfraPath(u.Path) {
		c.skip[p.RequestID] = true
		return
	}
	delete(c.skip, p.RequestID)
	if p.RedirectResponse != nil {
		c.store.FinishRequest(c.key(p.RequestID), func(e *NetworkEntry, start float64) bool {
			e.Status = int(p.RedirectResponse.Status)
			e.StatusText = p.RedirectResponse.StatusText
			e.ResponseHeaders = RedactHeaders(p.RedirectResponse.Headers)
			e.DurationMs = (p.Timestamp - start) * 1000
			return false
		})
	}
	e := NetworkEntry{
		Method:         p.Request.Method,
		URL:            RedactURL(p.Request.URL),
		Path:           u.Path,
		RPC:            RPCName(u.Path),
		Type:           p.Type,
		RequestHeaders: RedactHeaders(p.Request.Headers),
		RequestBody:    RedactBody(p.Request.PostData),
	}
	if p.WallTime > 0 {
		sec := int64(p.WallTime)
		e.Time = time.Unix(sec, int64((p.WallTime-float64(sec))*1e9)).UTC().Format(time.RFC3339Nano)
	}
	longLived := p.Type == "EventSource" || p.Type == "WebSocket"
	e.Target = c.target
	if c.target != "" {
		c.open[c.key(p.RequestID)] = true
	}
	c.store.BeginRequest(c.key(p.RequestID), e, p.Timestamp, longLived)
}

func (c *Collector) onResponse(raw json.RawMessage) {
	var p struct {
		RequestID string       `json:"requestId"`
		Type      string       `json:"type"`
		Response  responseInfo `json:"response"`
	}
	if json.Unmarshal(raw, &p) != nil || c.skip[p.RequestID] {
		return
	}
	r := p.Response
	c.store.UpdateRequest(c.key(p.RequestID), func(e *NetworkEntry) {
		e.Status = int(r.Status)
		e.StatusText = r.StatusText
		e.MimeType = r.MimeType
		e.ResponseHeaders = RedactHeaders(r.Headers)
		if e.Code == "" {
			e.Code = headerCode(r.Headers)
		}
	})
}

// headerCode returns an FW-* code carried by an x-fw-* response header.
func headerCode(h map[string]string) string {
	for name, v := range h {
		if strings.HasPrefix(strings.ToLower(name), "x-fw-") {
			if code := FindCode(v); code != "" {
				return code
			}
		}
	}
	return ""
}

func (c *Collector) onFinished(raw json.RawMessage) {
	var p struct {
		RequestID         string  `json:"requestId"`
		Timestamp         float64 `json:"timestamp"`
		EncodedDataLength float64 `json:"encodedDataLength"`
	}
	if json.Unmarshal(raw, &p) != nil || c.skip[p.RequestID] {
		delete(c.skip, p.RequestID)
		return
	}
	delete(c.open, c.key(p.RequestID))
	var wantBody bool
	c.store.FinishRequest(c.key(p.RequestID), func(e *NetworkEntry, start float64) bool {
		e.Size = int64(p.EncodedDataLength)
		e.DurationMs = (p.Timestamp - start) * 1000
		wantBody = (e.Status >= 400 || e.RPC != "") && e.Size <= maxBodyFetch && e.Type != "EventSource"
		return wantBody
	})
	if wantBody {
		c.wg.Add(1)
		go c.fetchBody(p.RequestID)
	}
}

// fetchBody reads a finished response's body for its error code and, redacted
// and cut, for fw_network includeBodies. It runs off the event loop because
// the protocol call waits for a reply that only this loop's connection delivers.
func (c *Collector) fetchBody(id string) {
	defer c.wg.Done()
	defer c.store.DoneBody()
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-c.ctx.Done():
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, 3*time.Second)
	defer cancel()
	out, err := c.sess.NetworkGetResponseBody(ctx, id)
	if err != nil || out.Base64Encoded {
		return
	}
	code := bodyCode(out.Body)
	body := RedactBody(out.Body)
	c.store.UpdateRequest(c.key(id), func(e *NetworkEntry) {
		e.ResponseBody = body
		if code != "" {
			e.Code = code
		}
	})
}

// bodyCode returns the "code" of a JSON error body, or "".
func bodyCode(body string) string {
	trimmed := strings.TrimSpace(body)
	if !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var v struct {
		Code any `json:"code"`
	}
	if json.Unmarshal([]byte(trimmed), &v) != nil {
		return ""
	}
	switch code := v.Code.(type) {
	case string:
		if len(code) <= 80 && !IsSensitiveName(code) {
			return code
		}
	case float64:
		return strconv.Itoa(int(code))
	}
	return ""
}

func (c *Collector) onFailed(raw json.RawMessage) {
	var p struct {
		RequestID     string  `json:"requestId"`
		Timestamp     float64 `json:"timestamp"`
		ErrorText     string  `json:"errorText"`
		Canceled      bool    `json:"canceled"`
		BlockedReason string  `json:"blockedReason"`
	}
	if json.Unmarshal(raw, &p) != nil || c.skip[p.RequestID] {
		return
	}
	delete(c.open, c.key(p.RequestID))
	c.store.FinishRequest(c.key(p.RequestID), func(e *NetworkEntry, start float64) bool {
		e.Failed = true
		e.ErrorText = p.ErrorText
		if p.Canceled && e.ErrorText == "" {
			e.ErrorText = "canceled"
		}
		if p.BlockedReason != "" {
			e.ErrorText += " (" + p.BlockedReason + ")"
		}
		e.DurationMs = (p.Timestamp - start) * 1000
		return false
	})
}

func (c *Collector) onWebSocketCreated(raw json.RawMessage) {
	var p struct {
		RequestID string `json:"requestId"`
		URL       string `json:"url"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	u, err := url.Parse(p.URL)
	if err != nil || IsInfraPath(u.Path) {
		c.skip[p.RequestID] = true
		return
	}
	c.store.BeginRequest(c.key(p.RequestID), NetworkEntry{Method: "WS", URL: RedactURL(p.URL), Path: u.Path, Type: "WebSocket", Target: c.target}, 0, true)
}

func (c *Collector) onWebSocketClosed(raw json.RawMessage) {
	var p struct {
		RequestID string `json:"requestId"`
	}
	if json.Unmarshal(raw, &p) != nil || c.skip[p.RequestID] {
		return
	}
	c.store.FinishRequest(c.key(p.RequestID), nil)
}

func (c *Collector) onWebSocketHandshake(raw json.RawMessage) {
	var p struct {
		RequestID string       `json:"requestId"`
		Response  responseInfo `json:"response"`
	}
	if json.Unmarshal(raw, &p) != nil || c.skip[p.RequestID] {
		return
	}
	for name, v := range p.Response.Headers {
		if strings.EqualFold(name, "Sec-WebSocket-Protocol") {
			c.store.SetSubprotocol(c.key(p.RequestID), v)
		}
	}
	c.store.UpdateRequest(c.key(p.RequestID), func(e *NetworkEntry) {
		e.Status = int(p.Response.Status)
		e.StatusText = p.Response.StatusText
		e.ResponseHeaders = RedactHeaders(p.Response.Headers)
	})
}

func (c *Collector) onWebSocketFrame(raw json.RawMessage, dir string) {
	var p struct {
		RequestID string `json:"requestId"`
		Response  struct {
			Opcode      float64 `json:"opcode"`
			PayloadData string  `json:"payloadData"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &p) != nil || c.skip[p.RequestID] {
		return
	}
	c.store.AddFrame(c.key(p.RequestID), dir, int(p.Response.Opcode), p.Response.PayloadData)
}
