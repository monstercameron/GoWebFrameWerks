package mcpserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// AgentTelemetryHub is an optional capability interface on RuntimeHub for
// fw_console, fw_network, fw_wait_for and fw_screenshot. Results name where
// they were captured: "cdp" for a browser the dev server owns, "page" for a tab
// a person opened.
type AgentTelemetryHub interface {
	Console(ctx context.Context, sessionID string, q telemetry.ConsoleQuery) (telemetry.ConsoleResult, error)
	Network(ctx context.Context, sessionID string, q telemetry.NetworkQuery) (telemetry.NetworkResult, error)
	WaitFor(ctx context.Context, sessionID string, req telemetry.WaitRequest) (telemetry.WaitResult, error)
	Screenshot(ctx context.Context, sessionID string, req telemetry.ScreenshotRequest) (telemetry.ScreenshotResult, error)
}
