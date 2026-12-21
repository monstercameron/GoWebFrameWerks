package delvetest

import (
	"os"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

// requireDlvEnv names the switch that turns a missing dlv from a skip into a
// failure. CI sets it, so the real-debugger tests can never pass by skipping.
const requireDlvEnv = "FW_REQUIRE_DLV"

// RequireDlv returns the path of the dlv that a real-debugger test drives. When
// dlv is missing it skips the test, unless FW_REQUIRE_DLV=1, in which case it
// fails the test.
func RequireDlv(t testing.TB) string {
	t.Helper()
	p, err := delve.FindDlv()
	if err == nil {
		return p
	}
	if os.Getenv(requireDlvEnv) == "1" {
		t.Fatalf("dlv is required because %s=1: %v", requireDlvEnv, err)
	}
	t.Skipf("dlv is not available: %v", err)
	return ""
}
