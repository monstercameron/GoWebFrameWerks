package mcpserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/netfault"
)

// AgentFaultHub is an optional capability interface on RuntimeHub for
// fw_net_fault and fw_offline. Both work only on browsers the dev server owns.
type AgentFaultHub interface {
	NetFault(ctx context.Context, sessionID string, req netfault.Request) (netfault.State, error)
	SetOffline(ctx context.Context, sessionID string, offline bool) (netfault.State, error)
}
