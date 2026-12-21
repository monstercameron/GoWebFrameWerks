package mcpserver

import (
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

// RenderReplayTest renders the testkit regression test fw_replay_to_test
// produces for the .fwreplay.json document raw, with extra imports added for
// an AppFactory that names packages. fw debug replay and fw_debug_start use it,
// so a replay under the debugger runs exactly the test an export would write.
func RenderReplayTest(raw []byte, o delve.ReplayOptions) (string, error) {
	sess, err := decodeReplaySession(raw)
	if err != nil {
		return "", err
	}
	return renderReplayRegressionTestWithImports(o.PackageName, o.TestName, sess, o.Imports, o.AppFactory)
}
