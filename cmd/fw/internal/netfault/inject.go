package netfault

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// commandTimeout bounds one protocol command sent for a paused request.
const commandTimeout = 10 * time.Second

// Page is the part of a DevTools session the injector uses.
type Page interface {
	Call(ctx context.Context, method string, params, result any) error
	Subscribe(method string, buffer int) *cdp.Subscription
	NetworkEmulateConditions(ctx context.Context, offline bool, latency, download, upload int) error
	FetchEnable(ctx context.Context, patterns []cdp.FetchPattern) error
	FetchDisable(ctx context.Context) error
	FetchContinueRequest(ctx context.Context, requestID string) error
	FetchFailRequest(ctx context.Context, requestID, errorReason string) error
	FetchFulfillRequest(ctx context.Context, f cdp.FetchFulfill) error
	QueryObjects(ctx context.Context, prototypeObjectID, objectGroup string) (string, error)
}

// Injector applies faults to one page. Fetch interception is on only while
// rules exist. It is safe for concurrent use.
type Injector struct {
	page Page

	// op serializes Apply, SetOffline and Stop, so interception is armed and
	// disarmed by one caller at a time.
	op sync.Mutex

	// mu guards the fields below; no protocol call is made while it is held.
	mu      sync.Mutex
	rules   []*RuleState
	held    []string
	offline bool
	armed   *arming
	stopped bool
}

// arming is one period of interception, from Fetch.enable to Fetch.disable.
type arming struct {
	ctx    context.Context
	cancel context.CancelFunc
	sub    *cdp.Subscription
	wg     sync.WaitGroup
}

// New returns an injector for page with no faults.
func New(page Page) *Injector { return &Injector{page: page} }

// Apply performs req: clear, then install rules, then close sockets. It
// returns the state afterwards.
func (in *Injector) Apply(ctx context.Context, req Request) (State, error) {
	if err := Validate(req); err != nil {
		return State{}, err
	}
	in.op.Lock()
	defer in.op.Unlock()
	if req.Clear {
		if err := in.clear(ctx); err != nil {
			return State{}, err
		}
	}
	if len(req.Rules) > 0 {
		rules := make([]*RuleState, 0, len(req.Rules))
		for _, r := range req.Rules {
			rules = append(rules, &RuleState{Rule: r})
		}
		in.mu.Lock()
		in.rules = rules
		in.mu.Unlock()
		if err := in.arm(ctx); err != nil {
			in.mu.Lock()
			in.rules = nil
			in.mu.Unlock()
			return State{}, err
		}
	}
	closed := 0
	if req.CloseSockets != nil {
		n, err := in.closeSockets(ctx, *req.CloseSockets)
		if err != nil {
			return State{}, err
		}
		closed = n
	}
	st := in.State()
	st.ClosedSockets = closed
	return st, nil
}

// SetOffline turns offline emulation on or off. The page's navigator.onLine
// and its online and offline events follow.
func (in *Injector) SetOffline(ctx context.Context, offline bool) (State, error) {
	in.op.Lock()
	defer in.op.Unlock()
	err := in.page.NetworkEmulateConditions(ctx, offline, 0, -1, -1)
	if err != nil {
		return State{}, err
	}
	in.mu.Lock()
	in.offline = offline
	in.mu.Unlock()
	return in.State(), nil
}

// State returns the rules in force, their hit counts and whether the page is offline.
func (in *Injector) State() State {
	in.mu.Lock()
	defer in.mu.Unlock()
	st := State{Rules: make([]RuleState, 0, len(in.rules)), Offline: in.offline, Held: len(in.held)}
	for _, r := range in.rules {
		st.Rules = append(st.Rules, *r)
	}
	return st
}

// Stop removes every rule and ends the injector's goroutines. It is called
// when the browser session ends; the browser may already be gone.
func (in *Injector) Stop() {
	in.op.Lock()
	defer in.op.Unlock()
	in.mu.Lock()
	in.stopped = true
	in.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	// A dead browser rejects the commands; its faults ended with it.
	_ = in.clear(ctx)
}

