package mcpserver

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
)

// serverLogDefaultLines and serverLogMaxLines bound how many app-server lines
// one fw_server_log call returns.
const (
	serverLogDefaultLines = 200
	serverLogMaxLines     = 500
	// serverPanicMaxLines caps the stack excerpt returned for the last panic.
	serverPanicMaxLines = 80
)

// ServerLogLine is one line the app server wrote to stdout or stderr. Text is
// redacted before it is stored, so no token printed by the app reaches a client.
type ServerLogLine struct {
	Seq    uint64 `json:"seq"`
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

// ServerLogHub is the optional interface of a hub that supervises the app
// server, which is the dev server's AgentHub. A hub without it answers
// fw_server_log by asking the dev server over its MCP endpoint.
type ServerLogHub interface {
	// ServerLog returns the last n lines the app server wrote, oldest first;
	// n <= 0 returns every line kept.
	ServerLog(n int) []ServerLogLine
	// ServerStartupFailure returns the failure of the app server's last start,
	// or "" when it started or has not been started.
	ServerStartupFailure() string
}

// ServerLogData is the payload of fw_server_log and of the server section that
// fw_build and fw_crash_report attach.
type ServerLogData struct {
	Lines          []ServerLogLine `json:"lines"`
	Panic          string          `json:"panic,omitempty"`
	StartupFailure string          `json:"startupFailure,omitempty"`
}

// NewServerLogData builds the payload from the lines and the startup failure.
// Lines keeps the last n lines, but Panic is searched in all of them: a caller
// that asks for a few lines must still see the panic that ended the server.
func NewServerLogData(lines []ServerLogLine, startupFailure string, n int) ServerLogData {
	if lines == nil {
		lines = []ServerLogLine{}
	}
	if n <= 0 {
		n = serverLogDefaultLines
	}
	panicText := serverPanic(lines)
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return ServerLogData{
		Lines:          lines,
		Panic:          panicText,
		StartupFailure: startupFailure,
	}
}

// serverPanic returns the text from the last "panic:" or "fatal error:" line
// through the end of lines, capped at serverPanicMaxLines. It is "" when there
// is no such line.
func serverPanic(lines []ServerLogLine) string {
	start := -1
	for i, ln := range lines {
		if strings.HasPrefix(ln.Text, "panic: ") || strings.HasPrefix(ln.Text, "fatal error: ") {
			start = i
		}
	}
	if start < 0 {
		return ""
	}
	rest := lines[start:]
	if len(rest) > serverPanicMaxLines {
		rest = rest[:serverPanicMaxLines]
	}
	parts := make([]string, 0, len(rest))
	for _, ln := range rest {
		parts = append(parts, ln.Text)
	}
	return strings.Join(parts, "\n")
}

// buildOutput is the fw_build payload: the build result and the app server's
// output at the time of the build.
type buildOutput struct {
	builder.BuildResult
	Server *ServerLogData `json:"server"`
}

// serverOutput returns the app server's output for a tool that reports on a
// build or a crash. It is nil when no dev server answers, and it never fails
// the tool that asks.
func (s *Server) serverOutput(ctx context.Context, n int) *ServerLogData {
	if hub, ok := s.opts.Runtime.(ServerLogHub); ok {
		data := NewServerLogData(hub.ServerLog(0), hub.ServerStartupFailure(), n)
		return &data
	}
	res, rpcErr := s.forwardRuntimeTool(ctx, "fw_server_log", map[string]any{"lines": n})
	if rpcErr != nil || res.IsError || len(res.Content) == 0 {
		return nil
	}
	var env struct {
		OK   bool          `json:"ok"`
		Data ServerLogData `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &env); err != nil || !env.OK {
		return nil
	}
	return &env.Data
}

// serverLogLines reads the optional lines argument of fw_server_log.
func serverLogLines(args map[string]any) int {
	n, _ := args["lines"].(float64)
	if n <= 0 {
		return serverLogDefaultLines
	}
	return min(int(n), serverLogMaxLines)
}

func (s *Server) registerServerLogTools() {
	s.registerTool(toolDef{
		Name: "fw_server_log",
		Description: "Return the recent output of the app server (stdout and stderr, redacted, with the last panic " +
			"and any startup failure). Use it when a build, a page or a crash report points at the server.",
		InputSchema: objSchema(map[string]any{
			"lines": intProp("Recent lines to return (default 200, at most 500)"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if hub, ok := s.opts.Runtime.(ServerLogHub); ok {
				n := serverLogLines(args)
				data := NewServerLogData(hub.ServerLog(0), hub.ServerStartupFailure(), n)
				return toolOK("", data), nil
			}
			return s.forwardRuntimeTool(ctx, "fw_server_log", args)
		},
	})
}
