package devserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// errPageDisconnected is the reply an RPC gets when its page's socket closes
// while the RPC is waiting, as happens on every reload.
const errPageDisconnected = "browser session disconnected"

// pageGapTimeout bounds how long a call waits for a page that is reloading or
// reconnecting. A reload takes a fraction of a second, and a rebuild that
// reloads the page can take longer than that, so the call waits up to this
// long for the same session to answer again (#180).
const pageGapTimeout = 15 * time.Second

// pageGapPoll is how often a waiting call checks whether the page answers.
const pageGapPoll = 50 * time.Millisecond

// callSessionRPC sends one RPC to a page. When the page drops during the call,
// as a reload does, it waits for the same session to reconnect and asks once
// more, so an MCP call made during the gap is answered by the new page and not
// failed. The session ID carries over because the page keeps it in
// sessionStorage.
func (h *AgentHub) callSessionRPC(ctx context.Context, sessionID, method string, params any, defaultTimeout time.Duration, out any) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	sid, err := h.callSessionRPCOnce(ctx, sessionID, method, params, defaultTimeout, out)
	if err == nil || !isPageGap(err) {
		return sid, err
	}
	if sid == "" {
		sid = sessionID
	}
	if !h.awaitPage(ctx, sid) {
		return sid, err
	}
	return h.callSessionRPCOnce(ctx, sid, method, params, defaultTimeout, out)
}

// isPageGap reports whether err means the page is gone for now, not that the
// call itself was wrong.
func isPageGap(err error) bool {
	return err.Error() == errPageDisconnected || strings.Contains(err.Error(), "has no active WebSocket connection")
}

// awaitPage waits until session sid has a connection that answers state RPCs,
// for at most pageGapTimeout or until ctx ends. It reports whether it arrived.
func (h *AgentHub) awaitPage(ctx context.Context, sid string) bool {
	if sid == "" {
		return false
	}
	deadline := time.NewTimer(pageGapTimeout)
	defer deadline.Stop()
	poll := time.NewTicker(pageGapPoll)
	defer poll.Stop()
	for {
		if h.pageAnswers(sid) {
			return true
		}
		if !h.mayAwaitPage(sid) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-poll.C:
		}
	}
}

// pageAnswers reports whether session sid has a live page that answers RPCs.
func (h *AgentHub) pageAnswers(sid string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, ok := h.sessions[sid]
	return ok && st.conn != nil && st.answersState
}

// awaitManagedPage waits for the page of a managed browser to reconnect under
// its session ID after a navigation or reload. A session that is not a managed
// browser is not waited for, so an unknown ID still fails at once.
func (h *AgentHub) awaitManagedPage(ctx context.Context, sid string) {
	if sid == "" || h.browsers == nil {
		return
	}
	if _, ok := h.browsers.BySession(sid); !ok {
		return
	}
	h.awaitPage(ctx, sid)
}

// codePageLost is the code of pageLostAfterSend; it is FW-MCP-PAGE-LOST in
// internal/errcode and docs/error-codes.md.
const codePageLost = "FW-MCP-PAGE-LOST"

// pageReadOnlyRPC lists the RPCs that only read the page. When the page drops
// after one was sent, the call is sent again to the page that reconnects. Every
// other RPC may change the page (a signal set, a drive, a probe), so it is not
// sent again: it may have run already, and a repeated click can post a form
// twice. A method missing from this list counts as a write.
var pageReadOnlyRPC = map[string]bool{
	"inspect":       true,
	"snapshot":      true,
	"why":           true,
	"breaks":        true,
	"stack":         true,
	"componentTree": true,
	"component":     true,
	"highlight":     true,
	"console":       true,
	"network":       true,
	"waitFor":       true,
	"signals":       true,
	"ownerTree":     true,
	"causal":        true,
}

// markDelivered records that an RPC frame is being written to st's page. It runs
// before the write, so a close that races the write cannot leave a frame that
// may have reached the page unmarked.
func (h *AgentHub) markDelivered(st *sessionState, frame []byte) {
	var head struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if err := json.Unmarshal(frame, &head); err != nil || head.Type != "rpc:request" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if st.delivered == nil {
		st.delivered = make(map[string]bool)
	}
	st.delivered[head.ID] = true
}

// sentToPage reports whether the RPC reqID of st was written to its page.
func (h *AgentHub) sentToPage(st *sessionState, reqID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return st.delivered[reqID]
}

