package devserver

import (
	"context"
	"encoding/json"
	"net"
	"time"
)

// sendPageChange sends a navigate or reload message to a page. When replaces is
// true and the page belongs to a managed browser, it returns only once the new
// document has connected. The old document stays connected until the server
// answers, so without that wait the caller's next click or read reached a
// document that was about to go away, and was lost with it.
//
// The wait is bounded by ctx and pageGapTimeout. A page that does not connect in
// that time, because it carries no dev client, is not an error here: the next
// call reports what it finds.
func (h *AgentHub) sendPageChange(ctx context.Context, sessionID string, replaces bool, message map[string]any, sent func(*sessionState)) error {
	msg, err := json.Marshal(message)
	if err != nil {
		return err
	}
	h.mu.Lock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		h.mu.Unlock()
		return err
	}
	if sent != nil {
		sent(st)
	}
	sid, old := st.info.ID, st.conn
	select {
	case st.sendCh <- msg:
	default:
		replaces = false
	}
	h.mu.Unlock()
	if !replaces || old == nil || h.browsers == nil {
		return nil
	}
	if _, managed := h.browsers.BySession(sid); managed {
		h.awaitNewPage(ctx, sid, old)
	}
	return nil
}

// awaitNewPage waits until session sid answers on a connection other than old.
func (h *AgentHub) awaitNewPage(ctx context.Context, sid string, old net.Conn) {
	ctx, cancel := context.WithTimeout(ctx, pageGapTimeout)
	defer cancel()
	poll := time.NewTicker(pageGapPoll)
	defer poll.Stop()
	for !h.answersOnNewConn(sid, old) {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		}
	}
}

func (h *AgentHub) answersOnNewConn(sid string, old net.Conn) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, ok := h.sessions[sid]
	return ok && st.conn != nil && st.conn != old && st.answersState
}

// navigationReplacesPage reports whether going to url gives a managed browser a
// new document of the app. A move to a fragment of the current page keeps the
// document, and another origin has no dev client that could connect, so neither
// is waited for.
func (h *AgentHub) navigationReplacesPage(ctx context.Context, sessionID, url string) bool {
	_, mb, err := h.sessionBrowser(sessionID)
	if err != nil || mb == nil {
		return false
	}
	target, err := json.Marshal(url)
	if err != nil {
		return false
	}
	result, err := mb.page.Evaluate(ctx, `(() => {
  const to = new URL(`+string(target)+`, location.href), bare = (u) => u.split("#")[0];
  return to.origin === location.origin && !(to.href.includes("#") && bare(to.href) === bare(location.href));
})()`, false)
	return err == nil && string(result.Value) == "true"
}
