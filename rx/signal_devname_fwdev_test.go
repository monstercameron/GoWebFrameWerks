//go:build fwdev

package rx_test

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// autoEntry returns the registry entry under key, if any.
func autoEntry(t *testing.T, key string) (devhook.SignalEntry, bool) {
	t.Helper()
	for _, e := range devhook.Signals() {
		if e.Key == key {
			return e, true
		}
	}
	return devhook.SignalEntry{}, false
}

func TestAutoSignalNamedFromCreationSite(t *testing.T) {
	_, _, line, _ := runtime.Caller(0)
	s := rx.New(7) // the registered name is this line
	key := "rx/signal_devname_fwdev_test.go:" + strconv.Itoa(line+1)
	e, ok := autoEntry(t, key)
	if !ok {
		t.Fatalf("no automatic entry %q; registry keys: %v", key, registryKeys())
	}
	if !e.Auto {
		t.Fatalf("entry %q has Auto=false, want true", key)
	}
	if got := e.Get(); got != 7 {
		t.Fatalf("Get() = %v, want 7", got)
	}
	if !e.Set(9) || s.Peek() != 9 {
		t.Fatalf("Set by automatic name did not write the signal, got %v", s.Peek())
	}
}

func TestAutoSignalNewEqualAlsoNamed(t *testing.T) {
	_, _, line, _ := runtime.Caller(0)
	rx.NewEqual([]int{1}, func(a, b []int) bool { return len(a) == len(b) })
	key := "rx/signal_devname_fwdev_test.go:" + strconv.Itoa(line+1)
	if _, ok := autoEntry(t, key); !ok {
		t.Fatalf("NewEqual did not register %q", key)
	}
}

func TestExplicitDevKeyReplacesAutomaticName(t *testing.T) {
	_, _, line, _ := runtime.Caller(0)
	s := rx.New(1).DevKey("explicitName")
	auto := "rx/signal_devname_fwdev_test.go:" + strconv.Itoa(line+1)
	if _, ok := autoEntry(t, auto); ok {
		t.Fatalf("automatic entry %q survived DevKey", auto)
	}
	e, ok := autoEntry(t, "explicitName")
	if !ok || e.Auto {
		t.Fatalf("explicit entry missing or marked automatic: ok=%v auto=%v", ok, e.Auto)
	}
	e.Set(3)
	if s.Peek() != 3 {
		t.Fatalf("explicit entry did not write the signal, got %v", s.Peek())
	}
}

func TestAutomaticNameStableAcrossRenders(t *testing.T) {
	// One creation site, many signals: the registry keeps one entry for the
	// site, holding the newest signal, so it cannot grow with renders.
	before := len(devhook.Signals())
	for i := range 50 {
		newAtSite(i)
	}
	if got := len(devhook.Signals()) - before; got > 1 {
		t.Fatalf("50 signals from one site added %d registry entries, want at most 1", got)
	}
	for _, e := range devhook.Signals() {
		if e.Auto && strings.HasPrefix(e.Key, "rx/signal_devname_fwdev_test.go:") && e.Get() == any(49) {
			return
		}
	}
	t.Fatalf("no automatic entry holds the newest signal (49); keys: %s", registryKeys())
}

// Two signals on one line get two names, in evaluation order, and the names are
// the same each time the line runs.
func TestAutomaticNamesForTwoSignalsOnOneLine(t *testing.T) {
	var a, b *rx.Signal[int]
	var line int
	for range 3 {
		_, _, line, _ = runtime.Caller(0)
		a, b = rx.New(1), rx.New(2)
	}
	key := "rx/signal_devname_fwdev_test.go:" + strconv.Itoa(line+1)
	for _, tc := range []struct {
		key  string
		want *rx.Signal[int]
	}{{key, a}, {key + "#2", b}} {
		e, ok := autoEntry(t, tc.key)
		if !ok {
			t.Fatalf("no entry %q; keys: %s", tc.key, registryKeys())
		}
		e.Set(40)
		if tc.want.Peek() != 40 {
			t.Fatalf("entry %q did not write its own signal", tc.key)
		}
		tc.want.Set(0)
	}
	if _, ok := autoEntry(t, key+"#3"); ok {
		t.Fatalf("a rerun of the line added a third name")
	}
}

// Inlined copies of one source call are one name, not one per copy.
func TestAutomaticNameSharedByCallersOfOneHelper(t *testing.T) {
	_, line := newAtOtherSite(1)
	newAtOtherSite(2)
	s, _ := newAtOtherSite(3)
	key := "rx/signal_devname_fwdev_test.go:" + strconv.Itoa(line)
	e, ok := autoEntry(t, key)
	if !ok {
		t.Fatalf("no entry %q; keys: %s", key, registryKeys())
	}
	e.Set(30)
	if s.Peek() != 30 {
		t.Fatalf("entry %q does not hold the newest signal", key)
	}
	for _, dup := range []string{key + "#2", key + "#3"} {
		if _, ok := autoEntry(t, dup); ok {
			t.Fatalf("callers of one helper added %q", dup)
		}
	}
}

// newAtOtherSite returns a signal and the line that created it.
func newAtOtherSite(v int) (*rx.Signal[int], int) {
	_, _, line, _ := runtime.Caller(0)
	return rx.New(v), line + 1
}

// Instantiations of a generic function share the name of its one call.
func TestAutomaticNameSharedByGenericInstantiations(t *testing.T) {
	line := newGeneric(1)
	newGeneric("two")
	newGeneric([2]int{})
	key := "rx/signal_devname_fwdev_test.go:" + strconv.Itoa(line)
	if _, ok := autoEntry(t, key); !ok {
		t.Fatalf("no entry %q; keys: %s", key, registryKeys())
	}
	for _, dup := range []string{key + "#2", key + "#3"} {
		if _, ok := autoEntry(t, dup); ok {
			t.Fatalf("instantiations added %q", dup)
		}
	}
}

func newGeneric[T comparable](v T) int {
	_, _, line, _ := runtime.Caller(0)
	rx.New(v)
	return line + 1
}

// newAtSite creates a signal from one call site, so every call shares a name.
func newAtSite(v int) *rx.Signal[int] {
	return rx.New(v)
}

func registryKeys() string {
	var keys []string
	for _, e := range devhook.Signals() {
		if strings.HasPrefix(e.Key, "rx/") {
			keys = append(keys, e.Key)
		}
	}
	return strings.Join(keys, ", ")
}
