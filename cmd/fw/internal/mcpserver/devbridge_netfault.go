package mcpserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/netfault"
)

var _ AgentFaultHub = (*RemoteHub)(nil)

// NetFault implements AgentFaultHub through the dev server. Only a request
// that changes something takes the write lease.
func (h *RemoteHub) NetFault(ctx context.Context, sessionID string, req netfault.Request) (netfault.State, error) {
	args := sessionArgs(sessionID, map[string]any{})
	if len(req.Rules) > 0 {
		args["rules"] = req.Rules
	}
	if req.Clear {
		args["clear"] = true
	}
	if req.CloseSockets != nil {
		args["closeSockets"] = req.CloseSockets
	}
	var st netfault.State
	call := h.callToolWith
	if req.Changes() {
		call = h.callMutatingToolWith
	}
	err := call(ctx, h.slow, "fw_net_fault", args, &st)
	return st, err
}

// SetOffline implements AgentFaultHub through the dev server.
func (h *RemoteHub) SetOffline(ctx context.Context, sessionID string, offline bool) (netfault.State, error) {
	var st netfault.State
	err := h.callMutatingToolWith(ctx, h.slow, "fw_offline", sessionArgs(sessionID, map[string]any{"offline": offline}), &st)
	return st, err
}
