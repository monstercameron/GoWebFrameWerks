package devserver

import (
	"context"
	"time"
)

// replayDOMTimeout bounds the read of a managed page's serialized DOM.
const replayDOMTimeout = 10 * time.Second

// DOMHTML implements mcpserver.AgentReplayDOMHub: it returns the serialized
// document of a managed browser so fw_replay_run can hash and diff it. It reads
// the page through DevTools and runs no page code of the app. A tab a person
// opened is FW-BROWSER-NOT-MANAGED, because its DOM cannot be read without the
// in-page driver.
func (h *AgentHub) DOMHTML(ctx context.Context, sessionID string) (string, error) {
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, replayDOMTimeout)
	defer cancel()
	var html string
	if err := evalInto(ctx, mb.page, `document.documentElement ? document.documentElement.outerHTML : ""`, &html); err != nil {
		return "", err
	}
	return html, nil
}