// pageLostAfterSend is the error of a state-changing RPC whose page disconnected
// after the request reached it. The action may or may not have run, so it is
// not sent again; the error is not retryable.
func pageLostAfterSend(method, sid string) error {
	return &mcpserver.RemoteToolError{
		Code:      codePageLost,
		Message:   fmt.Sprintf("the page of session %q disconnected after %s was sent to it, so the action may or may not have run; it was not sent again", sid, method),
		Hint:      "Check the page state (fw_signal_list, fw_snapshot) before repeating the action.",
		Retryable: false,
	}
}

// sessionGraceWindow is how long a call for a session whose socket just closed
// waits for the page to reconnect under the same ID (#180). A reload or a dropped
// connection is back within moments; the window covers a slow reconnect too.
const sessionGraceWindow = pageGapTimeout

// droppedRetention is how long the hub keeps the ID of a dropped session after
// its window, so a call that comes later fails as page-lost, not unknown. The
// record is bounded in age and count, so the hub's memory stays bounded.
const droppedRetention = 5 * time.Minute

// droppedCap bounds how many dropped session IDs the hub keeps.
const droppedCap = 64

// clock is the hub's time: h.now, which tests replace with a fake clock.
func (h *AgentHub) clock() time.Time {
	if h.now == nil {
		return time.Now()
	}
	return h.now()
}

// rememberDroppedLocked records that session st, with ID sid, lost its socket
// now. A session the dev server closed on purpose is not remembered, so a call
// for it fails at once with unknown session. The caller holds h.mu.
func (h *AgentHub) rememberDroppedLocked(sid string, st *sessionState) {
	if st.closing {
		return
	}
	now := h.clock()
	if h.dropped == nil {
		h.dropped = make(map[string]time.Time)
	}
	for id, at := range h.dropped {
		if now.Sub(at) >= droppedRetention {
			delete(h.dropped, id)
		}
	}
	h.dropped[sid] = now
	for len(h.dropped) > droppedCap {
		oldest, oldestAt := "", time.Time{}
		for id, at := range h.dropped {
			if oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = id, at
			}
		}
		delete(h.dropped, oldest)
	}
}

// markClosing records that the managed browser of sid is closed on purpose: its
// socket closing is not a drop, and a call for it does not wait (#180).
func (h *AgentHub) markClosing(sid string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if st, ok := h.sessions[sid]; ok {
		st.closing = true
	}
	delete(h.dropped, sid)
}

// sessionInGap reports whether sid is gone but still inside its grace window, so
// a call for it should wait for the page to reconnect.
func (h *AgentHub) sessionInGap(sid string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if _, live := h.sessions[sid]; live {
		return false
	}
	at, gone := h.dropped[sid]
	return gone && h.clock().Before(at.Add(sessionGraceWindow))
}

// awaitSessionGap makes a call for session sid wait while the session is in its
// grace window, until the page reconnects under sid, the window ends, or ctx ends.
// An ID the hub never saw, or one closed on purpose, returns at once, so the
// call then fails with unknown session.
func (h *AgentHub) awaitSessionGap(ctx context.Context, sid string) {
	if sid == "" || !h.sessionInGap(sid) {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	h.gapWaiters.Add(1)
	defer h.gapWaiters.Add(-1)
	tick := time.NewTicker(pageGapPoll)
	defer tick.Stop()
	for h.sessionInGap(sid) {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// pageGoneError is the error for a call whose session's window has ended: the
// page is gone, and the call says so instead of reporting an unknown session.
func pageGoneError(sid string) error {
	return fmt.Errorf("session %q has no active WebSocket connection: its page closed and did not reconnect within %s", sid, sessionGraceWindow)
}

// mayAwaitPage reports whether a call that lost its page may still wait for it:
// the session is live, or it is in its grace window, or it is a managed browser
// that has not connected yet. Anything else would wait for nothing.
func (h *AgentHub) mayAwaitPage(sid string) bool {
	h.mu.RLock()
	_, live := h.sessions[sid]
	at, gone := h.dropped[sid]
	h.mu.RUnlock()
	if live {
		return true
	}
	if gone {
		return h.clock().Before(at.Add(sessionGraceWindow))
	}
	if h.browsers == nil {
		return false
	}
	_, managed := h.browsers.BySession(sid)
	return managed
}

// liveSessionGap is liveSession for a call that may have lost its page. The page
// can drop between awaitSessionGap, which saw it live, and this lookup, so a page
// that is gone inside its grace window is waited for once, then looked up again.
func (h *AgentHub) liveSessionGap(ctx context.Context, sessionID string) (string, bool, error) {
	sid, live, err := h.liveSession(sessionID)
	if err != nil && isPageGap(err) && h.awaitPage(ctx, sessionID) {
		return h.liveSession(sessionID)
	}
	return sid, live, err
}
