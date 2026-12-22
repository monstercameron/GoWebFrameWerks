package devserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/netfault"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

var _ mcpserver.AgentFaultHub = (*AgentHub)(nil)

// NetFault implements mcpserver.AgentFaultHub. Only browsers the dev server
// owns can be faulted, because the faults are applied over the DevTools protocol.
func (h *AgentHub) NetFault(ctx context.Context, sessionID string, req netfault.Request) (netfault.State, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return netfault.State{}, err
	}
	if c := req.CloseSockets; c != nil && c.Method != "" {
		path, err := socketPathOfMethod(mb.store, c.Method)
		if err != nil {
			return netfault.State{}, err
		}
		resolved := *c
		resolved.URL, resolved.Method = path, ""
		req.CloseSockets = &resolved
	}
	st, err := mb.faults.Apply(ctx, req)
	st.SessionID = mb.sessionID
	return st, err
}

// SetOffline implements mcpserver.AgentFaultHub.
func (h *AgentHub) SetOffline(ctx context.Context, sessionID string, offline bool) (netfault.State, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return netfault.State{}, err
	}
	st, err := mb.faults.SetOffline(ctx, offline)
	st.SessionID = mb.sessionID
	return st, err
}

// socketPathOfMethod finds the path of the WebSocket that carried a gRPC-WS
// call of method, from the frames the dev server recorded. The path is what the
// injector matches, because the recorded URL has its sensitive query removed.
func socketPathOfMethod(store *telemetry.Store, method string) (string, error) {
	paths := map[string]bool{}
	for _, e := range store.Network(telemetry.NetworkQuery{}).Entries {
		for _, f := range e.Frames {
			if f.Method == method {
				paths[e.Path] = true
			}
		}
	}
	switch len(paths) {
	case 0:
		return "", &netfault.Error{Code: netfault.CodeNoSocket, Message: "no recorded gRPC-WS call of " + method + " to close"}
	case 1:
		for path := range paths {
			return path, nil
		}
	}
	return "", &netfault.Error{Code: netfault.CodeInvalid, Message: "closeSockets.method " + method + " is on more than one socket; close one of them with url"}
}
