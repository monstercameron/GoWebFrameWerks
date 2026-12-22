package app

import "testing"

func TestPanicTraceStartsAtThePanic(t *testing.T) {
	const stack = "goroutine 1 [running]:\napp.captureStack()\n\t/a/app.go:1 +0x1\npanic({0x1, 0x2})\n\t/go/panic.go:2 +0x2\nmain.pick(0x7)\n\t/m/main.go:3 +0x3\n"
	if got, want := panicTrace([]byte(stack)), "panic({0x1, 0x2})\n\t/go/panic.go:2 +0x2\nmain.pick(0x7)\n\t/m/main.go:3 +0x3\n"; got != want {
		t.Errorf("panicTrace = %q, want %q", got, want)
	}
	// Without a panic frame the stack stays whole, with one final newline.
	if got, want := panicTrace([]byte("goroutine 1 [running]:\nmain.f()")), "goroutine 1 [running]:\nmain.f()\n"; got != want {
		t.Errorf("panicTrace = %q, want %q", got, want)
	}
}
