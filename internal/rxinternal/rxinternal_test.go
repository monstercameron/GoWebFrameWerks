package rxinternal

import "testing"

func TestUnregisteredHooksDoNotPanic(t *testing.T) {
	saved := hooks
	t.Cleanup(func() {
		hooks = saved
	})
	hooks = Hooks{}

	if got := NewChildOwners(nil, 4); got != nil {
		t.Fatalf("NewChildOwners() before Register = %v, want nil", got)
	}
	WatchWithOwner(nil, nil)
	SetAfterFlush(nil, nil)
	BeginMount(nil)
	EndMount(nil)
	DeferEffects(nil, true)
	SetBootData(nil, "k", []byte("v"))
	if raw, ok := BootData(nil, "k"); raw != nil || ok {
		t.Fatalf("BootData() before Register = (%v, %v), want (nil, false)", raw, ok)
	}

	// Verify Register wires through all 8 callbacks cleanly.
	called := 0
	Register(Hooks{
		NewChildOwners: func(any, int) any { called++; return "slab" },
		WatchWithOwner: func(any, any) { called++ },
		SetAfterFlush:  func(any, func()) { called++ },
		BeginMount:     func(any) { called++ },
		EndMount:       func(any) { called++ },
		DeferEffects:   func(any, bool) { called++ },
		SetBootData:    func(any, string, []byte) { called++ },
		BootData:       func(any, string) ([]byte, bool) { called++; return []byte("ok"), true },
	})

	if got := NewChildOwners("p", 1); got != "slab" {
		t.Fatalf("NewChildOwners() = %v, want slab", got)
	}
	WatchWithOwner("o", "fn")
	SetAfterFlush("rt", nil)
	BeginMount("rt")
	EndMount("rt")
	DeferEffects("rt", false)
	SetBootData("rt", "k", []byte("ok"))
	if raw, ok := BootData("rt", "k"); !ok || string(raw) != "ok" {
		t.Fatalf("BootData() = (%q, %v), want (ok, true)", string(raw), ok)
	}
	if called != 8 {
		t.Fatalf("called = %d, want 8", called)
	}
}
