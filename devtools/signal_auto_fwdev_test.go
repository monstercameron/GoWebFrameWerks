//go:build fwdev

package devtools

import (
	"runtime"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestSignalsReportAutomaticNames checks that a signal without a DevKey is
// listed under its source location, flagged Auto, and that a DevKey replaces it
// with an explicit, unflagged entry.
func TestSignalsReportAutomaticNames(t *testing.T) {
	_, _, line, _ := runtime.Caller(0)
	rx.New(4)
	autoKey := "devtools/signal_auto_fwdev_test.go:" + strconv.Itoa(line+1)
	var found, flagged bool
	for _, s := range Signals() {
		if s.Key == autoKey {
			found = true
			flagged = s.Auto
		}
	}
	if !found || !flagged {
		t.Fatalf("automatic entry %q found=%v auto=%v", autoKey, found, flagged)
	}

	rx.New(5).DevKey("explicitFive")
	for _, s := range Signals() {
		if s.Key == "explicitFive" && s.Auto {
			t.Fatalf("explicit entry carries Auto=true")
		}
	}
}