// arm enables interception if it is not on. The caller holds op.
func (in *Injector) arm(ctx context.Context) error {
	in.mu.Lock()
	armed, stopped := in.armed != nil, in.stopped
	in.mu.Unlock()
	if stopped {
		return &Error{Code: cdp.CodeClosed, Message: "the browser session has ended"}
	}
	if armed {
		return nil
	}
	a := &arming{sub: in.page.Subscribe(cdp.EventFetchRequestPaused, 4096)}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.wg.Add(1)
	go in.loop(a)
	err := in.page.FetchEnable(ctx, []cdp.FetchPattern{{URLPattern: "*", RequestStage: "Request"}})
	if err != nil {
		a.cancel()
		a.sub.Close()
		a.wg.Wait()
		return err
	}
	in.mu.Lock()
	in.armed = a
	in.mu.Unlock()
	return nil
}

// clear removes the rules, lets held and delayed requests reach the server and
// turns interception off. The caller holds op.
func (in *Injector) clear(ctx context.Context) error {
	in.mu.Lock()
	a := in.armed
	in.armed, in.rules = nil, nil
	in.mu.Unlock()
	if a == nil {
		return nil
	}
	// Cancel first: the loop stops and delayed requests are released.
	a.cancel()
	a.wg.Wait()
	in.mu.Lock()
	held := in.held
	in.held = nil
	in.mu.Unlock()
	for _, id := range held {
		// The page may have canceled the request already; that is not an error.
		_ = in.resume(ctx, id)
	}
	// Disabling also resumes anything still paused.
	err := in.page.FetchDisable(ctx)
	a.sub.Close()
	return err
}

type pausedRequest struct {
	RequestID string `json:"requestId"`
	Request   struct {
		URL string `json:"url"`
	} `json:"request"`
}

func (in *Injector) loop(a *arming) {
	defer a.wg.Done()
	for {
		select {
		case <-a.ctx.Done():
			return
		case ev, ok := <-a.sub.C:
			if !ok {
				return
			}
			var p pausedRequest
			if json.Unmarshal(ev.Params, &p) == nil && p.RequestID != "" {
				in.handle(a, p)
			}
		}
	}
}

// pick returns a copy of the first rule that applies to the request and counts the hit.
func (in *Injector) pick(rawURL string) (Rule, bool) {
	u, err := url.Parse(rawURL)
	if err != nil || telemetry.IsInfraPath(u.Path) {
		// The dev server's own routes are never faulted: the tools need them.
		return Rule{}, false
	}
	rpc := telemetry.RPCName(u.Path)
	in.mu.Lock()
	defer in.mu.Unlock()
	for _, r := range in.rules {
		if r.Spent || !r.matches(rawURL, rpc) {
			continue
		}
		r.Hits++
		if n := r.limit(); n > 0 && r.Hits >= n {
			r.Spent = true
		}
		return r.Rule, true
	}
	return Rule{}, false
}

func (in *Injector) handle(a *arming, p pausedRequest) {
	rule, ok := in.pick(p.Request.URL)
	switch {
	case !ok:
		in.run(func(ctx context.Context) error { return in.resume(ctx, p.RequestID) })
	case rule.Hang:
		in.mu.Lock()
		in.held = append(in.held, p.RequestID)
		in.mu.Unlock()
	case rule.DelayMs > 0:
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			timer := time.NewTimer(time.Duration(rule.DelayMs) * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
				in.finish(p.RequestID, rule)
			case <-a.ctx.Done():
				in.run(func(ctx context.Context) error { return in.resume(ctx, p.RequestID) })
			}
		}()
	default:
		in.finish(p.RequestID, rule)
	}
}

