package tools

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// ManagedLaneRunner runs a lane through the managed browser sessions of the dev
// server that runs for projectDir: the "browser" lane replays the recorded
// sessions under tests/replay, and the "perf" lane reads the Web Vitals of a
// page. A failing run writes its artifacts under artifactDir. It is a parameter
// because the runner needs the dev server, which imports this package; cmd/fw
// passes mcpserver.RunManagedLane.
type ManagedLaneRunner func(ctx context.Context, projectDir string, cfg config.Config, lane, artifactDir string) LaneResult
