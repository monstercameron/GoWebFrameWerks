package devserver

import (
	"context"
	"time"
)

// replayDOMTimeout bounds the read of a managed page's serialized DOM.
const replayDOMTimeout = 10 * time.Second

// replayDOMExpr serializes the document with the values the dev server
// assigns per page load removed: the owner IDs on elements and the dev session
// token and state flags on the injected meta tags. The app's own markup is
// kept, so the same session replayed on a fresh page hashes the same.
const replayDOMExpr = `(function () {
  if (!document.documentElement) return "";
  var root = document.documentElement.cloneNode(true);
  var all = root.querySelectorAll("*");
  for (var i = 0; i < all.length; i++) all[i].removeAttribute("data-fw-owner");
  var metas = root.querySelectorAll('meta[name^="fw-dev"], meta[name="fw-request-id"]');
  for (var j = 0; j < metas.length; j++) metas[j].setAttribute("content", "");
  return root.outerHTML;
})()`

// DOMHTML implements mcpserver.AgentReplayDOMHub: it returns the serialized
// document of a managed browser so fw_replay_run can hash and diff it. It reads
// the page through DevTools and runs no page code of the app. A tab a person
// opened is FW-BROWSER-NOT-MANAGED, because its DOM cannot be read without the
// in-page driver.
func (h *AgentHub) DOMHTML(ctx context.Context, sessionID string) (string, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, replayDOMTimeout)
	defer cancel()
	var html string
	if err := evalInto(ctx, mb.page, replayDOMExpr, &html); err != nil {
		return "", err
	}
	return html, nil
}