// finish ends a paused request the way rule says.
func (in *Injector) finish(id string, rule Rule) {
	in.run(func(ctx context.Context) error {
		switch {
		case rule.Abort:
			return in.page.FetchFailRequest(ctx, id, "Failed")
		case rule.Status != 0:
			return in.page.FetchFulfillRequest(ctx, fulfillParams(id, rule))
		default:
			return in.resume(ctx, id)
		}
	})
}

// run sends one command with its own deadline. An error means the page
// canceled the request or the browser is gone; neither can be reported to anyone.
func (in *Injector) run(send func(ctx context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	_ = send(ctx)
}

func (in *Injector) resume(ctx context.Context, id string) error {
	return in.page.FetchContinueRequest(ctx, id)
}

func fulfillParams(id string, rule Rule) cdp.FetchFulfill {
	body := rule.responseBody()
	names := make([]string, 0, len(rule.Headers))
	hasType := false
	for name := range rule.Headers {
		names = append(names, name)
		hasType = hasType || strings.EqualFold(name, "Content-Type")
	}
	slices.Sort(names)
	headers := make([]cdp.FetchHeader, 0, len(names)+2)
	for _, name := range names {
		headers = append(headers, cdp.FetchHeader{Name: name, Value: rule.Headers[name]})
	}
	if !hasType && len(body) > 0 {
		contentType := "text/plain; charset=utf-8"
		switch {
		case rule.BodyBase64 != "":
			contentType = "application/octet-stream"
		case json.Valid(body):
			contentType = "application/json"
		}
		headers = append(headers, cdp.FetchHeader{Name: "Content-Type", Value: contentType})
	}
	headers = append(headers, cdp.FetchHeader{Name: "Content-Length", Value: strconv.Itoa(len(body))})
	return cdp.FetchFulfill{RequestID: id, ResponseCode: rule.Status, ResponseHeaders: headers, Body: body}
}

// closeSockets closes the page's live WebSockets that match c. It finds them
// with Runtime.queryObjects, so nothing is added to the page beforehand.
func (in *Injector) closeSockets(ctx context.Context, c SocketClose) (int, error) {
	const group = "fw-netfault"
	var proto struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	err := in.page.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "WebSocket.prototype", "objectGroup": group}, &proto)
	if err != nil {
		return 0, err
	}
	// Releasing is best effort: the group dies with the page either way.
	defer func() {
		_ = in.page.Call(ctx, "Runtime.releaseObjectGroup", map[string]any{"objectGroup": group}, nil)
	}()
	foundID, err := in.page.QueryObjects(ctx, proto.Result.ObjectID, group)
	if err != nil {
		return 0, err
	}
	var urls struct {
		Result struct {
			Value []string `json:"value"`
		} `json:"result"`
	}
	err = in.page.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId":            foundID,
		"functionDeclaration": "function () { return this.map((s, i) => s.readyState < 2 ? s.url : ''); }",
		"returnByValue":       true,
	}, &urls)
	if err != nil {
		return 0, err
	}
	var picked []int
	for i, raw := range urls.Result.Value {
		u, perr := url.Parse(raw)
		if raw == "" || perr != nil || telemetry.IsInfraPath(u.Path) || (c.URL != "" && !MatchURL(c.URL, raw)) {
			continue
		}
		picked = append(picked, i)
	}
	if len(picked) == 0 {
		return 0, &Error{Code: CodeNoSocket, Message: "no open WebSocket matches " + strconv.Quote(c.URL)}
	}
	code := c.Code
	if code == 0 {
		code = 1000
	}
	err = in.page.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId":            foundID,
		"functionDeclaration": "function (at, code, reason) { at.forEach((i) => this[i].close(code, reason)); }",
		"arguments":           []map[string]any{{"value": picked}, {"value": code}, {"value": c.Reason}},
		"returnByValue":       true,
	}, nil)
	if err != nil {
		return 0, err
	}
	return len(picked), nil
}
