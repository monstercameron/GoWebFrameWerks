//go:build !js || !wasm

package testkit_test

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type bugfixFatalSentinel struct{}

type bugfixFatalTB struct {
	testing.TB
	fatalMsg string
}

func (f *bugfixFatalTB) Helper() {}

func (f *bugfixFatalTB) Fatalf(format string, args ...any) {
	f.fatalMsg = fmt.Sprintf(format, args...)
	panic(bugfixFatalSentinel{})
}

func TestBugfixNilEnvAssertNoLeaks(t *testing.T) {
	var nilEnv *testkit.Env
	nilEnv.AssertNoLeaks()
}

func TestBugfixAssertNoLeaksDetectsLeakedGoroutine(t *testing.T) {
	if pprof.Lookup("goroutineleak") == nil {
		t.Skip("goroutineleak profile unavailable in this Go build")
	}
	if os.Getenv("FW_TEST_LEAK_SUBPROC") == "1" {
		spy := &bugfixFatalTB{TB: t}
		env := testkit.New(spy)

		started := make(chan struct{})
		go func() {
			ch := make(chan struct{})
			close(started)
			<-ch
		}()
		<-started
		runtime.Gosched()

		var caught bool
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(bugfixFatalSentinel); ok {
						caught = true
						return
					}
					panic(r)
				}
			}()
			env.AssertNoLeaks()
		}()
		if !caught || !strings.Contains(spy.fatalMsg, "leaked goroutine") {
			t.Fatalf("AssertNoLeaks failed to detect leaked goroutine: caught=%v msg=%q", caught, spy.fatalMsg)
		}
		return
	}

	// Run leak reproduction in a subprocess so the intentionally leaked goroutine
	// does not poison subsequent AssertNoLeaks calls in the parent test binary.
	cmd := exec.Command(os.Args[0], "-test.run=^TestBugfixAssertNoLeaksDetectsLeakedGoroutine$", "-test.v")
	cmd.Env = append(os.Environ(), "FW_TEST_LEAK_SUBPROC=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("leak detection subprocess failed: %v\n%s", err, string(out))
	}
}
