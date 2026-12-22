package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

// The browser and perf lanes need a running dev server. Without one each lane
// fails with a diagnostic that says how to start it, rather than passing.
func TestManagedLanesFailWithoutDevServer(t *testing.T) {
	dir := t.TempDir()
	for _, lane := range []string{"browser", "perf"} {
		res := RunManagedLane(context.Background(), dir, config.Config{}, lane, t.TempDir())
		if res.OK || len(res.Diagnostics) != 1 {
			t.Fatalf("%s lane without a dev server: got ok=%v diagnostics=%+v, want a failing lane", lane, res.OK, res.Diagnostics)
		}
		if !strings.Contains(res.Diagnostics[0].Hint, "fw dev") {
			t.Errorf("%s lane hint: got %q, want it to name fw dev", lane, res.Diagnostics[0].Hint)
		}
	}
}

// A project with no recorded sessions skips the browser lane with a note that
// says where to put them.
func TestBrowserReplayLaneSkipsWithoutSessions(t *testing.T) {
	dir := t.TempDir()
	res := runBrowserReplayLane(context.Background(), NewRemoteHub(dir), dir, t.TempDir())
	if !res.OK || !res.Skipped || !strings.Contains(res.Note, "tests/replay") {
		t.Fatalf("browser lane with no sessions: got %+v, want a skip that names tests/replay", res)
	}
}

// perfProblems applies the good thresholds: LCP and INP in milliseconds, CLS
// unitless. A missing LCP is a problem, and a missing INP is not.
func TestPerfProblemsAppliesThresholds(t *testing.T) {
	ms := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		v    perf.WebVitals
		want int
	}{
		{"within budget", perf.WebVitals{LCPMs: ms(800), INPMs: ms(50), CLS: 0.01}, 0},
		{"slow LCP", perf.WebVitals{LCPMs: ms(3000), CLS: 0}, 1},
		{"slow INP", perf.WebVitals{LCPMs: ms(800), INPMs: ms(300)}, 1},
		{"layout shift", perf.WebVitals{LCPMs: ms(800), CLS: 0.25}, 1},
		{"no LCP", perf.WebVitals{}, 1},
		{"no INP is fine", perf.WebVitals{LCPMs: ms(800)}, 0},
	}
	for _, tc := range cases {
		if got := perfProblems(tc.v); len(got) != tc.want {
			t.Errorf("%s: got %d problems %v, want %d", tc.name, len(got), got, tc.want)
		}
	}
}
