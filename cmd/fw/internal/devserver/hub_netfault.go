package devserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/netfault"
)

var _ mcpserver.AgentFaultHub = (*AgentHub)(nil)

// NetFault implements mcpserver.AgentFaultHub. Only browsers the dev server
// owns can be faulted, because the faults are applied over the DevTools protocol.
func (h *AgentHub) NetFault(ctx context.Context, sessionID string, req netfault.Request) (netfault.State, error) {
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return netfault.State{}, err
	}
	st, err := mb.faults.Apply(ctx, req)
	st.SessionID = mb.sessionID
	return st, err
}

// SetOffline implements mcpserver.AgentFaultHub.
func (h *AgentHub) SetOffline(ctx context.Context, sessionID string, offline bool) (netfault.State, error) {
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return netfault.State{}, err
	}
	st, err := mb.faults.SetOffline(ctx, offline)
	st.SessionID = mb.sessionID
	return st, err
}
