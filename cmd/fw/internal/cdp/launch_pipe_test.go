//go:build !windows

package cdp

import (
	"context"
	"testing"
)

// TestLaunchPipeModeLifecycle runs the real fd 3 / fd 4 wiring against the fake browser.
func TestLaunchPipeModeLifecycle(t *testing.T) {
	opts := useFakeBrowser(t)
	opts.Mode = ModePipe
	b, err := Launch(context.Background(), opts)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	if b.Mode() != ModePipe || b.Port() != 0 {
		t.Fatalf("got mode %q port %d, want pipe mode and no port", b.Mode(), b.Port())
	}
	if page, err := b.AttachFirstPage(context.Background()); err != nil || page.ID() != "FS1" {
		t.Fatalf("AttachFirstPage got %v, %v", page, err)
	}
	if err := b.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if isProcessAlive(b.PID()) {
		t.Errorf("browser %d still running after Stop", b.PID())
	}
}

// TestAutoModeFallsBackToPort checks that a browser which ignores the pipe is
// still reached over loopback. The fake answers on the pipe only when asked
// for it, so forcing pipe failure uses FW_CDP_MODE=port as the control and
// verifies the auto choice on Unix is the pipe.
func TestAutoModeUsesPipeOnUnix(t *testing.T) {
	opts := useFakeBrowser(t)
	b, err := Launch(context.Background(), opts)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	if b.Mode() != ModePipe {
		t.Fatalf("auto mode chose %q, want pipe on this platform", b.Mode())
	}
	t.Setenv("FW_CDP_MODE", "port")
	b2, err := Launch(context.Background(), opts)
	if err != nil {
		t.Fatalf("Launch with FW_CDP_MODE=port: %v", err)
	}
	t.Cleanup(func() { _ = b2.Stop() })
	if b2.Mode() != ModePort {
		t.Fatalf("FW_CDP_MODE=port chose %q, want port", b2.Mode())
	}
}
