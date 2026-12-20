//go:build !fwdev

package devtools_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TestBreakProbeDoNothingWithoutFWDev pins the default and production build contract:
// the whole Break and Probe surface exists with the same signatures as under -tags
// fwdev, stores nothing, and costs no allocation at the call site.
func TestBreakProbeDoNothingWithoutFWDev(t *testing.T) {
	fields := []devtools.Field{
		devtools.Int("qty", 2),
		devtools.Str("sku", "A1"),
		devtools.Bool("vip", true),
		devtools.Float("price", 9.5),
		devtools.Any("note", "x"),
	}
	devtools.Break("cart.add", fields...)
	devtools.Probe("cart.add", fields...)
	devtools.EnableProbes("cart.*")
	devtools.Probe("cart.add", fields...)

	if got := devtools.Breaks(); got != nil {
		t.Errorf("Breaks() = %v, want nil", got)
	}
	if got := devtools.BreakPoints(); got != nil {
		t.Errorf("BreakPoints() = %v, want nil", got)
	}
	if got := devtools.Probes("", 0); got != nil {
		t.Errorf("Probes() = %v, want nil", got)
	}
	if got := devtools.ProbePatterns(); got != nil {
		t.Errorf("ProbePatterns() = %v, want nil", got)
	}
	if bp, err := devtools.ConfigureBreak(devtools.BreakConfig{Label: "cart.add", Mode: devtools.BreakPause}); err == nil || bp != (devtools.BreakPoint{}) {
		t.Errorf("ConfigureBreak() = (%+v, %v), want a zero BreakPoint and an error", bp, err)
	} else if got, _ := errcode.CodeOf(err); got != errcode.DevtoolsUnavailable || !strings.Contains(err.Error(), "-tags fwdev") {
		t.Errorf("ConfigureBreak() error = %v (code %q), want code %q naming -tags fwdev", err, got, errcode.DevtoolsUnavailable)
	}
	if got := devtools.Stacks(); got.Text != "" || got.Goroutines != nil {
		t.Errorf("Stacks() = %+v, want the zero StackDump", got)
	}
	devtools.DisableProbes("")
	devtools.ResetBreaks()
	devtools.ResetProbes()

	allocs := testing.AllocsPerRun(100, func() {
		devtools.Break("cart.add", devtools.Int("qty", 2), devtools.Str("sku", "A1"), devtools.Any("note", "x"))
		devtools.Probe("cart.add", devtools.Int("qty", 2), devtools.Float("price", 9.5))
	})
	if allocs != 0 {
		t.Errorf("Break and Probe allocated %v times per call, want 0", allocs)
	}
}
