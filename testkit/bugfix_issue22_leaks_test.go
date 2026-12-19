//go:build !js || !wasm

package testkit_test

import (
	"fmt"
	"runtime/pprof"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// bugfixLeakSpyTB records Logf output so the test can see what AssertNoLeaks
// reports about the checks it could not run.
type bugfixLeakSpyTB struct {
	testing.TB
	logs []string
}

func (s *bugfixLeakSpyTB) Helper() {}
func (s *bugfixLeakSpyTB) Logf(format string, args ...any) {
	s.logs = append(s.logs, fmt.Sprintf(format, args...))
}
func (s *bugfixLeakSpyTB) Fatalf(format string, args ...any) {
	s.logs = append(s.logs, "FATAL "+fmt.Sprintf(format, args...))
}

// On toolchains without the goroutineleak profile (Go 1.25.0) the goroutine
// half of AssertNoLeaks cannot run; it must say so rather than pass silently.
func TestBugfixIssue22AssertNoLeaksReportsSkippedGoroutineCheck(t *testing.T) {
	if pprof.Lookup("goroutineleak") != nil {
		t.Skip("goroutineleak profile available: the goroutine check runs and needs no log")
	}
	spy := &bugfixLeakSpyTB{TB: t}
	env := testkit.New(spy)
	env.AssertNoLeaks()
	for _, msg := range spy.logs {
		if strings.Contains(msg, "goroutineleak") {
			return
		}
	}
	t.Errorf("AssertNoLeaks logs = %q, want a message that the goroutine leak check was skipped", spy.logs)
}
