package devtools_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func TestDevtoolsDefaultAndFWDev(t *testing.T) {
	devtools.Install(context.Background())

	if !devhook.Enabled {
		if got := devtools.Signals(); got != nil {
			t.Errorf("Signals() in !fwdev = %v, want nil", got)
		}
		if got := devtools.CausalTrace(); got != nil {
			t.Errorf("CausalTrace() in !fwdev = %v, want nil", got)
		}
		devtools.RecordLastError([]byte(`{"code":"FW-TEST"}`))
		if got := devtools.LastError(); got != nil {
			t.Errorf("LastError() in !fwdev = %v, want nil", got)
		}
		if devtools.SetSignal("k", "v") {
			t.Error("SetSignal() in !fwdev = true, want false")
		}
		return
	}

	// fwdev enabled:
	devhook.ResetCausal()
	devtools.RecordLastError(nil)
	if got := devtools.LastError(); got != nil {
		t.Fatalf("LastError() before record = %v, want nil", got)
	}
	if got := devtools.CausalTrace(); got != nil {
		t.Fatalf("CausalTrace() before record = %v, want nil", got)
	}

	valA := "hello"
	valB := 42
	devhook.RegisterSignal("b.count", func() any { return valB }, func(v any) bool {
		n, ok := v.(int)
		if !ok {
			return false
		}
		valB = n
		return true
	}, "int")
	devhook.RegisterSignal("a.name", func() any { return valA }, func(v any) bool {
		s, ok := v.(string)
		if !ok {
			return false
		}
		valA = s
		return true
	}, "string")
	t.Cleanup(func() {
		devhook.UnregisterSignal("a.name")
		devhook.UnregisterSignal("b.count")
		devhook.ResetCausal()
		devtools.RecordLastError(nil)
	})

	sigs := devtools.Signals()
	if len(sigs) < 2 {
		t.Fatalf("len(Signals()) = %d, want >= 2", len(sigs))
	}
	// Verify sorted order ("a.name" before "b.count").
	idxA, idxB := -1, -1
	for i, s := range sigs {
		if s.Key == "a.name" {
			idxA = i
		}
		if s.Key == "b.count" {
			idxB = i
		}
	}
	if idxA < 0 || idxB < 0 || idxA >= idxB {
		t.Fatalf("Signals() not sorted or missing keys: %+v", sigs)
	}

	if !devtools.SetSignal("a.name", "world") || valA != "world" {
		t.Errorf("SetSignal(a.name) failed, valA = %q", valA)
	}
	if devtools.SetSignal("", "x") || devtools.SetSignal("missing", "x") {
		t.Error("SetSignal with empty/missing key returned true")
	}

	devhook.RecordCausal(devhook.CausalEvent{Kind: "signal", Target: "a.name", Detail: "set"})
	trace := devtools.CausalTrace()
	if len(trace) != 1 || trace[0].Kind != "signal" || trace[0].Target != "a.name" {
		t.Fatalf("CausalTrace() = %+v, want 1 signal event", trace)
	}

	payload := []byte(`{"code":"FW-CONC-PANIC"}`)
	devtools.RecordLastError(payload)
	payload[0] = 'X' // mutate caller slice
	gotErr := devtools.LastError()
	if string(gotErr) != `{"code":"FW-CONC-PANIC"}` {
		t.Fatalf("LastError() = %q, want original JSON", gotErr)
	}
	gotErr[0] = 'Y' // mutate returned slice
	if string(devtools.LastError()) != `{"code":"FW-CONC-PANIC"}` {
		t.Fatal("LastError() did not return a defensive copy")
	}
	devtools.RecordLastError(nil)
	if devtools.LastError() != nil {
		t.Fatal("RecordLastError(nil) did not clear lastError")
	}
}
