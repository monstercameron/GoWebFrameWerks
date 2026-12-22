package devserver

import "github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"

var _ mcpserver.ServerLogHub = (*AgentHub)(nil)

// ServerLog implements mcpserver.ServerLogHub: the last n lines the app server
// wrote, oldest first. It is empty when the dev server runs no app server.
func (h *AgentHub) ServerLog(n int) []mcpserver.ServerLogLine {
	return h.upstream.ServerLog(n)
}

// ServerStartupFailure implements mcpserver.ServerLogHub: the failure of the
// app server's last start, or "" when it is up or was never started.
func (h *AgentHub) ServerStartupFailure() string {
	return h.upstream.StartupFailure()
}
